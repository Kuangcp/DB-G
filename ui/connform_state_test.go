package ui

import (
	"testing"

	"db-g/engine"
	"db-g/locales"
)

// 新建/编辑连接的表单状态收进 connForm，不再散落在 root 的 connForm* 字段上。
func TestConnFormStateIsGrouped(t *testing.T) {
	a := newRoot("")
	a.openNewConnForm("folder-1")
	if !a.connForm.Open {
		t.Fatal("form must be open")
	}
	if a.connForm.Kind != "sqlite" || a.connForm.Folder.Get() != "folder-1" {
		t.Fatalf("kind/folder = %q/%q", a.connForm.Kind, a.connForm.Folder.Get())
	}
	a.connForm.Name.Set("本地库")
	a.connForm.Path.Set("/tmp/a.db")
	if p, err := a.connFormProfile(); err != nil || p.Name != "本地库" || p.Path != "/tmp/a.db" {
		t.Fatalf("profile = %+v err=%v", p, err)
	}
}

// 插件 kind 走 LocalFile 元数据时，连接弹窗应显示文件路径与可选连接参数，
// 而不是主机/端口/用户名/库名；保存时参数要带进档案。
func TestConnFormPluginLocalFile(t *testing.T) {
	const kind = "test-ui-plugin"
	if err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "Plugin Local", Order: 900, LocalFile: true, DSNOptions: true, NoDatabase: true,
	}, func(engine.Profile) (engine.Session, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal(kind) })

	a := newConsoleRoot(t)
	a.openNewConnForm("")
	a.switchConnKind(kind)
	a.connForm.Name.Set("插件库")
	a.connForm.Path.Set("")

	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if !tt.HasText("Plugin Local") {
		t.Fatal("plugin label missing from connection form")
	}
	if !tt.HasText(locales.ConnFormBrowse()) || !tt.HasText(locales.ConnFormNewFile()) {
		t.Fatal("local-file plugin must show browse/new buttons")
	}
	if tt.HasText(locales.ConnFormDatabase()) {
		t.Fatal("local-file plugin must not show database field")
	}

	a.connForm.Path.Set("/tmp/plugin.db")
	a.connForm.Params.Set("threads=4")
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != kind || p.Path != "/tmp/plugin.db" || p.Params != "threads=4" {
		t.Fatalf("profile = %+v", p)
	}
	if p.Host != "" || p.Port != 0 || p.User != "" || p.Password != "" || p.Database != "" {
		t.Fatalf("local-file plugin must not persist network fields: %+v", p)
	}
}
