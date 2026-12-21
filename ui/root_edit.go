package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
)

// afterEditorInput syncs the edited buffer and marks after each input.
// 圆点重画由 refreshStmtMarks 在标记集合变化时自己触发，不再每键 bump。
func (a *root) afterEditorInput(myeditor.InputEvent) bool {
	a.deferUI(func() {
		a.syncActiveBuffer()
	})
	return false
}

// hasSelection 报告当前是否有选区（「仅执行选中」的开关）。
func (a *root) hasSelection() bool {
	_, _, has := a.code.Selection()
	return has
}

// setActiveText 整体替换当前正文（测试与设置窗口预设用）。
func (a *root) setActiveText(text string) { a.code.SetText(text) }

// activeText 返回当前正文。
func (a *root) activeText() string { return a.code.Text() }

// insertSQLAtCaret 把一条 SQL 插到光标所在行的下一行，避免从光标处切断已有语句；
// 光标落在跨行语句内部时，插到该语句结束后的下一行。
func (a *root) insertSQLAtCaret(sql string) {
	text := a.code.Text()
	start, _ := a.code.CaretRunes()
	caret := runeToByte(text, start)
	if caret < 0 || caret > len(text) {
		caret = len(text)
	}
	at := insertSQLOffset(text, caret)
	insert := sql
	if at > 0 && text[at-1] != '\n' {
		insert = "\n" + insert
	}
	if at < len(text) && text[at] != '\n' {
		insert += "\n"
	}
	a.code.SetSelectionBytes(at, at)
	a.code.Insert(insert)
	// 光标停在这条 SQL 的末尾，紧接着的执行才会命中它而不是后面的语句。
	end := at + len(insert)
	if strings.HasSuffix(insert, "\n") {
		end--
	}
	a.code.SetSelectionBytes(end, end)
}

// terminateSQL 给插入的语句补上结尾分号：已有分号（允许尾随空白）不重复追加，
// 空白语句原样返回。
func terminateSQL(sql string) string {
	sql = strings.TrimRight(sql, " \t\r\n")
	if sql != "" && !strings.HasSuffix(sql, ";") {
		sql += ";"
	}
	return sql
}

// insertSQLOffset 返回插入新语句的字节偏移：默认是光标所在行的下一行行首；
// 光标位于跨行语句内部（识别分号）时，改取该语句结束后的下一行行首。
func insertSQLOffset(text string, caret int) int {
	if caret < 0 {
		caret = 0
	}
	if caret > len(text) {
		caret = len(text)
	}
	lineEnd := len(text)
	if i := strings.IndexByte(text[caret:], '\n'); i >= 0 {
		lineEnd = caret + i
	}
	at := lineEnd
	if at < len(text) {
		at++
	}
	stmt, ok := statementAround(text, caret)
	if !ok || stmt.End <= lineEnd {
		return at
	}
	// 语句跨过光标行：落到语句结束行的下一行。
	at = len(text)
	if i := strings.IndexByte(text[stmt.End:], '\n'); i >= 0 {
		at = stmt.End + i + 1
	}
	return at
}

// statementAround 返回字节范围内包含 offset 的语句（含端点）。
func statementAround(text string, offset int) (app.SQLStatement, bool) {
	for _, s := range app.SplitStatements(text) {
		if offset >= s.Start && offset <= s.End {
			return s, true
		}
	}
	return app.SQLStatement{}, false
}

// setSelection 用 rune 偏移设置选区（测试用；编辑器内部是字节）。
func (a *root) setSelection(startRune, endRune int) { a.code.SetSelection(startRune, endRune) }

// flushActive 落盘当前控制台的正文与光标（切标签/关闭/执行前/退出）。
func (a *root) flushActive() error {
	if a.tabs.ActiveConsole == "" {
		return nil
	}
	m := a.consoleMgr()
	if m == nil {
		return nil
	}
	s, e := a.code.CaretRunes()
	m.SetCaret(a.tabs.ActiveConsole, s, e)
	// 退出/切标签前补记一次视口首行：滚轮之后可能还没到下一帧。
	if line := firstVisibleLine(a.code.state); line != a.tabs.LastScroll {
		a.tabs.LastScroll = line
		m.SetScroll(a.tabs.ActiveConsole, line)
	}
	m.FlushCarets()
	if _, st, ok := a.activeExternal(); ok && (st.conflict || st.missing) {
		// 外部文件冲突/缺失：把编辑器正文存回内存缓存，切标签不丢内容。
		m.SetText(a.tabs.ActiveConsole, a.code.Text())
		return nil
	}
	m.SetText(a.tabs.ActiveConsole, a.code.Text())
	if err := m.Flush(a.tabs.ActiveConsole); err != nil {
		a.consoleErr = err.Error()
		app.LogWarn("console", "flush failed", "console", a.tabs.ActiveConsole, "err", err.Error())
		return err
	}
	return nil
}

// syncActiveBuffer 把编辑器改动同步给管理器：只在文本版本变化时取 String()（O(n)），
// 只在选区变化时记光标，保持逐帧成本为常数级。
func (a *root) syncActiveBuffer() {
	// 没有激活控制台时的临时缓冲同样要响应编辑：否则旧语句的行底色会留在正文上。
	ver := a.code.Version()
	if a.tabs.ActiveConsole == "" {
		if ver != a.tabs.LastVer[""] {
			a.tabs.LastVer[""] = ver
			a.refreshStmtMarks()
		}
		return
	}
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if ver != a.tabs.LastVer[a.tabs.ActiveConsole] {
		a.tabs.LastVer[a.tabs.ActiveConsole] = ver
		m.TouchVersion(a.tabs.ActiveConsole, ver)
		a.refreshStmtMarks()
	}
	// 逐帧只比较字节选区（廉价）；只有它变了才把整段正文拷出来换算 rune。
	// 否则每次指针事件触发一帧都要 O(n) 扫全文，大控制台下右键菜单会明显延迟。
	var sel [2]int
	ui.Untrack(func() bool {
		sel[0], sel[1], _ = a.code.Selection()
		return true
	})
	if !a.tabs.CaretBytesValid || sel != a.tabs.LastCaretBytes {
		a.tabs.LastCaretBytes = sel
		a.tabs.CaretBytesValid = true
		var caret [2]int
		ui.Untrack(func() bool {
			caret[0], caret[1] = a.code.CaretRunes()
			return true
		})
		if caret != a.tabs.LastCaret {
			a.tabs.LastCaret = caret
			m.SetCaret(a.tabs.ActiveConsole, caret[0], caret[1])
		}
	}
	// 视口首行同样防抖落库：滚动时逐帧算，SetScroll 内部去重。
	if line := firstVisibleLine(a.code.state); line != a.tabs.LastScroll {
		a.tabs.LastScroll = line
		m.SetScroll(a.tabs.ActiveConsole, line)
	}
}

// applyEditorLanguage 让编辑器的语法跟随当前数据源与控制台方言
// （MySQL 的 AUTO_INCREMENT 等按方言高亮；命令式控制台不套 SQL 词表）。
func (a *root) applyEditorLanguage() {
	a.code.SetLanguage(a.connKind(), a.consoleSyntax())
}
