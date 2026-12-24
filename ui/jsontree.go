package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// maxJSONTreeRows 是 JSON 树一次最多构建的行数；列表是虚拟滚动的，
// 但树本身仍要按这个上限截断，避免超大文档把内存吃满。
const maxJSONTreeRows = 5000

// maxJSONTreeValueRunes 是 JSON 树里单个值的展示上限；超出后保留省略号，
// 完整原文仍可通过「复制原文」取得。展示时允许折行，避免长文本在窄弹窗里被截断。
const maxJSONTreeValueRunes = 4000

// jsonTreeNode 是 JSON 树的一个节点。渲染时先展平成 jsonTreeRow 列表，
// 交给虚拟列表，折叠只重建列表，不递归构建界面。
type jsonTreeNode struct {
	key      string
	path     string
	depth    int
	kind     string // object / array / string / number / boolean / null / value
	summary  string
	parent   *jsonTreeNode
	children []*jsonTreeNode
}

type jsonTreeRow struct {
	node *jsonTreeNode
	open bool
}

// jsonParseError 记录一次解析失败的位置与上下文行，工具页据此提示错在哪。
type jsonParseError struct {
	line, col int
	detail    string
	lineText  string
	caret     string
}

// jsonTreeState 是 JSON 树的模型与展开状态，单元格查看器和插件工具页共用。
type jsonTreeState struct {
	root      *jsonTreeNode
	rows      []jsonTreeRow
	expanded  map[string]bool
	truncated bool
	raw       string
	parseErr  *jsonParseError
}

// load 解析 JSON 并装载新树；失败时保留原文并记录位置，树被清空。
func (s *jsonTreeState) load(data []byte) error {
	s.raw = string(data)
	root, truncated, err := buildJSONTree(data)
	if err != nil {
		s.root, s.rows, s.expanded, s.truncated = nil, nil, nil, false
		s.parseErr = newJSONParseError(data, err)
		return err
	}
	s.parseErr = nil
	s.set(root, truncated)
	return nil
}

// set 装载已解析的树：默认只展开根，列表里显示顶层节点。
func (s *jsonTreeState) set(root *jsonTreeNode, truncated bool) {
	s.root = root
	s.truncated = truncated
	s.expanded = map[string]bool{"": true}
	s.rebuild()
}

// reset 清空树与解析错误。
func (s *jsonTreeState) reset() {
	s.root, s.rows, s.expanded, s.truncated = nil, nil, nil, false
	s.raw, s.parseErr = "", nil
}

// rebuild 按当前展开状态生成可见行；折叠的子树整段跳过。
func (s *jsonTreeState) rebuild() {
	s.rows = s.rows[:0]
	if s.root == nil {
		return
	}
	var walk func(n *jsonTreeNode)
	walk = func(n *jsonTreeNode) {
		if len(s.rows) >= maxJSONTreeRows {
			s.truncated = true
			return
		}
		open := len(n.children) > 0 && s.expanded[n.path]
		s.rows = append(s.rows, jsonTreeRow{node: n, open: open})
		if open {
			for _, child := range n.children {
				walk(child)
			}
		}
	}
	walk(s.root)
}

// toggle 展开/折叠一个节点，只重建可见行列表。
func (s *jsonTreeState) toggle(n *jsonTreeNode) {
	s.expanded[n.path] = !s.expanded[n.path]
	s.rebuild()
}

// expandAll 展开全部可折叠节点；false 时收回到只剩根。
func (s *jsonTreeState) expandAll(open bool) {
	if s.root == nil {
		return
	}
	if !open {
		s.expanded = map[string]bool{"": true}
		s.rebuild()
		return
	}
	var walk func(n *jsonTreeNode)
	walk = func(n *jsonTreeNode) {
		if len(n.children) > 0 {
			s.expanded[n.path] = true
			for _, child := range n.children {
				walk(child)
			}
		}
	}
	walk(s.root)
	s.rebuild()
}

// newJSONParseError 把解析错误换算成 1-based 行/列，并留一行上下文与插入符。
func newJSONParseError(data []byte, err error) *jsonParseError {
	pe := &jsonParseError{detail: err.Error()}
	var se *json.SyntaxError
	if !errors.As(err, &se) || se.Offset <= 0 {
		return pe
	}
	off := int(se.Offset) - 1
	if off > len(data) {
		off = len(data)
	}
	pe.line = bytes.Count(data[:off], []byte{'\n'}) + 1
	lineStart := bytes.LastIndexByte(data[:off], '\n') + 1
	pe.col = utf8.RuneCount(data[lineStart:off]) + 1
	lines := bytes.Split(data, []byte{'\n'})
	if pe.line <= 0 || pe.line > len(lines) {
		return pe
	}
	text := strings.TrimSuffix(string(lines[pe.line-1]), "\r")
	pe.lineText = cutRunes(text, 240)
	caret := pe.col - 1
	if n := len([]rune(pe.lineText)); caret > n {
		caret = n
	}
	pe.caret = strings.Repeat(" ", caret) + "^"
	return pe
}

// buildJSONTree 解析 JSON 并展平成树；超过 maxJSONTreeRows 时截断。
func buildJSONTree(data []byte) (*jsonTreeNode, bool, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false, err
	}
	truncated := false
	count := 0
	var build func(key, path string, depth int, v any) *jsonTreeNode
	build = func(key, path string, depth int, v any) *jsonTreeNode {
		count++
		node := &jsonTreeNode{key: key, path: path, depth: depth}
		switch x := v.(type) {
		case map[string]any:
			node.kind = "object"
			node.summary = fmt.Sprintf("{%d}", len(x))
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if count >= maxJSONTreeRows {
					truncated = true
					break
				}
				child := build(k, path+"/"+k, depth+1, x[k])
				child.parent = node
				node.children = append(node.children, child)
			}
		case []any:
			node.kind = "array"
			node.summary = fmt.Sprintf("[%d]", len(x))
			for i, item := range x {
				if count >= maxJSONTreeRows {
					truncated = true
					break
				}
				child := build(fmt.Sprint(i), fmt.Sprintf("%s[%d]", path, i), depth+1, item)
				child.parent = node
				node.children = append(node.children, child)
			}
		case string:
			node.kind = "string"
			node.summary = jsonQuote(x)
		case json.Number:
			node.kind = "number"
			node.summary = x.String()
		case bool:
			node.kind = "boolean"
			node.summary = "false"
			if x {
				node.summary = "true"
			}
		case nil:
			node.kind = "null"
			node.summary = "null"
		default:
			node.kind = "value"
			b, _ := json.Marshal(x)
			node.summary = string(b)
		}
		return node
	}
	return build("", "", 0, value), truncated, nil
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// applyCellJSON 装载新树：默认只展开根，列表里显示顶层节点。
func (a *root) applyCellJSON(root *jsonTreeNode, truncated bool) {
	a.cellView.JSON.set(root, truncated)
}

// rebuildCellJSONRows 按当前展开状态生成可见行；折叠的子树整段跳过。
func (a *root) rebuildCellJSONRows() { a.cellView.JSON.rebuild() }

// expandAllJSON 展开全部可折叠节点；false 时收回到只剩根。
func (a *root) expandAllJSON(open bool) {
	a.cellView.JSON.expandAll(open)
	a.bumpCellView()
}

// cellViewFindBar 是 JSON 预览里的搜索条：匹配键名和值，Enter/Shift+Enter 或按钮跳转。
func (a *root) cellViewFindBar() {
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(4, 8), style.BorderColor(style.Palette.
		Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Icon(iconSearch).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
		q := a.cellView.FindQuery
		ui.Watch(func() string { return q.Get() }, func(_, _ string) {
			a.refreshCellFind()
		})
		input := ui.TextInput(q).
			Placeholder(locales.CellViewerFindPlaceholder()).
			OnTextKey(func(k ui.TextKey) bool {
				switch {
				case k.Key == ui.KeyEnter && k.Mods == ui.Shift:
					a.cellViewFindStep(-1)
					return true
				case k.Key == ui.KeyEnter:
					a.cellViewFindStep(1)
					return true
				case k.Key == ui.KeyEscape:
					a.cellView.FindOpen = false
					a.bumpCellView()
					return true
				}
				return false
			}).Label(locales.CellViewerFind()).
			Style(style.FontSize(12), style.Grow(1)).AutoFocus()

		input.OnChange(func() {
			a.refreshCellFind()
		})
		switch {
		case strings.TrimSpace(a.cellView.FindQuery.Peek()) == "":
			ui.Text(locales.CellViewerFindHint()).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		case len(a.cellView.FindHits) == 0:
			ui.Text(locales.CellViewerFindNoMatch()).Style(style.FontSize(11), style.TextColor(style.Palette.Danger))
		default:
			ui.Textf("%d / %d", a.cellView.FindCur+1, len(a.cellView.FindHits)).
				Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}
		iconButtonPlain(iconChevronLeft, locales.CellViewerFindPrev(), style.Transparent).OnClick(func() {
			a.cellViewFindStep(-1)
		})
		iconButtonPlain(iconChevronRight, locales.CellViewerFindNext(), style.Transparent).OnClick(func() {
			a.cellViewFindStep(1)
		})
		iconButtonPlain(iconClose, locales.CommonClose(), style.Transparent).OnClick(func() {
			a.cellView.FindOpen = false
		})
	})
}

// refreshCellFind 重新计算匹配：展开命中节点的所有祖先，再重建可见行。
func (a *root) refreshCellFind() {
	q := strings.ToLower(strings.TrimSpace(a.cellView.FindQuery.Peek()))
	if q == a.cellView.FindLast {
		return
	}
	a.cellView.FindLast = q
	a.cellView.FindHits = a.cellView.FindHits[:0]
	a.cellView.FindCur = 0
	if q == "" || a.cellView.JSON.root == nil {
		a.rebuildCellJSONRows()
		return
	}
	var walk func(n *jsonTreeNode)
	walk = func(n *jsonTreeNode) {
		if strings.Contains(strings.ToLower(n.key), q) ||
			strings.Contains(strings.ToLower(n.summary), q) {
			a.cellView.FindHits = append(a.cellView.FindHits, n)
		}
		for _, child := range n.children {
			walk(child)
		}
	}
	walk(a.cellView.JSON.root)
	for _, hit := range a.cellView.FindHits {
		for p := hit.parent; p != nil; p = p.parent {
			a.cellView.JSON.expanded[p.path] = true
		}
	}
	a.rebuildCellJSONRows()
	a.scrollToCellFind()
}

// cellViewFindStep 在匹配之间前后跳转；首尾循环。
func (a *root) cellViewFindStep(delta int) {
	if len(a.cellView.FindHits) == 0 {
		return
	}
	n := len(a.cellView.FindHits)
	a.cellView.FindCur = (a.cellView.FindCur + delta + n) % n
	a.scrollToCellFind()
	a.bumpCellView()
}

func (a *root) scrollToCellFind() {
	if a.cellView.FindCur < 0 || a.cellView.FindCur >= len(a.cellView.FindHits) {
		return
	}
	hit := a.cellView.FindHits[a.cellView.FindCur]
	for _, row := range a.cellView.JSON.rows {
		if row.node == hit {
			return
		}
	}
}

// jsonRowsView 是单元格查看器的 JSON 列表：套结果区字体并高亮搜索命中。
func (a *root) jsonRowsView() {
	var highlight *jsonTreeNode
	if a.cellView.FindOpen && a.cellView.FindCur < len(a.cellView.FindHits) {
		highlight = a.cellView.FindHits[a.cellView.FindCur]
	}
	jsonTreeList(&a.cellView.JSON, a.withResultFont, highlight, a.toggleJSONRow)
}

// jsonTreeList 渲染 JSON 树的虚拟列表，单元格查看器和工具页共用。
// font 给行文本套字体，highlight 是搜索命中节点（工具页传 nil），onToggle 处理展开/折叠。
func jsonTreeList(st *jsonTreeState, font func(ui.Element) ui.Element, highlight *jsonTreeNode, onToggle func(*jsonTreeNode)) {
	c := ui.Current()
	t := themeOf(c)
	if font == nil {
		font = func(el ui.Element) ui.Element { return el }
	}
	ui.List(st.rows, func(row jsonTreeRow) string {
		return fmt.Sprintf("%s\x00%t", row.node.path, row.open)
	}, func(row jsonTreeRow, lr ui.ListRow) {
		node := row.node
		rootNode := node.key == ""
		display := node.key
		if rootNode {
			display = "root"
		}
		label := display
		if len(node.children) > 0 {
			label = locales.JsonExpandKey(display)
			if row.open {
				label = locales.JsonCollapseKey(display)
			}
		}
		rowEl := ui.Row().Style(style.Padding(2, 6), style.Align(style.Start), style.Width(style.Fill)).Children(func() {
			ui.Box().Style(style.Width(float32(node.depth) * 14))
			if len(node.children) > 0 {
				icon := iconChevronRight
				if row.open {
					icon = iconChevronDown
				}
				ui.Icon(icon).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Width(14))
			} else {
				ui.Box().Style(style.Width(14))
			}
			if rootNode {
				font(ui.Text("root").Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(style.Palette.
					TextMuted), style.NoShrink(true)))
			} else {
				// 键名不参与收缩，只让值占剩余宽度并在不够时省略。
				font(ui.Text(cutRunes(node.key, 120)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(style.Palette.
					Accent), style.SingleLine(true), style.NoShrink(true), style.MaxWidth(240))).Tooltip(node.key)
				font(ui.Text(": ").Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(style.Palette.
					TextMuted), style.NoShrink(true)))
			}
			// 值占满剩余宽度并按面板宽度折行；BreakAll 让没有空格的 JSON/URL 也能断开。
			font(ui.Text(cutRunes(node.summary, maxJSONTreeValueRunes)).Style(
				style.Font("monospace"), style.FontSize(11.5),
				style.TextColor(jsonTreeValueColor(t, node.kind)),
				style.SingleLine(false), style.BreakAll(true), style.Grow(1), style.MinWidth(0)))
		})
		rowEl.Label(label)
		rowEl.OnClick(func() {
			if len(node.children) == 0 {
				return
			}
			onToggle(node)
		})
		lr.Element().Style(style.Hover(style.Background(style.Palette.SurfaceHover)))
		if highlight == node {
			lr.Element().Style(style.Background(style.Palette.Accent.Alpha(0.16)))
		}
	}).EstimatedRowHeight(22).RowStyle(style.Of(style.Direction(style.Horizontal))).Style(style.Grow(1))
}

// toggleJSONRow 展开/折叠单元格查看器的 JSON 节点，只重建可见行列表。
func (a *root) toggleJSONRow(node *jsonTreeNode) {
	a.cellView.JSON.toggle(node)
	a.bumpCellView()
}

// jsonTreeValueColor 给不同类型的 JSON 值上色：字符串绿、数字/布尔黄、null 灰。
func jsonTreeValueColor(t *ui.Theme, kind string) style.Color {
	switch kind {
	case "string":
		return t.Success
	case "number", "boolean":
		return t.Warning
	default:
		return t.TextMuted
	}
}
