package ui

import (
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// viewerDataPage 渲染数据页。
func (a *root) viewerDataPage(t *viewerTab) {
	if t.query.loading && (t.rt == nil || !t.rt.Running()) {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Spinner()
			ui.Text(locales.ViewerLoading()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		})
	}
	if t.rt != nil && t.rt.Running() {
		rows, bytes := t.rt.Progress()
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Spinner()
			ui.Text(locales.ViewerLoading())
			if rows > 0 {
				detail := locales.ResultReceivedRows(rows)
				if bytes > 0 {
					detail += " · " + humanBytes(bytes)
				}
				ui.Text(detail).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
			ui.Button(locales.ResultStop()).OnClick(func() {
				t.rt.Cancel()
			})
		})
	}
	r := a.gridRuntimeResult(t)
	if r == nil {
		// 没有可保留的结果时才在页内显示错误；有旧结果时只弹浮窗。
		if t.query.err != "" {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(t.query.err).Style(style.TextColor(style.Palette.Danger), style.SingleLine(true)).Tooltip(t.query.err)
				ui.Button(locales.ViewerRetry()).OnClick(func() {
					a.viewerReload(t, nil)
				})
			})
		} else if !t.query.loading {
			ui.Text(locales.ResultRunHint()).Style(style.TextColor(style.Palette.TextMuted))
		}
		return
	}
	a.ensureEditState(r)
	a.viewerDataToolbar(t, r)
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		a.resultActions(func() { a.editToolbar(r) })
		if a.edit.Status != "" {
			ui.Text(a.edit.Status).Style(style.FontSize(12), style.TextColor(style.Palette.Success), style.SingleLine(true))
		}
		if r.Truncated {
			ui.Badge(locales.ResultTruncated(a.settings.ResultPrefs.BudgetMB))
		}
	})
	a.gridTable(r, gridViewer)
	a.viewerDataFooter(t, r)
}

// gridRuntimeResult 返回表视图运行态的结果（刷新期间回退到上一份结果，无结果时 nil）。
func (a *root) gridRuntimeResult(t *viewerTab) *engine.QueryResult {
	if t.rt == nil {
		return nil
	}
	if r := t.rt.Result(); r != nil {
		return r
	}
	// 刷新或失败期间都保留上一份成功结果，错误只弹浮窗。
	return t.rt.LastResult()
}

// viewerDataToolbar 是数据页的第一行：WHERE、排序、刷新、复制 SQL、带去控制台、翻页。
func (a *root) viewerDataToolbar(t *viewerTab, r *engine.QueryResult) {
	c := ui.Current()
	th := themeOf(c)
	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		box := ui.Row().Style(style.Gap(6), style.Grow(1), style.Padding(3, 6), style.Radius(th.Radius), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.
			Border))
		box.Children(func() {
			ui.Icon(iconSearch).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			ui.Text("WHERE").Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			a.viewerWhereField(t, r)
			if t.query.where != "" {
				iconButtonPlain(iconClose, locales.ViewerClearWhere(), style.Transparent).OnClick(func() {
					t.query.where, t.query.whereIn = "", ""
					t.query.offset = 0
					a.viewerReload(t, nil)
				})
			}
		})
		// 排序：单列服务端 ORDER BY；再点同一列切降序/取消。
		sortLabel := locales.ViewerSort()
		if len(t.query.sortBy) > 0 {
			s := t.query.sortBy[0]
			sortLabel += " · " + s.Column
			if s.Descending {
				sortLabel += " ↓"
			} else {
				sortLabel += " ↑"
			}
		}
		ui.Button(sortLabel).Style(style.FontSize(12)).Menu(func(m *ui.Menu) {
			for _, name := range r.Columns {
				name := name
				label := name
				same := len(t.query.sortBy) > 0 && t.query.sortBy[0].Column == name
				desc := same && t.query.sortBy[0].Descending
				if same {
					if desc {
						label += " ↓"
					} else {
						label += " ↑"
					}
				}
				m.Item(label).OnClick(func() {
					switch {
					case same && !desc:
						t.query.sortBy = []ui.SortOrder{{Column: name, Descending: true}}
					case same && desc:
						t.query.sortBy = nil
					default:
						t.query.sortBy = []ui.SortOrder{{Column: name}}
					}
					t.query.offset = 0
					a.viewerReload(t, nil)
				})
			}
			if len(t.query.sortBy) > 0 {
				m.Separator()
				m.Item(locales.ViewerSortClear()).OnClick(func() {
					t.query.sortBy = nil
					t.query.offset = 0
					a.viewerReload(t, nil)
				})
			}
		})
		iconButtonPlain(iconRefresh, locales.ViewerRefresh(), style.Transparent).OnClick(func() {
			if a.editSet().Count() > 0 {
				a.toastError(locales.PageDirty())
			} else {
				a.viewerReload(t, nil)
			}
		})
		iconButtonPlain(iconCopy, locales.ViewerCopySQL(), style.Transparent).OnClick(func() {
			if sql, err := a.viewerSQL(t, false); err == nil {
				c.WriteClipboard(sql)
				a.toastInfo(locales.ViewerCopied())
			}
		})
		iconButtonPlain(iconTerminal, locales.ViewerOpenInConsole(), style.Transparent).OnClick(func() {
			if sql, err := a.viewerSQL(t, false); err == nil {
				a.openSQLInConsole(t.connID, sql+"\n")
			}
		})
		ui.Divider()
		iconButtonFlat(iconChevronLeft, locales.PagingPrev(), style.Transparent).
			Disabled(t.query.loading || t.query.offset <= 0).OnClick(func() {
			t.query.offset = max(t.query.offset-a.settings.ResultPrefs.PageSize, 0)
			a.viewerReload(t, nil)
		})
		pageNo := t.query.offset/a.pageSize() + 1
		ui.Text(locales.PagingPage(pageNo)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		iconButtonFlat(iconChevronRight, locales.PagingNext(), style.Transparent).
			Disabled(t.query.loading || !a.viewerHasMore(t)).OnClick(func() {
			t.query.offset += a.pageSize()
			a.viewerReload(t, nil)
		})
	})
}

// viewerWhereField 是 WHERE 条件输入框：输入当前词时补全结果集的列名。
// 选中候选后只替换光标所在的词，条件其余部分保持不变。
func (a *root) viewerWhereField(t *viewerTab, r *engine.QueryResult) {
	c := ui.Current()
	kind := a.viewerKind(t)
	if t.whereSig == nil {
		t.whereSig = ui.NewSignal(t.query.whereIn)
	}
	cb := comboboxBase(t.whereSig)
	in := cb.Input
	in.AutoComplete(ui.AutoCompleteList)
	in.Placeholder(locales.ViewerWherePlaceholder())
	in.Label(locales.ViewerWhereLabel())
	in.Style(style.FontSize(12), style.Width(style.Fill), style.Height(style.Fill), style.Padding(2, 0))
	in.OnSubmit(func() {
		full := t.whereSig.Peek()
		_, caret := in.TextSelection()
		start, end, prefix := viewerFilterWordAt(full, caret)
		if prefix != "" {
			if cands := viewerFilterColumns(r.Columns, prefix, true); len(cands) > 0 {
				next := string([]rune(full)[:start]) + viewerFilterInsert(kind, cands[0]) + string([]rune(full)[end:])
				in.ReplaceText(start, end, viewerFilterInsert(kind, cands[0]))
				t.whereSig.Set(next)
				t.query.whereIn = next
				return // 先补全；下一次 Enter 才应用条件
			}
		}
		t.query.whereIn = full
		t.query.where = strings.TrimSpace(t.query.whereIn)
		t.query.offset = 0
		a.viewerReload(t, nil)
	})

	cb.Popup(func(panel ui.Element) {
		th := themeOf(c)
		panel.Style(style.Padding(4), style.Radius(th.Radius), style.Background(style.Palette.Background),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border))
		ui.Dynamic(func() {
			full := t.whereSig.Get()
			_, caret := in.TextSelection()
			start, end, prefix := viewerFilterWordAt(full, caret)
			columns := viewerFilterColumns(r.Columns, prefix, cb.Filtering())
			if sqlInComment(full, caret, kind) || sqlInString(full, caret, kind) {
				columns = nil
			}
			for _, name := range columns {
				item := cb.Item(name).Style(style.Padding(3, 8), style.Radius(th.Radius))
				item.OnHover(func(in bool) {
					if in {
						item.Style(style.Background(style.Palette.Accent.Alpha(0.12)))
					}
				})
				item.Children(func() {
					ui.Text(name).Style(style.FontSize(12), style.SingleLine(true))
				})
				item.OnClick(func() {
					// Item 的 choose 已把输入改成 name；恢复整段条件再只替换当前词。
					next := string([]rune(full)[:start]) + viewerFilterInsert(kind, name) + string([]rune(full)[end:])
					in.ReplaceText(0, len([]rune(name)), next)
					t.whereSig.Set(next)
					t.query.whereIn = next
					caret := start + len([]rune(viewerFilterInsert(kind, name)))
					in.SetTextSelection(caret, caret)
				})
			}
			if len(columns) == 0 {
				ui.Text(locales.CellViewerFindNoMatch()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
		})
	})
}

// viewerFilterWordAt 返回光标所在标识符的起止（rune 偏移）与光标前的词前缀。
func viewerFilterWordAt(text string, caret int) (start, end int, prefix string) {
	rs := []rune(text)
	caret = min(max(caret, 0), len(rs))
	start, end = caret, caret
	for start > 0 && completionWordRune(rs[start-1]) {
		start--
	}
	for end < len(rs) && completionWordRune(rs[end]) {
		end++
	}
	return start, end, string(rs[start:caret])
}

// viewerFilterColumns 按前缀过滤列名；刚点开（没有键入）时给全部列。
// 已经完整输入列名时不再提示它自己，让下一次 Enter 直接应用条件。
func viewerFilterColumns(columns []string, prefix string, filtering bool) []string {
	if filtering && prefix == "" {
		return nil
	}
	out := make([]string, 0, len(columns))
	lower := strings.ToLower(prefix)
	for _, name := range columns {
		if name == "" {
			continue
		}
		if filtering {
			if !strings.HasPrefix(strings.ToLower(name), lower) || strings.EqualFold(name, prefix) {
				continue
			}
		}
		out = append(out, name)
	}
	return out
}

// viewerFilterInsert 返回插入条件的列名：普通标识符原样，其余按方言加引号。
func viewerFilterInsert(kind, name string) string {
	simple := name != ""
	for i, r := range name {
		if r == '_' || r == '$' || unicode.IsLetter(r) || (i > 0 && unicode.IsDigit(r)) {
			continue
		}
		simple = false
		break
	}
	if simple {
		return name
	}
	return app.QuoteIdent(kind, name)
}

// pageSize 返回结果页大小（设置里的每页行数）。
func (a *root) pageSize() int {
	if a.settings.ResultPrefs.PageSize > 0 {
		return a.settings.ResultPrefs.PageSize
	}
	return app.DefaultResultPageSize
}

// viewerHasMore 报告当前页之后是否还有行。
func (a *root) viewerHasMore(t *viewerTab) bool {
	if t.query.loading {
		return false
	}
	r := a.gridRuntimeResult(t)
	if r == nil || r.Truncated {
		return false
	}
	return len(r.Rows) >= a.pageSize()
}

// viewerDataFooter 显示已读行数与页大小。
func (a *root) viewerDataFooter(t *viewerTab, r *engine.QueryResult) {
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(locales.ViewerRowsRead(len(r.Rows))).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		ui.Spacer()
		ui.Text(locales.PagingPerPage(a.pageSize())).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
	})
}
