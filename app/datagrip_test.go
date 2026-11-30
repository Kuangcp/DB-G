package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type dgFixture struct {
	idea  string
	home  string
	uuids map[string]string
}

func writeDataGripFixture(t *testing.T) dgFixture {
	t.Helper()
	home := t.TempDir()
	cfg := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	if err := os.MkdirAll(filepath.Join(home, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "data", "app.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	idea := filepath.Join(proj, ".idea")
	if err := os.MkdirAll(idea, 0o755); err != nil {
		t.Fatal(err)
	}
	uuids := map[string]string{"pg": "u-pg", "my": "u-my", "lite": "u-lite", "ck": "u-ck", "oracle": "u-oracle"}
	sources := `<?xml version="1.0" encoding="UTF-8"?>
<project version="4">
  <component name="DataSourceManagerImpl" format="xml" multifile-model="true">
    <data-source source="LOCAL" name="pg" group="生产/主库" uuid="u-pg">
      <driver-ref>postgresql</driver-ref>
      <jdbc-url>jdbc:postgresql://db.local:5432/app</jdbc-url>
    </data-source>
    <data-source source="LOCAL" name="my" group="生产" uuid="u-my">
      <driver-ref>mysql.8</driver-ref>
      <jdbc-url>jdbc:mysql://mysql.local:3307/shop?useSSL=false&amp;connectTimeout=3000</jdbc-url>
    </data-source>
    <data-source source="LOCAL" name="lite" uuid="u-lite">
      <driver-ref>sqlite.xerial</driver-ref>
      <jdbc-url>jdbc:sqlite:$USER_HOME$/data/app.db</jdbc-url>
    </data-source>
    <data-source source="LOCAL" name="ck" group="分析" uuid="u-ck">
      <driver-ref>clickhouse</driver-ref>
      <jdbc-url>jdbc:clickhouse://ck.local:8123/analytics</jdbc-url>
    </data-source>
    <data-source source="LOCAL" name="ora" uuid="u-oracle">
      <driver-ref>oracle</driver-ref>
      <jdbc-url>jdbc:oracle:thin:@db:1521:xe</jdbc-url>
    </data-source>
  </component>
</project>`
	if err := os.WriteFile(filepath.Join(idea, "dataSources.xml"), []byte(sources), 0o644); err != nil {
		t.Fatal(err)
	}
	local := `<?xml version="1.0" encoding="UTF-8"?>
<project version="4">
  <component name="dataSourceStorageLocal">
    <data-source name="pg" uuid="u-pg"><user-name>pguser</user-name><password>secret</password></data-source>
    <data-source name="my" uuid="u-my"><user-name>root</user-name></data-source>
    <data-source name="ck" uuid="u-ck"><user-name>default</user-name></data-source>
  </component>
</project>`
	if err := os.WriteFile(filepath.Join(idea, "dataSources.local.xml"), []byte(local), 0o644); err != nil {
		t.Fatal(err)
	}
	// 新版本有一个 console.sql；旧版本还有一个不同内容，用来确认优先最新版本。
	writeConsole := func(ver, uuid, name, text string) {
		dir := filepath.Join(cfg, "JetBrains", ver, "consoles", "db", uuid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeConsole("DataGrip2026.1", "u-pg", "console.sql", "select 1;\n")
	writeConsole("DataGrip2023.2", "u-pg", "console.sql", "select old;\n")
	writeConsole("DataGrip2026.1", "u-my", "console_37.sql", "select 37;\n")
	return dgFixture{idea: idea, home: home, uuids: uuids}
}

func TestParseDataGripProject(t *testing.T) {
	f := writeDataGripFixture(t)
	plan, err := ParseDataGripProject(f.idea)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sources) != 4 || len(plan.Unsupported) != 1 {
		t.Fatalf("sources=%d unsupported=%d", len(plan.Sources), len(plan.Unsupported))
	}
	if got := plan.Unsupported[0]; !strings.Contains(got, "ora") || !strings.Contains(got, "oracle") {
		t.Fatalf("unsupported detail must name source and driver: %q", got)
	}
	byName := map[string]DataGripSource{}
	for _, s := range plan.Sources {
		byName[s.Profile.Name] = s
	}
	pg := byName["pg"]
	if pg.Profile.Kind != "postgres" || pg.Profile.Host != "db.local" || pg.Profile.Port != 5432 ||
		pg.Profile.Database != "app" || pg.Profile.User != "pguser" || pg.Profile.Password != "secret" {
		t.Fatalf("pg: %+v", pg)
	}
	if pg.Group != "生产/主库" || byName["my"].Group != "生产" {
		t.Fatalf("groups not parsed: pg=%q my=%q", pg.Group, byName["my"].Group)
	}
	my := byName["my"]
	if my.Profile.Kind != "mysql" || my.Profile.Port != 3307 || my.Profile.Database != "shop" ||
		my.Profile.User != "root" || my.Profile.Params != "" {
		t.Fatalf("mysql: %+v", my)
	}
	lite := byName["lite"]
	if lite.Profile.Kind != "sqlite" || lite.Profile.Path != filepath.Join(f.home, "data", "app.db") {
		t.Fatalf("sqlite: %+v", lite)
	}
	ck := byName["ck"]
	if ck.Profile.Kind != "clickhouse" || ck.Profile.Protocol != "http" || ck.Profile.Port != 8123 ||
		ck.Profile.Database != "analytics" {
		t.Fatalf("clickhouse: %+v", ck)
	}
	if len(plan.Consoles) != 2 {
		t.Fatalf("consoles=%d want 2", len(plan.Consoles))
	}
	for _, c := range plan.Consoles {
		if c.SourceUUID == f.uuids["pg"] && !strings.Contains(c.Text, "select 1") {
			t.Fatalf("must take newest DataGrip console: %q", c.Text)
		}
	}
}

func TestApplyDataGripProjectDedupes(t *testing.T) {
	f := writeDataGripFixture(t)
	plan, err := ParseDataGripProject(f.idea)
	if err != nil {
		t.Fatal(err)
	}
	store := tempStore(t)
	files := ConsoleFiles{Dir: store.ConsolesDir(), Store: store}
	mgr := NewConsoleManager(store, files)

	rep := plan.Apply(store, mgr)
	if rep.Added != 4 || rep.Consoles != 2 || rep.Unsupported != 1 || rep.MissingPassword != 2 {
		t.Fatalf("report: %+v", rep)
	}
	if len(rep.UnsupportedDetails) != 1 || !strings.Contains(rep.UnsupportedDetails[0], "ora") {
		t.Fatalf("unsupported details: %v", rep.UnsupportedDetails)
	}
	conns := store.List()
	if len(conns) != 4 {
		t.Fatalf("store conns=%d", len(conns))
	}
	folders := store.Folders()
	folderByName := map[string]ConnFolder{}
	for _, f := range folders {
		folderByName[f.Name] = f
	}
	root, okRoot := folderByName["生产"]
	child, okChild := folderByName["主库"]
	analysis, okAnalysis := folderByName["分析"]
	if !okRoot || !okChild || !okAnalysis || child.ParentID != root.ID {
		t.Fatalf("DataGrip folders not imported: %+v", folders)
	}
	var myID string
	for _, c := range conns {
		switch c.Name {
		case "my":
			myID = c.ID
			if c.FolderID != root.ID {
				t.Fatalf("my folder = %q want %q", c.FolderID, root.ID)
			}
		case "pg":
			if c.FolderID != child.ID {
				t.Fatalf("pg folder = %q want %q", c.FolderID, child.ID)
			}
		case "ck":
			if c.FolderID != analysis.ID {
				t.Fatalf("ck folder = %q want %q", c.FolderID, analysis.ID)
			}
		case "lite":
			if c.FolderID != "" {
				t.Fatalf("lite must stay at root: %q", c.FolderID)
			}
		}
	}
	recs := mgr.ConsolesOf(myID)
	if len(recs) != 1 || recs[0].Name != "console_37" {
		t.Fatalf("consoles: %+v", recs)
	}
	text, err := files.Read(recs[0].ID)
	if err != nil || text != "select 37;\n" {
		t.Fatalf("console body: %q %v", text, err)
	}

	// 再导入一次：数据源与 SQL 全部识别为重复。
	again := plan.Apply(store, mgr)
	if again.Added != 0 || again.Duplicates != 4 || again.Consoles != 0 || again.ConsolesSkipped != 2 {
		t.Fatalf("second apply: %+v", again)
	}
	if got := len(store.List()); got != 4 {
		t.Fatalf("no duplicate profiles: %d", got)
	}
	if got := len(store.Folders()); got != 3 {
		t.Fatalf("duplicates must not create folders: %+v", store.Folders())
	}
	if got := len(mgr.ConsolesOf(myID)); got != 1 {
		t.Fatalf("no duplicate consoles: %d", got)
	}
}

func TestParseDataGripAcceptsProjectRoot(t *testing.T) {
	f := writeDataGripFixture(t)
	plan, err := ParseDataGripProject(filepath.Dir(f.idea))
	if err != nil || len(plan.Sources) != 4 {
		t.Fatalf("root: sources=%d err=%v", len(plan.Sources), err)
	}
}

func TestParseDataGripMissingProject(t *testing.T) {
	if _, err := ParseDataGripProject(t.TempDir()); err == nil {
		t.Fatal("must reject a directory without dataSources.xml")
	}
}

func TestDataGripGroupParts(t *testing.T) {
	got := dataGripGroupParts(" 生产 / /主库/ ")
	if len(got) != 2 || got[0] != "生产" || got[1] != "主库" {
		t.Fatalf("group parts = %v", got)
	}
	if got := dataGripGroupParts(""); len(got) != 0 {
		t.Fatalf("empty group = %v", got)
	}
}
