package ui

import (
	"slices"
	"strings"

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
func (a *root) snippetSection(c *ui.Context) {
	t := c.Theme()
	cr := controlRadius(c)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.SnippetsTitle()).Bold()
		ui.Spacer(c)
		if ui.Button(c, locales.SnippetsAdd()).Radius(cr).Clicked() {
			a.openSnippetEditor(-1)
		}
	})
	ui.Text(c, locales.SnippetsHint()).FontSize(12).TextColor(t.TextMuted)
	a.settingsNoticeLine(c, "snippet")
	items := a.settings.Snippets.Items
	if len(items) == 0 {
		ui.Text(c, locales.SnippetsEmpty()).FontSize(12).TextColor(t.TextMuted)
		return
	}
	keyWidth := snippetKeyWidth(c)
	for i := range items {
		it := items[i]
		row := ui.ButtonBase(c).Label(it.Key).Padding(8, 6).Gap(10).
			Justify(ui.Start).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(t.Border)
		if row.Hovered() {
			row.Background(t.SurfaceHover)
		}
		row.Children(func() {
			ui.Text(c, it.Key).Font("monospace").FontSize(14).Bold().
				SingleLine().Tooltip(it.Key).Width(keyWidth)
			ui.Text(c, snippetPreview(it.Body)).FontSize(11).TextColor(t.TextMuted).
				SingleLine().Tooltip(it.Body).Grow(1)
		})
		if row.Clicked() {
			a.openSnippetEditor(i)
		}
	}
}

// snippetKeyColumns 是片段列表里触发词列的宽度（按等宽字符数预留），
// 让各行内容预览对齐成表格。
const snippetKeyColumns = 12

// snippetKeyWidth 按当前字体量出 12 个等宽字符的宽度。
func snippetKeyWidth(c *ui.Context) float32 {
	w, _ := c.MeasureText(0, ui.Span{
		Text:   strings.Repeat("M", snippetKeyColumns),
		Font:   "monospace",
		Size:   14,
		Weight: 700,
	})
	return w
}

// snippetEditorModal 是片段的增改删弹窗；列点行或「添加片段」打开。
func (a *root) snippetEditorModal(c *ui.Context) {
	st := &a.settings.SnippetEdit
	if !st.Open {
		return
	}
	t := c.Theme()
	title := locales.SnippetsNewTitle()
	if st.Index >= 0 {
		title = locales.SnippetsEditTitle()
	}
	m := ui.Modal(c, &st.Open, func() {
		ui.Text(c, title).Bold()
		ui.Text(c, locales.SnippetsEditorHint()).FontSize(11).TextColor(t.TextMuted)

		ui.Text(c, locales.SnippetsKeyLabel()).FontSize(12).TextColor(t.TextMuted)
		if ui.TextInput(c, &st.Key).
			Placeholder(locales.SnippetsKeyPlaceholder()).
			Label(locales.SnippetsKeyLabel()).
			AutoFocus().
			Changed() {
			st.ConfirmDelete = false
			st.Err = ""
		}

		ui.Text(c, locales.SnippetsValueLabel()).FontSize(12).TextColor(t.TextMuted)
		if ui.TextArea(c, &st.Body).
			Lines(10, 18).
			Grow(1).
			FillWidth().
			Placeholder(locales.SnippetsValuePlaceholder()).
			Label(locales.SnippetsValueLabel()).
			Changed() {
			st.ConfirmDelete = false
			st.Err = ""
		}

		if st.Err != "" {
			ui.Text(c, st.Err).FontSize(11).TextColor(t.Danger).SingleLine().Tooltip(st.Err)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if st.Index >= 0 {
				label := locales.SnippetsDelete()
				if st.ConfirmDelete {
					label = locales.SnippetsDeleteConfirm()
				}
				if ui.Button(c, label).TextColor(t.Danger).Clicked() {
					if st.ConfirmDelete {
						a.deleteSnippetEdit()
					} else {
						st.ConfirmDelete = true
					}
				}
			}
			ui.Spacer(c)
			if ui.Button(c, locales.CommonCancel()).Clicked() {
				st.Open = false
			}
			if ui.PrimaryButton(c, locales.CommonSave()).Clicked() {
				a.saveSnippetEdit()
			}
		})
	}).Width(640).Height(420)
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
