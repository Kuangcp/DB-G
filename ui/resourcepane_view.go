package ui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
)

// resourceViewTabs 是右侧的页内资源标签栏：一个已打开的索引/别名一个标签，
// 每个标签保留自己的基础信息、查询结果、记录表与滚动位置。
func (a *root) resourceViewTabs(t *resourceTab) {
	if len(t.viewOrder) == 0 {
		return
	}
	th := themeOf(ui.Current())
	ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Padding(0, 0, 3, 0),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(func() {
			for _, id := range append([]engine.ResourceID(nil), t.viewOrder...) {
				id := id
				v := a.resourceViewOf(t, id)
				if v == nil {
					continue
				}
				active := t.activeView == id
				tab := ui.Row().Style(s.Align(s.Center), s.Gap(1), s.Padding(2, 5), s.Radius(controlRadius()))
				if active {
					tab.Style(s.Background(th.Accent.Alpha(0.12)))
				} else {
					tab.Style(s.Hover(s.Background(th.SurfaceHover)))
				}
				name := v.viewName()
				tab.Children(func() {
					nameBtn := ui.ButtonBase().Label(name).OnClick(func() {
						a.activateResourceView(t, id)
					})
					nameBtn.Style(s.Justify(s.Start), s.Padding(2, 2), s.Gap(4))
					nameBtn.Children(func() {
						weight := s.Regular
						if active {
							weight = s.Bold
						}
						ui.Text(name).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true),
							s.FontWeight(weight), s.TextColor(th.Text))
					})
					closeBtn := iconButtonPlain(iconClose, locales.ResourceTabClose(name), s.Palette.TextMuted)
					closeBtn.OnClick(func() { a.closeResourceView(t, id) })
				})
			}
		})
	})
}

func (a *root) resourceRecordsPane(t *resourceTab) {
	th := themeOf(ui.Current())
	v := a.activeResourceView(t)
	if v == nil {
		ui.Text(locales.ResourceSelectHint()).Style(s.TextColor(th.TextMuted))
		return
	}
	a.resourceInfoPane(t, v)
	a.resourceActionPane(v)
	a.resourceRecordSection(t, v)
}

// resourceInfoPane 是当前资源的基础信息：固定高度，内容在内部滚动，避免把记录区挤下去。
func (a *root) resourceInfoPane(t *resourceTab, v *resourceView) {
	th := themeOf(ui.Current())
	ui.Column().Style(s.Width(s.Fill), s.Height(resourceInfoPaneHeight), s.Gap(2),
		s.Padding(0, 0, 4, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(func() {
		ui.Text(v.viewName()).Style(s.FontWeight(s.Bold), s.SingleLine(true))
		if v.detailEr != "" {
			ui.Text(v.detailEr).Style(s.FontSize(11), s.TextColor(th.Danger))
			return
		}
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(2)).Children(func() {
			if v.detail == nil {
				return
			}
			for _, p := range v.detail.Properties {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(p.Label).Style(s.FontSize(11), s.TextColor(th.TextMuted), s.Width(120), s.SingleLine(true)).Tooltip(p.Label)
					ui.Text(p.Value).Style(s.FontSize(11), s.SingleLine(true), s.Grow(1)).Tooltip(p.Value)
				})
			}
		})
	})
}

func resourceActionCopyText(v *resourceView) string {
	var b strings.Builder
	if v.actionTitle != "" {
		b.WriteString(v.actionTitle)
		b.WriteString("\n")
	}
	for _, p := range v.actionProps {
		b.WriteString(p.Label)
		b.WriteString(": ")
		b.WriteString(p.Value)
		b.WriteString("\n")
	}
	if len(v.actionBody) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.Write(v.actionBody)
		if !strings.HasSuffix(string(v.actionBody), "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// resourceActionPane 展示索引统计/元信息/定义等右键查询结果：正文可选、整块可一键复制。
func (a *root) resourceActionPane(v *resourceView) {
	th := themeOf(ui.Current())
	hasContent := v.actionTitle != "" || len(v.actionProps) > 0 || len(v.actionBody) > 0
	if !v.actionLoad && v.actionErr == "" && !hasContent {
		return
	}
	if v.actionLoad && !hasContent {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Spinner()
			ui.Text(locales.ResourceActionRunning()).Style(s.FontSize(11), s.TextColor(th.TextMuted))
		})
		return
	}
	if v.actionErr != "" && !hasContent {
		ui.Text(v.actionErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(resourceActionPaneHeight), s.Gap(4),
		s.Padding(0, 0, 4, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			if v.actionTitle != "" {
				ui.Text(v.actionTitle).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1)).Selectable()
			} else {
				ui.Spacer()
			}
			if v.actionTrunc {
				ui.Text(locales.ResourceTruncated()).Style(s.FontSize(10), s.TextColor(th.Warning))
			}
			if hasContent {
				all := resourceActionCopyText(v)
				iconButtonPlain(iconCopy, locales.ResourceCopyAll(), s.Palette.TextMuted).OnClick(func() {
					ui.Current().WriteClipboard(all)
				})
			}
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(2)).Children(func() {
			if v.actionErr != "" {
				ui.Text(v.actionErr).Style(s.FontSize(11), s.TextColor(th.Danger)).Selectable()
			}
			for _, p := range v.actionProps {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(p.Label).Style(s.FontSize(11), s.TextColor(th.TextMuted), s.Width(120)).Selectable()
					ui.Text(p.Value).Style(s.FontSize(11), s.Grow(1)).Selectable()
				})
			}
			if len(v.actionBody) > 0 {
				ui.Text(string(v.actionBody)).Style(s.Font("monospace"), s.FontSize(11),
					s.TextColor(th.Text), s.Width(s.Fill), s.SingleLine(false)).Selectable()
			}
		})
	})
}

func (a *root) resourceRecordSection(t *resourceTab, v *resourceView) {
	th := themeOf(ui.Current())
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(locales.ResourceRecords()).Style(s.FontWeight(s.Bold))
			if v.pages != nil && v.pages.Total >= 0 {
				ui.Text(strconv.FormatInt(v.pages.Total, 10)).Style(s.FontSize(11), s.TextColor(th.TextMuted))
			}
			ui.Spacer()
			if v.pageLoad || v.recordLoad {
				ui.Spinner()
			}
		})
		if v.pageErr != "" {
			ui.Text(v.pageErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		}
		if v.recordErr != "" {
			ui.Text(v.recordErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		}
		if v.pages == nil {
			if !v.pageLoad {
				ui.Text(locales.ResourceNoRecords()).Style(s.FontSize(11), s.TextColor(th.TextMuted))
			}
			return
		}
		a.resourceRecordTable(t, v)
		if !v.pages.Done {
			ui.Button(locales.ResourceLoadMore()).Style(s.FontSize(11)).OnClick(func() {
				a.loadResourceRecords(t, v, v.pages.Cursor)
			})
		}
	})
}

func resourceRecordColumnWidth(name string) float32 {
	switch name {
	case "_source":
		return 420
	case "_index":
		return 180
	case "_id":
		return 220
	case "_score", "_version", "_seq_no":
		return 80
	}
	return 160
}

func resourceRecordRowText(page *engine.RecordPage, row int) string {
	if page == nil || row < 0 || row >= len(page.Rows) {
		return ""
	}
	vals := page.Rows[row]
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = tsvField(resourceCellString(v))
	}
	return strings.Join(parts, "\t")
}

func (a *root) resourceRecordTable(t *resourceTab, v *resourceView) {
	th := themeOf(ui.Current())
	page := v.pages
	if page == nil {
		return
	}
	g := a.resourceGridEnsure(v)
	cols := make([]ui.TableColumn, 0, len(page.Columns)+1)
	cols = append(cols, ui.TableColumn{Title: "#", ID: "#", Width: rowHeaderWidth, Fixed: true, Align: s.End})
	for _, name := range page.Columns {
		cols = append(cols, ui.TableColumn{Title: name, ID: name, Width: resourceRecordColumnWidth(name), MinWidth: minColumnWidth})
	}
	rows := make([]int, len(page.Rows))
	for i := range rows {
		rows[i] = i
	}
	tbl := ui.Table(rows, func(row int) int { return row }, cols, func(row, col int) {
		if row < 0 || row >= len(page.Rows) {
			return
		}
		if col == 0 {
			ui.Text(strconv.Itoa(row + 1)).Style(s.TextColor(th.TextMuted))
			return
		}
		dataCol := col - 1
		if dataCol >= len(page.Columns) || dataCol >= len(page.Rows[row]) {
			return
		}
		ui.Text(resourceCellString(page.Rows[row][dataCol])).Style(s.SingleLine(true))
	})
	tbl.CellsStyle(resultCellsStyle()).SelectMany(g.chosen).CellSelect(g.cells).Columns(g.layout)
	tbl.OnActivate(func(row int) {
		a.openResourceRecordModal(t, v, row)
	})
	tbl.CellMenu(func(m *ui.Menu, row, col int) {
		if row < 0 || row >= len(page.Rows) {
			return
		}
		dataCol := col - 1
		if dataCol >= 0 && dataCol < len(page.Rows[row]) {
			val := resourceCellString(page.Rows[row][dataCol])
			m.Item(locales.CopyCell()).OnClick(func() {
				ui.Current().WriteClipboard(val)
			})
		}
		m.Item(locales.CopyRow()).OnClick(func() {
			ui.Current().WriteClipboard(resourceRecordRowText(page, row))
		})
		m.Separator()
		m.Item(locales.ResourceDetail()).OnClick(func() {
			a.openResourceRecordModal(t, v, row)
		})
	})
	tbl.Element.TrackScroll(g.hscroll)
	tbl.Key("resource-records:"+t.id+":"+string(v.id)).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
}

// showResourceRecordModal 把完整记录拼成 JSON（保留元信息并把 _source 内嵌为对象），
// 复用单元格查看器的 JSON 树高亮/折叠/搜索。
func (a *root) showResourceRecordModal(detail *engine.RecordDetail) {
	title := locales.ResourceDetail()
	if detail.Truncated {
		title += " (" + locales.ResourceTruncated() + ")"
	}
	payload := map[string]any{}
	for i, col := range detail.Columns {
		if i >= len(detail.Row) {
			continue
		}
		if col == "_source" && len(detail.Body) > 0 {
			var src any
			if json.Unmarshal(detail.Body, &src) == nil {
				payload[col] = src
			} else {
				payload[col] = string(detail.Body)
			}
			continue
		}
		payload[col] = detail.Row[i]
	}
	if len(payload) > 0 {
		if data, err := json.MarshalIndent(payload, "", "  "); err == nil {
			a.showCellViewer(title, string(data), "")
			return
		}
	}
	if len(detail.Body) > 0 {
		a.showCellViewer(title, string(detail.Body), "")
	}
}

func resourceCellString(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(fmt.Sprint(v)), "\n", " "), "\t", " ")
	}
}
