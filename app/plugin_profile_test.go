package app

import (
	"path/filepath"
	"testing"

	"db-g/engine"
)

func registerTestKind(t *testing.T, kind string, meta engine.DriverMeta) {
	t.Helper()
	if err := engine.RegisterExternal(kind, meta, func(engine.Profile) (engine.Session, error) {
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal(kind) })
}

func TestValidatePluginLocalFile(t *testing.T) {
	const kind = "test-plugin-local"
	registerTestKind(t, kind, engine.DriverMeta{
		Label: "Local", LocalFile: true, AllowMissingFile: true,
	})
	dir := t.TempDir()

	// 允许创建尚不存在的文件，但父目录必须存在。
	if err := validateProfile(ConnProfile{Name: "n", Kind: kind, Path: filepath.Join(dir, "new.db")}); err != nil {
		t.Fatal(err)
	}
	if err := validateProfile(ConnProfile{Name: "n", Kind: kind, Path: ":memory:"}); err != nil {
		t.Fatal(err)
	}
	if err := validateProfile(ConnProfile{Name: "n", Kind: kind, Path: filepath.Join(dir, "missing", "new.db")}); err == nil {
		t.Fatal("missing parent must fail")
	}
	if err := validateProfile(ConnProfile{Name: "n", Kind: kind, Path: dir}); err == nil {
		t.Fatal("directory path must fail")
	}

	registerTestKind(t, "test-plugin-strict", engine.DriverMeta{Label: "Strict", LocalFile: true})
	if err := validateProfile(ConnProfile{Name: "n", Kind: "test-plugin-strict", Path: filepath.Join(dir, "new.db")}); err == nil {
		t.Fatal("missing file must fail when creation is not allowed")
	}
}

func TestProbePluginLocalFile(t *testing.T) {
	const kind = "test-plugin-probe"
	registerTestKind(t, kind, engine.DriverMeta{Label: "Probe", LocalFile: true, AllowMissingFile: true})
	dir := t.TempDir()

	if res := ProbeConn(t.Context(), ConnProfile{Kind: kind, Path: ":memory:"}); !res.OK {
		t.Fatalf("memory probe = %+v", res)
	}
	if res := ProbeConn(t.Context(), ConnProfile{Kind: kind, Path: filepath.Join(dir, "new.db")}); !res.OK {
		t.Fatalf("create probe = %+v", res)
	}
	if res := ProbeConn(t.Context(), ConnProfile{Kind: kind, Path: filepath.Join(dir, "missing", "new.db")}); res.OK {
		t.Fatalf("missing parent probe = %+v", res)
	}
}
