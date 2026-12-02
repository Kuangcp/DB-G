package ui

import (
	"context"
	"strings"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/engine"
)

// showCommandCompletions 在命令式控制台按位置弹命令/子命令候选。
func (a *root) showCommandCompletions(r myeditor.CompletionRequest) {
	items := a.commandCompletionItems(r)
	a.code.state.ShowCompletions(r.Offset-len(r.Prefix), items)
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
		return nil
	}
	return nil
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
