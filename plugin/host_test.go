package plugin

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"db-g/engine"
	"db-g/plugin/protocol"
	"db-g/toolui"
)

var (
	fakeExe     string
	resourceExe string
	sqlExe      string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "db-g-plugin-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	exe := filepath.Join(dir, "fakeplugin")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", exe, "./testdata/fakeplugin")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build fake plugin: %v\n%s\n", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	fakeExe = exe
	resourceExe = filepath.Join(dir, "resourceplugin")
	if runtime.GOOS == "windows" {
		resourceExe += ".exe"
	}
	cmd = exec.Command("go", "build", "-o", resourceExe, "./testdata/resourceplugin")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build resource plugin: %v\n%s\n", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	sqlExe = filepath.Join(dir, "sqlplugin")
	if runtime.GOOS == "windows" {
		sqlExe += ".exe"
	}
	cmd = exec.Command("go", "build", "-o", sqlExe, "./testdata/sqlplugin")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build sql plugin: %v\n%s\n", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	sqlExe = filepath.Join(dir, "sqlplugin")
	if runtime.GOOS == "windows" {
		sqlExe += ".exe"
	}
	cmd = exec.Command("go", "build", "-o", sqlExe, "./testdata/sqlplugin")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build sql plugin: %v\n%s\n", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func installFakePlugin(t *testing.T, root string, version string) Manifest {
	t.Helper()
	m := validManifest("io.db-g.fake", version)
	m.Name = "Fake"
	entry := "bin/plugin"
	if runtime.GOOS == "windows" {
		entry = "bin/plugin.exe"
	}
	m.Entrypoint = entry
	m.Kinds = []KindSpec{{
		Kind:        "fake",
		Label:       "Fake",
		Order:       900,
		Quote:       "double",
		LocalFile:   true,
		ObjectTypes: []string{"table", "view", "index", "sequence"},
		Caps: []string{
			"objects", "columns", "indexes", "fetch-more", "object-ddl",
			"object-stats", "foreign-keys", "explain", "explain-analyze",
			"server-info", "stream",
		},
	}}
	dir := writePlugin(t, root, m.ID, m.Version, m)
	data, err := os.ReadFile(fakeExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, m.Entrypoint), data, 0o755); err != nil {
		t.Fatal(err)
	}
	return m
}

func installToolPlugin(t *testing.T, root, version string) Manifest {
	t.Helper()
	m := Manifest{
		ManifestVersion: ManifestVersion,
		ID:              "io.db-g.fake",
		Name:            "Tool Fake",
		Version:         version,
		Protocol:        2,
		Entrypoint:      "bin/plugin",
		Target:          Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Tools: []toolui.Tool{{
			ID: "greet", Label: "Greet", AutoRun: "hello",
			UI: toolui.Widget{Type: toolui.TypeColumn, Children: []toolui.Widget{
				{Type: toolui.TypeEditor, ID: "input"},
				{Type: toolui.TypeButton, Action: "hello", Label: "Hello"},
				{Type: toolui.TypeButton, Action: "sleep", Label: "Sleep"},
			}},
		}},
	}
	if runtime.GOOS == "windows" {
		m.Entrypoint = "bin/plugin.exe"
	}
	dir := writePlugin(t, root, m.ID, m.Version, m)
	data, err := os.ReadFile(fakeExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, m.Entrypoint), data, 0o755); err != nil {
		t.Fatal(err)
	}
	return m
}

func newTestManager(t *testing.T, idle time.Duration) *Manager {
	t.Helper()
	return newTestManagerWithLog(t, idle, func(level, msg string, kv ...any) {
		t.Logf("%s %s %v", level, msg, kv)
	})
}

func newTestManagerWithLog(t *testing.T, idle time.Duration, logf func(string, string, ...any)) *Manager {
	t.Helper()
	m := NewManager(Options{
		CoreVersion:  "1.0.0",
		StartTimeout: 2 * time.Second,
		IdleTimeout:  idle,
		Logf:         logf,
	})
	t.Cleanup(m.Close)
	return m
}

func TestCanceledRequestLateResponseDoesNotWarn(t *testing.T) {
	root := t.TempDir()
	installFakePlugin(t, root, "1.0.0")
	warns := make(chan string, 4)
	m := newTestManagerWithLog(t, time.Minute, func(level, msg string, _ ...any) {
		if level == "warn" && strings.Contains(msg, "unknown request") {
			select {
			case warns <- msg:
			default:
			}
		}
	})
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")
	raw, err := engine.Open(engine.Profile{Kind: "fake", Name: "n", DSN: "x"})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := raw.Open(ctx); err != nil {
		t.Fatal(err)
	}
	short, cancelShort := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancelShort()
	if _, err := raw.RunStatement(short, "SLEEP"); err == nil {
		t.Fatal("SLEEP should time out")
	}
	select {
	case msg := <-warns:
		t.Fatalf("late canceled response warned: %s", msg)
	case <-time.After(900 * time.Millisecond):
	}
}

func TestManagerOpenRunClose(t *testing.T) {
	root := t.TempDir()
	installFakePlugin(t, root, "1.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")
	if !engine.ExternalRegistered("fake") {
		t.Fatal("kind not registered")
	}
	meta, ok := engine.Meta("fake")
	if !ok || !meta.LocalFile || meta.Label != "Fake" {
		t.Fatalf("meta = %+v", meta)
	}

	raw, err := engine.Open(engine.Profile{Kind: "fake", Name: "n", DSN: "x"})
	if err != nil {
		t.Fatal(err)
	}
	sess := raw
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sess.Open(ctx); err != nil {
		t.Fatal(err)
	}
	if !sess.Caps().Has(engine.CapFetchMore) {
		t.Fatal("fetch-more cap missing")
	}
	info, ok := sess.(engine.ServerInfoer)
	if !ok {
		t.Fatal("server-info wrapper missing")
	}
	gotInfo, err := info.ServerInfo(ctx)
	if err != nil || gotInfo.Database != "fake" || gotInfo.Version != "9.9" {
		t.Fatalf("server info = %+v, %v", gotInfo, err)
	}

	pageCtx := engine.WithPageSize(ctx, 2)
	res, err := sess.RunStatement(pageCtx, "SELECT")
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || !res.HasMore || len(res.Rows) != 2 {
		t.Fatalf("result = %+v", res)
	}
	if res.Rows[0][0] != int64(1) || res.Rows[0][1] != "x" {
		t.Fatalf("row = %#v", res.Rows[0])
	}
	if !reflectBytes(res.Rows[0][2], []byte{1, 2}) {
		t.Fatalf("bytes = %#v", res.Rows[0][2])
	}
	if res.Rows[1][0] != nil {
		t.Fatalf("null = %#v", res.Rows[1][0])
	}

	ins, err := sess.RunStatement(ctx, "INSERT")
	if err != nil {
		t.Fatal(err)
	}
	if ins.IsQuery || ins.Affected != 1 {
		t.Fatalf("insert = %+v", ins)
	}

	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestManagerToolsAndRunTool(t *testing.T) {
	root := t.TempDir()
	installToolPlugin(t, root, "1.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	tools := m.Tools()
	if len(tools) != 1 || tools[0].PluginID != "io.db-g.fake" ||
		tools[0].PluginName != "Tool Fake" || tools[0].Tool.ID != "greet" {
		t.Fatalf("tools = %+v", tools)
	}
	if got := tools[0].Tool.Actions(); len(got) != 2 || got[0] != "hello" || got[1] != "sleep" {
		t.Fatalf("actions = %v", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := m.RunTool(ctx, "io.db-g.fake", "greet", protocol.ToolRunParams{
		ActionID: "hello",
		Values:   map[string]any{"input": "world"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Values["output"] != "hello:world" || out.Values["echo"] != "world" {
		t.Fatalf("output = %#v", out.Values)
	}

	if _, err := m.RunTool(ctx, "io.db-g.fake", "greet", protocol.ToolRunParams{ActionID: "nope"}); err == nil {
		t.Fatal("unknown action must fail")
	} else if ue, ok := engine.AsUserError(err); !ok || ue.Code != engine.ErrUnsupportedCapability {
		t.Fatalf("unknown action err = %v", err)
	}
	if _, err := m.RunTool(ctx, "io.db-g.fake", "missing", protocol.ToolRunParams{ActionID: "hello"}); err == nil {
		t.Fatal("unknown tool must fail")
	} else if ue, ok := engine.AsUserError(err); !ok || ue.Code != engine.ErrPluginNotInstalled {
		t.Fatalf("unknown tool err = %v", err)
	}

	// 进程已在 hello 时启动；这里的短超时只覆盖 sleep 动作本身。
	short, cancelShort := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancelShort()
	if _, err := m.RunTool(short, "io.db-g.fake", "greet", protocol.ToolRunParams{ActionID: "sleep"}); err == nil {
		t.Fatal("sleep should time out")
	} else if ue, ok := engine.AsUserError(err); !ok || ue.Code != engine.ErrToolTimeout {
		t.Fatalf("timeout err = %v", err)
	}
}

func reflectBytes(v any, want []byte) bool {
	b, ok := v.([]byte)
	if !ok || len(b) != len(want) {
		return false
	}
	for i := range b {
		if b[i] != want[i] {
			return false
		}
	}
	return true
}

func TestManagerFullProfileRPC(t *testing.T) {
	root := t.TempDir()
	installFakePlugin(t, root, "1.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")
	s, err := engine.Open(engine.Profile{Kind: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	schemas, ok := s.(engine.SchemaLister)
	if !ok {
		t.Fatal("SchemaLister missing")
	}
	got, err := schemas.Schemas(ctx)
	if err != nil || len(got) != 2 || got[0] != "main" {
		t.Fatalf("schemas = %v, %v", got, err)
	}
	sw, ok := s.(engine.SchemaSwitcher)
	if !ok {
		t.Fatal("SchemaSwitcher missing")
	}
	if err := sw.UseSchema(ctx, "analytics"); err != nil {
		t.Fatal(err)
	}
	active, err := sw.ActiveSchema(ctx)
	if err != nil || active != "main" {
		t.Fatalf("active = %q, %v", active, err)
	}

	objects, ok := s.(engine.PagedObjectLister)
	if !ok {
		t.Fatal("PagedObjectLister missing")
	}
	page, err := objects.ObjectsPage(ctx, "main", engine.ObjectTable, 0, 10)
	if err != nil || len(page) != 2 || page[0].Name != "first" {
		t.Fatalf("objects = %+v, %v", page, err)
	}
	counter, ok := s.(engine.ObjectCounter)
	if !ok {
		t.Fatal("ObjectCounter missing")
	}
	counts, err := counter.ObjectCounts(ctx, "main")
	if err != nil || counts[engine.ObjectTable] != 1 || counts[engine.ObjectView] != 1 {
		t.Fatalf("counts = %+v, %v", counts, err)
	}

	cols, ok := s.(engine.SchemaColumnLister)
	if !ok {
		t.Fatal("SchemaColumnLister missing")
	}
	columns, err := cols.ColumnsIn(ctx, "main", "t")
	if err != nil || len(columns) != 2 || !columns[0].PrimaryKey || !columns[1].Nullable {
		t.Fatalf("columns = %+v, %v", columns, err)
	}
	idxs, ok := s.(engine.SchemaIndexLister)
	if !ok {
		t.Fatal("SchemaIndexLister missing")
	}
	indexes, err := idxs.IndexesIn(ctx, "main", "t")
	if err != nil || len(indexes) != 1 || !indexes[0].Unique || indexes[0].Columns[0] != "name" {
		t.Fatalf("indexes = %+v, %v", indexes, err)
	}
	ddl, ok := s.(engine.SchemaObjectDDLer)
	if !ok {
		t.Fatal("SchemaObjectDDLer missing")
	}
	sqlText, err := ddl.ObjectDDLIn(ctx, "main", engine.DBObject{Kind: engine.ObjectTable, Name: "t"})
	if err != nil || !strings.Contains(sqlText, "CREATE TABLE") {
		t.Fatalf("ddl = %q, %v", sqlText, err)
	}
	statser, ok := s.(engine.SchemaObjectStatter)
	if !ok {
		t.Fatal("SchemaObjectStatter missing")
	}
	stats, err := statser.ObjectStatsIn(ctx, "main", engine.ObjectTable, "t")
	if err != nil || stats.Rows == nil || *stats.Rows != 2 || stats.Columns == nil || *stats.Columns != 4 {
		t.Fatalf("stats = %+v, %v", stats, err)
	}
	fks, ok := s.(engine.ForeignKeyer)
	if !ok {
		t.Fatal("ForeignKeyer missing")
	}
	keys, err := fks.ForeignKeys(ctx, "main", "t")
	if err != nil || len(keys) != 1 || keys[0].RefTable != "parent" {
		t.Fatalf("fks = %+v, %v", keys, err)
	}

	explainer, ok := s.(engine.PlanExplainer)
	if !ok {
		t.Fatal("PlanExplainer missing")
	}
	plan, err := explainer.Explain(ctx, "select 1", engine.ExplainOptions{Analyze: true})
	if err != nil || !plan.IsQuery || len(plan.Rows) != 1 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}

	streamer, ok := s.(engine.RowStreamer)
	if !ok {
		t.Fatal("RowStreamer missing")
	}
	var gotCols []string
	var rows [][]any
	err = streamer.Stream(ctx, "select * from t", func(cols []string) error {
		gotCols = append([]string(nil), cols...)
		return nil
	}, func(row []any) error {
		rows = append(rows, append([]any(nil), row...))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(gotCols) != 4 || len(rows) != 2 {
		t.Fatalf("stream cols=%v rows=%d", gotCols, len(rows))
	}
	if rows[1][0] != int64(2) {
		t.Fatalf("stream rows = %+v", rows)
	}

	sequences, ok := s.(engine.SequenceValuer)
	if !ok {
		t.Fatal("SequenceValuer missing")
	}
	values, err := sequences.SequenceValues(ctx, "main")
	if err != nil || len(values) != 1 || values[0].RestoreSQL == "" {
		t.Fatalf("sequences = %+v, %v", values, err)
	}
	restorer, ok := s.(engine.SequenceRestorer)
	if !ok || restorer.RestoreSequenceSQL(values[0]) != values[0].RestoreSQL {
		t.Fatal("SequenceRestorer missing or not using plugin SQL")
	}
}

func TestManagerReusesProcess(t *testing.T) {
	root := t.TempDir()
	installFakePlugin(t, root, "1.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")

	open := func() engine.Session {
		s, err := engine.Open(engine.Profile{Kind: "fake", Name: "n"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Open(ctx); err != nil {
			t.Fatal(err)
		}
		return s
	}
	a := open()
	b := open()
	ctx := context.Background()
	if _, err := a.RunStatement(ctx, "SELECT"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RunStatement(ctx, "SELECT"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	procCount := len(m.procs)
	m.mu.Unlock()
	if procCount != 1 {
		t.Fatalf("processes = %d, want 1", procCount)
	}
	_ = a.Close()
	_ = b.Close()
}

func TestManagerIdleExit(t *testing.T) {
	root := t.TempDir()
	installFakePlugin(t, root, "1.0.0")
	m := newTestManager(t, 50*time.Millisecond)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")

	s, err := engine.Open(engine.Profile{Kind: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		n := len(m.procs)
		m.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("plugin process did not exit when idle")
}

func TestManagerCrashRecovers(t *testing.T) {
	root := t.TempDir()
	installFakePlugin(t, root, "1.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")

	open := func() engine.Session {
		s, err := engine.Open(engine.Profile{Kind: "fake"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Open(ctx); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.RunStatement(ctx, "CRASH"); err == nil {
		t.Fatal("crash must surface an error")
	}
	// 下一次打开应启动新进程，而不是复用死进程。
	s2 := open()
	if _, err := s2.RunStatement(ctx, "SELECT"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	_ = s2.Close()
}

func TestManagerStartFailure(t *testing.T) {
	root := t.TempDir()
	mf := installFakePlugin(t, root, "1.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")
	// 删除可执行文件后，打开必须给出可本地化的 plugin_start_failed。
	exe := filepath.Join(root, mf.ID, mf.Version, mf.Entrypoint)
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Open(engine.Profile{Kind: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = s.Open(ctx)
	ue, ok := engine.AsUserError(err)
	if !ok || ue.Code != engine.ErrPluginStartFailed {
		t.Fatalf("err = %v, want plugin_start_failed", err)
	}
}

func TestManagerFailureErrorCode(t *testing.T) {
	root := t.TempDir()
	installFakePlugin(t, root, "1.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")
	s, err := engine.Open(engine.Profile{Kind: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = s.RunStatement(ctx, "FAIL")
	ue, ok := engine.AsUserError(err)
	if !ok || ue.Code != engine.ErrSessionClosed {
		t.Fatalf("err = %v, want session_closed", err)
	}
	_ = s.Close()
}

func TestManagerLoadMissingRoot(t *testing.T) {
	m := newTestManager(t, time.Minute)
	if err := m.Load(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Fatal(err)
	}
	if len(m.Manifests()) != 0 {
		t.Fatal("missing root must load no manifests")
	}
}

func TestManagerRegistersOnlySupportedCaps(t *testing.T) {
	// 直接 SetManifests 绕过 Store 的校验，确认 RegisterAll 不会因一个坏 kind
	// 阻断其它插件；这里同时验证无效 meta 的聚合错误。
	m := newTestManager(t, time.Minute)
	m.SetManifests([]Manifest{{
		ManifestVersion: 2, ID: "bad", Name: "Bad", Version: "1.0.0", Protocol: 2,
		Entrypoint: "bin/plugin",
		Kinds:      []KindSpec{{Kind: "badkind", ObjectTypes: []string{"bogus"}}},
	}})
	if err := m.RegisterAll(); err == nil {
		t.Fatal("invalid object type must be reported")
	}
	if engine.Registered("badkind") {
		t.Fatal("invalid kind must not be registered")
	}
}

func TestManagerDuplicateKindKeepsFirst(t *testing.T) {
	m := newTestManager(t, time.Minute)
	mk := func(id, label string) Manifest {
		return Manifest{
			ManifestVersion: 2, ID: id, Name: id, Version: "1.0.0", Protocol: 2,
			Entrypoint: "bin/plugin",
			Kinds:      []KindSpec{{Kind: "dupkind", Label: label}},
		}
	}
	m.SetManifests([]Manifest{mk("a", "A"), mk("b", "B")})
	meta, ok := m.KindMeta("dupkind")
	if !ok || meta.Label != "A" {
		t.Fatalf("meta = %+v, ok=%v", meta, ok)
	}
}

func TestHostCloseStopsProcesses(t *testing.T) {
	root := t.TempDir()
	installFakePlugin(t, root, "1.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("fake")
	s, err := engine.Open(engine.Profile{Kind: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	m.Close()
	if _, err := s.RunStatement(ctx, "SELECT"); err == nil {
		t.Fatal("session after host close must fail")
	}
}

func installResourcePlugin(t *testing.T, root, version string) Manifest {
	t.Helper()
	m := validManifest("io.db-g.resourceplugin", version)
	m.Name = "Resource"
	entry := "bin/plugin"
	if runtime.GOOS == "windows" {
		entry = "bin/plugin.exe"
	}
	m.Entrypoint = entry
	m.Kinds = []KindSpec{
		{
			Kind: "resource", Label: "Resource", Order: 910,
			Console: "document", QueryLabel: "JSON query", QuerySyntax: "json",
			Caps:           []string{"server-info", "resources", "records", "health"},
			ResourceExport: true,
			Fields: []engine.ConnField{
				{Key: "endpoint", Label: "Endpoint", Type: engine.FieldText, Required: true},
				{Key: "token", Label: "Token", Type: engine.FieldSecret},
			},
		},
		{
			Kind: "resource-basic", Label: "Resource Basic", Order: 911,
			Caps: []string{"resources"},
		},
	}
	dir := writePlugin(t, root, m.ID, m.Version, m)
	data, err := os.ReadFile(resourceExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, m.Entrypoint), data, 0o755); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestManagerV2ResourcePlugin(t *testing.T) {
	root := t.TempDir()
	installResourcePlugin(t, root, "2.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("resource")
	defer engine.RemoveExternal("resource-basic")

	meta, ok := engine.Meta("resource")
	if !ok || meta.Console != engine.SyntaxDocument || meta.QueryLabel != "JSON query" || !meta.ResourceExport {
		t.Fatalf("meta = %+v, ok=%v", meta, ok)
	}
	if len(meta.Fields) != 2 || meta.Fields[0].Key != "endpoint" || !meta.Fields[0].Required {
		t.Fatalf("fields = %+v", meta.Fields)
	}
	if meta.Caps&(engine.CapResources|engine.CapRecords|engine.CapHealth) != engine.CapResources|engine.CapRecords|engine.CapHealth {
		t.Fatalf("static caps = %v", meta.Caps)
	}

	raw, err := engine.Open(engine.Profile{Kind: "resource", Options: map[string]string{"endpoint": "http://x"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := raw.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if !raw.Caps().Has(engine.CapResources) || !raw.Caps().Has(engine.CapRecords) {
		t.Fatalf("caps = %v", raw.Caps())
	}
	info, ok := raw.(engine.ServerInfoer)
	if !ok {
		t.Fatal("ServerInfoer missing")
	}
	if got, err := info.ServerInfo(ctx); err != nil || got.Version != "2.0" {
		t.Fatalf("server info = %+v, %v", got, err)
	}
	browser, ok := raw.(engine.ResourceBrowser)
	if !ok {
		t.Fatal("ResourceBrowser missing")
	}
	roots, err := browser.ResourceRoots(ctx)
	if err != nil || len(roots) != 1 || roots[0].Name != "one" {
		t.Fatalf("roots = %+v, %v", roots, err)
	}
	records, ok := raw.(engine.RecordReader)
	if !ok {
		t.Fatal("RecordReader missing")
	}
	page, err := records.RecordPage(ctx, "idx:one", "", 2)
	if err != nil || len(page.Rows) != 2 || page.Rows[0][0] != "r0" || page.Total != 3 {
		t.Fatalf("page = %+v, %v", page, err)
	}
	if page.Cursor != "r2" || page.Done {
		t.Fatalf("page cursor = %q done=%v", page.Cursor, page.Done)
	}
	detail, err := records.RecordDetail(ctx, "idx:one", "r1")
	if err != nil || string(detail.Body) != `{"id":"r1"}` {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	big, err := records.RecordDetail(ctx, "idx:one", "big")
	if err != nil || !big.Truncated || len(big.Body) != engine.MaxRecordBody {
		t.Fatalf("big detail truncated=%v len=%d err=%v", big.Truncated, len(big.Body), err)
	}
	health, ok := raw.(engine.HealthReporter)
	if !ok {
		t.Fatal("HealthReporter missing")
	}
	if h, err := health.Health(ctx); err != nil || h.Status != engine.HealthOK {
		t.Fatalf("health = %+v, %v", h, err)
	}
	exporter, ok := raw.(engine.ResourceExporter)
	if !ok {
		t.Fatal("ResourceExporter missing")
	}
	first, err := exporter.ExportResource(ctx, "", "", engine.ResourceExportOptions{Format: "json"})
	if err != nil || string(first.Data) != "[" || first.Next != "p2" || first.Done {
		t.Fatalf("export page1 = %+v err=%v", first, err)
	}
	second, err := exporter.ExportResource(ctx, "", first.Next, engine.ResourceExportOptions{Format: "json"})
	if err != nil || string(second.Data) != "]" || !second.Done {
		t.Fatalf("export page2 = %+v err=%v", second, err)
	}

	// 未声明 records 的 kind 不能被断言成 RecordReader。
	basic, err := engine.Open(engine.Profile{Kind: "resource-basic"})
	if err != nil {
		t.Fatal(err)
	}
	if err := basic.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer basic.Close()
	if _, ok := basic.(engine.RecordReader); ok {
		t.Fatal("resource-basic must not expose RecordReader")
	}
	if _, ok := basic.(engine.ResourceBrowser); !ok {
		t.Fatal("resource-basic should expose ResourceBrowser")
	}
	if _, ok := basic.(engine.ResourceExporter); ok {
		t.Fatal("resource-basic must not expose ResourceExporter")
	}
}

func installSQLPlugin(t *testing.T, root, version string) Manifest {
	t.Helper()
	m := validManifest("io.db-g.sqlplugin", version)
	m.Name = "SQL"
	entry := "bin/plugin"
	if runtime.GOOS == "windows" {
		entry = "bin/plugin.exe"
	}
	m.Entrypoint = entry
	m.Kinds = []KindSpec{{
		Kind: "sqlplug", Label: "SQL Plug", Order: 920, Quote: "double",
		Caps: []string{
			"server-info", "objects", "columns", "indexes", "object-ddl",
			"object-stats", "foreign-keys", "explain", "explain-analyze",
			"stream", "editable-result", "fetch-more", "sql-completion",
		},
		ExtraFields: []engine.ConnField{
			{Key: "instance", Label: "Instance", Type: engine.FieldText},
		},
	}}
	dir := writePlugin(t, root, m.ID, m.Version, m)
	data, err := os.ReadFile(sqlExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, m.Entrypoint), data, 0o755); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestManagerV2SQLPluginSDKRelational(t *testing.T) {
	root := t.TempDir()
	installSQLPlugin(t, root, "2.0.0")
	m := newTestManager(t, time.Minute)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("sqlplug")
	meta, ok := engine.Meta("sqlplug")
	if !ok || len(meta.ExtraFields) != 1 || meta.ExtraFields[0].Key != "instance" ||
		len(meta.AllFields()) != 1 || !meta.Caps.Has(engine.CapObjects) {
		t.Fatalf("meta = %+v ok=%v", meta, ok)
	}
	raw, err := engine.Open(engine.Profile{Kind: "sqlplug", Options: map[string]string{"instance": "SQLEXPRESS"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := raw.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if !raw.Caps().Has(engine.CapEditableResult) || !raw.Caps().Has(engine.CapObjects) {
		t.Fatalf("caps = %v", raw.Caps())
	}
	info, ok := raw.(engine.ServerInfoer)
	if !ok || info == nil {
		t.Fatal("ServerInfoer missing")
	}
	if got, err := info.ServerInfo(ctx); err != nil || got.Database != "sqltest" || got.Version != "TestDB 1.0" {
		t.Fatalf("server info = %+v err=%v", got, err)
	}
	schemas, err := raw.(engine.SchemaLister).Schemas(ctx)
	if err != nil || len(schemas) != 2 || schemas[1] != "alt" {
		t.Fatalf("schemas = %v err=%v", schemas, err)
	}
	if got, err := raw.(engine.SchemaSwitcher).ActiveSchema(ctx); err != nil || got != "main" {
		t.Fatalf("active = %q err=%v", got, err)
	}
	if err := raw.(engine.SchemaSwitcher).UseSchema(ctx, "alt"); err != nil {
		t.Fatal(err)
	}
	if got, err := raw.(engine.SchemaSwitcher).ActiveSchema(ctx); err != nil || got != "alt" {
		t.Fatalf("active after use = %q err=%v", got, err)
	}
	counts, err := raw.(engine.ObjectCounter).ObjectCounts(ctx, "alt")
	if err != nil || counts[engine.ObjectTable] != 2 || counts[engine.ObjectView] != 1 {
		t.Fatalf("counts = %v err=%v", counts, err)
	}
	objs, err := raw.(engine.PagedObjectLister).ObjectsPage(ctx, "alt", engine.ObjectTable, 0, 10)
	if err != nil || len(objs) != 1 || objs[0].Name != "table_0" || objs[0].Schema != "alt/obj" || objs[0].Owner != "owner" {
		t.Fatalf("objects = %+v err=%v", objs, err)
	}
	cols, err := raw.(engine.SchemaColumnLister).ColumnsIn(ctx, "alt", "orders")
	if err != nil || len(cols) != 2 || !cols[0].PrimaryKey || cols[0].Comment != "alt.orders" {
		t.Fatalf("columns = %+v err=%v", cols, err)
	}
	idx, err := raw.(engine.SchemaIndexLister).IndexesIn(ctx, "alt", "orders")
	if err != nil || len(idx) != 1 || idx[0].Name != "pk_orders" || !idx[0].Primary {
		t.Fatalf("indexes = %+v err=%v", idx, err)
	}
	obj := engine.DBObject{Kind: engine.ObjectTable, Name: "orders", Schema: "alt"}
	ddl, err := raw.(engine.SchemaObjectDDLer).ObjectDDLIn(ctx, "alt", obj)
	if err != nil || ddl != "CREATE TABLE alt.orders" {
		t.Fatalf("ddl = %q err=%v", ddl, err)
	}
	stats, err := raw.(engine.SchemaObjectStatter).ObjectStatsIn(ctx, "alt", engine.ObjectTable, "orders")
	if err != nil || stats.Rows == nil || *stats.Rows != 42 || len(stats.Extra) != 1 || stats.ExactRowsSQL == "" {
		t.Fatalf("stats = %+v err=%v", stats, err)
	}
	fks, err := raw.(engine.ForeignKeyer).ForeignKeys(ctx, "alt", "orders")
	if err != nil || len(fks) != 1 || fks[0].RefTable != "users" {
		t.Fatalf("fks = %+v err=%v", fks, err)
	}
	seqs, err := raw.(engine.SequenceValuer).SequenceValues(ctx, "alt")
	if err != nil || len(seqs) != 1 || seqs[0].Name != "seq" || seqs[0].Last != 7 ||
		raw.(engine.SequenceRestorer).RestoreSequenceSQL(seqs[0]) != "ALTER SEQUENCE seq RESTART WITH 9" {
		t.Fatalf("sequences = %+v err=%v", seqs, err)
	}
	explainer, ok := raw.(engine.PlanExplainer)
	if !ok {
		t.Fatal("PlanExplainer missing")
	}
	plan, err := explainer.Explain(ctx, "SELECT 1", engine.ExplainOptions{Analyze: true})
	if err != nil || len(plan.Rows) != 1 || len(plan.Rows[0]) != 1 {
		t.Fatalf("plan = %+v err=%v", plan, err)
	}
	if s, _ := plan.Rows[0][0].(string); s != "EXPLAIN true false SELECT 1" {
		t.Fatalf("plan row = %#v", plan.Rows[0][0])
	}
	var (
		streamCols int
		streamRows int
		firstText  any
		lastRow    any
	)
	err = raw.(engine.RowStreamer).Stream(ctx, "SELECT n", func(cols []string) error {
		streamCols++
		if len(cols) != 2 {
			t.Errorf("stream cols = %v", cols)
		}
		return nil
	}, func(row []any) error {
		if streamRows == 0 {
			firstText = row[1]
		}
		lastRow = row[0]
		streamRows++
		return nil
	})
	if err != nil || streamCols != 1 || streamRows != 1200 || firstText != "row-0" || lastRow != int64(1199) {
		t.Fatalf("stream cols=%d rows=%d first=%v last=%#v err=%v", streamCols, streamRows, firstText, lastRow, err)
	}
	tx, err := raw.(engine.Transactional).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, err := tx.Exec(ctx, "UPDATE t", "a", 1)
	if err != nil || n != 10 {
		t.Fatalf("tx exec = %d err=%v", n, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx, err = raw.(engine.Transactional).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
}
