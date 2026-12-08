package ui

import (
	"strings"
	"testing"

	"db-g/app"
	"db-g/locales"
)

// chooseConnMore 打开右上角「更多操作」菜单并选中一项。
func chooseConnMore(t *testing.T, tt *testRootTester, item string) {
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
	a.connForm.Name.Set("分享库")
	a.connForm.Host.Set("db.example")
	a.connForm.Port.Set("5433")
	a.connForm.User.Set("u")
	a.connForm.Pass.Set("p@ss")
	a.connForm.DB.Set("app")
	a.connForm.Params.Set("sslmode=require")
	a.connForm.TLS.Set(true)
	a.connForm.TLSCA.Set("/etc/ca.pem")
	a.connForm.TLSInsecure.Set(true)
	a.connForm.Timeout.Set("12")
	a.connForm.Guard.Set(true)
	a.connForm.AIStrict.Set(true)
	a.connForm.Tags = []connTagDraft{{label: "prod", color: "red"}}
	tt.Frame()
	chooseConnMore(t, tt, locales.ConnFormExport())
	tt.Frame()
	raw := tt.Clipboard()
	if _, err := app.ParseConnProfileExport(raw); err != nil {
		t.Fatalf("剪贴板不是可解析的分享配置: %v\n%s", err, raw)
	}

	a.connForm.Kind = "mysql"
	a.connForm.Name.Set("改坏了")
	a.connForm.Host.Set("x")
	a.connForm.Pass.Set("x")
	a.connForm.Tags = nil
	tt.Frame()
	chooseConnMore(t, tt, locales.ConnFormImport())
	tt.Frame()
	if a.connForm.Name.Get() != "分享库" || a.connForm.Kind != "postgres" || a.connForm.Host.Get() != "db.example" ||
		a.connForm.Port.Get() != "5433" || a.connForm.User.Get() != "u" || a.connForm.Pass.Get() != "p@ss" ||
		a.connForm.DB.Get() != "app" || a.connForm.Params.Get() != "sslmode=require" || !a.connForm.TLS.Get() ||
		a.connForm.TLSCA.Get() != "/etc/ca.pem" || !a.connForm.TLSInsecure.Get() || a.connForm.Timeout.Get() != "12" ||
		!a.connForm.Guard.Get() || !a.connForm.AIStrict.Get() {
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
	a.connForm.Kind = "postgres"
	a.connForm.Host.Set("keep.example")
	tt.Frame()
	tt.SetClipboard("hello")
	chooseConnMore(t, tt, locales.ConnFormImport())
	tt.Frame()
	if a.connForm.Kind != "postgres" || a.connForm.Host.Get() != "keep.example" {
		t.Fatalf("失败不应改表单: kind=%q host=%q", a.connForm.Kind, a.connForm.Host.Get())
	}
	if !a.connForm.TestErr || a.connForm.TestMsg != locales.ConnFormImportInvalid() {
		t.Fatalf("导入失败反馈: msg=%q err=%v", a.connForm.TestMsg, a.connForm.TestErr)
	}
}

// 导出/导入收在右上角「更多操作」菜单里，底栏不再常驻一排同权重按钮。
func TestConnFormMoreMenuHoldsAuxActions(t *testing.T) {
	_, tt := openConnModal(t)
	for _, name := range []string{locales.ConnFormExport(), locales.ConnFormImport()} {
		if tt.HasText(name) {
			t.Fatalf("%q 不应常驻表单: %v", name, tt.Texts())
		}
	}
	if err := tt.Click(locales.ConnFormMore()); err != nil {
		t.Fatalf("找不到「更多操作」: %v", tt.Texts())
	}
	want := strings.Join([]string{locales.ConnFormExport(), "-", locales.ConnFormImport()}, "|")
	if got := strings.Join(tt.Menu(), "|"); got != want {
		t.Fatalf("菜单 = %q, want %q", got, want)
	}
}

// 「解析URL」是高频动作：常驻底栏左侧，「测试/保存」成组贴在右侧。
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
	if parse.X+parse.W > test.X {
		t.Fatalf("解析URL 应在 测试 左侧: parse=[%v,%v] test.x=%v", parse.X, parse.X+parse.W, test.X)
	}
}
