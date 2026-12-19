package ui

import (
	"time"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
)

// consoleMgr 懒初始化控制台管理器；没有连接库（无持久化）时返回 nil。
func (a *root) consoleMgr() *app.ConsoleManager {
	if a.session.Mgr == nil && a.store != nil {
		a.session.Mgr = app.NewConsoleManager(a.store, app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store})
	}
	return a.session.Mgr
}

// execDoneLogger 返回一次执行结束的日志回调（连接名在执行时读取，避免陈旧）。
func (a *root) execDoneLogger(consoleID string) func(*engine.QueryResult, string, time.Duration) {
	return func(_ *engine.QueryResult, errMsg string, dur time.Duration) {
		// 成功不落日志（语句已在 exec/start 记过）；失败只补错误与耗时。
		if errMsg == "" {
			return
		}
		app.LogError("exec", "failed", "console", consoleID, "dur_ms", dur.Milliseconds(), "err", errMsg)
	}
}

// newConsole 创建一个带当前结果设置（页大小/预算）的运行态。
func (a *root) newConsole() *app.Console {
	c := app.NewConsole()
	c.SetPageSize(a.settings.ResultPrefs.PageSize)
	c.SetResultBudgetMB(a.settings.ResultPrefs.BudgetMB)
	return c
}

// applyResultLimits 把结果设置下发给所有已存在的运行态（含表视图）。
func (a *root) applyResultLimits() {
	set := func(c *app.Console) {
		if c == nil {
			return
		}
		c.SetPageSize(a.settings.ResultPrefs.PageSize)
		c.SetResultBudgetMB(a.settings.ResultPrefs.BudgetMB)
	}
	set(a.con)
	for _, c := range a.tabs.Consoles {
		set(c)
	}
	for _, tt := range a.tabs.TempTabs {
		if t, ok := tt.(*viewerTab); ok && t.rt != nil {
			set(t.rt)
		}
	}
}

// runtime 返回某控制台的执行运行态（懒创建，结果按控制台各自保留）。
func (a *root) runtime(id string) *app.Console {
	if c, ok := a.tabs.Consoles[id]; ok {
		return c
	}
	c := a.newConsole()
	c.SetOnDone(a.execDoneLogger(id))
	if a.hasWindow() {
		a.wireConsolePublisher(a.win, c)
	}
	a.tabs.Consoles[id] = c
	return c
}

// runtimeFor 返回某个运行态 id 的实例；空 id 用默认实例（scratch 执行/测试口）。
func (a *root) runtimeFor(id string) *app.Console {
	if id == "" {
		return a.con
	}
	return a.runtime(id)
}

// currentRuntimeID 返回当前结果对应的运行态 id（多语句时为 consoleID#i）。
func (a *root) currentRuntimeID() string {
	if len(a.tabs.StmtRuns) > 0 && a.tabs.ActiveStmt < len(a.tabs.StmtRuns) {
		return a.tabs.StmtRuns[a.tabs.ActiveStmt].runtimeID
	}
	return a.tabs.ActiveConsole
}

// currentRuntime 返回结果区展示的运行态：多语句时是当前语句，否则是当前控制台。
func (a *root) currentRuntime() *app.Console {
	if len(a.tabs.StmtRuns) > 0 && a.tabs.ActiveStmt < len(a.tabs.StmtRuns) {
		return a.runtimeFor(a.tabs.StmtRuns[a.tabs.ActiveStmt].runtimeID)
	}
	return a.runtimeFor(a.tabs.ActiveConsole)
}

// hasPinned 报告本次执行里是否有钉住的结果 tab。
func (a *root) hasPinned() bool {
	for _, run := range a.tabs.StmtRuns {
		if run.pinned {
			return true
		}
	}
	return false
}

// refreshStmtMarks 按语句范围与状态刷新编辑器 gutter 上的状态圆点：
// 执行中强调色、成功绿色、失败红色。正文不再整行着色，免得和当前行高亮抢注意力。
func (a *root) refreshStmtMarks() {
	st := a.code.state
	st.GutterMarks = nil
	if len(a.tabs.StmtRuns) == 0 || st.Buffer == nil {
		a.setStmtMarks(nil)
		return
	}
	buf := st.Buffer
	out := make([]myeditor.GutterMark, 0, len(a.tabs.StmtRuns))
	for _, run := range a.tabs.StmtRuns {
		// 钉住的结果来自旧正文，行号已经失效，不画 gutter 标记。
		if run.pinned || !run.started || run.sql == "" {
			continue
		}
		// 正文被编辑后偏移不再可信：只有当前切片仍等于执行时的语句快照才上色。
		// 这样改过的语句、删掉的行以及被编辑挤位的后续语句都不会再挂错颜色。
		if run.stmt.Start < 0 || run.stmt.Start >= run.stmt.End || run.stmt.End > buf.Len() ||
			buf.Slice(run.stmt.Start, run.stmt.End) != run.sql {
			continue
		}
		first := buf.Pos(run.stmt.Start).Line
		last := buf.Pos(run.stmt.End - 1).Line
		rt := a.runtimeFor(run.runtimeID)
		col := a.stmtOKColor
		switch {
		case rt.Running():
			col = a.stmtRunColor
		case rt.Err() != "":
			col = a.stmtErrColor
		}
		for line := first; line <= last; line++ {
			out = append(out, myeditor.GutterMark{Line: line, Color: col})
		}
	}
	if len(out) == 0 {
		out = nil
	}
	a.setStmtMarks(out)
}

// setStmtMarks 只在圆点集合（行号或颜色）真的变化时重画 gutter 层；
// 普通输入、无圆点控制台编辑等不再每键触发一次动态重建。
func (a *root) setStmtMarks(out []myeditor.GutterMark) {
	a.code.state.LineBackgrounds = nil
	old := a.code.marks
	if len(old) == len(out) {
		same := true
		for i := range old {
			if old[i] != out[i] {
				same = false
				break
			}
		}
		if same {
			if len(out) == 0 {
				a.code.marks = nil
			}
			return
		}
	}
	a.code.marks = out
	// refreshStmtMarks 可能在帧首/frameStart（owned 作用域）里被调用，
	// 信号写入必须排到帧外；headless/无上下文时 deferUI 会同步执行。
	a.deferUI(func() { a.bumpEditor() })
}

// activateConsole 把编辑器切成该控制台的正文，并安排光标回位。
func (a *root) activateConsole(id string) bool {
	defer a.tabsChanged()
	defer a.resultChanged()
	m := a.consoleMgr()
	if m == nil {
		return false
	}
	if a.tempActive() {
		a.leaveTemp()
		if id == a.tabs.ActiveConsole {
			return true
		}
	}
	if id == a.tabs.ActiveConsole {
		return true
	}
	a.ai.Plan.open = false
	prev := a.tabs.ActiveConsole
	if err := a.flushActive(); err != nil {
		return false // 落盘失败不切换，避免丢编辑
	}
	// 旧控制台：flush 之后磁盘是权威，丢掉它的编辑器来源与内存正文。
	m.DetachTextSource(prev)
	rec, ok := m.OpenConsole(id)
	if !ok {
		return false
	}
	if rec.External {
		a.ensureExternal(rec.ID)
	}
	// 目标控制台：同样以磁盘为准（它上次离开时已落盘）。
	m.DetachTextSource(rec.ID)
	a.saveStmtRuns(prev)
	a.loadStmtRuns(rec.ID)
	text, _ := m.Text(rec.ID)
	a.code.SetActive(rec.ID, text)
	start, end := m.Caret(rec.ID)
	a.code.SetSelection(start, end)
	a.tabs.ActiveConsole = rec.ID
	// 状态点来自该控制台的 stmtRuns，必须在 SetActive 换成它的正文之后再算，
	// 否则会沿用上一个控制台的圆点或按错误正文校验而全部丢掉。
	a.refreshStmtMarks()
	a.touchConsoleMRU(rec.ID)
	// 活动控制台的正文惰性取自编辑器：逐帧只比较版本号，落盘时才拷贝。
	m.SetTextSource(rec.ID, func() string { return a.code.Text() })
	a.tabs.LastVer[rec.ID] = a.code.Version()
	a.tabs.LastCaret = [2]int{start, end}
	a.tabs.CaretBytesValid = false
	// 还原上次的视口：记住的是可视区首行，而不是光标行——否则几百行的控制台
	// 重启后会把光标那行顶到编辑器最上面，看起来像没记住位置。
	line := m.Scroll(rec.ID)
	if n := a.code.state.Buffer.LineCount(); line > n-1 {
		line = max(0, n-1)
	}
	a.code.state.ScrollTo(line)
	a.tabs.LastScroll = line
	a.runtime(rec.ID)
	return true
}

// formatActive 格式化选区（无选区时整篇）；看不懂就保持原样。
// 命令式控制台没有 SQL 格式化。格式化后光标与选区按 token 对齐留在原处。
func (a *root) formatActive() {
	if a.commandConsole() {
		return
	}
	text := a.code.Text()
	segStart, segEnd := 0, len(text)
	selStart, selEnd, hadSel := a.code.Selection()
	if hadSel {
		segStart, segEnd = selStart, selEnd
	}
	if segStart >= segEnd {
		return
	}
	// 要映射的是用户的光标/选区（相对片段）；无选区时映射光标。
	spots := []int{selStart - segStart}
	if hadSel {
		spots = append(spots, selEnd-segStart)
	}
	formatted, mapped := app.FormatSQLMapped(a.connKind(), text[segStart:segEnd], spots...)
	if formatted == text[segStart:segEnd] || formatted == "" {
		return
	}
	if a.tabs.ActiveConsole != "" {
		a.syncActiveBuffer()
	}
	a.code.Replace(segStart, segEnd, formatted)
	if mapped == nil {
		return // 映射失败：保留 Replace 后的光标（替换区末尾）
	}
	caret := segStart + mapped[0]
	end := caret
	if hadSel {
		end = segStart + mapped[1]
	}
	// LastCaret 存 rune 偏移，由下一帧的 saveActiveCaret 从编辑器重新取，避免单位混用。
	a.code.SetSelectionBytes(caret, end)
}
