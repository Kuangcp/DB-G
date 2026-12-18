package plan

import (
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// parseDuckDB 解析 EXPLAIN 的 physical_plan 文本。DuckDB 输出是带边框的算子块，
// 目前按块提取算子名与详情；块之间的父子关系由边框连接线表达，v1 先返回平铺
// 列表（UI 仍可完整展示每个算子），后续再补严格的树关系。
func parseDuckDB(columns []string, rows [][]any) ([]PlanNode, error) {
	raw := ""
	// EXPLAIN 的列名随版本变化（physical_plan / explain_value），直接找包含
	// 计划边框的单元格最稳。
	for _, row := range rows {
		for _, v := range row {
			text := cell([][]any{{v}}, 0, 0)
			if strings.Contains(text, "╭") || strings.Contains(text, "┌") {
				raw = text
				break
			}
		}
		if raw != "" {
			break
		}
	}
	if raw == "" {
		for i, name := range columns {
			if strings.EqualFold(name, "physical_plan") {
				for _, row := range rows {
					if i < len(row) {
						if text := cell([][]any{row}, 0, i); text != "" {
							raw = text
						}
					}
				}
				break
			}
		}
	}
	if raw == "" {
		raw = rawText(columns, rows)
	}
	nodes := parseDuckDBPlan(raw)
	if len(nodes) == 0 {
		return nil, errors.New("DuckDB 计划为空或格式未知")
	}
	return nodes, nil
}

func parseDuckDBPlan(raw string) []PlanNode {
	lines := strings.Split(raw, "\n")
	var nodes []PlanNode
	var current *PlanNode
	pendingLegacy := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "╭"):
			name := duckDBBoxName(trimmed)
			if name != "" {
				nodes = append(nodes, PlanNode{Op: name, Detail: name})
				current = &nodes[len(nodes)-1]
			}
			pendingLegacy = false
			continue
		case strings.HasPrefix(trimmed, "┌"):
			pendingLegacy = true
			continue
		case strings.HasPrefix(trimmed, "└") || strings.HasPrefix(trimmed, "╰"):
			pendingLegacy = false
			if strings.HasPrefix(trimmed, "╰") {
				current = nil
			}
			continue
		case strings.HasPrefix(trimmed, "│"):
			body := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "│"), "│"))
			if pendingLegacy {
				pendingLegacy = false
				if isDuckDBOperator(body) {
					nodes = append(nodes, PlanNode{Op: body, Detail: body})
					current = &nodes[len(nodes)-1]
				}
				continue
			}
			if current != nil {
				appendDuckDBDetail(current, body)
			}
			continue
		}
		pendingLegacy = false
	}
	return nodes
}

func appendDuckDBDetail(node *PlanNode, body string) {
	if body == "" || strings.Trim(body, "─┴┬├┤┼ ") == "" {
		return
	}
	if node.Detail == node.Op {
		node.Detail = body
	} else {
		node.Detail += "\n" + body
	}
	if n, ok := duckDBRowEstimate(body); ok {
		node.Rows = n
	}
	if n, ok := duckDBActualRows(body); ok {
		node.ActualRows = n
	}
	if d, ok := duckDBActualTime(body); ok {
		node.Actual = d
	}
}

func isDuckDBOperator(body string) bool {
	if body == "" || strings.ContainsAny(body, ":/") {
		return false
	}
	hasLetter := false
	for _, r := range body {
		if unicode.IsLower(r) {
			return false
		}
		if unicode.IsLetter(r) {
			hasLetter = true
		}
	}
	return hasLetter
}

func duckDBBoxName(line string) string {
	line = strings.TrimPrefix(line, "╭")
	line = strings.TrimSuffix(line, "╮")
	if i := strings.Index(line, "─"); i >= 0 {
		line = line[i+len("─"):]
	}
	line = strings.TrimSpace(line)
	line = strings.Trim(line, "─┴┬├┤ ")
	line = strings.TrimSpace(line)
	line = strings.TrimRight(line, "─┴┬├┤ ")
	return strings.TrimSpace(line)
}

func duckDBRowEstimate(body string) (float64, bool) {
	// DuckDB 用 "~3 rows" 或 "~3" + "rows" 表示估算行数。
	fields := strings.Fields(body)
	for i, field := range fields {
		if !strings.HasPrefix(field, "~") {
			continue
		}
		raw := strings.TrimPrefix(field, "~")
		if strings.HasSuffix(raw, "row") || strings.HasSuffix(raw, "rows") {
			raw = strings.TrimSuffix(strings.TrimSuffix(raw, "rows"), "row")
		} else if i+1 < len(fields) && (fields[i+1] == "row" || fields[i+1] == "rows") {
			// 下一个字段是单位
		} else {
			continue
		}
		n, err := strconv.ParseFloat(raw, 64)
		return n, err == nil
	}
	return 0, false
}

func duckDBActualRows(body string) (float64, bool) {
	lower := strings.ToLower(body)
	if !strings.Contains(lower, "rows") {
		return 0, false
	}
	fields := strings.Fields(body)
	for i, f := range fields {
		if strings.EqualFold(f, "rows") && i > 0 {
			n, err := strconv.ParseFloat(strings.TrimRight(fields[i-1], ","), 64)
			return n, err == nil
		}
	}
	return 0, false
}

func duckDBActualTime(body string) (time.Duration, bool) {
	// 由上层转换为 time.Duration；这里只识别 "X ms"/"X s"。
	for i, field := range strings.Fields(body) {
		unit := strings.ToLower(strings.TrimRight(field, ","))
		if unit != "ms" && unit != "s" {
			continue
		}
		if i == 0 {
			continue
		}
		n, err := strconv.ParseFloat(strings.TrimRight(strings.Fields(body)[i-1], ","), 64)
		if err != nil {
			continue
		}
		if unit == "s" {
			n *= 1000
		}
		return time.Duration(n * float64(time.Millisecond)), true
	}
	return 0, false
}
