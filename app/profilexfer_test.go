package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportProfilesEncryptsAndKeepsPasswords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conns.dbg")
	conns := []ConnProfile{
		{ID: "a", Name: "local", Kind: "sqlite", Path: "/tmp/x.db"},
		{ID: "b", Name: "m", Kind: "mysql", Host: "h", Port: 3306, User: "u", Password: "secret"},
	}
	n, err := ExportProfiles(path, conns, nil, "口令123")
	if err != nil || n != 2 {
		t.Fatalf("export: n=%d err=%v", n, err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "口令123") {
		t.Fatalf("bundle must not contain plaintext: %s", raw)
	}
	if string(raw[:8]) != string(bundleMagic[:]) {
		t.Fatalf("missing magic: %q", raw[:8])
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("perms: %v", info.Mode().Perm())
	}
	plain, err := parseBundle(raw, "口令123")
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if !strings.Contains(string(plain), "secret") {
		t.Fatal("password must survive the round trip")
	}
}

func TestImportWrongPassphrase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conns.dbg")
	if _, err := ExportProfiles(path, []ConnProfile{{Name: "x", Kind: "sqlite", Path: "x.db"}}, nil, "right"); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportProfiles(path, nil, "wrong"); err == nil {
		t.Fatal("wrong passphrase must fail")
	}
}

func TestImportProfilesDedupesAndRemapsIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conns.dbg")
	exported := []ConnProfile{
		{ID: "x", Name: "local", Kind: "sqlite", Path: "/tmp/x.db"},
		{ID: "y", Name: "m", Kind: "mysql", Host: "h", Port: 3306, User: "u"},
	}
	if _, err := ExportProfiles(path, exported, nil, "pw"); err != nil {
		t.Fatal(err)
	}
	existing := []ConnProfile{{ID: "x", Name: "local", Kind: "sqlite", Path: "/tmp/x.db"}}
	imp, err := ImportProfiles(path, existing, "pw")
	if err != nil {
		t.Fatal(err)
	}
	added, skipped := imp.Conns, imp.Skipped
	if len(added) != 1 || added[0].Name != "m" {
		t.Fatalf("added: %+v", added)
	}
	if added[0].ID != "y" {
		t.Fatalf("ids only remap on conflict, got %q", added[0].ID)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d, want 1", skipped)
	}
	// 再导入一次：全部重复 → 不新增，且统计出 2 条重复
	again, err := ImportProfiles(path, append(existing, added...), "pw")
	if err != nil || len(again.Conns) != 0 || again.Skipped != 2 {
		t.Fatalf("second import: %+v skipped=%d err=%v", again, again.Skipped, err)
	}
}

func TestImportRejectsGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.dbg")
	if err := os.WriteFile(path, []byte("not a bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportProfiles(path, nil, "pw"); err == nil {
		t.Fatal("garbage must be rejected")
	}
}

func TestImportRemapsConflictingID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conns.dbg")
	if _, err := ExportProfiles(path, []ConnProfile{
		{ID: "same", Name: "db2", Kind: "sqlite", Path: "/tmp/y.db"},
	}, nil, "pw"); err != nil {
		t.Fatal(err)
	}
	existing := []ConnProfile{{ID: "same", Name: "db1", Kind: "sqlite", Path: "/tmp/x.db"}}
	imp, err := ImportProfiles(path, existing, "pw")
	if err != nil {
		t.Fatal(err)
	}
	added := imp.Conns
	if len(added) != 1 || added[0].ID == "same" || added[0].ID == "" {
		t.Fatalf("conflicting id must be remapped: %+v", added)
	}
}

func TestBundleFileName(t *testing.T) {
	at := time.Date(2026, 11, 29, 0, 13, 46, 0, time.Local)
	if got := BundleFileName(at); got != "20261129_001346.dbg" {
		t.Fatalf("name = %q", got)
	}
}

func TestImportProfilesRestoresFolderTree(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tree.dbg")
	folders := []ConnFolder{
		{ID: "root", Name: "生产"},
		{ID: "child", Name: "订单", ParentID: "root"},
	}
	conns := []ConnProfile{{Name: "订单库", Kind: "sqlite", Path: "/tmp/o.db", FolderID: "child"}}
	if _, err := ExportProfiles(path, conns, folders, "pw"); err != nil {
		t.Fatal(err)
	}
	imp, err := ImportProfiles(path, nil, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.Folders) != 2 || imp.Folders[0].ID != "root" || imp.Folders[1].ParentID != "root" {
		t.Fatalf("folders must come parents first: %+v", imp.Folders)
	}
	if len(imp.Conns) != 1 || imp.Conns[0].FolderID != "child" {
		t.Fatalf("connection folder not preserved: %+v", imp.Conns)
	}
}
