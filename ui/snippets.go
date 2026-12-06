package ui

import (
	"strings"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/locales"
)

// snippetItems 把用户配置的片段转成补全候选。只有合法 key/body 才出现；
// 插入用 Insert 纯文本（不能用 myeditor.Snippet：PostgreSQL 的 $1 会被当占位符）。
func (a *root) snippetItems() []myeditor.Completion {
	items := a.settings.Snippets.Items
	if len(items) == 0 {
		return nil
	}
	out := make([]myeditor.Completion, 0, len(items))
	for _, sn := range items {
		if sn.Key == "" || strings.TrimSpace(sn.Body) == "" {
			continue
		}
		out = append(out, myeditor.Completion{
			Label:         sn.Key,
			FilterText:    sn.Key,
			Insert:        sn.Body,
			Detail:        locales.CompletionSnippet(),
			Documentation: sn.Body,
			Kind:          myeditor.CompletionSnippet,
		})
	}
	return out
}

// withSnippets 把片段候选放到最前，并去掉与片段同名的内置候选（大小写不敏感），
// 避免弹层出现两行同名、选中时不确定插入哪一份。
func (a *root) withSnippets(items []myeditor.Completion) []myeditor.Completion {
	snippets := a.snippetItems()
	if len(snippets) == 0 {
		return items
	}
	keys := make(map[string]bool, len(snippets))
	for _, it := range snippets {
		keys[strings.ToLower(it.Label)] = true
	}
	out := make([]myeditor.Completion, 0, len(snippets)+len(items))
	out = append(out, snippets...)
	for _, it := range items {
		if keys[strings.ToLower(it.Label)] {
			continue
		}
		out = append(out, it)
	}
	return out
}
