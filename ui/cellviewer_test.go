package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func TestResultCellViewerShowsFullValue(t *testing.T) {
	a := newTestRoot()
	long := strings.Repeat("长", 40)
	a.con.SetOutcome(resultWith([]string{"note"}, []any{long}), "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.RightClick(long); err != nil {
		t.Fatalf("right click failed: %v", err)
	}
	if err := tt.ChooseMenuItem("查看完整内容"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(long) {
		t.Fatalf("viewer must show the full value: %q", tt.Texts())
	}
}

// 查看完整内容：合法 JSON 渲染成可折叠树，折叠后隐藏子节点。
func TestCellViewerJSONTree(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"payload"},
		Rows:    [][]any{{`{"user":{"name":"alice","age":30},"ok":true}`}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	if !a.cellView.JSONOK {
		t.Fatal("JSON should render as a tree")
	}
	if !tt.HasText("user") {
		t.Fatalf("json tree: %q", tt.Texts())
	}
	if err := tt.Click("展开：user"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("name"); !ok {
		t.Fatalf("expanded node should show its children: %q", tt.Texts())
	}
	if err := tt.Click("收起：user"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("name"); ok {
		t.Fatalf("collapsed node still shows its children: %q", tt.Texts())
	}
	if _, ok := tt.Find("展开：user"); !ok {
		t.Fatal("折叠后应显示为可展开状态")
	}
	if err := tt.Click("复制原文"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); !strings.Contains(got, `"alice"`) {
		t.Fatalf("copy original: %q", got)
	}
}

// JSON 树里的长值按弹窗宽度折行，多行展示而不是单行截断。
func TestCellViewerJSONLongValueWraps(t *testing.T) {
	a := newTestRoot()
	long := strings.Repeat("用于普通感冒或流行性感冒引起的发热，也用于缓解轻至中度疼痛。", 4)
	payload := `{"indications":"` + long + `"}`
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"payload"},
		Rows:    [][]any{{payload}},
	}, "")
	tt := newRootTester(t, a, 900, 700)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	a.cellView.ModalW = 460
	a.bumpCellView()
	tt.Frame()
	if !a.cellView.JSONOK {
		t.Fatal("JSON expected as tree")
	}
	if len(a.cellView.JSON.rows) < 2 {
		t.Fatalf("JSON rows = %d, want root + indications", len(a.cellView.JSON.rows))
	}
	var valueH float32
	for _, row := range a.cellView.JSON.rows {
		if row.node.key == "indications" {
			if !strings.Contains(row.node.summary, long) {
				t.Fatalf("long value was cut: %q", row.node.summary)
			}
		}
	}
	for _, n := range tt.AccessAll() {
		if strings.Contains(n.Name, long) || n.Name == "indications" {
			if n.Bounds.H > valueH {
				valueH = n.Bounds.H
			}
		}
	}
	if valueH <= 24 {
		t.Fatalf("long JSON value should wrap to multiple lines, got height %.1f", valueH)
	}
}

func TestCellViewerShowsTimeZoneHint(t *testing.T) {
	a := newTestRoot()
	zone := time.FixedZone("CST", 8*3600)
	ts := time.Date(2030, 11, 11, 18, 28, 47, 123000000, zone)
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery:     true,
		Columns:     []string{"ts"},
		ColumnTypes: []string{"TIMESTAMPTZ"},
		Rows:        [][]any{{ts}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()

	hint, ok := app.TimeZoneHint("postgres", "TIMESTAMPTZ", ts)
	if !ok {
		t.Fatal("test value must have a time zone")
	}
	if !tt.HasText(locales.CellViewerTimeZone(hint)) {
		t.Fatalf("time zone hint missing: %q", tt.Texts())
	}
	if strings.Contains(a.cellView.Text, "UTC") || strings.Contains(a.cellView.Text, "CST") {
		t.Fatalf("zone info must not enter the copied text: %q", a.cellView.Text)
	}
	if err := tt.Click(locales.JsonCopyRaw()); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != a.cellView.Text {
		t.Fatalf("copy must keep raw value: got %q want %q", got, a.cellView.Text)
	}
}

func TestCellViewerResizable(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{strings.Repeat("长文本", 20)}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	if a.cellView.ModalW <= 0 || a.cellView.ModalH <= 0 {
		t.Fatalf("size not initialized: %v×%v", a.cellView.ModalW, a.cellView.ModalH)
	}
	grip, ok := tt.Find("调整弹窗大小")
	if !ok {
		t.Fatalf("resize grip missing: %q", tt.Texts())
	}
	beforeW, beforeH := a.cellView.ModalW, a.cellView.ModalH
	tt.Press(grip.X+grip.W/2, grip.Y+grip.H/2)
	tt.Move(grip.X+grip.W/2+60, grip.Y+grip.H/2+30)
	tt.Release(grip.X+grip.W/2+60, grip.Y+grip.H/2+30)
	tt.Frame()
	if a.cellView.ModalW <= beforeW || a.cellView.ModalH <= beforeH {
		t.Fatalf("resize did not grow: before %v×%v after %v×%v", beforeW, beforeH, a.cellView.ModalW, a.cellView.ModalH)
	}
	if a.cellView.ModalW > 1200-40 || a.cellView.ModalH > 800-40 {
		t.Fatalf("size escaped window: %v×%v", a.cellView.ModalW, a.cellView.ModalH)
	}
}

func TestCellViewerSizesToContent(t *testing.T) {
	short := newTestRoot()
	short.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: []string{"v"}, Rows: [][]any{{"hi"}}}, "")
	ts := newRootTester(t, short, 1200, 800)
	ts.Frame()
	short.openCellViewer(short.con.Result(), 0, 0)
	ts.Frame()
	if short.cellView.ModalW > 560 || short.cellView.ModalH > 400 {
		t.Fatalf("short text should use the minimum dialog: %v×%v", short.cellView.ModalW, short.cellView.ModalH)
	}
	if short.cellView.ModalW < cellModalMinW || short.cellView.ModalH < cellModalMinH {
		t.Fatalf("dialog must keep a readable minimum: %v×%v", short.cellView.ModalW, short.cellView.ModalH)
	}

	big := newTestRoot()
	payload := "{\n"
	for i := range 80 {
		payload += fmt.Sprintf("  %q: %q,\n", fmt.Sprintf("key%02d", i), strings.Repeat("值", i%20+1))
	}
	payload += "  \"end\": true\n}"
	big.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: []string{"json"}, Rows: [][]any{{payload}}}, "")
	tb := newRootTester(t, big, 1200, 800)
	tb.Frame()
	big.openCellViewer(big.con.Result(), 0, 0)
	tb.Frame()
	if big.cellView.ModalW < 500 || big.cellView.ModalH < 600 {
		t.Fatalf("large JSON should use a large dialog: %v×%v", big.cellView.ModalW, big.cellView.ModalH)
	}
}

func TestCellViewerFitUsesDisplayWidthAndLines(t *testing.T) {
	a := newTestRoot()
	a.fitCellModal(strings.Repeat("x", 80), false)
	asciiW := a.cellView.ModalW
	a.fitCellModal(strings.Repeat("字", 80), false)
	if a.cellView.ModalW <= asciiW {
		t.Fatalf("full-width text must ask for a wider dialog: ascii=%v cjk=%v", asciiW, a.cellView.ModalW)
	}
	a.fitCellModal(strings.Repeat("line\n", 60), false)
	if a.cellView.ModalH <= cellModalMinH {
		t.Fatalf("many lines must grow the dialog: %v", a.cellView.ModalH)
	}
	if a.cellView.ModalH > cellModalMaxH {
		t.Fatalf("dialog height must stay at the expected ceiling: %v", a.cellView.ModalH)
	}
	if a.cellView.ModalW < cellModalMinW || a.cellView.ModalH < cellModalMinH {
		t.Fatalf("dialog must keep a readable minimum: %v×%v", a.cellView.ModalW, a.cellView.ModalH)
	}
}

func TestCellViewerWrapToggle(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{strings.Repeat("很长的文本 ", 80)}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	if !a.cellView.Wrap {
		t.Fatal("wrap must default on")
	}
	if err := tt.Click("自动折行：开（点击关闭）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.cellView.Wrap {
		t.Fatal("wrap toggle must turn it off")
	}
	if err := tt.Click("自动折行：关（点击开启）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.cellView.Wrap {
		t.Fatal("wrap toggle must turn it back on")
	}
}

func TestCellViewerWrapChangesTextWidth(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: []string{"v"}, Rows: [][]any{{"seed"}}}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	text := strings.Repeat("x", 400)
	a.cellView.Text = text
	a.fitCellModal(text, false)
	tt.Frame()
	wrapped, ok := tt.Find(text)
	if !ok {
		t.Fatalf("viewer text missing: %q", tt.Texts())
	}
	if err := tt.Click("自动折行：开（点击关闭）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	plain, ok := tt.Find(text)
	if !ok {
		t.Fatalf("viewer text missing after unwrap: %q", tt.Texts())
	}
	if wrapped.H <= plain.H {
		t.Fatalf("wrap must render multiple lines: wrapped=%v plain=%v", wrapped, plain)
	}
}

// JSON 预览支持搜索：匹配键和值，自动展开祖先并可在匹配间跳转。
func TestCellViewerJSONFind(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"payload"},
		Rows:    [][]any{{`{"a":{"k":"needle"},"b":{"k":"needle"}}`}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	if err := tt.Click(locales.CellViewerFind()); err != nil {
		t.Fatalf("预览弹窗应有搜索入口: %v", err)
	}
	tt.Frame()
	tt.Type("needle")
	tt.Frame()
	if got := len(a.cellView.FindHits); got != 2 {
		t.Fatalf("应匹配 2 个节点，得到 %d", got)
	}
	if _, ok := tt.Find("k"); !ok {
		t.Fatalf("命中节点的祖先应自动展开: %v", tt.Texts())
	}
	if !tt.HasText("1 / 2") {
		t.Fatalf("缺少匹配计数: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.cellView.FindCur != 1 || !tt.HasText("2 / 2") {
		t.Fatalf("Enter 应跳到下一个匹配: cur=%d texts=%v", a.cellView.FindCur, tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.cellView.FindCur != 0 {
		t.Fatalf("最后一个匹配后应回到第一个: cur=%d", a.cellView.FindCur)
	}
}

// JSON 预览里 Ctrl+F 也能打开搜索条。
func TestCellViewerJSONFindShortcut(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"payload"},
		Rows:    [][]any{{`{"ok":true}`}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	if err := tt.Click("ok"); err != nil {
		t.Fatalf("预览行应可聚焦: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyF)
	tt.Frame()
	if !a.cellView.FindOpen {
		t.Fatal("Ctrl+F 应打开预览搜索条")
	}
}

// 查看弹窗：长文本高度受窗口约束；右下角可拖拽改大小；Wrap 按钮即时生效。
func TestCellViewerResizeAndWrap(t *testing.T) {
	a := newTestRoot()
	long := strings.Repeat("x", 200) + "\n" + strings.Repeat("short line\n", 600)
	a.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: []string{"body"}, Rows: [][]any{{long}}}, "")
	tt := newRootTester(t, a, 1200, 900)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	grip, ok := tt.Find(locales.CellViewerResize())
	if !ok {
		t.Fatalf("resize grip missing: %q", tt.Texts())
	}
	if bottom := grip.Y + grip.H; bottom > 880 {
		t.Fatalf("viewer taller than window: bottom=%v", bottom)
	}
	w0, h0 := a.cellView.ModalW, a.cellView.ModalH
	tt.Drag(ui.Point{X: grip.X + grip.W/2, Y: grip.Y + grip.H/2},
		ui.Point{X: grip.X + grip.W/2 - 60, Y: grip.Y + grip.H/2 - 40})
	tt.Frame()
	if a.cellView.ModalW >= w0 || a.cellView.ModalH >= h0 {
		t.Fatalf("grip did not resize: %vx%v -> %vx%v", w0, h0, a.cellView.ModalW, a.cellView.ModalH)
	}
}

// 向左上逐步拖动缩窄查看弹窗时，尺寸应单调平滑变化，不能来回弹跳。
func TestCellViewerResizeDragNarrowIsMonotonic(t *testing.T) {
	a := newTestRoot()
	text := strings.Repeat("x", 300) + "\n" + strings.Repeat("short line of text\n", 40)
	a.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: []string{"body"}, Rows: [][]any{{text}}}, "")
	tt := newRootTester(t, a, 1000, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	grip, ok := tt.Find(locales.CellViewerResize())
	if !ok {
		t.Fatalf("resize grip missing: %v", tt.Texts())
	}
	contentVer := a.cellView.Version.Get()
	x, y := grip.X+grip.W/2, grip.Y+grip.H/2
	tt.Press(x, y)
	prevW, prevH := a.cellView.ModalW, a.cellView.ModalH
	prevGripX, prevGripY := grip.X, grip.Y
	for step := 1; step <= 6; step++ {
		x -= 16
		y -= 12
		tt.Move(x, y)
		tt.Frame()
		w, h := a.cellView.ModalW, a.cellView.ModalH
		g, _ := tt.Find(locales.CellViewerResize())
		if g.X >= prevGripX || g.Y >= prevGripY {
			t.Fatalf("step %d panel did not shrink visually in place: grip %.1f,%.1f -> %.1f,%.1f",
				step, prevGripX, prevGripY, g.X, g.Y)
		}
		prevGripX, prevGripY = g.X, g.Y
		if w >= prevW || h >= prevH {
			t.Fatalf("step %d should shrink monotonically: %.1fx%.1f -> %.1fx%.1f", step, prevW, prevH, w, h)
		}
		if prevW-w > 40 || prevH-h > 32 {
			t.Fatalf("step %d jumped instead of tracking pointer: %.1fx%.1f -> %.1fx%.1f", step, prevW, prevH, w, h)
		}
		prevW, prevH = w, h
	}
	tt.Release(x, y)
	if a.cellView.Version.Get() != contentVer {
		t.Fatal("resizing must not rebuild modal content")
	}
}

// 大 JSON 用虚拟列表：只挂载视口内的行，展开/折叠不阻塞。
func TestCellViewerJSONVirtualRows(t *testing.T) {
	a := newTestRoot()
	var b strings.Builder
	b.WriteString(`{`)
	for i := 0; i < 1500; i++ {
		if i > 0 {
			b.WriteString(`,`)
		}
		fmt.Fprintf(&b, `"k%d":%d`, i, i)
	}
	b.WriteString(`}`)
	a.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: []string{"payload"}, Rows: [][]any{{b.String()}}}, "")
	tt := newRootTester(t, a, 1000, 700)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	if !a.cellView.JSONOK {
		t.Fatal("JSON tree expected")
	}
	if n := len(tt.Texts()); n > 400 {
		t.Fatalf("too many mounted JSON rows: %d texts", n)
	}
	if err := tt.Click(locales.JsonExpandAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if n := len(tt.Texts()); n > 400 {
		t.Fatalf("expanded JSON should stay virtual: %d texts", n)
	}
}
