package plan

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func parseOraclePlan(columns []string, rows [][]any) ([]PlanNode, error) {
	lines := flattenPlanLines(columns, rows)
	headerIdx := -1
	var headers []string
	for i, line := range lines {
		if strings.Contains(line, "|") && strings.Contains(strings.ToLower(line), "operation") {
			headers = oraclePlanCells(line, true)
			headerIdx = i
			break
		}
	}
	if headerIdx < 0 {
		return nil, errors.New("Oracle 计划缺少执行计划表")
	}
	colIdx := map[string]int{}
	for i, h := range headers {
		colIdx[strings.ToLower(strings.TrimSpace(h))] = i
	}
	idI, okID := colIdx["id"]
	opI, okOp := colIdx["operation"]
	if !okID || !okOp {
		return nil, errors.New("Oracle 计划缺少 Id/Operation 列")
	}
	nameI := oracleColumnIndex(colIdx, "name")
	rowsI := oracleColumnIndex(colIdx, "e-rows", "rows")
	costI := oracleColumnIndex(colIdx, "cost (%cpu)", "cost")
	aRowsI := oracleColumnIndex(colIdx, "a-rows")
	aTimeI := oracleColumnIndex(colIdx, "a-time")
	startsI := oracleColumnIndex(colIdx, "starts")
	bufI := oracleColumnIndex(colIdx, "buffers")

	var roots []*oraclePlanNode
	var stack []*oraclePlanNode
	var indents []int
	for _, line := range lines[headerIdx+1:] {
		if !strings.Contains(line, "|") {
			continue
		}
		cells := oraclePlanCells(line, false)
		if idI >= len(cells) || opI >= len(cells) {
			continue
		}
		idText := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(cells[idI]), "*"))
		if _, err := strconv.Atoi(idText); err != nil {
			continue
		}
		opRaw := cells[opI]
		op := strings.TrimSpace(opRaw)
		if op == "" {
			continue
		}
		indent := oracleIndent(opRaw)
		node := PlanNode{Op: op}
		if nameI >= 0 && nameI < len(cells) {
			node.Relation = strings.TrimSpace(cells[nameI])
		}
		if rowsI >= 0 && rowsI < len(cells) {
			node.Rows = planFloat(cells[rowsI])
		}
		if costI >= 0 && costI < len(cells) {
			node.Cost = planFloat(cells[costI])
		}
		if aRowsI >= 0 && aRowsI < len(cells) {
			node.ActualRows = planFloat(cells[aRowsI])
		}
		if aTimeI >= 0 && aTimeI < len(cells) {
			node.Actual = parseOraclePlanDuration(cells[aTimeI])
		}
		if startsI >= 0 && startsI < len(cells) {
			node.Loops = planFloat(cells[startsI])
		}
		if bufI >= 0 && bufI < len(cells) {
			if b := strings.TrimSpace(cells[bufI]); b != "" && b != "0" {
				node.Buffers = b
				node.Detail = "Buffers: " + b
			}
		}
		p := &oraclePlanNode{node: node}
		for len(stack) > 0 && indent <= indents[len(indents)-1] {
			stack = stack[:len(stack)-1]
			indents = indents[:len(indents)-1]
		}
		if len(stack) == 0 {
			roots = append(roots, p)
		} else {
			stack[len(stack)-1].children = append(stack[len(stack)-1].children, p)
		}
		stack = append(stack, p)
		indents = append(indents, indent)
	}
	if len(roots) == 0 {
		return nil, errors.New("Oracle 计划没有可解析的节点")
	}
	out := make([]PlanNode, 0, len(roots))
	for _, r := range roots {
		out = append(out, convertOracleNode(r))
	}
	return out, nil
}

type oraclePlanNode struct {
	node     PlanNode
	children []*oraclePlanNode
}

func convertOracleNode(p *oraclePlanNode) PlanNode {
	n := p.node
	for _, c := range p.children {
		n.Children = append(n.Children, convertOracleNode(c))
	}
	return n
}

func flattenPlanLines(columns []string, rows [][]any) []string {
	var lines []string
	if len(rows) > 0 {
		for _, row := range rows {
			for _, cell := range row {
				for _, line := range strings.Split(cellText(cell), "\n") {
					lines = append(lines, strings.TrimRight(line, "\r"))
				}
			}
		}
		return lines
	}
	for _, v := range columns {
		lines = append(lines, v)
	}
	return lines
}

func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

func oraclePlanCells(line string, trim bool) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return nil
	}
	parts := strings.Split(line, "|")
	if len(parts) < 3 {
		return nil
	}
	parts = parts[1 : len(parts)-1]
	if trim {
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
	}
	return parts
}

func oracleColumnIndex(cols map[string]int, names ...string) int {
	for _, n := range names {
		if i, ok := cols[n]; ok {
			return i
		}
	}
	return -1
}

func oracleIndent(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

func parseOraclePlanDuration(s string) time.Duration {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0
	}
	h, errH := strconv.ParseFloat(parts[0], 64)
	m, errM := strconv.ParseFloat(parts[1], 64)
	sec, errS := strconv.ParseFloat(parts[2], 64)
	if errH != nil || errM != nil || errS != nil {
		return 0
	}
	return time.Duration((h*3600 + m*60 + sec) * float64(time.Second))
}
