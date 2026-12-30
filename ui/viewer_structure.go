package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/locales"
)

// viewerStructurePage 渲染结构页：字段与索引两张表格。
func (a *root) viewerStructurePage(t *viewerTab) {
	a.viewerLoadColumns(t)
	a.viewerLoadIndexes(t)

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(6)).Children(func() {
		ui.Text(locales.ViewerFieldsTitle()).Style(style.FontSize(12), style.FontWeight(style.Bold))
		switch {
		case t.colsErr != "":
			ui.Text(t.colsErr).Style(style.TextColor(style.Palette.TextMuted), style.Padding(4))
		case t.colsLoading || t.cols == nil:
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				ui.Text(locales.ViewerLoading()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			})
		default:
			cols := []ui.TableColumn{
				{Title: locales.ViewerColName(), ID: "name", Width: 220},
				{Title: locales.ViewerColType(), ID: "type", Width: 220},
				{Title: locales.ViewerColNullable(), ID: "null", Width: 90, Fixed: true},
				{Title: locales.ViewerColPrimaryKey(), ID: "pk", Width: 90, Fixed: true},
				{Title: locales.ViewerColComment(), ID: "comment", MinWidth: 160},
			}
			rows := make([]int, len(t.cols))
			for i := range rows {
				rows[i] = i
			}
			ui.Table(rows, func(i int) int { return i }, cols, func(row, col int) {
				if row < 0 || row >= len(t.cols) {
					return
				}
				cl := t.cols[row]
				switch col {
				case 0:
					ui.Text(cl.Name).Style(style.SingleLine(true))
				case 1:
					ui.Text(cl.Type).Style(style.Font("monospace"), style.FontSize(12), style.SingleLine(true))
				case 2:
					if cl.Nullable {
						ui.Text("NULL").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					} else {
						ui.Text("NOT NULL").Style(style.FontSize(12))
					}
				case 3:
					if cl.PrimaryKey {
						ui.Text("PK").Style(style.FontSize(12), style.TextColor(style.Palette.Warning))
					}
				case 4:
					ui.Text(cl.Comment).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).
						Tooltip(commentTip(cl.Comment))
				}
			}).Style(style.Grow(1))
		}

		ui.Text(locales.ViewerIndexesTitle()).Style(style.FontSize(12), style.FontWeight(style.Bold))
		switch {
		case t.idxErr != "":
			ui.Text(t.idxErr).Style(style.TextColor(style.Palette.TextMuted), style.Padding(4))
		case t.idxLoading || t.idx == nil:
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				ui.Text(locales.ViewerLoading()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			})
		case len(t.idx) == 0:
			ui.Text(locales.ViewerNoIndexes()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(4))
		default:
			idxCols := []ui.TableColumn{
				{Title: locales.ViewerIndexName(), ID: "name", Width: 200},
				{Title: locales.ViewerIndexColumns(), ID: "columns", MinWidth: 200},
				{Title: locales.ViewerIndexUnique(), ID: "unique", Width: 70, Fixed: true},
				{Title: locales.ViewerIndexPrimary(), ID: "primary", Width: 70, Fixed: true},
				{Title: locales.ViewerIndexType(), ID: "type", Width: 110},
				{Title: locales.ViewerIndexPredicate(), ID: "predicate", MinWidth: 160},
			}
			idxRows := make([]int, len(t.idx))
			for i := range idxRows {
				idxRows[i] = i
			}
			ui.Table(idxRows, func(i int) int { return i }, idxCols, func(row, col int) {
				if row < 0 || row >= len(t.idx) {
					return
				}
				ix := t.idx[row]
				switch col {
				case 0:
					ui.Text(ix.Name).Style(style.SingleLine(true))
				case 1:
					ui.Text(strings.Join(ix.Columns, ", ")).Style(style.Font("monospace"), style.FontSize(12), style.SingleLine(true)).Tooltip(strings.Join(ix.Columns, ", "))
				case 2:
					if ix.Unique {
						ui.Icon(iconCheck).Style(style.FontSize(13), style.TextColor(style.Palette.Success))
					}
				case 3:
					if ix.Primary {
						ui.Icon(iconCheck).Style(style.FontSize(13), style.TextColor(style.Palette.Warning))
					}
				case 4:
					ui.Text(ix.Type).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				case 5:
					ui.Text(ix.Predicate).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).
						Tooltip(ix.Predicate)
				}
			}).Style(style.Grow(1))
		}
	})
}

// viewerDDLPage 渲染 DDL 页：只读高亮编辑器（与 Ctrl+Q 弹窗同源）。
func (a *root) viewerDDLPage(t *viewerTab) {
	c := ui.Current()
	a.viewerLoadDDL(t)
	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		iconButtonPlain(iconCopy, locales.TreeCopyAll(), style.Transparent).OnClick(func() {
			if t.ddl != "" {
				c.WriteClipboard(t.ddl)
				a.toastInfo(locales.ViewerCopied())
			}
		})
		iconButtonPlain(iconTerminal, locales.ViewerOpenInConsole(), style.Transparent).OnClick(func() {
			if t.ddl != "" {
				a.openSQLInConsole(t.connID, t.ddl+"\n")
			}
		})
		ui.Spacer()
	})
	switch {
	case t.ddlErr != "":
		ui.Text(t.ddlErr).Style(style.TextColor(style.Palette.TextMuted), style.Padding(4))
	case t.ddlLoading || t.ddl == "":
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Spinner()
			ui.Text(locales.ViewerLoading()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		})
	default:
		if t.ddlView == nil {
			buf := myeditor.NewBuffer(t.ddl)
			buf.SetLanguage(sqlLanguageForKind(a.viewerKind(t)))
			t.ddlView = &myeditor.State{
				Buffer:       buf,
				ReadOnly:     true,
				LineNumbers:  myeditor.LineNumbersOff,
				NoActiveLine: true,
				NoFolding:    true,
			}
		} else if t.ddlView.Buffer.String() != t.ddl {
			t.ddlView.Buffer.Reset(t.ddl)
			t.ddlView.Buffer.SetLanguage(sqlLanguageForKind(a.viewerKind(t)))
		}
		editorView(t.ddlView).Style(style.Grow(1), style.Width(style.Fill))
	}
}

// openSQLInConsole 把 SQL 带到该数据源的控制台：有控制台就追加并激活，没有就新建。
func (a *root) openSQLInConsole(connID, sql string) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if recs := m.ConsolesOf(connID); len(recs) > 0 {
		target := recs[0]
		if cur, ok := a.store.GetConsole(a.tabs.ActiveConsole); ok && cur.ConnectionID == connID {
			target = cur
		}
		a.deferActivateConsole(target.ID, sql)
		return
	}
	rec, err := m.Create(connID, "")
	if err != nil {
		a.toastError(locales.ConsoleCreateFailed(err.Error()))
		return
	}
	a.deferActivateConsole(rec.ID, sql)
}
