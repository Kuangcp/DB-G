package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
	"db-g/sql"
)

func (a *root) resultPane() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(6)).Children(func() {
		a.resultStatusBar()
		a.resultToolbarHost()
		a.resultGridHost()
	})
}

// resultGridHost 只按「运行态 + 列签名」重建表格：同一份查询刷新时只更新
// items 信号，表格节点（以及它的横向滚动位置）保持不动。
func (a *root) resultGridHost() {
	ui.DynamicOn(func() string { return a.grid.tableSig.Get() }, func(sig string) {
		if sig == "" {
			return
		}
		a.buildResultTable()
	})
}

const (
	// resultRestoreRight 是悬浮恢复按钮距窗口右边框的距离。
	resultRestoreRight float32 = 16
	// resultRestoreBottom 是它距状态栏上分隔线的距离。
	resultRestoreBottom float32 = 20
)

// resultRestoreButton 是结果区隐藏后停在右下角的悬浮入口；图标与工具栏里的
// 「隐藏结果区」一致，点击把结果区恢复为普通分屏。
func (a *root) resultRestoreButton() {
	row := ui.Row().Style(style.Position(style.Absolute), style.Right(resultRestoreRight), style.Bottom(resultFooterHeight+resultRestoreBottom))
	row.Hidden(func() bool {
		a.resultsDockVersion.Get()
		return !a.resultsHidden
	})
	row.Children(func() {
		iconButtonPlain(iconPanelClose, locales.ResultShow(), style.Transparent).OnClick(func() {
			a.resultsHidden = false
			a.resultsMaximized = false
			a.resultsIntroHidden = false
			a.bumpResultsDock()
			a.resultChanged()
		})
	})
}

// resultDockButtons 是结果区工具栏最右侧的两个按钮：最大化/还原结果区、
// 隐藏结果区。隐藏后的悬浮入口复用同一个隐藏图标。
func (a *root) resultDockButtons() {
	icon, label := iconMaximize, locales.ResultMaximize()
	if a.resultsMaximized {
		icon, label = iconMinimize, locales.ResultRestore()
	}
	iconButtonPlain(icon, label, style.Transparent).OnClick(func() {
		a.resultsMaximized = !a.resultsMaximized
		a.bumpResultsDock()
		a.resultChanged()
	})
	iconButtonPlain(iconPanelClose, locales.ResultHide(), style.Transparent).OnClick(func() {
		a.resultsHidden = true
		a.resultsMaximized = false
		a.resultsIntroHidden = false
		a.bumpResultsDock()
		a.resultChanged()
	})
}

// 结果网格的列宽：按值自适应，带下限与硬上限。
const (
	rowHeaderWidth     = 56  // 行号列固定宽
	minColumnWidth     = 56  // 每列下限，避免空列挤成缝
	maxColumnWidth     = 320 // 自动测量的初始宽度上限；手动拖拽不受此限制
	charWidth          = 8   // 半角字符宽度的下限（默认 13px 等宽字体）
	cellCharEm         = 0.7 // 半角字符约占字号的 0.7em；等宽字体通常 0.6em，留出余量
	cellPad            = 24  // 单元格左右内边距
	resultFontFallback = 13  // 结果区未设字号且主题未给出时的估算字号
)

// stmtTabs 是结果区的 Tab 条（结果 N · 状态）：pinned 固定在最左，新执行追加到右侧。
// 点击切换当前展示的结果；钉住的结果带图钉标记（对照 db-k 的 ResultChip）。
func (a *root) stmtTabs() {
	c := ui.Current()
	t := themeOf(c)
	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX)).Children(func() {
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			for i := range a.tabs.StmtRuns {
				run := a.tabs.StmtRuns[i]
				rt := a.runtimeFor(run.runtimeID)
				active := i == a.tabs.ActiveStmt
				label := locales.ResultTab(run.tabNo)
				state := locales.ResultStateSuccess()
				switch {
				case !run.started:
					state = locales.ResultStateNotRun()
				case rt.Running():
					state = locales.ResultStateRunning()
				case rt.Err() != "":
					state = locales.ResultStateFailed()
				}
				btn := ui.ButtonBase().Label(label+" · "+state).Style(style.Gap(4), style.Padding(2, 7), style.Radius(t.Space(1.25)))
				if active {
					btn.Style(style.Background(style.Palette.Accent.Alpha(0.14)))
				} else {
					btn.Style(style.Hover(style.Background(style.Palette.SurfaceHover)))
				}
				btn.Children(func() {
					if run.pinned {
						ui.Icon(iconPin).Style(style.FontSize(12), style.TextColor(style.Palette.Accent))
					}
					if state == locales.ResultStateNotRun() || state == locales.ResultStateRunning() {
						ui.Text(label+" · "+state).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						return
					}
					txt := ui.Text(label).Style(style.FontSize(12))
					switch {
					case active:
						txt.Style(style.FontWeight(style.Bold)).Style(style.TextColor(style.Palette.Accent))
					case rt.Err() != "":
						txt.Style(style.TextColor(style.Palette.Danger))
					default:
						txt.Style(style.TextColor(style.Palette.TextMuted))
					}
					// 结束时用状态点代替文案：绿=成功，红=失败。
					switch state {
					case locales.ResultStateFailed():
						dot := ui.Text("●").Style(style.FontSize(10), style.TextColor(style.Palette.Danger))
						if err := rt.Err(); err != "" {
							dot.Tooltip(err)
						}
					default:
						ui.Text("●").Style(style.FontSize(10), style.TextColor(style.Palette.Success))
					}
				})
				btn.OnClick(func() {
					a.tabs.ActiveStmt = i
					a.refreshStmtMarks()
					// tab 条、网格、工具条、底栏都挂在 resultVersion 上；只改字段
					// 不会重建它们，点了看起来毫无反应。
					a.resultChanged()
				})
			}
		})
	})
}

// rowTable 返回「复制本行 → INSERT」用的表名：从最近执行语句里取唯一的关系名。
func (a *root) rowTable() (string, bool) {
	rels := sql.Relations(a.gridSQL())
	seen := map[string]string{}
	for _, r := range rels {
		if r.Table != "" {
			seen[strings.ToLower(r.Table)] = r.Table
		}
	}
	if len(seen) != 1 {
		return "", false
	}
	for _, name := range seen {
		return name, true
	}
	return "", false
}

// connKind 返回当前连接的种类（决定引用符），无连接按 sqlite。
func (a *root) connKind() string {
	if k := a.connKindOf(a.activeConnID()); k != "" {
		return k
	}
	return "sqlite"
}

// humanBytes 把字节数缩成 KB/MB，结果区的进度提示用。
func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// 单元格查看/编辑弹窗的默认、最小与期望最大尺寸；窗口再小时由 Modal 的
// MaxWidth/MaxHeight 兜底，fitCellModal 负责按内容给出初始值。
const (
	cellModalDefaultW = 880
	cellModalDefaultH = 660
	cellModalMinW     = 520
	cellModalMinH     = 360
	cellModalMaxW     = 1280
	cellModalMaxH     = 900
)

const (
	gridConsole = iota
	gridViewer
)

// resultActions 渲染结果区/表视图的那组操作按钮。语义上仍是 toolbar（读屏认、
// 键盘左右移动），但不用 ui.Toolbar：它总会附带一个溢出菜单按钮，结果区没有
// 需要它回收的控件，那个按钮只会是个点开没内容的空壳。
func (a *root) resultActions(fn func()) {
	c := ui.Current()
	ui.Row().Style(style.Gap(themeOf(c).Space(0.5)), style.Align(style.Center), style.NoShrink(true)).
		FocusGroup(ui.Horizontal).Role(ui.RoleToolbar).Label(locales.ResultActions()).
		Children(fn)
}

// pinButton 显示钉住按钮：当前结果已钉住时图标上强调色，再点一次取消。
func (a *root) pinButton() {
	pinned := len(a.tabs.StmtRuns) > 0 && a.tabs.ActiveStmt < len(a.tabs.StmtRuns) && a.tabs.StmtRuns[a.tabs.ActiveStmt].pinned
	label := locales.PinResult()
	col := style.Transparent
	if pinned {
		label = locales.UnpinResult()
		col = style.Palette.Accent
	}
	iconButtonPlain(iconPin, label, col).OnClick(func() {
		a.togglePin()
	})
}
