package ui

import (
	"context"
	"sort"
	"strconv"
	"strings"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/engine"
)

// showCommandCompletions 在命令式控制台按位置弹命令/子命令候选。
func (a *root) showCommandCompletions(r myeditor.CompletionRequest) {
	items := a.commandCompletionItems(r)
	a.code.state.ShowCompletions(r.Offset-len(r.Prefix), items)
}

// commandCompletionRequestAt 用光标处的整行内容构造补全请求；Ctrl+Space 走这里，
// 和打字触发时编辑器给的 Offset/Prefix 语义一致（前缀是本行的最后一个词）。
func (a *root) commandCompletionRequestAt(offset int) myeditor.CompletionRequest {
	text := a.code.Text()
	off := min(max(offset, 0), len(text))
	lineStart := strings.LastIndexByte(text[:off], '\n') + 1
	raw := text[lineStart:off]
	prefix := raw
	if i := strings.LastIndexAny(raw, " \t"); i >= 0 {
		prefix = raw[i+1:]
	}
	return myeditor.CompletionRequest{Offset: off, Prefix: prefix, Explicit: true}
}

func (a *root) commandCompletionItems(r myeditor.CompletionRequest) []myeditor.Completion {
	sess := a.sessionFor(a.activeConsoleConnID())
	if sess == nil {
		return nil
	}
	lister, ok := sess.(engine.CommandLister)
	if !ok {
		return nil
	}
	specs := lister.Commands(context.Background())
	text := a.code.Text()
	off := min(r.Offset, len(text))
	lineStart := strings.LastIndexByte(text[:off], '\n') + 1
	raw := text[lineStart:off]
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return commandItems(specs, r.Prefix)
	}
	parts := strings.Fields(trimmed)
	if len(parts) > 2 {
		return nil
	}
	trailingSpace := len(raw) > 0 && (raw[len(raw)-1] == ' ' || raw[len(raw)-1] == '\t')
	if len(parts) == 1 && !trailingSpace {
		return commandItems(specs, r.Prefix)
	}
	// 正在开始一个新参数（命令/子命令后已有空格）时不补：插入位置为空词，
	// 用上一个词做前缀会插错（和 REPL 一致）。
	if trailingSpace && len(parts) >= 2 {
		return nil
	}
	connID := a.activeConsoleConnID()
	for _, spec := range specs {
		if !strings.EqualFold(spec.Name, parts[0]) {
			continue
		}
		if len(spec.Subcommands) > 0 {
			prefix := ""
			if len(parts) == 2 {
				prefix = parts[1]
			}
			return commandItems(spec.Subcommands, prefix)
		}
		// 无子命令：第一个参数按已加载的键名补全（和 REPL 一致，不触发 SCAN）。
		prefix := ""
		if len(parts) == 2 {
			prefix = parts[1]
		}
		return a.commandKeyItems(connID, prefix)
	}
	return nil
}

// commandKeyItems 返回命令式控制台里可补全的键名：已加载、键名能安全插入行、
// 按控制台连接自己的数据库取键空间（Redis 默认 db0）。
func (a *root) commandKeyItems(connID, prefix string) []myeditor.Completion {
	if connID == "" {
		return nil
	}
	p, ok := a.store.Get(connID)
	if !ok {
		return nil
	}
	db := "db0"
	if p.Kind == "redis" && p.Database != "" {
		if n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(p.Database), "db")); err == nil {
			db = "db" + strconv.Itoa(n)
		}
	}
	st := a.keyspaceFor(connID, db)
	if st == nil || len(st.keys) == 0 {
		return nil
	}
	keys := make([]string, 0, min(len(st.keys), 200))
	for key := range st.keys {
		if !strings.HasPrefix(key, prefix) || !replKeySafe(key) {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) > 200 {
		keys = keys[:200]
	}
	out := make([]myeditor.Completion, 0, len(keys))
	for _, key := range keys {
		out = append(out, myeditor.Completion{Label: key, Kind: myeditor.CompletionVariable})
	}
	return out
}

func commandItems(specs []engine.CommandSpec, prefix string) []myeditor.Completion {
	prefix = strings.ToUpper(prefix)
	out := make([]myeditor.Completion, 0, min(len(specs), 200))
	for _, spec := range specs {
		if prefix != "" && !strings.HasPrefix(strings.ToUpper(spec.Name), prefix) {
			continue
		}
		out = append(out, myeditor.Completion{
			Label:         spec.Name,
			Detail:        spec.Args,
			Documentation: spec.Summary,
			Kind:          myeditor.CompletionKeyword,
		})
		if len(out) >= 200 {
			break
		}
	}
	return out
}
