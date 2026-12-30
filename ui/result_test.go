package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type blockingFake struct{}

func (blockingFake) Open(context.Context) error { return nil }
func (blockingFake) Close() error               { return nil }
func (blockingFake) Caps() engine.Capabilities  { return 0 }
func (blockingFake) Cancel() bool               { return false }
func (blockingFake) RunStatement(ctx context.Context, _ string) (*engine.QueryResult, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func newTestRoot() *root {
	return newRoot("")
}

func TestResultPaneEmpty(t *testing.T) {
	a := newTestRoot()
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("请先连接数据源") {
		t.Fatalf("empty hint missing: %q", tt.Texts())
	}
}

func TestResultPaneTable(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"id", "name"},
		Rows:    [][]any{{int64(1), "alice"}, {int64(2), nil}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	for range 3 {
		tt.Frame()
	}
	for _, want := range []string{"id", "name", "alice", "NULL"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
}

func TestResultToolbarCompact(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"id", "name"},
		Rows:    [][]any{{int64(1), "alice"}},
	}, "")
	a.tabs.PageStates[a.currentRuntimeID()] = &pageState{Size: 500, HasMore: true}
	tt := newRootTester(t, a, 1400, 800)
	for range 3 {
		tt.Frame()
	}
	// 分页文案：若允许折行，CJK 行高会把整条撑到 36+；这里要求高度只由
	// 按钮决定（20），且不再出现 Toolbar 自带的空「更多」溢出菜单。
	bar, ok := tt.Find("结果操作")
	if !ok {
		t.Fatalf("result toolbar missing: %q", tt.Texts())
	}
	if bar.H != 20 {
		t.Fatalf("result toolbar is %v DIPs high, want 20", bar.H)
	}
	for _, label := range []string{"更多", "More"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("overflow menu %q must not exist: %q", label, tt.Texts())
		}
	}
	for _, label := range []string{"上一页", "下一页", "统计总行数"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("button %q missing: %q", label, tt.Texts())
		}
		if r.H != 20 {
			t.Fatalf("button %q is %v DIPs high, want 20", label, r.H)
		}
	}
	if page, ok := tt.Find(locales.PagingPage(1)); !ok || page.H > 18 {
		t.Fatalf("paging label wraps: %+v ok=%v", page, ok)
	}
}

func TestResultPaneTruncatedAndAffected(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true, Truncated: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"x"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("结果已截断") {
		t.Fatalf("truncation badge missing: %q", tt.Texts())
	}

	a.con.SetOutcome(&engine.QueryResult{Affected: 7}, "")
	tt.Frame()
	if !tt.HasText("7 行受影响") {
		t.Fatalf("affected text missing: %q", tt.Texts())
	}
}

func TestResultPaneErrorAndStop(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(nil, "no such table: missing")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("no such table: missing") {
		t.Fatalf("error banner missing: %q", tt.Texts())
	}

	a.con.SetOutcome(nil, "")
	a.testSetSession("test", blockingFake{})
	if !a.con.Run(a.sessionFor("test"), "SELECT 1") {
		t.Fatal("run must start")
	}
	tt.Frame()
	if !tt.HasText("执行中") {
		t.Fatalf("running state missing: %q", tt.Texts())
	}
	if err := tt.Click("停止"); err != nil {
		t.Fatal(err)
	}
}

func TestCellTextAndCutRunes(t *testing.T) {
	if got := cellText(nil); got != "NULL" {
		t.Fatalf("nil → %q", got)
	}
	if got := cellText([]byte{1, 2, 3}); got != "[3 bytes]" {
		t.Fatalf("binary []byte → %q", got)
	}
	// MySQL 的 TEXT/VARCHAR 以 []byte 返回：必须渲染真实文本，而不是字节数摘要。
	if got := cellText([]byte("hello 世界")); got != "hello 世界" {
		t.Fatalf("text []byte → %q", got)
	}
	if got := cellText([]byte("a\x00b")); got != "[3 bytes]" {
		t.Fatalf("NUL bytes must stay binary → %q", got)
	}
	if got := cellText([]byte{0xff, 0xfe}); got != "[2 bytes]" {
		t.Fatalf("invalid UTF-8 must stay binary → %q", got)
	}
	longText := strings.Repeat("好", 600)
	if got := cellText(longText); got != longText {
		t.Fatalf("long string must stay complete, runes=%d", len([]rune(got)))
	}
	longBytes := []byte(longText)
	if got := cellText(longBytes); got != longText {
		t.Fatalf("long text []byte must stay complete, runes=%d", len([]rune(got)))
	}
	if got := cellText(int64(42)); got != "42" {
		t.Fatalf("int64 → %q", got)
	}
	if got := cutRunes("short", 512); got != "short" {
		t.Fatalf("short cut = %q", got)
	}
	long := strings.Repeat("好", 600)
	got := cutRunes(long, 512)
	if !strings.HasSuffix(got, "…") || len([]rune(got)) != 513 {
		t.Fatalf("cutRunes runes = %d, suffix ok=%v", len([]rune(got)), strings.HasSuffix(got, "…"))
	}
}

func TestDisplayWidthCountsWideRunes(t *testing.T) {
	cases := map[string]int{
		"":           0,
		"abc":        3,
		"中文":         4,
		"a中b":        4,
		"2026-11-04": 10,
		"ＡＢ":         4, // 全角
	}
	for in, want := range cases {
		if got := displayWidth(in); got != want {
			t.Fatalf("displayWidth(%q) = %d, want %d", in, got, want)
		}
	}
}

func resultWith(cols []string, rows ...[]any) *engine.QueryResult {
	return &engine.QueryResult{IsQuery: true, Columns: cols, Rows: rows}
}

func TestResultPaneRendersTextBytes(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(resultWith([]string{"v"}, []any{[]byte("真实文本")}), "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("真实文本") {
		t.Fatalf("text cell missing: %q", tt.Texts())
	}
	if tt.HasText("bytes]") {
		t.Fatalf("byte summary must not show for text: %q", tt.Texts())
	}
}

func TestResultCopyRowInsertViaMenu(t *testing.T) {
	a := openForSelection(t)
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (name) VALUES ('alice')"); err != nil {
		t.Fatal(err)
	}
	a.setActiveText("SELECT id, name FROM users ORDER BY id")
	a.setSelection(0, len([]rune("SELECT id, name FROM users ORDER BY id")))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	pollResult(t, a, tt)
	tt.Frame()
	if err := tt.RightClick("alice"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制本行 → INSERT"); err != nil {
		t.Fatal(err)
	}
	got := tt.Clipboard()
	if !strings.HasPrefix(got, `INSERT INTO "users" (`) || !strings.Contains(got, "'alice'") {
		t.Fatalf("clipboard: %q", got)
	}
}

func TestResultHeaderMenuCopiesColumnName(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"user_name", "age"},
		Rows:    [][]any{{"alice", int64(30)}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.RightClick("user_name"); err != nil {
		t.Fatalf("right click header failed: %v", err)
	}
	if err := tt.ChooseMenuItem(locales.CopyColumnName()); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "user_name" {
		t.Fatalf("clipboard: %q", got)
	}
}

// 结果表头菜单改排序/筛选后必须立即重建 items；只改 resultView 的话表格仍显示旧顺序。
func TestResultHeaderSortAndFilterRefreshRows(t *testing.T) {
	a := newConsoleRoot(t)
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"name"},
		Rows:    [][]any{{"apple"}, {"banana"}, {"cherry"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	tt.Frame()

	if err := tt.RightClick("name"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.SortDesc()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := []int{2, 1, 0}; !slices.Equal(a.grid.data.rows, want) {
		t.Fatalf("sorted rows = %v, want %v", a.grid.data.rows, want)
	}

	if err := tt.RightClick("name"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.FilterMenu()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.grid.filterText.Set("banana")
	if err := tt.Click(locales.FilterApply()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := []int{1}; !slices.Equal(a.grid.data.rows, want) {
		t.Fatalf("filtered rows = %v, want %v", a.grid.data.rows, want)
	}
}

// 控制台的持久结果表只建一次，行在挂载时才读 CellsStyle；斑马纹必须在建表前
// 就位，放到 gridControls 里会晚于 buildResultTable，整片结果就没有明暗交替。
func TestResultRowsKeepStripes(t *testing.T) {
	a := newConsoleRoot(t)
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"name"},
		Rows:    [][]any{{"alice"}, {"bob"}, {"carol"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	tt.Frame()

	img := tt.Image()
	even, okEven := tt.Find("alice")
	odd, okOdd := tt.Find("bob")
	if !okEven || !okOdd {
		t.Fatalf("result rows missing: alice=%v bob=%v", okEven, okOdd)
	}
	// 取单元格左侧内边距，避开文字字形。
	x := int(even.X) - 6
	evenBG := img.At(x, int(even.Y+even.H/2))
	oddBG := img.At(x, int(odd.Y+odd.H/2))
	if evenBG == oddBG {
		t.Fatalf("adjacent result rows share the same background %v; stripes missing", evenBG)
	}
}

// 结果表可以选中单个单元格：点击同时移动行/列光标，Ctrl+C 只复制该格。
func TestResultCellSelectionAndCopy(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"id", "name"},
		Rows:    [][]any{{int64(1), "alice"}, {int64(2), "bob"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click("bob"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.grid.row != 1 {
		t.Fatalf("row cursor: %d", a.grid.row)
	}
	if got := a.grid.state.Cells.Cursor; got != "name" {
		t.Fatalf("column cursor: %q", got)
	}
	if !a.grid.chosen.Has(1) {
		t.Fatal("the clicked row is not chosen")
	}
	if a.grid.state.CellsStyle.Cell == (style.Color{}) || a.grid.state.CellsStyle.Row == (style.Color{}) {
		t.Fatal("result table must paint chosen cells and rows with CellsStyle")
	}
	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); got != "bob" {
		t.Fatalf("Ctrl+C copied %q, want the chosen cell only", got)
	}
}

// 多行多列选区：Ctrl+C 按 TSV 复制，右键可复制 CSV/含表头 TSV，并可导出选区。
func TestResultSelectionCopyAndExport(t *testing.T) {
	a := newTestRoot()
	r := &engine.QueryResult{
		IsQuery: true,
		Columns: []string{"id", "name"},
		Rows:    [][]any{{int64(10), "alice, A"}, {int64(20), "bob"}},
	}
	a.con.SetOutcome(r, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click("alice, A"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ClickWith(ui.Shift, "20"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	rows, cols, multi := a.resultSelection(r)
	if !multi || len(rows) != 2 || len(cols) != 2 {
		t.Fatalf("selection: rows=%v cols=%v multi=%v", rows, cols, multi)
	}

	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); got != "10\talice, A\n20\tbob" {
		t.Fatalf("Ctrl+C TSV: %q", got)
	}

	// 右键落在选区内部：保留块，给出复制/导出项。
	if err := tt.RightClick("bob"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制选区", "CSV"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "10,\"alice, A\"\n20,bob" {
		t.Fatalf("CSV copy: %q", got)
	}
	if err := tt.RightClick("bob"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制选区", "TSV（含表头）"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "id\tname\n10\talice, A\n20\tbob" {
		t.Fatalf("header TSV copy: %q", got)
	}

	path := filepath.Join(t.TempDir(), "selection.csv")
	n, err := a.exportSelectionTo(path, "csv", rows, cols, app.DefaultExportOptions())
	if err != nil || n != 2 {
		t.Fatalf("export: n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "id,name\n10,\"alice, A\"\n20,bob\n"
	if string(data) != want {
		t.Fatalf("exported CSV:\n%q\nwant:\n%q", data, want)
	}
}

type stuckFake struct{ done chan struct{} }

func (s stuckFake) Open(context.Context) error { return nil }
func (s stuckFake) Close() error               { return nil }
func (s stuckFake) Caps() engine.Capabilities  { return 0 }
func (s stuckFake) Cancel() bool               { return false }
func (s stuckFake) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	<-s.done
	return nil, fmt.Errorf("released")
}

func TestForceStopDropsSession(t *testing.T) {
	a := newTestRoot()
	sess := stuckFake{done: make(chan struct{})}
	a.testSetSession("test", sess)
	if !a.con.Run(sess, "SELECT 1") {
		t.Fatal("run must start")
	}
	gen := a.con.Generation()
	a.forceStopRuntime(a.con, gen, "test")
	if a.con.Running() || !strings.Contains(a.con.Err(), "强制停止") {
		t.Fatalf("force stop: running=%v err=%q", a.con.Running(), a.con.Err())
	}
	if a.sessionFor("test") != nil {
		t.Fatal("session must be dropped after cancel timeout")
	}
	close(sess.done)
}

type progressFake struct {
	started chan struct{}
	release chan struct{}
}

func (p *progressFake) Open(context.Context) error { return nil }
func (p *progressFake) Close() error               { return nil }
func (p *progressFake) Caps() engine.Capabilities  { return 0 }
func (p *progressFake) Cancel() bool               { return false }
func (p *progressFake) RunStatement(ctx context.Context, _ string) (*engine.QueryResult, error) {
	engine.ReportProgress(ctx, engine.QueryProgress{Rows: 123, Bytes: 2 << 20})
	close(p.started)
	<-p.release
	return nil, context.Canceled
}

func TestResultPaneProgressAndCanceling(t *testing.T) {
	a := newTestRoot()
	p := &progressFake{started: make(chan struct{}), release: make(chan struct{})}
	a.testSetSession("test", p)
	if !a.con.Run(p, "SELECT slow") {
		t.Fatal("run must start")
	}
	<-p.started
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	for _, want := range []string{"执行中", "已接收 123 行", "2.0 MB", "停止"} {
		if !tt.HasText(want) {
			t.Fatalf("progress missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("停止"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("正在停止") {
		t.Fatalf("canceling state missing: %q", tt.Texts())
	}
	for _, text := range tt.Texts() {
		if text == "停止" {
			t.Fatalf("stop button should disappear while canceling: %q", tt.Texts())
		}
	}
	close(p.release)
}

func TestResultFooterPersistentAndTiming(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	if timing := a.runtimeTiming(); !strings.Contains(timing, "耗时") || !strings.Contains(timing, "执行") || !strings.Contains(timing, "读取") {
		t.Fatalf("timing text: %q", timing)
	}
	if !tt.HasText("数据库") {
		t.Fatalf("footer missing: %q", tt.Texts())
	}
	a.resultsHidden = true
	tt.Frame()
	if !tt.HasText("数据库") || !tt.HasText("耗时") {
		t.Fatalf("footer must stay when results are hidden: %q", tt.Texts())
	}
}

// 结果区滚到最后一行时整行可见，不会被窗口底边裁掉一半。
func TestResultLastRowFullyVisible(t *testing.T) {
	a := newTestRoot()
	rows := make([][]any, 0, 100)
	for i := 0; i < 100; i++ {
		rows = append(rows, []any{int64(i), fmt.Sprintf("zzlast_%03d", i)})
	}
	a.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: []string{"id", "name"}, Rows: rows}, "")
	tt := newRootTester(t, a, 1200, 500)
	for range 3 {
		tt.Frame()
	}
	a.grid.state.ScrollTo(99, style.End)
	for range 2 {
		tt.Frame()
	}
	last, ok := tt.Find("zzlast_099")
	if !ok {
		t.Fatalf("找不到最后一行: %v", tt.Texts())
	}
	if last.H < 16 {
		t.Fatalf("最后一行被裁掉了: %+v", last)
	}
	if last.Y+last.H > 500 {
		t.Fatalf("最后一行超出窗口: %+v", last)
	}
	footer, ok := tt.Find("未连接数据源")
	if !ok {
		t.Fatalf("状态栏不见了: %v", tt.Texts())
	}
	if footer.Y+footer.H > 500 {
		t.Fatalf("状态栏被挤出窗口: %+v", footer)
	}
}
