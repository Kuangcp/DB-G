package plugin

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testManifest(id, version string) Manifest {
	return Manifest{
		ManifestVersion: 2,
		ID:              id,
		Name:            "Test",
		Version:         version,
		Protocol:        2,
		Entrypoint:      "bin/plugin",
		Target:          Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Kinds: []KindSpec{{
			Kind: "testkind", Label: "Test", LocalFile: true,
			ObjectTypes: []string{"table"},
			Caps:        []string{"fetch-more"},
		}},
	}
}

type packageSpec struct {
	manifest     Manifest
	files        map[string][]byte
	noChecksums  bool
	badChecksums bool
}

func buildPackage(t *testing.T, dir string, spec packageSpec) string {
	t.Helper()
	path := filepath.Join(dir, "plugin.dbgp")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	mf, _ := json.Marshal(spec.manifest)
	files := map[string][]byte{"manifest.json": mf, "bin/plugin": []byte("#!/bin/sh\n")}
	for k, v := range spec.files {
		files[k] = v
	}
	sums := map[string]string{}
	for name, data := range files {
		h := sha256.Sum256(data)
		sum := hex.EncodeToString(h[:])
		if spec.badChecksums && name == "bin/plugin" {
			sum = strings.Repeat("0", 64)
		}
		sums[name] = sum
	}
	if !spec.noChecksums {
		data, _ := json.Marshal(sums)
		files["checksums.json"] = data
	}
	for name, data := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInstallerInstallsAndLoads(t *testing.T) {
	root := t.TempDir()
	pkg := buildPackage(t, root, packageSpec{manifest: testManifest("io.test.plugin", "1.0.0")})
	m, err := NewInstaller(root).InstallFile(pkg, InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Dir != filepath.Join(root, "io.test.plugin", "1.0.0") {
		t.Fatalf("dir = %q", m.Dir)
	}
	list, warnings := NewStore(root).Load()
	if len(warnings) != 0 || len(list) != 1 || list[0].ID != "io.test.plugin" {
		t.Fatalf("load = %+v, warnings=%v", list, warnings)
	}
	entry := filepath.Join(m.Dir, "bin", "plugin")
	if fi, err := os.Stat(entry); err != nil {
		t.Fatalf("entrypoint missing: %v", err)
	} else if runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
		t.Fatalf("entrypoint not executable: %v", fi.Mode())
	}
	if _, err := NewInstaller(root).InstallFile(pkg, InstallOptions{}); !errors.Is(err, ErrPluginExists) {
		t.Fatalf("second install err = %v", err)
	}
}

func TestInstallerRejectsTraversalAndChecksums(t *testing.T) {
	root := t.TempDir()
	pkg := buildPackage(t, root, packageSpec{manifest: testManifest("io.test.plugin", "1.0.0"), badChecksums: true})
	if _, err := NewInstaller(root).InstallFile(pkg, InstallOptions{}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("checksum error = %v", err)
	}

	// 构造一个带 ../ 的包。
	path := filepath.Join(root, "evil.dbgp")
	f, _ := os.Create(path)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../evil")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	_ = f.Close()
	if _, err := NewInstaller(filepath.Join(root, "plugins")).InstallFile(path, InstallOptions{AllowUnsigned: true}); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("traversal error = %v", err)
	}
}

func TestInstallerUnsignedLocal(t *testing.T) {
	root := t.TempDir()
	pkg := buildPackage(t, root, packageSpec{manifest: testManifest("io.test.unsigned", "1.0.0"), noChecksums: true})
	if _, err := NewInstaller(root).InstallFile(pkg, InstallOptions{}); err == nil {
		t.Fatal("unsigned package must need explicit permission")
	}
	if _, err := NewInstaller(root).InstallFile(pkg, InstallOptions{AllowUnsigned: true}); err != nil {
		t.Fatal(err)
	}
}

func TestInstallerUninstall(t *testing.T) {
	root := t.TempDir()
	pkg := buildPackage(t, root, packageSpec{manifest: testManifest("io.test.remove", "1.0.0")})
	if _, err := NewInstaller(root).InstallFile(pkg, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	ok, err := NewInstaller(root).Uninstall("io.test.remove")
	if err != nil || !ok {
		t.Fatalf("uninstall = %v, %v", ok, err)
	}
	if list, _ := NewStore(root).Load(); len(list) != 0 {
		t.Fatalf("still installed: %+v", list)
	}
}

func TestSafeArchiveName(t *testing.T) {
	good := []string{"manifest.json", "bin/plugin", "lib/libduckdb.so"}
	for _, name := range good {
		if got, err := safeArchiveName(name); err != nil || got != name {
			t.Fatalf("%q = %q, %v", name, got, err)
		}
	}
	bad := []string{"/abs", "../up", "a/../../b", `C:\x`, "a\\..\\b"}
	for _, name := range bad {
		if _, err := safeArchiveName(name); err == nil {
			t.Fatalf("%q must be rejected", name)
		}
	}
}

func TestInstallerVersionsAndActivate(t *testing.T) {
	root := t.TempDir()
	installer := NewInstaller(root)
	first := buildPackage(t, t.TempDir(), packageSpec{manifest: testManifest("io.test.versions", "1.0.0")})
	if _, err := installer.InstallFile(first, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	second := buildPackage(t, t.TempDir(), packageSpec{manifest: testManifest("io.test.versions", "1.1.0")})
	if _, err := installer.InstallFile(second, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	versions, active := NewStore(root).Versions("io.test.versions")
	if active != "1.1.0" || len(versions) != 2 || versions[0].Version != "1.1.0" {
		t.Fatalf("versions=%+v active=%q", versions, active)
	}
	if _, err := installer.SetActive("io.test.versions", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	versions, active = NewStore(root).Versions("io.test.versions")
	if active != "1.0.0" || len(versions) != 2 || versions[0].Version != "1.1.0" {
		t.Fatalf("after activate versions=%+v active=%q", versions, active)
	}
	list, warnings := NewStore(root).Load()
	if len(warnings) != 0 || len(list) != 1 || list[0].Version != "1.0.0" {
		t.Fatalf("load=%+v warnings=%v", list, warnings)
	}
	if _, err := installer.SetActive("io.test.versions", "9.9.9"); err == nil {
		t.Fatal("missing version must fail")
	}
}
