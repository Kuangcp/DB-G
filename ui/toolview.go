package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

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
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(6)).Children(func() {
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
			if t.busy {
				ui.Spinner()
				ui.Text(locales.ToolRunning()).Style(style.FontSize(11), style.TextColor(th.TextMuted))
			}
		})
		body := a.toolWidget(t, t.tool.UI)
		body.Style(style.Grow(1), style.Width(style.Fill))
		if t.err != "" {
			ui.Text(t.err).Style(style.FontSize(11), style.TextColor(th.Danger), style.SingleLine(true)).Tooltip(t.err)
		}
	})
}

// toolWidget 把声明式控件树映射到 mygo 原生控件。
func (a *root) toolWidget(t *toolTab, w toolui.Widget) ui.Element {
	c := ui.Current()
	th := themeOf(c)
	locale := uiLocale()
	switch w.Type {
	case toolui.TypeColumn, toolui.TypeRow:
		var el ui.Element
		if w.Type == toolui.TypeRow {
			el = ui.Row()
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
	case toolui.TypeEditor:
		st := t.editors[w.ID]
		if st == nil {
			st = &myeditor.State{Buffer: myeditor.NewBuffer(""), ReadOnly: w.ReadOnly}
			t.editors[w.ID] = st
		}
		el := myeditor.View(st).Style(style.Grow(1), style.Width(style.Fill))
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
			a.scheduleToolAutoRun(t)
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
			a.scheduleToolAutoRun(t)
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
		if t.busy {
			el = el.Disabled(true)
		}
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
