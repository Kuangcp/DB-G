package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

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

func TestResultWidthsFollowValues(t *testing.T) {
	r := resultWith([]string{"id", "name", "memo"},
		[]any{int64(1), "短", strings.Repeat("长", 200)},
		[]any{int64(2), "一个比较长的名字", ""},
	)
	w := resultWidths(r, charWidth)
	if len(w) != 3 {
		t.Fatalf("widths len = %d", len(w))
	}
	if w[0] != minColumnWidth {
		t.Fatalf("id column must fall back to the minimum: %v", w[0])
	}
	if w[1] <= minColumnWidth || w[1] >= maxColumnWidth {
		t.Fatalf("name column must fit its widest value: %v", w[1])
	}
	if w[2] != maxColumnWidth {
		t.Fatalf("memo column must be capped at the maximum: %v", w[2])
	}
	if w[1] >= w[2] {
		t.Fatalf("wide value must be wider than a short one: %v vs %v", w[1], w[2])
	}
}

func TestResultWidthsCountHeader(t *testing.T) {
	r := resultWith([]string{"一个很长的列标题名字"}, []any{"1"})
	w := resultWidths(r, charWidth)
	if w[0] <= minColumnWidth {
		t.Fatalf("header must widen the column: %v", w[0])
	}
}

func TestResultWidthsSeeRenderedTextNotByteCounts(t *testing.T) {
	// MySQL 的 TEXT 以 []byte 返回：宽度必须按渲染后的字符算，不是 "[N bytes]"。
	r := resultWith([]string{"t"}, []any{[]byte("abcdef")}, []any{[]byte("x")})
	w := resultWidths(r, charWidth)
	if want := float32(6*charWidth + cellPad); w[0] < want || w[0] > want+1 {
		t.Fatalf("text []byte width = %v, want ~%v", w[0], want)
	}
}

func TestResultWidthsCachedPerResult(t *testing.T) {
	a := newTestRoot()
	r := resultWith([]string{"c"}, []any{"v"})
	first := a.columnWidths(r)
	second := a.columnWidths(r)
	if &first[0] != &second[0] {
		t.Fatal("widths must be cached for the same result")
	}
	other := resultWith([]string{"c"}, []any{"a much longer value here"})
	if w := a.columnWidths(other); w[0] <= first[0] {
		t.Fatalf("new result must be measured again: %v vs %v", w[0], first[0])
	}
}

// 结果区字号变大后，LONG/bigint 的 19 位数字和日期时间必须整列放得下。
func TestResultWidthsFollowResultFont(t *testing.T) {
	a := newTestRoot()
	a.settings.FontPrefs.Result.Size = 15
	r := resultWith([]string{"created_at", "big"},
		[]any{time.Date(2026, 12, 15, 17, 45, 8, 0, time.UTC), int64(9_223_372_036_854_775_807)},
	)
	w := a.columnWidths(r)
	// 19 个半角字符在 15px 等宽字体下约 19×9 DIP；旧的固定 8 DIP/字符
	// 只留 152 DIP 文本宽，日期时间和 bigint 都会被省略成 …。
	need := float32(19*9 + cellPad)
	if w[0] < need || w[1] < need {
		t.Fatalf("datetime/bigint widths = %v, want >= %v", w[:2], need)
	}
}

// 改结果区字号要让缓存的列宽失效，否则表格仍按旧字号截断。
func TestResultWidthsInvalidateOnFontChange(t *testing.T) {
	a := newTestRoot()
	r := resultWith([]string{"v"}, []any{"2026-12-15 17:45:08"})
	a.settings.FontPrefs.Result.Size = 12
	small := a.columnWidths(r)[0]
	a.settings.FontPrefs.Result.Size = 18
	big := a.columnWidths(r)[0]
	if big <= small {
		t.Fatalf("widening the result font must widen columns: %v -> %v", small, big)
	}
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

func TestExportIconOpensDialog(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(resultWith([]string{"id"}, []any{int64(1)}), "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click(locales.ExportMenu()); err != nil {
		t.Fatalf("export icon button: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		locales.ExportDialogTitle(),
		locales.ExportFormat(),
		locales.ExportRows(),
		locales.ExportDelimiter(),
		locales.ExportQuote(),
		locales.ExportHeader(),
		locales.ExportRowLimit(),
		locales.ExportAction(),
	} {
		if !tt.HasText(want) {
			t.Fatalf("export dialog missing %q: %q", want, tt.Texts())
		}
	}
	if !a.exportState.Open {
		t.Fatal("export dialog must stay open")
	}
	if got := &a.exportState; got.Format.Get() != "csv" || got.Delimiter.Get() != "," || got.Quote.Get() != `"` || !got.Header.Get() || got.RowLimit.Get() != 0 || got.Selection {
		t.Fatalf("default export state: %+v", got)
	}
}

func TestExportDialogUsesSavedPrefsAndSelection(t *testing.T) {
	a := newTestRoot()
	a.settings.ExportPrefs = app.ExportPrefs{Format: "jsonl", Delimiter: ";", Quote: "'", Header: false, RowLimit: 25}
	a.openExportDialog()
	if got := &a.exportState; got.Format.Get() != "jsonl" || got.Delimiter.Get() != ";" || got.Quote.Get() != "'" || got.Header.Get() || got.RowLimit.Get() != 25 {
		t.Fatalf("saved prefs not applied: %+v", got)
	}
	a.openExportSelectionDialog([]int{0, 2}, []int{0, 1})
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText(locales.ExportSelectionDialogTitle()) || !tt.HasText(locales.ExportSelectionSummary(2, 2)) {
		t.Fatalf("selection dialog missing: %q", tt.Texts())
	}
	if !a.exportState.Selection || len(a.exportState.SelRows) != 2 || len(a.exportState.SelCols) != 2 {
		t.Fatalf("selection state: %+v", &a.exportState)
	}
}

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

func TestExportBusyIndicator(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"id"},
		Rows:    [][]any{{int64(1)}},
	}, "")
	a.exportState.Busy = true
	a.exportState.Full.Set(true)
	a.exportState.Format.Set("csv")
	a.exportState.Rows.Store(1234)
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("正在全量导出 CSV") || !tt.HasText("已写 1234 行") {
		t.Fatalf("busy export indicator missing: %q", tt.Texts())
	}

	a.setDialogFlag(&a.exportState.CloseConfirm, true)
	tt.Frame()
	if !tt.HasText("正在导出，确定退出？") || !tt.HasText("继续导出") || !tt.HasText("仍要退出") {
		t.Fatalf("close confirmation missing: %q", tt.Texts())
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

func TestExportDefaultName(t *testing.T) {
	now := time.Date(2026, 11, 18, 9, 10, 59, 0, time.Local)
	if got := exportDefaultName(now, ".json"); got != "20261118-0910.json" {
		t.Fatalf("json name: %q", got)
	}
	if got := exportDefaultName(now, ".sql"); got != "20261118-0910.sql" {
		t.Fatalf("sql name: %q", got)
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

func TestExportDialogConfirmPersistsPrefs(t *testing.T) {
	a := newRootWithStore(filepath.Join(t.TempDir(), "connections.json"))
	a.con.SetOutcome(resultWith([]string{"id"}, []any{int64(1)}), "")
	a.openExportDialog()
	st := &a.exportState
	st.Format.Set("jsonl")
	st.Delimiter.Set(";")
	st.Quote.Set("'")
	st.Header.Set(false)
	st.RowLimit.Set(40)
	a.confirmExportDialog()
	if st.Open {
		t.Fatal("confirm must close the dialog")
	}
	want := app.ExportPrefs{Format: "jsonl", Delimiter: ";", Quote: "'", Header: false, RowLimit: 40}
	if a.settings.ExportPrefs != want {
		t.Fatalf("in-memory prefs = %+v", a.settings.ExportPrefs)
	}
	got, warn := app.LoadExportPrefs(a.settings.ExportPrefsPath)
	if warn != "" || got != want {
		t.Fatalf("persisted prefs = %+v warn=%q", got, warn)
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

func TestResultViewCacheInvalidation(t *testing.T) {
	r := resultWith([]string{"v"}, []any{"a"}, []any{"b"})
	v := newResultView()
	v.setQuickFilter("a")
	if got := v.apply(r); !slices.Equal(got, []int{0}) {
		t.Fatalf("initial filter: %v", got)
	}
	// 翻页会原地替换 r.Rows（长度可能不变）；invalidate 后必须重算缓存。
	r.Rows[0][0] = "z"
	r.Rows[1][0] = "a"
	v.invalidate()
	if got := v.apply(r); !slices.Equal(got, []int{1}) {
		t.Fatalf("after in-place row replacement: %v", got)
	}
	// 修改过滤条件自身也要失效缓存。
	v.setQuickFilter("z")
	if got := v.apply(r); len(got) != 1 || got[0] != 0 {
		t.Fatalf("after quick filter change: %v", got)
	}
}

func TestResultViewSortMixedTypes(t *testing.T) {
	r := resultWith([]string{"v"},
		[]any{int64(2)},
		[]any{"10"},
		[]any{nil},
		[]any{int64(1)},
		[]any{[]byte("3")},
		[]any{"2"},
		[]any{time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)},
	)
	reference := func(desc bool) []int {
		out := make([]int, len(r.Rows))
		for i := range out {
			out[i] = i
		}
		sort.SliceStable(out, func(a, b int) bool {
			av, bv := r.Rows[out[a]][0], r.Rows[out[b]][0]
			if av == nil || bv == nil {
				if av == nil && bv == nil {
					return false
				}
				return av != nil
			}
			c := compareCells(av, bv)
			if c == 0 {
				return false
			}
			if desc {
				c = -c
			}
			return c < 0
		})
		return out
	}
	v := newResultView()
	for _, desc := range []bool{false, true} {
		v.sortBy(r, 0, desc)
		got, want := v.apply(r), reference(desc)
		if !slices.Equal(got, want) {
			t.Fatalf("mixed sort desc=%v: got %v want %v", desc, got, want)
		}
		if got[len(got)-1] != 2 {
			t.Fatalf("desc=%v: NULL must stay last: %v", desc, got)
		}
	}
}

func TestGridRowsOnlyChangeForAffectedRows(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"id", "name"},
		Rows:    [][]any{{int64(1), "alice"}, {int64(2), "bob"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	for range 3 {
		tt.Frame()
	}
	a.syncGridTable()
	before := append([]gridRow(nil), a.grid.rowsBuf...)
	made := tt.Stats().Made
	// 无变化的同步不应通知行信号，也不能重挂任何行。
	a.syncGridTable()
	tt.Frame()
	if got := tt.Stats().Made; got != made {
		t.Fatalf("no-op sync rebuilt rows: nodes %d -> %d", made, got)
	}
	// 只改第一行的某格：只有该行的 row 结构变化，第二行保持相等。
	a.editSet().SetCell(0, 1, "alice2")
	a.resultChanged()
	tt.Frame()
	after := append([]gridRow(nil), a.grid.rowsBuf...)
	if after[0] == before[0] {
		t.Fatalf("edited row must get a new revision: %+v", after[0])
	}
	if after[1] != before[1] {
		t.Fatalf("untouched row must keep its row identity: before=%+v after=%+v", before[1], after[1])
	}
	if !tt.HasText("alice2") {
		t.Fatalf("edited cell not rendered: %q", tt.Texts())
	}
	// 整表清空改动会推进 epoch，所有行都应刷新。
	a.editSet().Clear()
	a.resultChanged()
	tt.Frame()
	cleared := a.grid.rowsBuf
	for i := range cleared {
		if cleared[i].Epoch == after[i].Epoch {
			t.Fatalf("row %d epoch did not change on Clear: %+v", i, cleared[i])
		}
	}
}

func TestResultViewQuickFilterPrefixReuse(t *testing.T) {
	r := resultWith([]string{"v"},
		[]any{"abc"}, []any{"xab"}, []any{"Abc"}, []any{"zzz"}, []any{nil}, []any{int64(123)},
	)
	reference := func(quick string) []int {
		w := newResultView()
		w.setQuickFilter(quick)
		return w.apply(r)
	}
	v := newResultView()
	for _, q := range []string{"a", "ab", "abc", "ab", "a", "12", "123", "zz", ""} {
		v.setQuickFilter(q)
		got := v.apply(r)
		want := reference(q)
		if !slices.Equal(got, want) {
			t.Fatalf("quick filter %q: got %v want %v", q, got, want)
		}
	}
	// 排序变化可以复用快速过滤命中集合，且不破坏后续前缀延长。
	v.setQuickFilter("a")
	if got := v.apply(r); len(got) != 3 {
		t.Fatalf("filter a: %v", got)
	}
	v.sortBy(r, 0, true)
	if got := v.apply(r); len(got) != 3 {
		t.Fatalf("filtered+sorted: %v", got)
	}
	v.setQuickFilter("ab")
	wantSorted := []int{1, 0, 2} // 快速过滤沿用当前降序排序
	if got := v.apply(r); !slices.Equal(got, wantSorted) {
		t.Fatalf("prefix after sort: got %v want %v", got, wantSorted)
	}
}

func TestFilterMatchesLegacyLowercaseSemantics(t *testing.T) {
	cases := []struct {
		s, needle string
	}{
		{"hello world", "lo w"},
		{"HELLO", "hello"},
		{"Value-123", "value"},
		{"abc", "zzz"},
		{"", "a"},
		{"Kelvin", "k"}, // Kelvin 符号小写映射到 ASCII k
		{"İstanbul", "i"},
		{"中文Abc", "abc"},
		{"line\nbreak", "e\nb"},
	}
	for _, c := range cases {
		want := strings.Contains(strings.ToLower(c.s), c.needle)
		if got := containsLower(c.s, c.needle); got != want {
			t.Errorf("containsLower(%q, %q) = %v, want %v", c.s, c.needle, got, want)
		}
	}
	// 过滤常见类型与旧 cellString+ToLower 结果一致。
	row := []any{nil, int64(-42), uint(7), true, false, "Alice", []byte("Bob"), 3.5}
	needles := []string{"null", "-4", "7", "true", "false", "ali", "bo", "3.5", "zz"}
	for _, needle := range needles {
		want := false
		for _, cell := range row {
			if strings.Contains(strings.ToLower(cellString(cell)), needle) {
				want = true
				break
			}
		}
		if got := matchesFilters(row, nil, needle); got != want {
			t.Fatalf("quick filter %q = %v, want %v", needle, got, want)
		}
	}
}

func TestResultGridVirtualizesWideColumns(t *testing.T) {
	a := newTestRoot()
	cols := make([]string, 40)
	row := make([]any, 40)
	for i := range cols {
		cols[i] = fmt.Sprintf("column_%02d", i)
		row[i] = fmt.Sprintf("v%02d", i)
	}
	a.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: cols, Rows: [][]any{row}}, "")
	tt := newRootTester(t, a, 1200, 800)
	for range 3 {
		tt.Frame()
	}
	if tt.HasText("v39") {
		t.Fatal("far column cell must not be built before horizontal scroll")
	}
	cell, ok := tt.Find("v00")
	if !ok {
		t.Fatalf("first cell missing: %q", tt.Texts())
	}
	tt.Scroll(cell.X+5, cell.Y+2, 5000, 0)
	for range 3 {
		tt.Frame()
	}
	if !tt.HasText("v39") {
		t.Fatalf("far column cell must appear after horizontal scroll: %q", tt.Texts())
	}
}

func TestResultWidthsMatchReference(t *testing.T) {
	ref := func(r *engine.QueryResult) []float32 {
		out := make([]float32, len(r.Columns))
		for i := range r.Columns {
			units := displayWidth(r.Columns[i])
			for _, row := range r.Rows {
				if i >= len(row) {
					continue
				}
				if u := displayWidth(cutRunes(cellTextDisplay(row[i]), 128)); u > units {
					units = u
				}
			}
			w := float32(units*charWidth + cellPad)
			out[i] = min(max(w, minColumnWidth), maxColumnWidth)
		}
		return out
	}
	cases := []*engine.QueryResult{
		resultWith([]string{"id", "name"}, []any{int64(1), "短"}, []any{int64(2), "一个比较长的名字"}),
		resultWith([]string{"memo"}, []any{strings.Repeat("长", 200)}, []any{strings.Repeat("x", 1000)}),
		resultWith([]string{"wideheader" + strings.Repeat("h", 300)}, []any{"x"}),
		resultWith([]string{"b"}, []any{[]byte("abcdef")}, []any{[]byte{0xff, 0xfe}}, []any{nil}),
		resultWith([]string{""}, []any{""}, []any{""}),
		resultWith([]string{"emoji"}, []any{strings.Repeat("😀", 130)}),
		resultWith([]string{"multi"}, []any{"短", ""}, []any{"一个比较长的名字", strings.Repeat("z", 140)}),
		resultWith([]string{"numbers", "u", "f"},
			[]any{int64(-9223372036854775808), uint64(18446744073709551615), 1.5},
			[]any{int64(7), uint64(0), float64(1e20)},
			[]any{int(-12), uint8(255), float32(0.125)}),
		resultWith([]string{"bool", "nil", "ctrl"},
			[]any{true, nil, "a\tb\x00c"},
			[]any{false, nil, "a\x7fb"},
			[]any{true, nil, "a\x01b"}),
		resultWith([]string{"t", "tmillis", "told"},
			[]any{
				time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
				time.Date(2026, 1, 2, 3, 4, 5, 123_000_000, time.UTC),
				time.Date(12345, 1, 2, 3, 4, 5, 0, time.UTC),
			}),
	}
	for ci, r := range cases {
		got, want := resultWidths(r, charWidth), ref(r)
		if !slices.Equal(got, want) {
			t.Fatalf("case %d widths = %v, want %v", ci, got, want)
		}
	}
}
