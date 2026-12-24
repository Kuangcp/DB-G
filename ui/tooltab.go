package ui

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	"db-g/toolui"
)

// toolAutoRunDelay 是自动运行的防抖时间；测试会把它调小。
var toolAutoRunDelay = 250 * time.Millisecond

// toolTab 是一个插件工具标签：插件声明 UI 树，宿主用 mygo 原生控件渲染。
// 状态只在内存里，关闭标签即丢。
type toolTab struct {
	id         string
	pluginID   string
	toolID     string
	pluginName string
	version    string
	tool       toolui.Tool

	values    map[string]any
	editors   map[string]*myeditor.State
	toggles   map[string]*ui.Signal[bool]
	segs      map[string]*ui.Signal[int]
	choices   map[string][]toolui.Choice
	tabs      map[string]*ui.Signal[int]
	splits    map[string]*ui.Signal[float32]
	diffs     map[string]*ui.Signal[[]toolui.DiffSegment]
	jsons     map[string]*jsonTreeState
	jsonSig   map[string]*ui.Signal[int] // JSON 树展开/折叠或内容变化时重建列表
	autoRun   map[string]string          // 值控件 id → 所属页的自动重跑动作
	state     *ui.Signal[int]            // 运行中/错误等非输入状态；只驱动页头，不重建编辑器
	editorEls map[string]ui.Element
	diffRans  map[string]*ui.Signal[bool] // diff 控件是否已经跑过一次

	busy          bool
	err           string
	lastAction    string
	seq           uint64
	autoSeq       uint64
	pendingAction string
	applying      bool
	closed        bool
}

func toolTabID(pluginID, toolID string) string { return "tool:" + pluginID + "/" + toolID }

func (t *toolTab) tempID() string     { return t.id }
func (t *toolTab) tempConnID() string { return "" }

func newToolTab(a *root, pt app.PluginTool) *toolTab {
	t := &toolTab{
		id:         toolTabID(pt.PluginID, pt.Tool.ID),
		pluginID:   pt.PluginID,
		toolID:     pt.Tool.ID,
		pluginName: pt.PluginName,
		version:    pt.Version,
		tool:       pt.Tool,
		values:     map[string]any{},
		editors:    map[string]*myeditor.State{},
		toggles:    map[string]*ui.Signal[bool]{},
		segs:       map[string]*ui.Signal[int]{},
		choices:    map[string][]toolui.Choice{},
		tabs:       map[string]*ui.Signal[int]{},
		splits:     map[string]*ui.Signal[float32]{},
		diffs:      map[string]*ui.Signal[[]toolui.DiffSegment]{},
		jsons:      map[string]*jsonTreeState{},
		jsonSig:    map[string]*ui.Signal[int]{},
		autoRun:    map[string]string{},
		state:      ui.NewSignal(0),
		editorEls:  map[string]ui.Element{},
		diffRans:   map[string]*ui.Signal[bool]{},
		lastAction: pt.Tool.AutoRun,
	}
	t.initWidgets(a)
	if t.lastAction == "" {
		t.lastAction = t.primaryAction()
	}
	return t
}

func (t *toolTab) initWidgets(a *root) {
	t.initWidget(a, t.tool.UI, t.tool.AutoRun)
}

// initWidget 递归建控件状态；值控件的自动重跑动作取所在页的 autoRun，
// 页外的控件取工具级 autoRun。页的 autoRun 为空表示这一页不自动重跑。
func (t *toolTab) initWidget(a *root, w toolui.Widget, autoRun string) {
	switch w.Type {
	case toolui.TypeTabs:
		t.tabs[w.ID] = ui.NewSignal(0)
		for _, page := range w.Children {
			t.initWidget(a, page, page.AutoRun)
		}
		return
	case toolui.TypeEditor:
		def, _ := w.Default.(string)
		st := &myeditor.State{
			Buffer:      myeditor.NewBuffer(def),
			Font:        a.toolEditorFont(),
			ReadOnly:    w.ReadOnly,
			SoftWrap:    w.SoftWrap,
			Placeholder: w.Placeholder,
		}
		if w.NoLineNumbers {
			st.LineNumbers = myeditor.LineNumbersOff
		}
		if autoRun != "" {
			t.autoRun[w.ID] = autoRun
		}
		st.Buffer.OnEdit(func(myeditor.Snapshot, myeditor.Snapshot, []myeditor.Change) {
			if t.applying || t.closed {
				return
			}
			a.scheduleToolAutoRun(t, autoRun)
		})
		t.editors[w.ID] = st
		t.values[w.ID] = def
	case toolui.TypeToggle:
		def, _ := w.Default.(bool)
		t.toggles[w.ID] = ui.NewSignal(def)
		if autoRun != "" {
			t.autoRun[w.ID] = autoRun
		}
		t.values[w.ID] = def
	case toolui.TypeSegmented:
		t.choices[w.ID] = w.Choices
		def, _ := w.Default.(string)
		idx := 0
		for i, ch := range w.Choices {
			if ch.Value == def {
				idx = i
				break
			}
		}
		if def == "" && len(w.Choices) > 0 {
			def = w.Choices[0].Value
		}
		t.segs[w.ID] = ui.NewSignal(idx)
		if autoRun != "" {
			t.autoRun[w.ID] = autoRun
		}
		t.values[w.ID] = def
	case toolui.TypeSplit:
		ratio := splitRatio(w)
		t.splits[w.ID] = ui.NewSignal(ratio)
	case toolui.TypeDiff:
		t.diffs[w.ID] = newDiffSignal()
		t.diffRans[w.ID] = ui.NewSignal(false)
	case toolui.TypeJSON:
		st := &jsonTreeState{}
		if def, _ := w.Default.(string); def != "" {
			if err := st.load([]byte(def)); err != nil {
				app.LogDebug("plugin", "tool json default invalid", "plugin", t.pluginID, "tool", t.toolID, "id", w.ID)
			}
		}
		t.jsons[w.ID] = st
		t.jsonSig[w.ID] = ui.NewSignal(0)
	}
	for _, child := range w.Children {
		t.initWidget(a, child, autoRun)
	}
}

// walkActive 按当前页展开 tabs 后遍历：隐藏页的控件不参与主动作/输出/重置。
func (t *toolTab) walkActive(fn func(toolui.Widget)) {
	var walk func(w toolui.Widget)
	walk = func(w toolui.Widget) {
		fn(w)
		if w.Type == toolui.TypeTabs {
			i := 0
			if sig := t.tabs[w.ID]; sig != nil {
				i = sig.Peek()
			}
			if i < 0 || i >= len(w.Children) {
				return
			}
			walk(w.Children[i])
			return
		}
		for _, child := range w.Children {
			walk(child)
		}
	}
	walk(t.tool.UI)
}

// primaryAction 返回主按钮的动作；没有主按钮时回退 autoRun，再回退第一个动作。
func (t *toolTab) primaryAction() string {
	primary, first := "", ""
	t.walkActive(func(w toolui.Widget) {
		if w.Type != toolui.TypeButton || w.Action == "" {
			return
		}
		if first == "" {
			first = w.Action
		}
		if w.Primary && primary == "" {
			primary = w.Action
		}
	})
	if primary != "" {
		return primary
	}
	if t.tool.AutoRun != "" {
		return t.tool.AutoRun
	}
	return first
}

func (t *toolTab) editorText(id string) string {
	if st := t.editors[id]; st != nil {
		return st.Buffer.String()
	}
	if s, ok := t.values[id].(string); ok {
		return s
	}
	return ""
}

func (t *toolTab) segValue(id string, idx int) string {
	choices := t.choices[id]
	if idx < 0 || idx >= len(choices) {
		return ""
	}
	return choices[idx].Value
}

func (t *toolTab) segIndex(id, value string) int {
	for i, ch := range t.choices[id] {
		if ch.Value == value {
			return i
		}
	}
	return -1
}

// collectValues 汇总本次动作的输入：编辑器取实时正文，开关/分段取当前信号。
func (t *toolTab) collectValues() map[string]any {
	out := make(map[string]any, len(t.values))
	for k, v := range t.values {
		out[k] = v
	}
	for id, st := range t.editors {
		out[id] = st.Buffer.String()
	}
	for id, sig := range t.toggles {
		out[id] = sig.Peek()
	}
	for id, sig := range t.segs {
		out[id] = t.segValue(id, sig.Peek())
	}
	return out
}

// applyValues 把插件回写值应用到控件；类型不匹配/未知 id 只记调试日志。
func (t *toolTab) applyValues(values map[string]any) {
	t.applying = true
	defer func() { t.applying = false }()
	for id, value := range values {
		if _, ok := t.diffs[id]; ok {
			segs, err := toolui.DecodeDiff(value)
			if err != nil {
				app.LogDebug("plugin", "tool value ignored", "plugin", t.pluginID, "tool", t.toolID, "id", id, "reason", err)
				continue
			}
			t.diffs[id].Set(segs)
			t.diffRans[id].Set(true)
			continue
		}
		if st := t.editors[id]; st != nil {
			s, ok := value.(string)
			if !ok {
				app.LogDebug("plugin", "tool value ignored", "plugin", t.pluginID, "tool", t.toolID, "id", id, "reason", "editor wants string")
				continue
			}
			if st.Buffer.String() != s {
				st.Buffer.Reset(s)
			}
			t.values[id] = s
			continue
		}
		if sig := t.toggles[id]; sig != nil {
			b, ok := value.(bool)
			if !ok {
				app.LogDebug("plugin", "tool value ignored", "plugin", t.pluginID, "tool", t.toolID, "id", id, "reason", "toggle wants bool")
				continue
			}
			sig.Set(b)
			t.values[id] = b
			continue
		}
		if sig := t.segs[id]; sig != nil {
			s, ok := value.(string)
			if !ok {
				app.LogDebug("plugin", "tool value ignored", "plugin", t.pluginID, "tool", t.toolID, "id", id, "reason", "segmented wants string")
				continue
			}
			idx := t.segIndex(id, s)
			if idx < 0 {
				app.LogDebug("plugin", "tool value ignored", "plugin", t.pluginID, "tool", t.toolID, "id", id, "reason", "not a choice")
				continue
			}
			sig.Set(idx)
			t.values[id] = s
			continue
		}
		if st := t.jsons[id]; st != nil {
			s, ok := value.(string)
			if !ok {
				app.LogDebug("plugin", "tool value ignored", "plugin", t.pluginID, "tool", t.toolID, "id", id, "reason", "json wants string")
				continue
			}
			if strings.TrimSpace(s) == "" {
				st.reset()
			} else {
				// 解析失败不报错：错误位置直接画在 JSON 面板里。
				_ = st.load([]byte(s))
			}
			t.bumpJSON(id)
			continue
		}
		app.LogDebug("plugin", "tool value ignored", "plugin", t.pluginID, "tool", t.toolID, "id", id, "reason", "unknown widget")
	}
}

func (t *toolTab) outputText() string {
	var out string
	found := false
	t.walkActive(func(w toolui.Widget) {
		if found || w.Type != toolui.TypeEditor {
			return
		}
		if w.ReadOnly {
			out, found = t.editorText(w.ID), true
		}
	})
	if found {
		return out
	}
	t.walkActive(func(w toolui.Widget) {
		switch {
		case found:
		case w.Type == toolui.TypeEditor && w.ID == "output":
			out, found = t.editorText(w.ID), true
		case w.Type == toolui.TypeDiff:
			out, found = diffText(t.diffOf(w.ID)), true
		case w.Type == toolui.TypeJSON:
			out, found = t.jsonText(w.ID), true
		}
	})
	return out
}

// toolEditorFont 把「工具插件」字体设置变成编辑器字体；字号 0 用编辑器默认。
func (a *root) toolEditorFont() myeditor.Font {
	return myeditor.Font{
		Family: strings.TrimSpace(a.settings.FontPrefs.Tool.Family),
		Size:   float32(a.settings.FontPrefs.Tool.Size),
	}
}

// splitRatio 返回 split 第一块的默认百分比。
func splitRatio(w toolui.Widget) float32 {
	if w.Ratio > 0 && w.Ratio < 100 {
		return w.Ratio
	}
	return 50
}

// newDiffSignal 是 diff 片段信号；切片不能直接用 NewSignal。
func newDiffSignal() *ui.Signal[[]toolui.DiffSegment] {
	return ui.NewSignalFunc[[]toolui.DiffSegment](nil, slices.Equal)
}

// diffOf 返回某个 diff 控件最近一次的输出。
func (t *toolTab) diffOf(id string) []toolui.DiffSegment {
	if sig := t.diffs[id]; sig != nil {
		return sig.Peek()
	}
	return nil
}

// jsonText 返回某个 JSON 控件最近一次收到的原文（解析失败时也有）。
func (t *toolTab) jsonText(id string) string {
	if st := t.jsons[id]; st != nil {
		return st.raw
	}
	return ""
}

// bumpJSON 让 JSON 控件重建列表；展开/折叠与内容变化都走这里。
func (t *toolTab) bumpJSON(id string) {
	if sig := t.jsonSig[id]; sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

// withToolFont 给工具页的只读内容套上「工具插件」字体；字号 0 时保留继承值。
func (a *root) withToolFont(el ui.Element) ui.Element {
	f := a.settings.FontPrefs.Tool
	if fam := strings.TrimSpace(f.Family); fam != "" {
		el = el.Style(style.Font(fam))
	}
	if f.Size > 0 {
		el = el.Style(style.FontSize(float32(f.Size)))
	}
	return el
}

// diffText 是 diff 片段的纯文本：保留相同与新增部分，即比较后的新文本。
func diffText(segs []toolui.DiffSegment) string {
	var b strings.Builder
	for _, seg := range segs {
		if seg.Op == toolui.DiffEqual || seg.Op == toolui.DiffInsert {
			b.WriteString(seg.Text)
		}
	}
	return b.String()
}

func (a *root) toolByID(id string) *toolTab {
	t, _ := a.tabs.TempTabs[id].(*toolTab)
	return t
}

func (a *root) activeToolTab() *toolTab {
	if a.tabs.ActiveTemp == "" {
		return nil
	}
	return a.toolByID(a.tabs.ActiveTemp)
}

func toolMRUKey(id string) string { return "tool:" + id }

func (a *root) openToolTab(pt app.PluginTool) {
	if pt.Tool.ID == "" {
		return
	}
	id := toolTabID(pt.PluginID, pt.Tool.ID)
	if a.toolByID(id) != nil {
		a.activateToolTab(id)
		return
	}
	a.tabs.TempTabs[id] = newToolTab(a, pt)
	a.tabs.TempOrder = append(a.tabs.TempOrder, id)
	a.activateToolTab(id)
	app.LogInfo("plugin", "tool open", "plugin", pt.PluginID, "tool", pt.Tool.ID)
}

func (a *root) deferActivateTool(id string) {
	a.deferUI(func() { a.activateToolTab(id) })
}

func (a *root) activateToolTab(id string) {
	defer a.tabsChanged()
	t := a.toolByID(id)
	if t == nil {
		return
	}
	if a.tabs.ActiveTemp == id {
		a.tempChanged()
		return
	}
	if !a.tempActive() {
		if err := a.flushActive(); err != nil {
			a.externalFlushFailed(err)
			return
		}
		a.tabs.ConsoleGrid = a.grid
	}
	a.tabs.ActiveTemp = id
	a.stopInlineEdit()
	a.edit.CellOpen, a.edit.PreviewOpen = false, false
	a.setDialogFlag(&a.grid.filterOpen, false)
	a.touchConsoleMRU(toolMRUKey(id))
	a.tempChanged()
}

func (a *root) closeToolTab(id string) {
	defer a.tabsChanged()
	t := a.toolByID(id)
	if t == nil {
		return
	}
	t.closed = true
	t.autoSeq++
	delete(a.tabs.TempTabs, id)
	for i, v := range a.tabs.TempOrder {
		if v == id {
			a.tabs.TempOrder = append(a.tabs.TempOrder[:i], a.tabs.TempOrder[i+1:]...)
			break
		}
	}
	if a.tabs.ActiveTemp == id {
		a.tabs.ActiveTemp = ""
		if a.tabs.ConsoleGrid == nil {
			a.tabs.ConsoleGrid = newGridState()
		}
		a.grid = a.tabs.ConsoleGrid
	}
	app.LogInfo("plugin", "tool close", "plugin", t.pluginID, "tool", t.toolID)
}

func (a *root) closeToolsOf(pluginID string) {
	for _, id := range append([]string(nil), a.tabs.TempOrder...) {
		if t := a.toolByID(id); t != nil && t.pluginID == pluginID {
			a.closeToolTab(id)
		}
	}
}

func (a *root) pluginToolsOf(pluginID string) []app.PluginTool {
	if a.toolSvc == nil {
		return nil
	}
	var out []app.PluginTool
	for _, pt := range a.toolSvc.Tools() {
		if pt.PluginID == pluginID {
			out = append(out, pt)
		}
	}
	return out
}

// reinstateToolIME 在窗口重新获得焦点后刷新输入法上下文：GTK 的
// gtkIMContextFocusIn 只在文本控件已经有窗口焦点时才生效，窗口切走
// 回来时引擎先发文本状态、后拿到 GTK 焦点，输入法就不会再挂上。
// 先 Blur 再 Focus 同一个编辑器，让文本状态走一遍 inactive → active。
func (a *root) reinstateToolIME() {
	t := a.activeToolTab()
	if t == nil {
		return
	}
	focused, ok := t.focusedEditor()
	if !ok || a.uiCtx == nil {
		return
	}
	// 窗口 OnFocus 不在视图构建期，ui.Current 不可用：用最近一帧的上下文。
	a.uiCtx.Blur()
	focused.Focus(ui.FocusOptions{PreventScroll: true})
}

// focusedEditor 返回当前拿到焦点的工具编辑器；没聚焦在编辑器上时 false。
func (t *toolTab) focusedEditor() (ui.Element, bool) {
	for _, el := range t.editorEls {
		if ui.Untrack(func() bool { return el.Focused() }) {
			return el, true
		}
	}
	return ui.Element{}, false
}

// toolStateChanged 只刷新工具页的运行状态，不 bump TempVersion：
// 重建整页会卸载编辑器视图，正在输入法组合中的中文会被打断。
func (a *root) toolStateChanged(t *toolTab) {
	if t != nil && t.state != nil {
		t.state.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) scheduleToolAutoRun(t *toolTab, action string) {
	if t == nil || t.closed || action == "" {
		return
	}
	t.autoSeq++
	seq := t.autoSeq
	time.AfterFunc(toolAutoRunDelay, func() {
		a.postUI(func() {
			if t.closed || a.toolByID(t.id) != t || seq != t.autoSeq {
				return
			}
			a.runToolAction(t, action)
		})
	})
}

func (a *root) runToolAction(t *toolTab, action string) {
	if t == nil || t.closed || action == "" {
		return
	}
	if a.toolSvc == nil {
		t.err = locales.PluginsUnavailable()
		a.toolStateChanged(t)
		return
	}
	if t.busy {
		t.pendingAction = action
		return
	}
	t.busy = true
	t.err = ""
	t.lastAction = action
	t.seq++
	seq := t.seq
	values := t.collectValues()
	a.toolStateChanged(t)

	var out map[string]any
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), t.tool.Timeout()+time.Second)
		defer cancel()
		out, err = a.toolSvc.RunTool(ctx, t.pluginID, t.toolID, action, values)
	}, func() {
		a.finishToolRun(t, seq, out, err)
	})
}

func (a *root) finishToolRun(t *toolTab, seq uint64, out map[string]any, err error) {
	if t == nil || t.closed || a.toolByID(t.id) != t || seq != t.seq {
		return
	}
	t.busy = false
	if err != nil {
		t.err = app.ErrorText(err)
		t.pendingAction = ""
		a.toolStateChanged(t)
		return
	}
	t.applyValues(out)
	a.toolStateChanged(t)
	if t.pendingAction != "" {
		action := t.pendingAction
		t.pendingAction = ""
		a.runToolAction(t, action)
	}
}

// runToolPrimary 执行工具的主动作（Ctrl+Enter）。
func (a *root) runToolPrimary(t *toolTab) {
	action := t.primaryAction()
	if action == "" {
		action = t.lastAction
	}
	a.runToolAction(t, action)
}

// copyToolOutput 复制工具页里只读编辑器的内容（输出）。
func (a *root) copyToolOutput(t *toolTab) {
	text := t.outputText()
	if text == "" {
		return
	}
	ui.Current().WriteClipboard(text)
	a.toastInfo(locales.ToolCopied())
}

// resetTool 把工具页恢复到默认值。
func (a *root) resetTool(t *toolTab) {
	t.applying = true
	defer func() { t.applying = false }()
	t.err = ""
	// 只重置当前页：多工具页共用一个标签，互不影响。
	t.walkActive(func(w toolui.Widget) {
		switch w.Type {
		case toolui.TypeEditor:
			def, _ := w.Default.(string)
			if st := t.editors[w.ID]; st != nil {
				if st.Buffer.String() != def {
					st.Buffer.Reset(def)
				}
				t.values[w.ID] = def
			}
		case toolui.TypeToggle:
			def, _ := w.Default.(bool)
			if sig := t.toggles[w.ID]; sig != nil {
				sig.Set(def)
				t.values[w.ID] = def
			}
		case toolui.TypeSegmented:
			def, _ := w.Default.(string)
			idx := 0
			for i, ch := range w.Choices {
				if ch.Value == def {
					idx = i
					break
				}
			}
			if def == "" && len(w.Choices) > 0 {
				def = w.Choices[0].Value
			}
			if sig := t.segs[w.ID]; sig != nil {
				sig.Set(idx)
				t.values[w.ID] = def
			}
		case toolui.TypeDiff:
			if sig := t.diffs[w.ID]; sig != nil {
				sig.Set(nil)
			}
			if ran := t.diffRans[w.ID]; ran != nil {
				ran.Set(false)
			}
		case toolui.TypeJSON:
			if st := t.jsons[w.ID]; st != nil {
				st.reset()
				t.bumpJSON(w.ID)
			}
		}
	})
	t.autoSeq++
	t.seq++
	t.busy = false
	t.pendingAction = ""
	a.toolStateChanged(t)
}

func (a *root) copyToolSource(t *toolTab, source string) {
	text := t.editorText(source)
	if text == "" {
		text = t.jsonText(source)
	}
	if text == "" {
		text = diffText(t.diffOf(source))
	}
	if text == "" {
		return
	}
	ui.Current().WriteClipboard(text)
	a.toastInfo(locales.ToolCopied())
}

// toolSVG 把插件声明的图标变成 mygo 的单色 SVG；缺省返回 nil。
// 标签条/面板每帧渲染，按 spec 缓存解析结果。
func toolSVG(spec *engine.IconSpec) *ui.SVG {
	if spec == nil || strings.TrimSpace(spec.Path) == "" {
		return nil
	}
	if svg, ok := toolIconCache[*spec]; ok {
		return svg
	}
	viewBox := spec.ViewBox
	if strings.TrimSpace(viewBox) == "" {
		viewBox = "0 0 24 24"
	}
	stroke := ""
	if spec.Stroke > 0 {
		stroke = strconv.FormatFloat(float64(spec.Stroke), 'f', -1, 32)
	}
	svg := brandSVG(viewBox, spec.Path, stroke)
	toolIconCache[*spec] = svg
	return svg
}

var toolIconCache = map[engine.IconSpec]*ui.SVG{}

// toolStyle 把 UI 树里的布局字段套到元素上。
func toolStyle(el ui.Element, w toolui.Widget) ui.Element {
	if w.Grow > 0 {
		el = el.Style(style.Grow(w.Grow))
	}
	if w.Width > 0 {
		el = el.Style(style.Width(w.Width))
	}
	if w.Height > 0 {
		el = el.Style(style.Height(w.Height))
	}
	if w.Gap > 0 {
		el = el.Style(style.Gap(w.Gap))
	}
	if w.Padding > 0 {
		el = el.Style(style.Padding(w.Padding))
	}
	switch w.Align {
	case "center":
		el = el.Style(style.Align(style.Center))
	case "end":
		el = el.Style(style.Align(style.End))
	case "start":
		el = el.Style(style.Align(style.Start))
	}
	return el
}
