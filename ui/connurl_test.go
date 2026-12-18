package ui

import (
	"testing"

	"db-g/locales"
)

// URL 导入：解析后切换类型、填端口/协议/参数，名称空缺时用库名。
func TestConnFormURLImportMySQL(t *testing.T) {
	a, tt := openConnModal(t)
	tt.SetClipboard("jdbc:mysql://root:pw@db.local:3307/app?useSSL=false")
	if err := tt.Click(locales.ConnFormURLParseClipboard()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "mysql" || a.connForm.Host.Get() != "db.local" || a.connForm.Port.Get() != "3307" ||
		a.connForm.User.Get() != "root" || a.connForm.Pass.Get() != "pw" || a.connForm.DB.Get() != "app" ||
		a.connForm.Params.Get() != "useSSL=false" {
		t.Fatalf("导入字段: kind=%q host=%q port=%q user=%q pass=%q db=%q params=%q",
			a.connForm.Kind, a.connForm.Host.Get(), a.connForm.Port.Get(), a.connForm.User.Get(), a.connForm.Pass.Get(), a.connForm.DB.Get(), a.connForm.Params.Get())
	}
	if a.connForm.Name.Get() != "app" {
		t.Fatalf("空名称应建议为库名: %q", a.connForm.Name.Get())
	}
	if a.connForm.URL != "" {
		t.Fatalf("导入后应清空含密码的 URL: %q", a.connForm.URL)
	}
}

func TestConnFormURLImportClickHouse(t *testing.T) {
	a, tt := openConnModal(t)
	tt.SetClipboard("jdbc:clickhouse:https://ch.example/analytics?compress=0")
	if err := tt.Click(locales.ConnFormURLParseClipboard()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "clickhouse" || a.connProto != 2 || a.connForm.Port.Get() != "8443" ||
		a.connForm.DB.Get() != "analytics" || a.connForm.Params.Get() != "compress=0" {
		t.Fatalf("ClickHouse 导入: kind=%q proto=%d port=%q db=%q params=%q",
			a.connForm.Kind, a.connProto, a.connForm.Port.Get(), a.connForm.DB.Get(), a.connForm.Params.Get())
	}
}

func TestConnFormURLImportSQLite(t *testing.T) {
	a, tt := openConnModal(t)
	tt.SetClipboard("jdbc:sqlite:/tmp/app.db")
	if err := tt.Click(locales.ConnFormURLParseClipboard()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "sqlite" || a.connForm.Path.Get() != "/tmp/app.db" ||
		a.connForm.Host.Get() != "" || a.connForm.Port.Get() != "" {
		t.Fatalf("SQLite 导入: kind=%q path=%q host=%q port=%q",
			a.connForm.Kind, a.connForm.Path.Get(), a.connForm.Host.Get(), a.connForm.Port.Get())
	}
}

// 解析失败只提示，不覆盖已经填好的字段。
func TestConnFormURLImportFailureKeepsFields(t *testing.T) {
	a, tt := openConnModal(t)
	a.connForm.Kind = "postgres"
	a.connForm.Host.Set("keep.example")
	// 直接改表单字段后先重排一帧：按钮在底栏，点击坐标取自上一帧布局。
	tt.Frame()
	tt.SetClipboard("jdbc:oracle:thin:@host:1521:xe")
	if err := tt.Click(locales.ConnFormURLParseClipboard()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "postgres" || a.connForm.Host.Get() != "keep.example" {
		t.Fatalf("失败不应改表单: kind=%q host=%q", a.connForm.Kind, a.connForm.Host.Get())
	}
	if a.connForm.URLErr == "" {
		t.Fatal("应显示导入错误")
	}
}
