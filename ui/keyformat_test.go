package ui

import (
	"strings"
	"testing"
	"time"

	"db-g/engine"
	"db-g/locales"
)

func TestKeyPrettyJSON(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"name":"a"}`, "{\n  \"name\": \"a\"\n}"},
		{`{ "name" : "a" }`, "{\n  \"name\": \"a\"\n}"},
		// 被转义的 JSON：{\"name\":\"a\"}
		{`{\"name\":\"a\"}`, "{\n  \"name\": \"a\"\n}"},
		// 双重编码：字符串里再套一层 JSON。
		{`"{\"name\":\"a\"}"`, "{\n  \"name\": \"a\"\n}"},
		{`[1,2,{"ok":true}]`, "[\n  1,\n  2,\n  {\n    \"ok\": true\n  }\n]"},
		// UseNumber：大整数不能变成浮点科学计数法。
		{`{"id":18446744073709551615}`, "{\n  \"id\": 18446744073709551615\n}"},
		// 保留对象键顺序（json.MarshalIndent 会按字母排序）。
		{`{"b":1,"a":2}`, "{\n  \"b\": 1,\n  \"a\": 2\n}"},
		// 不把 <>& 转义成 \u003c 等。
		{`{"h":"<b>&"}`, "{\n  \"h\": \"<b>&\"\n}"},
		{`{}`, "{}"},
		{`[]`, "[]"},
		{`{"a":{}}`, "{\n  \"a\": {}\n}"},
		{`"plain"`, `"plain"`},
	}
	for _, c := range cases {
		got, ok := keyPrettyJSON(c.in)
		if !ok || got != c.want {
			t.Fatalf("keyPrettyJSON(%q) = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
	for _, in := range []string{"hello", `{"a":}`, "", "  "} {
		if got, ok := keyPrettyJSON(in); ok {
			t.Fatalf("keyPrettyJSON(%q) should fail, got %q", in, got)
		}
	}
}

func TestKeyPrettyXML(t *testing.T) {
	cases := []struct{ in, want string }{
		{`<a><b>1</b><c/></a>`, "<a>\n  <b>1</b>\n  <c></c>\n</a>"},
		// 原有缩进 / 空白文本节点不会叠加成空行。
		{"<a>\n  <b>x</b>\n</a>", "<a>\n  <b>x</b>\n</a>"},
		{`<a x="1">t</a>`, `<a x="1">t</a>`},
	}
	for _, c := range cases {
		got, ok := keyPrettyXML(c.in)
		if !ok || got != c.want {
			t.Fatalf("keyPrettyXML(%q) = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
	for _, in := range []string{"hello", "<a><b></a>", ""} {
		if got, ok := keyPrettyXML(in); ok {
			t.Fatalf("keyPrettyXML(%q) should fail, got %q", in, got)
		}
	}
}

func TestCellFormatDisplay(t *testing.T) {
	cases := []struct {
		v      any
		format string
		want   string
	}{
		// 文本模式与结果表格一致：控制字符转义。
		{"a\nb", keyFormatText, `a\nb`},
		// 转义 JSON 在单元格里压成紧凑单行，键顺序不变。
		{`{\"b\":1,\"a\":2}`, keyFormatJSON, `{"b":1,"a":2}`},
		{`{"id":18446744073709551615}`, keyFormatJSON, `{"id":18446744073709551615}`},
		// XML 压成一行。
		{`<a><b>1</b></a>`, keyFormatXML, `<a><b>1</b></a>`},
		// 二进制：前 16 字节 hex。
		{[]byte("A\x00bc"), keyFormatBinary, "41 00 62 63"},
		{[]byte(strings.Repeat("x", 20)), keyFormatBinary, "78 78 78 78 78 78 78 78 78 78 78 78 78 78 78 78 …"},
		// Markdown 在表格单元格里保持源文本。
		{"# Title", keyFormatMarkdown, "# Title"},
		// 解析失败回退文本。
		{"hello", keyFormatJSON, "hello"},
		{"hello", keyFormatXML, "hello"},
		{int64(42), keyFormatJSON, "42"},
	}
	for _, c := range cases {
		if got := cellFormatDisplay(c.v, c.format); got != c.want {
			t.Fatalf("cellFormatDisplay(%v, %s) = %q, want %q", c.v, c.format, got, c.want)
		}
	}
}

func TestKeyHexDump(t *testing.T) {
	got := keyHexDump([]byte("A\x00bc"))
	want := "00000000  41 00 62 63                                      |A.bc|\n"
	if got != want {
		t.Fatalf("keyHexDump = %q, want %q", got, want)
	}
}

// 内容区右上角的格式下拉：默认文本，可切 JSON（含转义 JSON）、二进制、XML；
// 集合类键沿用同一个格式下拉：单元格预览按格式渲染，双击单元格的查看器
// 继承当前格式（可直接按 JSON 树看转义 JSON），查看器里还能再切。
func TestKeyHashFormatAndCellViewer(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{{
		Type: "hash", Columns: []string{"field", "value"}, Done: true, TTL: time.Minute,
		Rows: [][]any{{"cfg", `{\"name\":\"a\",\"n\":1}`}, {"plain", "hello"}},
	}}}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	a.openDBTab(p, "db0")
	a.openKeyTab(p, "db0", "h")
	tt := newRootTester(t, a, 1000, 650)
	tt.Frame()
	tt.Frame()

	// 默认文本：转义 JSON 原样显示。
	if !tt.HasText(`{\"name\":\"a\",\"n\":1}`) {
		t.Fatalf("default text cell missing: %v", tt.Texts())
	}

	// 键详情头的下拉切到 JSON：单元格变紧凑单行。
	if err := tt.Click(locales.KeyViewFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("JSON"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(`{"name":"a","n":1}`) {
		t.Fatalf("json cell missing: %v", tt.Texts())
	}

	// 双击单元格：查看器继承 JSON 格式并按树展示。
	rect, ok := tt.Find(`{"name":"a","n":1}`)
	if !ok {
		t.Fatalf("json cell rect missing: %v", tt.Texts())
	}
	tt.ClickAt(rect.X+2, rect.Y+2)
	tt.ClickAt(rect.X+2, rect.Y+2)
	tt.Frame()
	tt.Frame()
	if !a.cellView.Open || a.cellView.Format != keyFormatJSON || !a.cellView.JSONOK {
		t.Fatalf("cell viewer = open=%v format=%q json=%v", a.cellView.Open, a.cellView.Format, a.cellView.JSONOK)
	}

	// 查看器里切到二进制：正文变 hex dump，并保留窗口尺寸。
	w, h := a.cellView.ModalW, a.cellView.ModalH
	if err := tt.Click(locales.CellFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.KeyFormatBinary()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.cellView.Format != keyFormatBinary || a.cellView.JSONOK {
		t.Fatalf("viewer format = %q json=%v", a.cellView.Format, a.cellView.JSONOK)
	}
	if !strings.HasPrefix(a.cellView.Text, "00000000  7b 5c 22") {
		t.Fatalf("binary dump = %q", a.cellView.Text)
	}
	if a.cellView.ModalW != w || a.cellView.ModalH != h {
		t.Fatalf("format switch resized the viewer: %vx%v -> %vx%v", w, h, a.cellView.ModalW, a.cellView.ModalH)
	}

	// 关掉查看器，键详情切回文本：缓存要失效，单元格恢复原文。
	a.setDialogFlag(&a.cellView.Open, false)
	if err := tt.Click(locales.KeyViewFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.KeyFormatText()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(`{\"name\":\"a\",\"n\":1}`) {
		t.Fatalf("text cell not restored after format switch: %v", tt.Texts())
	}
}

// 解析失败回退文本并提示，只影响展示。
func TestKeyStringFormatSwitch(t *testing.T) {
	raw := `{\"name\":\"a\"}`
	sess := &fakeKeySession{values: []engine.KeyValue{{
		Type: "string", Columns: []string{"value"}, Rows: [][]any{{raw}}, Done: true, TTL: time.Minute,
	}}}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	a.openDBTab(p, "db0")
	a.openKeyTab(p, "db0", "k")
	tt := newRootTester(t, a, 1000, 650)
	tt.Frame()
	tt.Frame()
	tb := a.activeKeyTab()
	if tb == nil || tb.stringView == nil {
		t.Fatal("string view missing")
	}
	if got := tb.stringView.Buffer.String(); got != raw {
		t.Fatalf("default format = %q, want raw text %q", got, raw)
	}
	if !tt.HasText(locales.KeyViewFormat()) {
		t.Fatalf("format selector missing: %v", tt.Texts())
	}

	// 转义 JSON → JSON 缩进 + 高亮。
	if err := tt.Click(locales.KeyViewFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("JSON"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := "{\n  \"name\": \"a\"\n}"
	if got := tb.stringView.Buffer.String(); got != want {
		t.Fatalf("json format = %q, want %q", got, want)
	}
	if lang := tb.stringView.Buffer.Language(); lang == nil || lang.Name != "JSON" {
		t.Fatalf("json highlighting = %+v", lang)
	}

	// 二进制 → hex dump。
	if err := tt.Click(locales.KeyViewFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.KeyFormatBinary()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	dump := tb.stringView.Buffer.String()
	if !strings.HasPrefix(dump, "00000000  7b 5c 22 6e 61 6d 65 5c  22 3a") || !strings.Contains(dump, `|{\"name\":\"a\"}|`) {
		t.Fatalf("binary format = %q", dump)
	}

	// Markdown → 源文本 + Markdown 高亮。
	if err := tt.Click(locales.KeyViewFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Markdown"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tb.stringView.Buffer.String(); got != raw {
		t.Fatalf("markdown format = %q, want raw %q", got, raw)
	}
	if lang := tb.stringView.Buffer.Language(); lang == nil || lang.Name != "Markdown" {
		t.Fatalf("markdown highlighting = %+v", lang)
	}

	// 非法 XML → 回退文本 + 提示。
	if err := tt.Click(locales.KeyViewFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("XML"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tb.stringView.Buffer.String(); got != raw {
		t.Fatalf("invalid xml must fall back to text: %q", got)
	}
	if !tt.HasText(locales.KeyFormatXMLInvalid()) {
		t.Fatalf("invalid xml hint missing: %v", tt.Texts())
	}
	if tb.viewMode.Peek() != keyFormatXML {
		t.Fatalf("view mode = %q", tb.viewMode.Peek())
	}
}

// 结果单元格查看器支持 Markdown：渲染成排版后的内容，复制仍取源文本。
func TestCellViewerMarkdown(t *testing.T) {
	raw := "# Release Notes\n\n- **fixed** crash\n- added `markdown` preview\n\n```go\nfunc main() {}\n```\n"
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"notes"},
		Rows:    [][]any{{raw}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	if !tt.HasText(raw) {
		t.Fatalf("default text format should show source: %q", tt.Texts())
	}

	if err := tt.Click(locales.CellFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Markdown"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.cellView.Format != keyFormatMarkdown || a.cellView.JSONOK {
		t.Fatalf("viewer format = %q json=%v", a.cellView.Format, a.cellView.JSONOK)
	}
	if a.cellView.Text != raw {
		t.Fatalf("markdown source changed: %q", a.cellView.Text)
	}
	if !tt.HasExactText("Release Notes") || !tt.HasExactText("fixed crash") ||
		!tt.HasExactText("added markdown preview") || !tt.HasExactText("func main() {}") {
		t.Fatalf("markdown not rendered: %q", tt.Texts())
	}
	if tt.HasExactText("# Release Notes") {
		t.Fatalf("markdown source markers should not show in rendered view: %q", tt.Texts())
	}
	if err := tt.Click(locales.JsonCopyRaw()); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != raw {
		t.Fatalf("copy markdown source = %q, want %q", got, raw)
	}

	// 切回文本：恢复原始 Markdown 源文本。
	if err := tt.Click(locales.CellFormat()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.KeyFormatText()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.cellView.Format != keyFormatText || !tt.HasExactText(raw) {
		t.Fatalf("text format not restored: format=%q texts=%q", a.cellView.Format, tt.Texts())
	}
}
