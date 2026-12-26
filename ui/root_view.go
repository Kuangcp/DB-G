package ui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// View 是窗口内容入口。
func (a *root) View() {
	rootView(a)()
}

func rootView(a *root) func() {
	return func() {
		a.guardView(func() { a.view() })
	}
}

// frameStart 是一帧开始时的状态迁移阶段：主题、编辑器缓冲、外部文件轮询，
// 以及上一帧排队的延迟动作。渲染分支此后只读，不再消费 pending* 字段。
func (a *root) frameStart() {
	a.applyTheme()
	a.applyMenuPresentation()
	a.flushToasts()
	a.maybeOpenSettings()
	a.syncActiveBuffer()
	a.applyEditorLanguage()
	a.pollExternalFiles(false)
	a.drainDeferred()
	a.dispatchKeys()
}

// view 是一帧的真正构建（由 guardView 包裹）。
func (a *root) view() {
	defer func() { a.pointerDouble = false }()
	// 窗口回调（如 OnFocus）可能不在构建期，当前上下文只能在这里留下。
	a.uiCtx = ui.Current()
	a.frameStart()
	a.drawOverlays()
	a.drawShell()
	// 最后画：浮窗提示盖在内容与弹窗之上。
	a.toastViewport()
	a.windowRim()
}

// asyncHost 在窗口句柄接通后建立对象树 Async 管道。
// 只在真正换窗口时重建：windowVersion 在设置窗口打开/关闭时也会 bump，
// 若按版本号重建，保留的请求信号会被新 Watch 立即重放（上次关掉的 DDL 弹窗
// 会再次弹出），正在进行的 schema/表详情/DDL 请求也会被取消。
func (a *root) asyncHost() {
	ui.DynamicOn(func() *mygo.Window {
		a.windowVersion.Get()
		return a.win
	}, func(*mygo.Window) {
		a.asyncBridge()
	})
}

// drawOverlays 画弹窗层：连接/单元格/设置等模态框与 REPL。
func (a *root) drawOverlays() {
	a.asyncHost()
	ui.Dynamic(func() {
		a.setWindowTheme()
		a.themeVersion.Get()
		a.tabs.Version.Get()
		a.overlayVersion.Get()
		a.modals.draw()
	})
	// DDL 弹窗常驻：内容里的只读编辑器跨重建复用同一个 State，
	// 放进上面的 Dynamic 会在重画时反复卸载/重挂，丢掉编辑器上下文。
	a.ddlPanel()
}

// drawShell 画窗口外壳：侧栏与主区域；隐藏侧栏时主区域独占。
func (a *root) drawShell() {
	ui.DynamicOn(func() [2]int {
		return [2]int{a.themeVersion.Get(), a.layoutVersion.Get()}
	}, func([2]int) {
		a.setWindowTheme()
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).ObserveInput(a.observeInputMods).Children(func() {
			if a.sidebarHidden {
				a.mainPane()
				return
			}
			ui.Split(a.sidebarWidth, func() {
				a.sidebar()
			}, func() {
				a.mainPane()
			}).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
	})
}

// mainPane 画侧栏右侧的主区域；AI 面板打开时与它左右分屏。
func (a *root) mainPane() {
	ui.DynamicOn(func() int { return a.ai.LayoutVersion.Get() }, func(int) {
		if a.ai.Chat.open {
			ui.SplitPercent(a.ai.Chat.split, func() {
				a.consoleShell()
			}, func() {
				a.aiPanel()
			}).Reset(68).Style(style.Width(style.Fill), style.Height(style.Fill))
			return
		}
		a.consoleShell()
	})
}

// consoleShell 画标题栏、标签行/标签面板与编辑器结果区。
func (a *root) consoleShell() {
	ui.DynamicOn(func() int { return a.tabChromeVersion.Get() }, func(int) {
		a.consoleShellNow()
	})
}

func (a *root) consoleShellNow() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// 标题栏（命令面板入口）；标签位置决定后面怎么排。
		a.topBar()
		if a.tabPosition() == app.TabPositionTop {
			a.tabsRow()
			a.connBar()
			a.consoleContent()
			return
		}
		a.tabPanelLayout()
	})
}

// tabPanelLayout 画标签在左/右时的面板与内容分屏。
func (a *root) tabPanelLayout() {
	left := a.tabPosition() == app.TabPositionLeft
	panel := func() { a.tabsPanel(left) }
	content := func() {
		ui.Column().Direction(ui.LeftToRight).Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
			a.connBar()
			a.consoleContent()
		})
	}
	// 折叠时是固定宽度的图标条，不需要分隔线。
	if a.tabPanelCollapsed() {
		ui.Row().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			if left {
				panel()
			}
			content()
			if !left {
				panel()
			}
		})
		return
	}
	a.clampTabPanelWidth()
	if left {
		a.tabPanelSplit(panel, content, false)
		return
	}
	// 右侧面板：从左到右分屏 + Second()，宽度信号量第二个 pane。
	a.tabPanelSplit(content, panel, true)
}

// tabPanelSplit 画可拖动的标签面板分隔线，并在松手时记住宽度。
func (a *root) tabPanelSplit(first, second func(), secondSize bool) {
	c := ui.Current()
	width := ptrSignal(&a.settings.ConsolePrefs.TabPanelWidth)
	split := ui.Split(width, first, second)
	if secondSize {
		split.Second()
	}
	split.Style(style.Width(style.Fill), style.Height(style.Fill))
	ui.Effect(func() {
		_ = width.Get()
		a.rememberTabPanelWidth(c.Now())
		a.tickTabPanelWidthAt(c)
	})
	a.tickTabPanelWidthAt(c)
}

// consoleContent 是数据源栏下面的编辑器/结果区（含状态栏）。
// 临时标签（监控/DB/表视图）单独放在 Dynamic 里；控制台区域静态保留，
// 切走时只 Hidden，编辑器节点与滚动状态不重建。
func (a *root) consoleContent() {
	tempMode := func() bool {
		a.tabs.Version.Get()
		return a.activeMonitorTab() != nil || a.activeDBTab() != nil || a.viewerActive() ||
			a.resourceActive() || a.activeToolTab() != nil
	}
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(8), style.Gap(6)).Children(func() {
		temp := ui.Column().Style(style.Grow(1), style.Width(style.Fill))
		temp.Hidden(func() bool { return !tempMode() })
		temp.Children(func() {
			ui.DynamicOn(func() [2]int {
				return [2]int{a.tabs.Version.Get(), a.tabs.TempVersion.Get()}
			}, func([2]int) {
				if a.activeMonitorTab() != nil {
					a.monitorPane()
					return
				}
				if t := a.activeDBTab(); t != nil {
					a.dbTabPane(t)
					return
				}
				if a.resourceActive() {
					a.resourcePane()
					return
				}
				if a.activeToolTab() != nil {
					a.toolPane()
					return
				}
				if a.viewerActive() {
					a.viewerPane()
					a.resultFooter()
				}
			})
		})
		ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Hidden(tempMode).Children(func() {
			a.consoleWorkArea()
			// 状态栏贴在主窗口底部：结果区隐藏、执行计划或结果很高时都不会被挤掉。
			a.resultFooter()
			a.resultRestoreButton()
		})
	})
}

// consoleWorkArea 画编辑器/结果分屏；命令式控制台可再挂命令历史面板。
func (a *root) consoleWorkArea() {
	work := func() { a.editorResultsArea() }
	prefs := &a.settings.ConsolePrefs
	if a.commandConsole() && prefs.CmdHistoryOpen {
		a.commandHistorySplit(prefs, work)
		return
	}
	work()
}

// editorResultsArea 画编辑器与结果区的上下分屏（或隐藏/最大化）。
// 只订阅结果区停靠状态：隐藏/最大化不再重建标题栏、标签、侧栏与状态栏。
func (a *root) editorResultsArea() {
	ui.DynamicOn(func() int { return a.resultsDockVersion.Get() }, func(int) {
		a.editorResultsAreaNow()
	})
}

func (a *root) editorResultsAreaNow() {
	editor := func() {
		a.externalBanner()
		ui.Box().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			ed := a.code.ViewWithDots()
			if a.tabs.Version != nil {
				ed.Hidden(func() bool {
					a.tabs.Version.Get()
					return a.emptyWorkspaceNoConsole()
				})
			}
			if a.tabs.Version != nil {
				// 空工作区没有控制台：用不透明空态盖住编辑器，旧正文不可见。
				ui.Show(func() bool {
					a.tabs.Version.Get()
					return a.emptyWorkspaceNoConsole()
				}, func() { a.emptyEditorPane() })
			}
		})
	}
	if a.resultsHidden {
		ui.Column().Style(style.Grow(1)).Children(editor)
		return
	}
	if a.resultsMaximized {
		a.resultPane()
		return
	}
	// 编辑器 / 结果 分屏：按窗口高度取比例。
	ui.SplitVerticalPercent(a.editorPercent, editor, func() {
		a.resultPane()
	}).Reset(65).Style(style.Grow(1))
}

// emptyWorkspaceNoConsole 报告当前是「存在工作区但没有任何控制台」。
func (a *root) emptyWorkspaceNoConsole() bool {
	m := a.consoleMgr()
	if m == nil {
		return false
	}
	if _, ok := m.ActiveWorkspace(); !ok {
		return false
	}
	return len(m.Open()) == 0
}

// emptyEditorPane 是无激活控制台时的编辑区占位。
func (a *root) emptyEditorPane() {
	ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
		style.Background(style.Palette.Background), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		ui.Text(locales.TabEmptyHint()).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
	})
}

// commandHistorySplit 在命令式控制台右侧挂命令历史面板。
func (a *root) commandHistorySplit(prefs *app.ConsolePrefs, work func()) {
	c := ui.Current()
	prefs.CmdHistoryWidth = max(app.MinCmdHistoryWidth, min(app.MaxCmdHistoryWidth, prefs.CmdHistoryWidth))
	// 面板在右侧：整个 Split 在「从右到左」容器里出生，第一块（历史）
	// 落到右边，分隔线与拖动方向自然镜像。
	box := ui.Column().Direction(ui.RightToLeft).Style(style.Grow(1), style.Width(style.Fill))
	box.Children(func() {
		split := ui.Split(ptrSignal(&prefs.CmdHistoryWidth), func() {
			a.commandHistoryPanel()
		}, func() {
			ui.Column().Direction(ui.LeftToRight).Style(style.Grow(1), style.Height(style.Fill)).Children(work)
		})
		split.OnChange(func() {
			a.rememberCmdHistoryWidth(c.Now())
		})
		split.Style(style.Width(style.Fill), style.Height(style.Fill))
	})
	a.tickCmdHistoryWidth()
}

// observeInputMods 记录指针按下/抬起时的修饰键和双击状态，供结果表格
// 的双击手势判定使用。指针事件自带修饰键；不能用键盘累计状态兜底——
// 弹窗打开期间可能收不到修饰键松开事件，累计值会粘住。
func (a *root) observeInputMods(ev ui.InputEvent) {
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputPointerUp:
		if ev.Kind == ui.InputPointerDown {
			a.lastPointerX, a.lastPointerY = ev.X, ev.Y
		}
		// Keep the modifiers of the gesture's first press: the platform's
		// double-click event may carry none, and the action is chosen by
		// the modifiers the user held when they started. A release comes
		// after the first press and may carry none; it must not clear it.
		if ev.Kind == ui.InputPointerDown && ev.Clicks <= 1 {
			a.resultClickMods = ev.Mods
		}
		a.pointerDouble = ev.Clicks >= 2
		a.pointerDown = ev.Kind == ui.InputPointerDown
	}
}
