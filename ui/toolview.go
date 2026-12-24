package ui

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/locales"
	"db-g/toolui"
)

// toolPane 是工具标签的整页：宿主提供标题与状态行，插件 UI 树在中间渲染。
func (a *root) toolPane() {
	t := a.activeToolTab()
	if t == nil {
		return
	}
	c := ui.Current()
	th := themeOf(c)
	pane := ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Gap(6))
	pane.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			if svg := toolSVG(t.tool.Icon); svg != nil {
				ui.Icon(svg).Style(style.FontSize(14), style.TextColor(th.TextMuted))
			} else {
				ui.Icon(iconFunction).Style(style.FontSize(14), style.TextColor(th.TextMuted))
			}
			ui.Text(t.tool.LabelFor(uiLocale())).Style(style.FontWeight(style.Bold), style.SingleLine(true))
			ui.Text(locales.ToolPluginInfo(t.pluginName, t.version)).
				Style(style.FontSize(11), style.TextColor(th.TextMuted), style.SingleLine(true))
			ui.Spacer()
			// 运行状态用信号单独刷新：重建整页会打断编辑器里的输入法组合。
			ui.Dynamic(func() {
				t.state.Get()
				if t.busy {
					ui.Spinner()
					ui.Text(locales.ToolRunning()).Style(style.FontSize(11), style.TextColor(th.TextMuted))
				}
			})
		})
		body := a.toolWidget(t, t.tool.UI)
		body.Style(style.Grow(1), style.Width(style.Fill))
		ui.Dynamic(func() {
			t.state.Get()
			if t.err != "" {
				ui.Text(t.err).Style(style.FontSize(11), style.TextColor(th.Danger), style.SingleLine(true)).Tooltip(t.err)
			}
		})
	})
}

// toolTrayGroup 是托盘里一个插件分组：一个插件一个图标。
type toolTrayGroup struct {
	PluginID   string
	PluginName string
	Version    string
	Tools      []app.PluginTool
}

func groupToolPlugins(tools []app.PluginTool) []toolTrayGroup {
	index := make(map[string]int, len(tools))
	out := make([]toolTrayGroup, 0, len(tools))
	for _, pt := range tools {
		if i, ok := index[pt.PluginID]; ok {
			out[i].Tools = append(out[i].Tools, pt)
			continue
		}
		index[pt.PluginID] = len(out)
		out = append(out, toolTrayGroup{
			PluginID: pt.PluginID, PluginName: pt.PluginName, Version: pt.Version,
			Tools: []app.PluginTool{pt},
		})
	}
	return out
}

// toolTray 是顶栏“工具”浮层：一个插件一个图标，图标下是工具名。
func (a *root) toolTray(panel ui.Element, tools []app.PluginTool) {
	th := themeOf(ui.Current())
	groups := groupToolPlugins(tools)
	width := float32(len(groups))*76 + 16
	if width < 92 {
		width = 92
	}
	if width > 340 {
		width = 340
	}
	panel.Style(style.Width(width), style.Padding(6), style.Radius(th.Space(1.5)))
	ui.Row().Style(style.Gap(4), style.Wrap(true), style.Align(style.Start)).Children(func() {
		for _, g := range groups {
			g := g
			label := g.PluginName
			if len(g.Tools) == 1 {
				label = g.Tools[0].Tool.LabelFor(uiLocale())
			}
			if label == "" {
				label = g.PluginID
			}
			tip := locales.ToolPluginInfo(g.PluginName, g.Version)
			for _, pt := range g.Tools {
				tip += " · " + pt.Tool.LabelFor(uiLocale())
			}
			tile := ui.ButtonBase().Label(label).Tooltip(tip)
			tile.Style(style.Width(72), style.Height(62), style.Padding(4), style.Radius(th.Space(1)),
				style.Direction(style.Vertical), style.Justify(style.Center), style.Align(style.Center),
				style.Gap(4), style.Hover(style.Background(style.Palette.SurfaceHover)))
			tile.Children(func() {
				if svg := toolSVG(g.Tools[0].Tool.Icon); svg != nil {
					ui.Icon(svg).Style(style.FontSize(18), style.TextColor(th.TextMuted))
				} else {
					ui.Icon(iconFunction).Style(style.FontSize(18), style.TextColor(th.TextMuted))
				}
				ui.Text(label).Style(style.FontSize(11), style.SingleLine(true))
			})
			tile.OnClick(func() {
				a.toolsTrayOpen.Set(false)
				a.openToolTab(g.Tools[0])
			})
		}
	})
}

// toolWidget 把声明式控件树映射到 mygo 原生控件。
func (a *root) toolWidget(t *toolTab, w toolui.Widget) ui.Element {
	c := ui.Current()
	th := themeOf(c)
	locale := uiLocale()
	switch w.Type {
	case toolui.TypeTabs:
		sig := t.tabs[w.ID]
		if sig == nil {
			sig = ui.NewSignal(0)
			t.tabs[w.ID] = sig
		}
		labels := make([]string, len(w.Children))
		for i := range w.Children {
			labels[i] = w.Children[i].LabelFor(locale)
		}
		panels := make([]func(), len(w.Children))
		for i := range w.Children {
			page := w.Children[i]
			panels[i] = func() {
				col := toolStyle(ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Gap(6)), page)
				col.Children(func() {
					for _, child := range page.Children {
						a.toolWidget(t, child)
					}
				})
			}
		}
		el := ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Gap(6))
		el.Children(func() {
			ui.Tabs(sig, labels...)
			ui.TabPanels(sig, panels...)
		})
		return toolStyle(el, w)
	case toolui.TypeSplit:
		sig := t.splits[w.ID]
		if sig == nil {
			sig = ui.NewSignal(splitRatio(w))
			t.splits[w.ID] = sig
		}
		pane := func(child toolui.Widget) func() {
			return func() {
				col := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill),
					style.MinWidth(0), style.MinHeight(0))
				col.Children(func() { a.toolWidget(t, child) })
			}
		}
		var el *ui.SplitElement
		if w.Direction == "column" {
			el = ui.SplitVerticalPercent(sig, pane(w.Children[0]), pane(w.Children[1]))
		} else {
			el = ui.SplitPercent(sig, pane(w.Children[0]), pane(w.Children[1]))
		}
		el.Reset(splitRatio(w))
		el.Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill))
		return toolStyle(el.Element, w)
	case toolui.TypeColumn, toolui.TypeRow:
		var el ui.Element
		if w.Type == toolui.TypeRow {
			el = ui.Row()
			// mygo 的 Row 默认 Align(Center)；工具布局里行内子项（编辑器）
			// 通常要撑满行高，插件没显式指定时用 Stretch。
			if w.Align == "" {
				el.Style(style.Align(style.Stretch))
			}
		} else {
			el = ui.Column()
		}
		el = toolStyle(el, w)
		el.Children(func() {
			for _, child := range w.Children {
				a.toolWidget(t, child)
			}
		})
		return el
	case toolui.TypeText:
		el := ui.Text(w.LabelFor(locale)).Style(style.FontSize(12))
		if w.Muted {
			el.Style(style.TextColor(th.TextMuted))
		}
		return toolStyle(el, w)
	case toolui.TypeSpacer:
		return toolStyle(ui.Spacer(), w)
	case toolui.TypeDivider:
		return toolStyle(ui.Divider(), w)
	case toolui.TypeDiff:
		sig := t.diffs[w.ID]
		if sig == nil {
			sig = newDiffSignal()
			t.diffs[w.ID] = sig
		}
		scroll := toolStyle(ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill), style.Padding(6)), w)
		baseFamily, baseSize := a.resultTextFont()
		// 深色主题下 0.18 的填充几乎看不出来：提高透明度，并用主题的
		// Success/Danger 给文字上色，亮暗主题都能分辨新增与删除。
		tint := float32(0.18)
		if th.Dark {
			tint = 0.34
		}
		scroll.Children(func() {
			// 输出走信号：自动运行只更新片段，不重建页面。
			ui.Spans(func() []ui.Span {
				a.fontVersion.Get()
				family, size := baseFamily, baseSize
				if fam := strings.TrimSpace(a.settings.FontPrefs.Tool.Family); fam != "" {
					family = fam
				}
				if sz := float32(a.settings.FontPrefs.Tool.Size); sz > 0 {
					size = sz
				}
				segs := sig.Get()
				if len(segs) == 0 {
					text := locales.ToolDiffIdle()
					if ran := t.diffRans[w.ID]; ran != nil && ran.Get() {
						text = locales.ToolDiffNone()
					}
					return []ui.Span{{
						Text:  text,
						Style: style.Of(style.FontSize(12), style.TextColor(th.TextMuted)),
					}}
				}
				spans := make([]ui.Span, 0, len(segs))
				for _, seg := range segs {
					text := seg.Text
					attrs := []style.Attr{style.FontSize(size)}
					if family != "" {
						attrs = append(attrs, style.Font(family))
					}
					switch seg.Op {
					case toolui.DiffInsert:
						attrs = append(attrs, style.Background(th.Success.Alpha(tint)), style.TextColor(th.Success))
					case toolui.DiffDelete:
						attrs = append(attrs, style.Background(th.Danger.Alpha(tint)), style.TextColor(th.Danger))
					case toolui.DiffSkip:
						n, _ := strconv.Atoi(seg.Text)
						text = locales.ToolDiffCollapsed(n)
						attrs = append(attrs, style.TextColor(th.TextMuted), style.Italic(true))
					}
					spans = append(spans, ui.Span{Text: text, Style: style.Of(attrs...)})
				}
				return spans
			}).Selectable()
		})
		return scroll
	case toolui.TypeEditor:
		st := t.editors[w.ID]
		if st == nil {
			st = &myeditor.State{Buffer: myeditor.NewBuffer(""), Font: a.toolEditorFont(), ReadOnly: w.ReadOnly}
			t.editors[w.ID] = st
		}
		el := myeditor.View(st).Style(style.Grow(1), style.Width(style.Fill))
		if label := w.LabelFor(locale); label != "" {
			el = el.Label(label)
		}
		el = toolStyle(el, w)
		t.editorEls[w.ID] = el
		return el
	case toolui.TypeJSON:
		st := t.jsons[w.ID]
		if st == nil {
			st = &jsonTreeState{}
			t.jsons[w.ID] = st
			t.jsonSig[w.ID] = ui.NewSignal(0)
		}
		sig := t.jsonSig[w.ID]
		el := ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0))
		el.Children(func() {
			ui.Dynamic(func() {
				sig.Get()
				a.toolJSONBody(t, w.ID, st)
			})
		})
		if label := w.LabelFor(locale); label != "" {
			el = el.Label(label)
		}
		return toolStyle(el, w)
	case toolui.TypeToggle:
		sig := t.toggles[w.ID]
		if sig == nil {
			sig = ui.NewSignal(false)
			t.toggles[w.ID] = sig
		}
		el := ui.Switch(sig, w.LabelFor(locale))
		el.OnChange(func() {
			t.values[w.ID] = sig.Peek()
			a.scheduleToolAutoRun(t, t.autoRun[w.ID])
		})
		return toolStyle(el, w)
	case toolui.TypeSegmented:
		sig := t.segs[w.ID]
		labels := make([]string, len(w.Choices))
		for i := range w.Choices {
			labels[i] = w.Choices[i].LabelFor(locale)
		}
		if sig == nil {
			sig = ui.NewSignal(0)
			t.segs[w.ID] = sig
		}
		el := ui.Segmented(sig, labels...).Label(w.LabelFor(locale))
		el.OnChange(func() {
			t.values[w.ID] = t.segValue(w.ID, sig.Peek())
			a.scheduleToolAutoRun(t, t.autoRun[w.ID])
		})
		return toolStyle(el, w)
	case toolui.TypeButton:
		label := w.LabelFor(locale)
		var el ui.Element
		if w.Primary {
			el = ui.PrimaryButton(label)
		} else {
			el = ui.Button(label)
		}
		el = el.Style(style.Radius(controlRadius()), style.Height(30), style.NoShrink(true))
		el = el.Disabled(func() bool {
			t.state.Get()
			return t.busy
		})
		switch {
		case w.Host == toolui.HostCopy:
			el.OnClick(func() { a.copyToolSource(t, w.Source) })
		case w.Host == toolui.HostReset:
			el.OnClick(func() { a.resetTool(t) })
		case w.Action != "":
			el.OnClick(func() { a.runToolAction(t, w.Action) })
		}
		return toolStyle(el, w)
	}
	return ui.Spacer()
}

// toolJSONBody 画工具页的 JSON 面板：合法 JSON 交给共享树组件，非法 JSON
// 显示行/列、解析器原文和出错行；空输入显示提示。解析失败不写状态行。
func (a *root) toolJSONBody(t *toolTab, id string, st *jsonTreeState) {
	th := themeOf(ui.Current())
	if pe := st.parseErr; pe != nil {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Gap(4), style.Padding(8)).Children(func() {
			ui.Text(locales.ToolJSONInvalid(pe.line, pe.col)).
				Style(style.FontSize(12), style.TextColor(th.Danger), style.SingleLine(true)).
				Tooltip(pe.detail)
			ui.Text(pe.detail).Style(style.Font("monospace"), style.FontSize(11.5),
				style.TextColor(th.Danger), style.SingleLine(false), style.BreakAll(true))
			if pe.lineText != "" {
				ui.Text(pe.lineText).Style(style.Font("monospace"), style.FontSize(11.5),
					style.TextColor(th.TextMuted), style.SingleLine(true))
				ui.Text(pe.caret).Style(style.Font("monospace"), style.FontSize(11.5),
					style.TextColor(th.Danger), style.SingleLine(true))
			}
		})
		return
	}
	if st.root == nil {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(8)).Children(func() {
			ui.Text(locales.ToolJSONEmpty()).Style(style.FontSize(12), style.TextColor(th.TextMuted))
		})
		return
	}
	if st.truncated {
		ui.Text(locales.JsonTooManyNodes(maxJSONTreeRows)).
			Style(style.FontSize(11), style.TextColor(th.Warning), style.SingleLine(true))
	}
	jsonTreeList(st, a.withToolFont, nil, func(node *jsonTreeNode) {
		st.toggle(node)
		t.bumpJSON(id)
	})
}
