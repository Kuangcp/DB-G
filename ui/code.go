package ui

import (
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// codeEditor 包住 ui/editor：每控制台一个 Buffer（切换零拷贝、撤销历史独立），
// 光标在 rune（持久化语义）与字节（编辑器语义）之间只在激活/读取时换算。
type codeEditor struct {
	state       *myeditor.State
	dotsVersion *ui.Signal[int]
	buffers     map[string]*myeditor.Buffer
	active      string
	langKind    string                // 当前 Buffer 用的数据源类型（决定 SQL 方言高亮）
	syntax      engine.ConsoleSyntax  // 当前控制台语法；命令式控制台不套 SQL 高亮
	marks       []myeditor.GutterMark // 语句执行状态点；由编辑器自己画在最左侧，避开行号
	mounted     bool                  // 当前 State 是否已经挂到过视图上
	textBuf     *myeditor.Buffer      // Text 缓存的 Buffer 身份
	textVer     uint64                // Text 缓存对应的正文版本
	textCache   string                // 同版本多次读取共享的正文快照
}

// newCodeEditor 创建编辑器封装；placeholder 在正文为空时显示。
func newCodeEditor(placeholder string) *codeEditor {
	return &codeEditor{
		dotsVersion: ui.NewSignal(0),
		state: &myeditor.State{
			// 兜底：Ctrl+Enter 属于窗口的「执行」，编辑器别拿它换行。
			// root.applyEditorBindings 会用 keymap 里的绑定整份替换掉它。
			Bindings: []myeditor.Binding{
				{Mods: ui.Ctrl, Key: ui.KeyEnter, Command: myeditor.NoCommand},
			},
			Placeholder: placeholder,
			// 默认允许把最后一行滚到顶部：短正文也会凭空多出一屏可滚空间。
			// 这里停在「末行贴视口底」，再由 ViewWithDots 的下留白给一点呼吸。
			NoScrollPastEnd: true,
		},
		buffers:  map[string]*myeditor.Buffer{},
		langKind: "sqlite",
	}
}

// SetLanguage 按数据源类型与控制台语法切换高亮：SQL 用方言词表，
// 命令式控制台用无词法的 Commands 语言。类型/语法都没变时不重建。
func (c *codeEditor) SetLanguage(kind string, syntax engine.ConsoleSyntax) {
	if c.langKind == kind && c.syntax == syntax {
		return
	}
	c.langKind, c.syntax = kind, syntax
	if c.state.Buffer != nil {
		c.state.Buffer.SetLanguage(languageForKind(kind, syntax))
	}
}

// SetActive 把编辑器切到该控制台的正文（同一控制台复用它的 Buffer）。
func (c *codeEditor) SetActive(consoleID, text string) {
	buf, ok := c.buffers[consoleID]
	switch {
	case !ok:
		buf = myeditor.NewBuffer(text)
		buf.SetLanguage(languageForKind(c.langKind, c.syntax))
		c.buffers[consoleID] = buf
	case buf.String() != text:
		// 只有正文真的不同（外部改动/首次载入）才 Reset；否则保留撤销历史。
		buf.Reset(text)
	}
	c.state.Buffer = buf
	c.active = consoleID
}

// Reload 用磁盘内容替换某个（非活动）控制台的缓冲；活动控制台由 SetActive 处理。
func (c *codeEditor) Reload(consoleID, text string) {
	if buf, ok := c.buffers[consoleID]; ok && buf.String() != text {
		buf.Reset(text)
	}
}

// Clear 进入「无激活控制台」空态（保留各控制台的 Buffer）。
func (c *codeEditor) Clear() {
	c.state.Buffer = myeditor.NewBuffer("")
	c.state.Buffer.SetLanguage(languageForKind(c.langKind, c.syntax))
	c.active = ""
}

// Drop 丢弃某控制台的 Buffer（控制台删除时）；丢掉的是当前控制台则进入空态。
func (c *codeEditor) Drop(consoleID string) {
	delete(c.buffers, consoleID)
	if c.active == consoleID {
		c.Clear()
	}
}

// Text 返回当前正文。按 Buffer 身份与版本缓存快照：补全、执行等路径在
// 同一次输入里会多次取全文，避免反复拼接整份 rope（11MB 约 2.2ms/次）。
func (c *codeEditor) Text() string {
	buf := c.state.Buffer
	if buf == nil {
		return ""
	}
	ver := buf.Version()
	if c.textBuf != buf || c.textVer != ver {
		c.textCache = buf.String()
		c.textBuf, c.textVer = buf, ver
	}
	return c.textCache
}

// SetText 整体替换正文（Reset：不产生撤销步，正如切换控制台）。
func (c *codeEditor) SetText(text string) {
	if c.state.Buffer == nil {
		c.state.Buffer = myeditor.NewBuffer(text)
		return
	}
	c.state.Buffer.Reset(text)
}

// Version 返回正文版本号（逐帧比较用，常数级）。
func (c *codeEditor) Version() uint64 {
	if c.state.Buffer == nil {
		return 0
	}
	return c.state.Buffer.Version()
}

// Selection 返回选区（字节偏移）；无选区时 start == end。
func (c *codeEditor) Selection() (start, end int, hasSel bool) {
	sel := c.state.Selection()
	return sel.Start(), sel.End(), !sel.Empty()
}

// SetSelection 用 rune 偏移设置选区/光标（持久化语义），内部换算成字节。
func (c *codeEditor) SetSelection(startRune, endRune int) {
	text := c.Text()
	c.state.Select(runeToByte(text, startRune), runeToByte(text, endRune))
}

// SetSelectionBytes 直接用字节偏移设置选区/光标（格式化映射结果是字节）。
func (c *codeEditor) SetSelectionBytes(start, end int) {
	c.state.Select(start, end)
}

// CaretRunes 返回光标/选区的 rune 偏移（有序）。
func (c *codeEditor) CaretRunes() (start, end int) {
	text := c.Text()
	start, end, _ = c.Selection()
	return byteToRune(text, start), byteToRune(text, end)
}

// SelectedText 返回选中的 SQL；无选区返回 false。
func (c *codeEditor) SelectedText() (string, bool) {
	if c.state.Selection().Empty() {
		return "", false
	}
	return c.state.SelectedText(), true
}

// Replace 用 text 替换字节范围 [start,end)（进入撤销栈）。
func (c *codeEditor) Replace(start, end int, text string) {
	c.state.Select(start, end)
	c.state.Insert(text)
}

// Insert 在光标处输入文本。
func (c *codeEditor) Insert(text string) { c.state.Insert(text) }

// Find 打开编辑器的查找栏。
func (c *codeEditor) Find() { c.state.Find("") }

// LineCount 返回行数（空文档为 1）。
func (c *codeEditor) LineCount() int {
	if c.state.Buffer == nil {
		return 0
	}
	return c.state.Buffer.LineCount()
}

// ByteLen 返回正文的字节长度。
func (c *codeEditor) ByteLen() int {
	if c.state.Buffer == nil {
		return 0
	}
	return c.state.Buffer.Len()
}

// View 构建编辑器元素。
func (c *codeEditor) View() ui.Element {
	pad := themeOf(ui.Current()).Space(1.5)
	st, sels := c.state, []myeditor.Selection(nil)
	var scrollX float32
	var scrollY float64
	focused := false
	// Dynamic 重建时先挂新编辑器、再清理旧编辑器；清理会把共享 State 的
	// 上下文清空，之后滚动/输入就拿到 nil Context 崩溃。每次重挂换一份
	// State，挂载后恢复光标、选区与滚动位置。
	if c.mounted {
		old := c.state
		_ = ui.Untrack(func() bool {
			sels = old.Selections()
			scrollX, scrollY = old.ScrollX(), old.ScrollY()
			focused = old.Focused()
			return true
		})
		st = cloneEditorState(old)
		c.state = st
	}
	c.mounted = true
	ui.OnCleanup(func() {
		if c.state == st {
			c.mounted = false
		}
	})
	el := myeditor.View(st).Label(locales.TopEditor()).Style(style.Grow(1), style.Width(style.Fill), style.Padding(0, 0, pad, 0))
	if app.DebugEnabled() {
		// 诊断：Ctrl+V 落到 SQL 编辑器说明结果网格没拿到焦点，粘贴会被编辑器吃掉。
		el.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyV && k.Mods&(ui.Ctrl|ui.Super) != 0 {
				app.LogDebug("ui", "editor got paste key", "mods", k.Mods)
			}
			return false
		})
	}
	if len(sels) > 0 || scrollX != 0 || scrollY != 0 || focused {
		ui.Current().Post(func() {
			if len(sels) > 0 {
				st.SetSelections(sels...)
			}
			st.SetScrollX(scrollX)
			st.SetScrollY(scrollY)
			if focused {
				el.Focus(ui.FocusOptions{PreventScroll: true})
			}
		})
	}
	return el
}

// cloneEditorState 复制一份可独立挂载的编辑器 State：共享正文 Buffer 与
// 所有导出配置，内部上下文留空，由挂载时的 init 重建。
func cloneEditorState(src *myeditor.State) *myeditor.State {
	dst := &myeditor.State{}
	sv := reflect.ValueOf(src).Elem()
	dv := reflect.ValueOf(dst).Elem()
	for i := 0; i < sv.NumField(); i++ {
		if dv.Field(i).CanSet() {
			dv.Field(i).Set(sv.Field(i))
		}
	}
	return dst
}

// ViewWithDots 在编辑器上叠加语句状态圆点。不用编辑器的 GutterMarks：
// 它固定画在行号左缘，行号到 3 位数就会和圆点重叠。圆点画在编辑器最左侧
// 的留白里（行号数字始终从 gutter 左侧一个字符宽处开始），按行高对齐。
func (c *codeEditor) ViewWithDots() ui.Element {
	// 底部留一点白：末行滚到边界时不要顶着边框。留白画在编辑器外框里，
	// 与编辑器同底色，看起来只是内容到边的距离。圆点按编辑器内容区定位，
	// 不受这层 padding 影响。
	box := ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Background(style.Palette.
		Background), style.Overflow(style.Clip))
	box.Children(func() {
		c.View()
		if c.dotsVersion != nil {
			scroll := ui.Untrack(func() float64 { return c.state.ScrollY() })
			vh := ui.Untrack(func() float64 { return c.state.ViewportHeight() })
			ui.Current().Post(func() {
				if c.state.ScrollY() != scroll || c.state.ViewportHeight() != vh {
					c.dotsVersion.Update(func(n int) int { return n + 1 })
				}
			})
			ui.Dynamic(func() {
				c.dotsVersion.Get()
				c.gutterDots()
			})
		}
	})
	return box
}

// gutterDots 按上帧的行位置画状态圆点；滚动时跟着 ScrollY 移动。
func (c *codeEditor) gutterDots() {
	if len(c.marks) == 0 {
		return
	}
	lh := c.state.LineTop(1) - c.state.LineTop(0)
	if lh <= 0 {
		lh = 16
	}
	d := lh * 0.35
	scroll := c.state.ScrollY()
	vh := c.state.ViewportHeight()
	for _, m := range c.marks {
		y := c.state.LineTop(m.Line) - scroll + (lh-d)/2
		if y+d < 0 {
			_ = vh
			continue
		}
		ui.Box().Style(style.Position(style.Absolute), style.Left(0.5), style.Top(float32(y)), style.Width(float32(d)), style.Height(float32(d)), style.Radius(float32(d/2)), style.Background(m.Color)).IgnoreInput(true).AccessHidden(true)
	}
}

// firstVisibleLine 返回视口顶端那行的行号（0 起）。不用 State.VisibleLines：
// 那是上一帧画出来的范围，切到另一个控制台的正文后会滞后一帧，落盘的视口
// 就会串台；这里按 ScrollY 与行高现算，与帧无关。
func firstVisibleLine(st *myeditor.State) int {
	if st.Buffer == nil {
		return 0
	}
	n := st.Buffer.LineCount()
	if n <= 1 {
		return 0
	}
	scroll := ui.Untrack(func() float64 { return st.ScrollY() })
	lo, hi := 0, n-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if st.LineTop(mid) <= scroll {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// runeToByte 把 rune 偏移换成字节偏移（越界夹紧）。
func runeToByte(s string, runeIdx int) int {
	if runeIdx <= 0 {
		return 0
	}
	off, n := 0, 0
	for off < len(s) && n < runeIdx {
		_, size := utf8.DecodeRuneInString(s[off:])
		off += size
		n++
	}
	return off
}

// byteToRune 把字节偏移换成 rune 偏移（越界夹紧，落在字符中间时回到该字符起点）。
func byteToRune(s string, byteOff int) int {
	if byteOff <= 0 {
		return 0
	}
	if byteOff > len(s) {
		byteOff = len(s)
	}
	for byteOff > 0 && byteOff < len(s) && !utf8.RuneStart(s[byteOff]) {
		byteOff--
	}
	return utf8.RuneCountInString(s[:byteOff])
}

// toggleCommentDown 注释/取消注释当前行；单光标时把光标移到下一行，
// 方便按住 Ctrl+/ 连续处理多行。多选/多光标保持 mygo 的原行为。
func (a *root) toggleCommentDown() {
	if a.code == nil || a.code.state == nil || a.code.state.Buffer == nil {
		return
	}
	st := a.code.state
	sel := st.Selection()
	lone := sel.Empty() && len(st.Selections()) == 1
	pos := st.CursorPos()
	if !st.Run(myeditor.ToggleComment) || !lone {
		return
	}
	text := a.code.Text()
	cursor := st.Cursor()
	nl := strings.IndexByte(text[cursor:], '\n')
	if nl < 0 {
		return
	}
	start := cursor + nl + 1
	end := len(text)
	if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
		end = start + i
	}
	col := min(pos.Col, end-start)
	st.Select(start+col, start+col)
}
