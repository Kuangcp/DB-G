package app

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type dbvFixture struct {
	root    string // DBeaverData
	meta    string // root/workspace6/General/.dbeaver
	project string
	ids     map[string]string
}

func writeDBeaverCredentials(t *testing.T, path string, creds map[string]dbeaverCredential) {
	t.Helper()
	entries := map[string]dbeaverCredentialEntry{}
	for id, c := range creds {
		entries[id] = dbeaverCredentialEntry{Connection: c}
	}
	plain, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(dbeaverKey)
	if err != nil {
		t.Fatal(err)
	}
	iv := make([]byte, aes.BlockSize)
	out := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, plain)
	if err := os.WriteFile(path, append(iv, out...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeDBeaverFixture(t *testing.T) dbvFixture {
	t.Helper()
	root := t.TempDir()
	project := filepath.Join(root, "workspace6", "General")
	meta := filepath.Join(project, ".dbeaver")
	if err := os.MkdirAll(meta, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "data", "lite.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "certs", "ca.pem"), []byte("ca"), 0o644); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{
		"pg": "pg-id", "my": "my-id", "lite": "lite-id", "ck": "ck-id", "rq": "rq-id", "ora": "ora-id", "extra": "extra-id",
	}
	main := `{
  "folders": {
    "生产": {},
    "生产/主库": {"description": "prod"},
    "空目录": {}
  },
  "connections": {
    "pg-id": {
      "provider": "postgresql", "driver": "postgres-jdbc", "name": "pg",
      "save-password": true, "folder": "生产/主库",
      "configuration": {
        "host": "db.local", "port": "5432", "database": "app",
        "url": "jdbc:postgresql://db.local:5432/app?sslmode=require",
        "configurationType": "MANUAL",
        "handlers": {
          "postgre_ssl": {"type": "CONFIG", "enabled": true, "properties": {
            "ssl.sslMode": "verify-full", "ssl.ca.cert": "${project.path}/certs/ca.pem"}},
          "ssh_tunnel": {"type": "TUNNEL", "enabled": true, "properties": {"host": "jump"}}
        }
      }
    },
    "my-id": {
      "provider": "mysql", "driver": "mysql8", "name": "my",
      "save-password": false, "folder": "生产",
      "configuration": {
        "host": "mysql.local", "port": 3307, "database": "shop",
        "configurationType": "MANUAL",
        "auth-properties": {"userName": "root"},
        "properties": {"tls": "true", "useSSL": "false"}
      }
    },
    "lite-id": {
      "provider": "sqlite", "driver": "sqlite_jdbc", "name": "lite",
      "configuration": {"url": "jdbc:sqlite:${project.path}/data/lite.db"}
    },
    "ck-id": {
      "provider": "clickhouse", "driver": "com_clickhouse", "name": "ck", "folder": "分析",
      "configuration": {"url": "jdbc:clickhouse:https://ck.local:8443/analytics"}
    },
    "rq-id": {
      "provider": "rqlite", "driver": "rqlite_jdbc", "name": "rq",
      "configuration": {"host": "rq.local", "port": "4001"}
    },
    "ora-id": {
      "provider": "oracle", "driver": "oracle_thin", "name": "ora",
      "configuration": {"host": "ora.local", "port": "1521"}
    }
  }
}`
	if err := os.WriteFile(filepath.Join(meta, "data-sources.json"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	extra := `{
  "connections": {
    "extra-id": {
      "provider": "postgresql", "driver": "postgres-jdbc", "name": "extra", "folder": "生产/主库",
      "configuration": {
        "host": "extra.local", "port": "5432", "database": "extra",
        "url": "jdbc:postgresql://extra.local:5432/extra"
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(meta, "data-sources-2.json"), []byte(extra), 0o644); err != nil {
		t.Fatal(err)
	}
	writeDBeaverCredentials(t, filepath.Join(meta, "credentials-config.json"), map[string]dbeaverCredential{
		"pg-id": {User: "pguser", Password: "secret"},
		"ck-id": {User: "default"},
	})
	return dbvFixture{root: root, meta: meta, project: project, ids: ids}
}

func TestParseDBeaverWorkspace(t *testing.T) {
	f := writeDBeaverFixture(t)
	plan, err := ParseDBeaverWorkspace(f.root)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sources) != 6 || len(plan.Unsupported) != 1 {
		t.Fatalf("sources=%d unsupported=%d warnings=%v", len(plan.Sources), len(plan.Unsupported), plan.Warnings)
	}
	if !strings.Contains(plan.Unsupported[0], "ora") || !strings.Contains(plan.Unsupported[0], "oracle_thin") {
		t.Fatalf("unsupported detail: %q", plan.Unsupported[0])
	}
	byName := map[string]DBeaverSource{}
	for _, s := range plan.Sources {
		byName[s.Profile.Name] = s
	}
	pg := byName["pg"]
	if pg.Profile.Kind != "postgres" || pg.Profile.Host != "db.local" || pg.Profile.Port != 5432 ||
		pg.Profile.Database != "app" || pg.Profile.User != "pguser" || pg.Profile.Password != "secret" {
		t.Fatalf("pg: %+v", pg.Profile)
	}
	if !pg.Profile.TLS || pg.Profile.TLSCA != filepath.Join(f.project, "certs", "ca.pem") {
		t.Fatalf("pg TLS not mapped: %+v", pg.Profile)
	}
	if !strings.Contains(pg.Profile.Params, "sslmode=require") {
		t.Fatalf("pg params: %q", pg.Profile.Params)
	}
	if pg.FolderPath != "生产/主库" {
		t.Fatalf("pg folder: %q", pg.FolderPath)
	}
	my := byName["my"]
	if my.Profile.Kind != "mysql" || my.Profile.Port != 3307 || my.Profile.Database != "shop" ||
		my.Profile.User != "root" || my.Profile.Params != "tls=true" || !my.MissingPassword {
		t.Fatalf("my: %+v missing=%v", my.Profile, my.MissingPassword)
	}
	lite := byName["lite"]
	if lite.Profile.Kind != "sqlite" || lite.Profile.Path != filepath.Join(f.project, "data", "lite.db") {
		t.Fatalf("lite: %+v", lite.Profile)
	}
	ck := byName["ck"]
	if ck.Profile.Kind != "clickhouse" || ck.Profile.Protocol != "https" || ck.Profile.Port != 8443 ||
		ck.Profile.Database != "analytics" || !ck.Profile.TLS || !ck.MissingPassword {
		t.Fatalf("ck: %+v missing=%v", ck.Profile, ck.MissingPassword)
	}
	rq := byName["rq"]
	if rq.Profile.Kind != "rqlite" || rq.Profile.Host != "rq.local" || rq.Profile.Port != 4001 {
		t.Fatalf("rq: %+v", rq.Profile)
	}
	extra := byName["extra"]
	if extra.Profile.Name != "extra" || extra.FolderPath != "生产/主库" {
		t.Fatalf("second data-sources file not merged: %+v", extra)
	}
	if len(plan.FolderPaths) != 4 {
		t.Fatalf("folder paths: %v", plan.FolderPaths)
	}
	var sawSSH bool
	for _, w := range plan.Warnings {
		if strings.Contains(w, "SSH") || strings.Contains(w, "ssh") {
			sawSSH = true
		}
	}
	if !sawSSH {
		t.Fatalf("SSH handler warning missing: %v", plan.Warnings)
	}
}

func TestApplyDBeaverWorkspace(t *testing.T) {
	f := writeDBeaverFixture(t)
	plan, err := ParseDBeaverWorkspace(f.meta)
	if err != nil {
		t.Fatal(err)
	}
	store := tempStore(t)
	rep := plan.Apply(store)
	if rep.Added != 6 || rep.Duplicates != 0 || rep.Unsupported != 1 || rep.MissingPassword != 4 {
		t.Fatalf("report: %+v", rep)
	}
	if len(store.List()) != 6 {
		t.Fatalf("conns: %d", len(store.List()))
	}
	folderByName := map[string]ConnFolder{}
	for _, f := range store.Folders() {
		folderByName[f.Name] = f
	}
	prod, okProd := folderByName["生产"]
	sub, okSub := folderByName["主库"]
	_, okEmpty := folderByName["空目录"]
	analysis, okAnalysis := folderByName["分析"]
	if !okProd || !okSub || !okEmpty || !okAnalysis || sub.ParentID != prod.ID {
		t.Fatalf("folders: %+v", store.Folders())
	}
	for _, c := range store.List() {
		switch c.Name {
		case "pg", "extra":
			if c.FolderID != sub.ID {
				t.Fatalf("%s folder = %q want %q", c.Name, c.FolderID, sub.ID)
			}
		case "my":
			if c.FolderID != prod.ID {
				t.Fatalf("my folder = %q want %q", c.FolderID, prod.ID)
			}
		case "ck":
			if c.FolderID != analysis.ID {
				t.Fatalf("ck folder = %q want %q", c.FolderID, analysis.ID)
			}
		}
	}

	again := plan.Apply(store)
	if again.Added != 0 || again.Duplicates != 6 {
		t.Fatalf("second apply: %+v", again)
	}
	if len(store.List()) != 6 || len(store.Folders()) != 4 {
		t.Fatalf("duplicates changed store: conns=%d folders=%d", len(store.List()), len(store.Folders()))
	}
}

func TestParseDBeaverWorkspaceResolveRoots(t *testing.T) {
	f := writeDBeaverFixture(t)
	for _, dir := range []string{f.root, filepath.Join(f.root, "workspace6"), filepath.Join(f.root, "workspace6", "General"), f.meta} {
		plan, err := ParseDBeaverWorkspace(dir)
		if err != nil || len(plan.Sources) != 6 {
			t.Fatalf("%s: sources=%d err=%v", dir, len(plan.Sources), err)
		}
	}
	if _, err := ParseDBeaverWorkspace(t.TempDir()); err == nil {
		t.Fatal("must reject a directory without data-sources.json")
	}
}

func TestParseDBeaverWorkspaceBadCredentials(t *testing.T) {
	f := writeDBeaverFixture(t)
	if err := os.WriteFile(filepath.Join(f.meta, "credentials-config.json"), []byte("not encrypted"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := ParseDBeaverWorkspace(f.root)
	if err != nil {
		t.Fatal(err)
	}
	var saw bool
	for _, w := range plan.Warnings {
		if strings.Contains(w, "密码") || strings.Contains(w, "password") {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("credentials warning missing: %v", plan.Warnings)
	}
	for _, s := range plan.Sources {
		if s.Profile.Name == "pg" && s.Profile.Password != "" {
			t.Fatalf("pg password must be empty: %+v", s.Profile)
		}
	}
}

func TestDecryptDBeaverCredentialsUnpads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials-config.json")
	writeDBeaverCredentials(t, path, map[string]dbeaverCredential{
		"a": {User: "u", Password: "p"},
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	creds, err := decryptDBeaverCredentials(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := creds["a"].Connection; got.User != "u" || got.Password != "p" {
		t.Fatalf("creds: %+v", got)
	}
}

func TestDBeaverKind(t *testing.T) {
	cases := []struct {
		provider, driver, raw, want string
	}{
		{"postgresql", "postgres-jdbc", "", "postgres"},
		{"", "", "jdbc:postgresql://h/db", "postgres"},
		{"mysql", "mysql8", "", "mysql"},
		{"", "mariadb", "", "mariadb"},
		{"", "", "jdbc:mariadb://h/db", "mariadb"},
		{"", "tidb", "", "tidb"},
		{"", "timescaledb", "", "timescaledb"},
		{"", "neon", "", "neon"},
		{"", "supabase", "", "supabase"},
		{"sqlite", "sqlite_jdbc", "", "sqlite"},
		{"rqlite", "rqlite_jdbc", "", "rqlite"},
		{"clickhouse", "com_clickhouse", "", "clickhouse"},
		{"oracle", "oracle_thin", "jdbc:oracle:thin:@h:1521:xe", ""},
	}
	for _, c := range cases {
		if got := dbeaverKind(c.provider, c.driver, c.raw); got != c.want {
			t.Errorf("%s/%s/%s = %q want %q", c.provider, c.driver, c.raw, got, c.want)
		}
	}
}
