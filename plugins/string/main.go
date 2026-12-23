// Command db-g-plugin-string 是 string 工具插件：把文本行做去重/排序/引号/JOIN。
//
// 它不连数据库、不建会话，只实现 tool.run；界面完全由 manifest 的 tools[].ui 声明。
package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
)

const (
	pluginID      = "io.db-g.string"
	pluginVersion = "0.1.0"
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
	if p.ActionID != "convert" {
		return nil, &protocol.RPCError{Code: protocol.CodeUnsupported, Message: p.ActionID}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := convert(sdk.StringValue(p.Values, "input"), options{
		dedupe: sdk.BoolValue(p.Values, "dedupe"),
		sort:   sdk.BoolValue(p.Values, "sort"),
		join:   sdk.BoolValue(p.Values, "join"),
		quote:  sdk.StringValue(p.Values, "quote"),
	})
	return &protocol.ToolRunResult{Values: map[string]any{"output": out}}, nil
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
