// Command db-g-plugin-string 是 string 工具插件：文本行转换、字符级 diff 与转义。
//
// 它不连数据库、不建会话，只实现 tool.run；界面完全由 manifest 的 tools[].ui 声明。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/sergi/go-diff/diffmatchpatch"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
	"db-g/toolui"
)

const (
	pluginID      = "io.db-g.string"
	pluginVersion = "0.4.0"

	// maxDiffBytes 限制参与字符级 diff 的文本总量：diff-match-patch 的
	// 时间复杂度随文本差量增长，超大文本会把 250ms 防抖后的自动运行拖死。
	maxDiffBytes = 256 << 10
	// collapseAfter 是折叠不变片段的阈值；保留首尾 collapseKeep 个字符。
	collapseAfter = 200
	collapseKeep  = 100
)

type handler struct{ sdk.ToolPlugin }

func main() {
	if len(os.Args) > 1 && os.Args[1] != "--stdio" {
		fmt.Fprintln(os.Stderr, "string plugin expects --stdio")
		os.Exit(2)
	}
	h := &handler{ToolPlugin: sdk.ToolPlugin{
		Info: sdk.Info{ID: pluginID, Version: pluginVersion},
		Run:  runTool,
	}}
	if err := sdk.Serve(h); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type options struct {
	dedupe bool
	sort   bool
	join   bool
	quote  string
}

func runTool(ctx context.Context, p protocol.ToolRunParams) (*protocol.ToolRunResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch p.ActionID {
	case "convert":
		out := convert(sdk.StringValue(p.Values, "input"), options{
			dedupe: sdk.BoolValue(p.Values, "dedupe"),
			sort:   sdk.BoolValue(p.Values, "sort"),
			join:   sdk.BoolValue(p.Values, "join"),
			quote:  sdk.StringValue(p.Values, "quote"),
		})
		return &protocol.ToolRunResult{Values: map[string]any{"output": out}}, nil
	case "unescape_lines":
		return outputValue(escapeOutput, unescapeNewlines(sdk.StringValue(p.Values, escapeInput))), nil
	case "escape_lines":
		return outputValue(escapeOutput, escapeNewlines(sdk.StringValue(p.Values, escapeInput))), nil
	case "unquote_json":
		out, err := unquoteJSON(sdk.StringValue(p.Values, escapeInput))
		if err != nil {
			return nil, &protocol.RPCError{Code: "invalid_input", Message: err.Error()}
		}
		return outputValue(escapeOutput, out), nil
	case "quote_json":
		out, err := quoteJSON(sdk.StringValue(p.Values, escapeInput))
		if err != nil {
			return nil, &protocol.RPCError{Code: "invalid_input", Message: err.Error()}
		}
		return outputValue(escapeOutput, out), nil
	case "json":
		// 解析与错误定位都在宿主做：工具页右侧直接复用结果区的 JSON 树组件。
		return outputValue(jsonOutput, sdk.StringValue(p.Values, jsonInput)), nil
	case "diff":
		before := sdk.StringValue(p.Values, "before")
		after := sdk.StringValue(p.Values, "after")
		if len(before)+len(after) > maxDiffBytes {
			return nil, &protocol.RPCError{
				Code:    protocol.CodeRecordTooLarge,
				Message: "diff input exceeds 256 KiB; shorten the texts",
			}
		}
		segs := diffText(before, after, sdk.BoolValue(p.Values, "collapse"))
		return &protocol.ToolRunResult{Values: map[string]any{"diff_out": segs}}, nil
	default:
		return nil, &protocol.RPCError{Code: protocol.CodeUnsupported, Message: p.ActionID}
	}
}

// 转义页的控件 id：输入编辑器与只读输出编辑器。
const (
	escapeInput  = "esc_input"
	escapeOutput = "esc_output"
)

// JSON 页的控件 id：左侧输入编辑器与右侧 JSON 树。
const (
	jsonInput  = "json_input"
	jsonOutput = "json_tree"
)

func outputValue(id, text string) *protocol.ToolRunResult {
	return &protocol.ToolRunResult{Values: map[string]any{id: text}}
}

// unescapeNewlines 把字面量 `\n`（反斜杠 + n）还原成真实换行。
func unescapeNewlines(s string) string { return strings.ReplaceAll(s, `\n`, "\n") }

// escapeNewlines 把真实换行写成字面量 `\n`，便于塞进单行配置或 SQL 字符串。
func escapeNewlines(s string) string { return strings.ReplaceAll(s, "\n", `\n`) }

// unquoteJSON 把 JSON 字符串字面量还原成正文：`"{\"name\":12}"` → `{"name":12}`。
func unquoteJSON(s string) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	var out string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return "", fmt.Errorf("not a JSON string literal: %w", err)
	}
	return out, nil
}

// quoteJSON 把正文编码成 JSON 字符串字面量；保留 <、>、& 原字符，不做 HTML 转义。
func quoteJSON(s string) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// diffText 做字符级 diff；collapse 打开时把超过 200 字符的相同片段折成
// 首尾各 100 字符加一个跳过标记，和原网页版一致。
func diffText(before, after string, collapse bool) []toolui.DiffSegment {
	// 只有一侧有内容时没有可比对象：不输出全量新增/删除，直接留空。
	if strings.TrimSpace(before) == "" || strings.TrimSpace(after) == "" {
		return nil
	}
	diffs := diffmatchpatch.New().DiffMain(before, after, false)
	out := make([]toolui.DiffSegment, 0, len(diffs))
	for _, d := range diffs {
		op := ""
		switch d.Type {
		case diffmatchpatch.DiffEqual:
			op = toolui.DiffEqual
		case diffmatchpatch.DiffInsert:
			op = toolui.DiffInsert
		case diffmatchpatch.DiffDelete:
			op = toolui.DiffDelete
		default:
			continue
		}
		if op == toolui.DiffEqual && collapse {
			out = append(out, collapseEqual(d.Text)...)
			continue
		}
		if d.Text != "" {
			out = append(out, toolui.DiffSegment{Op: op, Text: d.Text})
		}
	}
	return out
}

// collapseEqual 把长的相同片段拆成首、跳过标记、尾；短片段原样返回。
func collapseEqual(text string) []toolui.DiffSegment {
	runes := []rune(text)
	if len(runes) <= collapseAfter {
		return []toolui.DiffSegment{{Op: toolui.DiffEqual, Text: text}}
	}
	return []toolui.DiffSegment{
		{Op: toolui.DiffEqual, Text: string(runes[:collapseKeep])},
		{Op: toolui.DiffSkip, Text: fmt.Sprintf("%d", len(runes)-2*collapseKeep)},
		{Op: toolui.DiffEqual, Text: string(runes[len(runes)-collapseKeep:])},
	}
}

// convert 把输入按行拆分：丢弃空行、可选去重/排序/加引号，再按换行连接；
// join 打开时输出 SQL 的 IN 列表（`in ('a','b')`）。
func convert(text string, o options) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	seen := make(map[string]bool, len(lines))
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		if o.dedupe {
			if seen[line] {
				continue
			}
			seen[line] = true
		}
		out = append(out, line)
	}
	if len(out) == 0 {
		return ""
	}
	if o.sort {
		sort.Strings(out)
	}
	if o.quote == "single" || o.quote == "double" {
		q := "'"
		if o.quote == "double" {
			q = `"`
		}
		for i, line := range out {
			out[i] = q + line + q
		}
	}
	if o.join {
		return "in (" + strings.Join(out, ",") + ")"
	}
	return strings.Join(out, "\n")
}
