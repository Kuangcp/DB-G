package ui

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// previewObject 双击对象预览数据：优先复用该数据源已有的控制台，
// 没有控制台时才新建，避免堆出大量只有一句 SQL 的标签。
//
//   - 当前激活的就是该数据源的控制台：直接在它的光标处追加；
//   - 该数据源已有控制台：追加到第一个控制台保存的光标处并跳过去；
//   - 一个都没有：新建控制台。
//
// 只插入 SQL，不自动执行。
func (a *root) previewObject(p app.ConnProfile, o engine.DBObject) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	a.connectAsync(p, func(err error) {
		if err != nil {
			return // 建连失败已由 setSessionErr 弹出 toast
		}
		a.previewObjectNow(p, o)
	})
}

// insertSQLForConn 把一段 SQL 追加到该数据源自己的控制台：
// 当前激活的控制台属于它时留在原地，否则用它已有控制台里第一个，
// 一个都没有才新建。找不到连接库时什么也不做。
func (a *root) insertSQLForConn(p app.ConnProfile, sql, consoleName string) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if recs := m.ConsolesOf(p.ID); len(recs) > 0 {
		target := recs[0]
		if cur, ok := a.store.GetConsole(a.tabs.ActiveConsole); ok && cur.ConnectionID == p.ID {
			target = cur
		}
		a.deferActivateConsole(target.ID, sql)
		return
	}
	rec, err := m.Create(p.ID, consoleName)
	if err != nil {
		a.reportBackgroundError(locales.TreePreviewFailed(err.Error()))
		return
	}
	a.deferActivateConsole(rec.ID, sql)
}

// previewObjectNow 是 previewObject 建连之后的部分：只插 SQL，不自动执行。
func (a *root) previewObjectNow(p app.ConnProfile, o engine.DBObject) {
	sql := "SELECT * FROM " + qualifiedName(p.Kind, o) + " LIMIT 200;"
	a.insertSQLForConn(p, sql, locales.TreePreviewConsole(o.Name))
}

// showDDL 取对象的 DDL 并弹窗（headless 同步，有窗口时后台 + Update）。
func (a *root) showDDL(p app.ConnProfile, o engine.DBObject) {
	a.connectAsync(p, func(err error) {
		if err != nil {
			return // 建连失败已由 setSessionErr 弹出 toast
		}
		a.loadObjectDDL(p, o)
	})
}

// fetchObjectDDL 读取对象 DDL：supported=false 表示驱动不支持该能力。
// Ctrl+Q 弹窗与表视图 DDL 页共用，保证两处内容一致。
func fetchObjectDDL(ctx context.Context, sess engine.Session, o engine.DBObject) (string, bool, error) {
	if sess == nil {
		return "", false, nil
	}
	if !sess.Caps().Has(engine.CapObjectDDL) {
		return "", false, nil
	}
	ddl, err := engine.ObjectDDLOf(ctx, sess, o.Schema, o)
	if errors.Is(err, engine.ErrUnsupported) {
		return "", false, nil
	}
	return ddl, true, err
}

// loadObjectDDL 在会话就绪后读 DDL；headless 同步，有窗口时后台 + Update。
func (a *root) loadObjectDDL(p app.ConnProfile, o engine.DBObject) {
	sess := a.sessionFor(p.ID)
	if a.requestTreeAsync(&treeAsyncReq{Kind: "ddl", ConnID: p.ID, ConnKind: p.Kind, Schema: o.Schema, Object: o, Session: sess, Gen: a.tree.Gen}) {
		return
	}
	var (
		ddl       string
		supported bool
		err       error
	)
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ddl, supported, err = fetchObjectDDL(ctx, sess, o)
	}, func() {
		defer a.bumpOverlay()
		if !supported {
			a.setDDLNote(o.Name, locales.TreeDDLUnsupported())
			return
		}
		if err != nil {
			a.setDDLNote(o.Name, locales.TreeDDLFailed(app.ErrorText(err)))
			app.LogWarn("ddl", "load failed", "object", o.Name, "err", err.Error())
			return
		}
		a.setDDL(p.Kind, o.Name, ddl)
	})
}

// ddlConnForCaret 找出「编辑器光标查 DDL」要用的连接：
// 优先激活控制台所属的连接（用户多半正对着控制台），其次左侧树选中的连接。
func (a *root) ddlConnForCaret() (app.ConnProfile, bool) {
	if id := a.activeConnID(); id != "" && a.store != nil {
		if p, ok := a.store.Get(id); ok {
			return p, true
		}
	}
	if a.selConn.ID != "" {
		return a.selConn, true
	}
	return app.ConnProfile{}, false
}

// viewDDLFromEditor 尝试「按 Ctrl+Q 时查光标处的表」：成功返回 true。
// 失败时不弹任何东西（左侧树选中对象那条路还能走）。
func (a *root) viewDDLFromEditor() bool {
	return a.viewDDLForWord(editorWordAtCaret(a.code))
}

// viewDDLForWord 查一个标识符的 DDL：Ctrl+Q（光标处）与编辑器 Ctrl+点击共用同一条路径，
// 包括「只认已知表/视图」的过滤。空词或不成功时不弹任何东西。
func (a *root) viewDDLForWord(word string) bool {
	if word == "" {
		return false
	}
	p, ok := a.ddlConnForCaret()
	if !ok {
		return false
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return false
	}
	if !sess.Caps().Has(engine.CapObjectDDL) {
		return false
	}
	// 对象树/补全目录已加载时先确认光标处的词确实是个表/视图，
	// 免得把 select / 列名也当表名去查、弹一个「未找到」出来。
	kind := engine.ObjectTable
	if known := a.knownObjects(p.ID); known != nil {
		k, ok := known[strings.ToLower(word)]
		if !ok {
			return false
		}
		kind = k
	}
	a.showDDL(p, engine.DBObject{Kind: kind, Name: word, Schema: a.tree.ConnSchema[p.ID]})
	return true
}

// onEditorDefinition 是编辑器 Ctrl+点击 / F12 的回调：把指针下的标识符当表名查 DDL，
// 行为与光标停在该词上按 Ctrl+Q 一致；不是已知表/视图时什么也不做。
func (a *root) onEditorDefinition(offset int) {
	if a.code == nil {
		return
	}
	a.viewDDLForWord(editorWordAt(a.code, offset))
}

// knownObjects 返回该连接已知的表/视图名（小写）与类型；
// 树和补全目录都没加载时返回 nil。
func (a *root) knownObjects(connID string) map[string]engine.ObjectKind {
	key, _ := a.completionScope(connID)
	out := map[string]engine.ObjectKind{}
	if a.session.Catalog != nil {
		if tables, views, ok := a.session.Catalog.objects(key); ok {
			for _, n := range views {
				out[strings.ToLower(n)] = engine.ObjectView
			}
			for _, n := range tables {
				out[strings.ToLower(n)] = engine.ObjectTable
			}
		}
	}
	if m := a.tree.data()[key]; m != nil {
		for _, kind := range []engine.ObjectKind{engine.ObjectTable, engine.ObjectView, engine.ObjectMaterializedView} {
			for _, o := range m[kind] {
				out[strings.ToLower(o.Name)] = kind
			}
		}
	}
	if len(out) == 0 {
		return nil // 加载过但还空，当作未知
	}
	return out
}

// editorWordAtCaret 从编辑器的光标位置提取标识符（表名/列名）。
func editorWordAtCaret(c *codeEditor) string {
	text := c.Text()
	_, caretRune := c.CaretRunes()
	return editorWordAt(c, runeToByte(text, caretRune))
}

// editorWordAt 从字节偏移提取它所在的标识符；指针可能停在词的任意位置
// （甚至词中间），所以向前后各扫一次完整词边界。偏移越界时夹紧。
func editorWordAt(c *codeEditor, pos int) string {
	text := c.Text()
	if pos < 0 {
		pos = 0
	}
	if pos > len(text) {
		pos = len(text)
	}
	for pos > 0 && pos < len(text) && !utf8.RuneStart(text[pos]) {
		pos-- // 落在多字节字符中间时回到该字符起点
	}

	end := pos
	for end < len(text) {
		r, size := utf8.DecodeRuneInString(text[end:])
		if !isIdentRune(r) {
			break
		}
		end += size
	}
	start := pos
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:start])
		if !isIdentRune(r) {
			break
		}
		start -= size
	}
	if start == end {
		return ""
	}
	return text[start:end]
}

// isIdentRune 判断 rune 是否为 SQL 标识符合法字符（字母数字下划线）。
func isIdentRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
		r >= '0' && r <= '9' || r == '_'
}

// ddlViewState 返回 DDL 只读编辑器状态（首次用时创建）：SQL 高亮、可选中复制。
func (a *root) ddlViewState() *myeditor.State {
	if a.modal.DDLState == nil {
		buf := myeditor.NewBuffer("")
		buf.SetLanguage(sqlLanguageForKind(a.connKind()))
		a.modal.DDLState = &myeditor.State{
			Buffer:       buf,
			ReadOnly:     true,
			LineNumbers:  myeditor.LineNumbersOff,
			NoActiveLine: true,
			NoFolding:    true,
		}
		st := a.modal.DDLState
		// 只读 DDL 视图的复制由应用兜底：myeditor 的复制写各自的窗口剪贴板，
		// 在弹窗层次里不可靠；这里用当前上下文写选区（无选区时整段）。
		st.OnInput = func(ev myeditor.InputEvent) bool {
			if ev.Kind != myeditor.InputKeyDown || ev.Key != ui.KeyC || ev.Mods != ui.Ctrl {
				return false
			}
			text := st.SelectedText()
			if text == "" {
				text = st.Buffer.String()
			}
			ui.Current().WriteClipboard(text)
			return true
		}
	}
	return a.modal.DDLState
}

// setDDL 把格式化后的 DDL 装进只读高亮视图并打开弹窗。
func (a *root) setDDL(kind, title, ddl string) {
	a.modal.DDLTitle, a.modal.DDLText = title, ddl
	a.setDDLOpen(true)
	text := app.FormatSQL(kind, ddl)
	st := a.ddlViewState()
	st.Buffer.Reset(text)
	// 每次打开都从顶部看：编辑器状态跨弹窗复用，滚动位置不能跟着上一次的表走。
	st.SetScrollY(0)
}

// setDDLNote 在弹窗里显示一行提示（不支持 / 读取失败），不做格式化。
func (a *root) setDDLNote(title, msg string) {
	a.modal.DDLTitle, a.modal.DDLText = title, msg
	a.setDDLOpen(true)
	st := a.ddlViewState()
	st.Buffer.Reset(msg)
	st.SetScrollY(0)
}

// ddlPanel 渲染 DDL 弹窗：只读 SQL 编辑器支持高亮与部分选中复制。
func (a *root) ddlPanel() {
	open := a.modal.DDLOpen
	if open == nil {
		return
	}
	c := ui.Current()
	ui.Dialog(open, func(panel ui.Element) {
		panel.Style(s.Width(ddlPanelWidth), s.MaxWidth(ddlPanelWidth), s.Height(ddlPanelHeight))
		ui.Text(locales.TreeDDLTitle(a.modal.DDLTitle)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
		myeditor.View(a.ddlViewState()).Style(s.Width(s.Fill), s.Height(ddlPanelHeight-110)).AutoFocus()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(locales.TreeCopyAll()).Tooltip(locales.TreeCopyAllTip()).
				OnClick(func() {
					c.WriteClipboard(a.modal.DDLState.Buffer.String())
				})
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				open.Set(false)
			})
		})
	})
}

// setDDLOpen 开关 DDL 弹窗；信号未初始化时（构造在 newRoot 之前）兜底为无操作。
func (a *root) setDDLOpen(open bool) {
	if a.modal.DDLOpen != nil {
		a.modal.DDLOpen.Set(open)
	}
}
