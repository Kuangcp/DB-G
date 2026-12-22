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

func TestKeyHexDump(t *testing.T) {
	got := keyHexDump([]byte("A\x00bc"))
	want := "00000000  41 00 62 63                                      |A.bc|\n"
	if got != want {
		t.Fatalf("keyHexDump = %q, want %q", got, want)
	}
}

// 内容区右上角的格式下拉：默认文本，可切 JSON（含转义 JSON）、二进制、XML；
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
