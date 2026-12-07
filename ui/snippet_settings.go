package ui

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// snippetEditState 是「片段」分区编辑弹窗的状态。
type snippetEditState struct {
	Open          bool
	Index         int // -1 = 新增
	Key           string
	Body          string
	ConfirmDelete bool
	Err           string
}

// snippetSection 是设置窗口的「片段」分区：列出已配置的 key 与内容预览，
// 点行打开编辑弹窗。
func (a *root) snippetSection() {
	cr := controlRadius()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SnippetsTitle()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Button(locales.SnippetsAdd()).Style(s.Radius(cr)).OnClick(func() {
			a.openSnippetEditor(-1)
		})
	})
	ui.Text(locales.SnippetsHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	a.settingsNoticeLine("snippet")
	items := a.settings.Snippets.Items
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(items) == 0 {
		ui.Text(locales.SnippetsEmpty()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		return
	}
	keyWidth := snippetKeyWidth()
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for i := range items {
		it := items[i]
		row := ui.ButtonBase().Label(it.Key).Style(s.Padding(8, 6), s.Gap(10), s.Justify(s.Start), s.Align(s.Center), s.BorderColor(s.Palette.
			Border), s.BorderWidth(0, 0, 1, 0))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if row.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(s.Palette.SurfaceHover)
		}
		row.Children(func() {
			// TODO(mygo 1.0): .Width(keyWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(it.Key).Style(s.Font("monospace"), s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true), s.Width(keyWidth)).Tooltip(it.Key)
			ui.Text(snippetPreview(it.Body)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1)).Tooltip(it.Body)
		})
		row.OnClick(func() {
			a.openSnippetEditor(i)
		})
	}
}

// snippetKeyColumns 是片段列表里触发词列的宽度（按等宽字符数预留），
// 让各行内容预览对齐成表格。
const snippetKeyColumns = 12

// snippetKeyWidth 按当前字体量出 12 个等宽字符的宽度。
func snippetKeyWidth() float32 {
	c := ui.Current()
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	w, _ := c.MeasureText(0, ui.Span{
		Text: strings.Repeat("M", snippetKeyColumns),
		Style: s.Of(s.Font("monospace"),
			s.FontSize(14),
			s.FontWeight(700)),
	})
	return w
}

// snippetEditorModal 是片段的增改删弹窗；列点行或「添加片段」打开。
func (a *root) snippetEditorModal() {
	st := &a.settings.SnippetEdit
	if !st.Open {
		return
	}

	title := locales.SnippetsNewTitle()
	if st.Index >= 0 {
		title = locales.SnippetsEditTitle()
	}
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep st.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	m := ui.Modal(&st.Open, func() {
		ui.Text(title).Style(s.FontWeight(s.Bold))
		ui.Text(locales.SnippetsEditorHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

		ui.Text(locales.SnippetsKeyLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.Key in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.TextInput(&st.Key).
			Placeholder(locales.SnippetsKeyPlaceholder()).
			Label(locales.SnippetsKeyLabel()).
			AutoFocus().
			Changed() {
			st.ConfirmDelete = false
			st.Err = ""
		}

		ui.Text(locales.SnippetsValueLabel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep st.Body in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.TextArea(&st.Body).
			Lines(10, 18).
			Placeholder(locales.SnippetsValuePlaceholder()).Style(s.Grow(1), s.Width(s.Fill)).
			Label(locales.SnippetsValueLabel()).
			Changed() {
			st.ConfirmDelete = false
			st.Err = ""
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.Err != "" {
			ui.Text(st.Err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(st.Err)
		}
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Index >= 0 {
				label := locales.SnippetsDelete()
				if st.ConfirmDelete {
					label = locales.SnippetsDeleteConfirm()
				}
				// TODO(mygo 1.0): this handler changes st.ConfirmDelete, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(label).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
					if st.ConfirmDelete {
						a.deleteSnippetEdit()
					} else {
						st.ConfirmDelete = true
					}
				})
			}
			ui.Spacer()
			// TODO(mygo 1.0): this handler changes st.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				st.Open = false
			})
			ui.PrimaryButton(locales.CommonSave()).OnClick(func() {
				a.saveSnippetEdit()
			})
		})
	}).Style(s.Width(640), s.Height(420))
	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if m.Dismissed() {
		st.Open = false
	}
}

// openSnippetEditor 打开新增（idx < 0）或编辑已有片段。
func (a *root) openSnippetEditor(idx int) {
	st := &a.settings.SnippetEdit
	items := a.settings.Snippets.Items
	st.ConfirmDelete = false
	st.Err = ""
	if idx >= 0 && idx < len(items) {
		st.Index = idx
		st.Key = items[idx].Key
		st.Body = items[idx].Body
	} else {
		st.Index = -1
		st.Key = ""
		st.Body = ""
	}
	st.Open = true
}

// saveSnippetEdit 校验并保存当前弹窗内容；失败留在弹窗里显示原因。
func (a *root) saveSnippetEdit() {
	st := &a.settings.SnippetEdit
	items := a.settings.Snippets.Items
	sn, err := app.ValidateSnippet(items, st.Key, st.Body, st.Index)
	if err != nil {
		st.Err = err.Error()
		return
	}
	next := slices.Clone(items)
	if st.Index >= 0 && st.Index < len(next) {
		next[st.Index] = sn
	} else {
		next = append(next, sn)
	}
	if err := a.persistSnippets(next); err != nil {
		msg := locales.SettingsSaveSnippetsFailed(err.Error())
		st.Err = msg
		a.reportSettingsResult("snippet", msg, true)
		return
	}
	st.Open = false
}

// deleteSnippetEdit 删除当前编辑的片段（二次确认由弹窗按钮负责）。
func (a *root) deleteSnippetEdit() {
	st := &a.settings.SnippetEdit
	items := a.settings.Snippets.Items
	if st.Index < 0 || st.Index >= len(items) {
		st.Open = false
		return
	}
	next := make([]app.Snippet, 0, len(items)-1)
	next = append(next, items[:st.Index]...)
	next = append(next, items[st.Index+1:]...)
	if err := a.persistSnippets(next); err != nil {
		msg := locales.SettingsSaveSnippetsFailed(err.Error())
		st.Err = msg
		a.reportSettingsResult("snippet", msg, true)
		return
	}
	st.Open = false
}

// persistSnippets 归一化后更新内存并落盘；路径为空（测试）时只更新内存。
func (a *root) persistSnippets(items []app.Snippet) error {
	prefs := app.SnippetPrefs{Items: app.NormalizeSnippets(items)}
	if a.settings.SnippetsPath != "" {
		if err := app.SaveSnippets(a.settings.SnippetsPath, prefs); err != nil {
			return err
		}
	}
	a.settings.Snippets = prefs
	a.setSettingsNotice("snippet", "", false)
	a.updateSettingsWindow()
	return nil
}

// snippetPreview 把多行内容压成单行预览；换行显示成 ⏎，过长截断。
func snippetPreview(body string) string {
	flat := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", " ⏎ ")
	runes := []rune(flat)
	if len(runes) > 80 {
		return string(runes[:80]) + "…"
	}
	return flat
}
