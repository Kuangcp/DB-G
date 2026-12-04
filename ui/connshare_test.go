package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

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
	if err := tt.Click(locales.ConnFormExport()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	raw := tt.Clipboard()
	if _, err := app.ParseConnProfileExport(raw); err != nil {
		t.Fatalf("剪贴板不是可解析的分享配置: %v\n%s", err, raw)
	}

	a.connForm.Kind, a.connForm.Name, a.connForm.Host, a.connForm.Pass = "mysql", "改坏了", "x", "x"
	a.connForm.Tags = nil
	tt.Frame()
	if err := tt.Click(locales.ConnFormImport()); err != nil {
		t.Fatal(err)
	}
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
	if err := tt.Click(locales.ConnFormImport()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "postgres" || a.connForm.Host != "keep.example" {
		t.Fatalf("失败不应改表单: kind=%q host=%q", a.connForm.Kind, a.connForm.Host)
	}
	if !a.connForm.TestErr || a.connForm.TestMsg != locales.ConnFormImportInvalid() {
		t.Fatalf("导入失败反馈: msg=%q err=%v", a.connForm.TestMsg, a.connForm.TestErr)
	}
}

// 按钮顺序：「复制」|「导出」「DB-G导入」「URL导入」。
func TestConnFormExportImportButtonsRightOfURL(t *testing.T) {
	_, tt := openConnModal(t)
	copyRect, ok := tt.Find(locales.ConnFormCopy())
	if !ok {
		t.Fatalf("找不到复制按钮: %v", tt.Texts())
	}
	urlRect, ok := tt.Find(locales.ConnFormURLParseClipboard())
	if !ok {
		t.Fatalf("找不到 URL 导入按钮: %v", tt.Texts())
	}
	expRect, ok := tt.Find(locales.ConnFormExport())
	if !ok {
		t.Fatalf("找不到导出按钮: %v", tt.Texts())
	}
	impRect, ok := tt.Find(locales.ConnFormImport())
	if !ok {
		t.Fatalf("找不到导入按钮: %v", tt.Texts())
	}
	for _, r := range []ui.Rect{urlRect, expRect, impRect} {
		if dy := r.Y - copyRect.Y; dy < -2 || dy > 2 {
			t.Fatalf("按钮应同一行: copy.y=%v button.y=%v", copyRect.Y, r.Y)
		}
	}
	if expRect.X < copyRect.X+copyRect.W {
		t.Fatalf("导出应在复制右侧: copy=[%v,%v] export.x=%v",
			copyRect.X, copyRect.X+copyRect.W, expRect.X)
	}
	if impRect.X < expRect.X+expRect.W {
		t.Fatalf("DB-G导入应在导出右侧: export=[%v,%v] import.x=%v",
			expRect.X, expRect.X+expRect.W, impRect.X)
	}
	if urlRect.X < impRect.X+impRect.W {
		t.Fatalf("URL导入应在 DB-G导入右侧: import=[%v,%v] url.x=%v",
			impRect.X, impRect.X+impRect.W, urlRect.X)
	}
}
