package app

import (
	"path/filepath"
	"testing"
)

func TestConfigDirSplitsDevAndRelease(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	old := releaseBuild
	t.Cleanup(func() { releaseBuild = old })

	releaseBuild = ""
	if got := AppConfigDir(); got != filepath.Join(root, "db-g.dev") {
		t.Fatalf("开发构建目录 = %q", got)
	}
	if got := DefaultStorePath(); got != filepath.Join(root, "db-g.dev", "connections.json") {
		t.Fatalf("开发构建连接库 = %q", got)
	}

	releaseBuild = "1"
	if got := AppConfigDir(); got != filepath.Join(root, "db-g") {
		t.Fatalf("发布构建目录 = %q", got)
	}
	if got := DefaultLogDir(); got != filepath.Join(root, "db-g", "logs") {
		t.Fatalf("发布构建日志目录 = %q", got)
	}
}

func TestConfigDirOverride(t *testing.T) {
	t.Cleanup(func() { _ = SetConfigDir("") })
	dir := filepath.Join(t.TempDir(), "fresh-data")
	if err := SetConfigDir(dir); err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(dir)
	if !ConfigDirOverridden() {
		t.Fatal("override flag not set")
	}
	if got := AppConfigDir(); got != abs {
		t.Fatalf("override dir = %q want %q", got, abs)
	}
	if got := DefaultStorePath(); got != filepath.Join(abs, "connections.json") {
		t.Fatalf("override store = %q", got)
	}
	if got := DefaultLogDir(); got != filepath.Join(abs, "logs") {
		t.Fatalf("override logs = %q", got)
	}
	if err := SetConfigDir(""); err != nil || configDirOverride != "" || ConfigDirOverridden() {
		t.Fatalf("reset override: %q %v", configDirOverride, err)
	}
}

func TestVersionDropsVPrefix(t *testing.T) {
	old := buildVersion
	t.Cleanup(func() { buildVersion = old })

	for _, c := range []struct{ in, want string }{
		{"v1.0.0-4-g7e186e8", "1.0.0-4-g7e186e8"},
		{"1.0.0-4-g7e186e8", "1.0.0-4-g7e186e8"},
		{"v1.0.0-4-g7e186e8-dirty", "1.0.0-4-g7e186e8-dirty"},
	} {
		buildVersion = c.in
		if got := Version(); got != c.want {
			t.Errorf("Version() with %q = %q, want %q", c.in, got, c.want)
		}
	}
}
