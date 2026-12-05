package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// chooseConnMore 打开右上角「更多操作」菜单并选中一项。
func chooseConnMore(t *testing.T, tt *ui.Tester, item string) {
	t.Helper()
	if err := tt.Click(locales.ConnFormMore()); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(item); err != nil {
		t.Fatal(err)
	}
}

// 导出完整配置 -> 改乱表单 -> 导入还原；ID 属于当前连接，导入不覆盖。
func TestConnFormExportImportRoundTrip(t *testing.T) {
	a, tt := openConnModal(t)
	a.connForm.ID = "local-id"
	a.connForm.Kind = "postgres"
	a.connForm.Name, a.connForm.Host, a.connForm.Port = "分享库", "db.example", "5433"
	a.connForm.User, a.connForm.Pass, a.connForm.DB = "u", "p@ss", "app"
	a.connForm.Params = "sslmode=require"
	a.connForm.TLS, a.connForm.TLSCA, a.connForm.TLSInsecure = true, "/etc/ca.pem", true
	a.connForm.Timeout = "12"
	a.connForm.Guard, a.connForm.AIStrict = true, true
	a.connForm.Tags = []connTagDraft{{label: "prod", color: "red"}}
	tt.Frame()
	chooseConnMore(t, tt, locales.ConnFormExport())
	tt.Frame()
	raw := tt.Clipboard()
	if _, err := app.ParseConnProfileExport(raw); err != nil {
		t.Fatalf("剪贴板不是可解析的分享配置: %v\n%s", err, raw)
	}

	a.connForm.Kind, a.connForm.Name, a.connForm.Host, a.connForm.Pass = "mysql", "改坏了", "x", "x"
	a.connForm.Tags = nil
	tt.Frame()
	chooseConnMore(t, tt, locales.ConnFormImport())
	tt.Frame()
	if a.connForm.Name != "分享库" || a.connForm.Kind != "postgres" || a.connForm.Host != "db.example" ||
		a.connForm.Port != "5433" || a.connForm.User != "u" || a.connForm.Pass != "p@ss" ||
		a.connForm.DB != "app" || a.connForm.Params != "sslmode=require" || !a.connForm.TLS ||
		a.connForm.TLSCA != "/etc/ca.pem" || !a.connForm.TLSInsecure || a.connForm.Timeout != "12" ||
		!a.connForm.Guard || !a.connForm.AIStrict {
		t.Fatalf("导入未还原字段: %+v", a.connForm)
	}
	if len(a.connForm.Tags) != 1 || a.connForm.Tags[0].label != "prod" {
		t.Fatalf("导入未还原标签: %+v", a.connForm.Tags)
	}
	if a.connForm.ID != "local-id" {
		t.Fatalf("导入不应改动当前连接 ID: %q", a.connForm.ID)
	}
	if a.connForm.TestErr || a.connForm.TestMsg != locales.ConnFormImported() {
		t.Fatalf("导入反馈: msg=%q err=%v", a.connForm.TestMsg, a.connForm.TestErr)
	}
}

// 剪贴板不是分享配置时只提示，不覆盖已填字段。
func TestConnFormImportInvalidKeepsFields(t *testing.T) {
	a, tt := openConnModal(t)
	a.connForm.Kind, a.connForm.Host = "postgres", "keep.example"
	tt.Frame()
	tt.SetClipboard("hello")
	chooseConnMore(t, tt, locales.ConnFormImport())
	tt.Frame()
	if a.connForm.Kind != "postgres" || a.connForm.Host != "keep.example" {
		t.Fatalf("失败不应改表单: kind=%q host=%q", a.connForm.Kind, a.connForm.Host)
	}
	if !a.connForm.TestErr || a.connForm.TestMsg != locales.ConnFormImportInvalid() {
		t.Fatalf("导入失败反馈: msg=%q err=%v", a.connForm.TestMsg, a.connForm.TestErr)
	}
}

// 复制/导出/导入收在右上角「更多操作」菜单里，底栏不再常驻一排同权重按钮。
func TestConnFormMoreMenuHoldsAuxActions(t *testing.T) {
	_, tt := openConnModal(t)
	aux := []string{
		locales.ConnFormCopy(),
		locales.ConnFormExport(),
		locales.ConnFormImport(),
	}
	for _, name := range aux {
		if tt.HasText(name) {
			t.Fatalf("%q 不应常驻表单: %v", name, tt.Texts())
		}
	}
	if err := tt.Click(locales.ConnFormMore()); err != nil {
		t.Fatalf("找不到「更多操作」: %v", tt.Texts())
	}
	want := strings.Join([]string{aux[0], aux[1], "-", aux[2]}, "|")
	if got := strings.Join(tt.Menu(), "|"); got != want {
		t.Fatalf("菜单 = %q, want %q", got, want)
	}
}

// 「解析URL」是高频动作：常驻底栏，紧挨「测试」右侧。
func TestConnFormParseURLBesideTest(t *testing.T) {
	_, tt := openConnModal(t)
	test, ok := tt.Find(locales.ConnFormTest())
	if !ok {
		t.Fatalf("找不到「测试」: %v", tt.Texts())
	}
	parse, ok := tt.Find(locales.ConnFormURLParseClipboard())
	if !ok {
		t.Fatalf("找不到「解析URL」: %v", tt.Texts())
	}
	if parse.Y != test.Y {
		t.Fatalf("解析URL 应与 测试 同一行: test.y=%v parse.y=%v", test.Y, parse.Y)
	}
	if parse.X < test.X+test.W {
		t.Fatalf("解析URL 应在 测试 右侧: test=[%v,%v] parse.x=%v", test.X, test.X+test.W, parse.X)
	}
}
