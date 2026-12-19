package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"db-g/ai"
	"db-g/app"
	"db-g/locales"
)

func initTestLogs(t *testing.T) string {
	t.Helper()
	t.Setenv("DBG_LOG_STDERR", "0")
	dir := t.TempDir()
	if err := app.InitLogs(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.CloseLogs)
	return dir
}

func readLogs(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".log") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b.Write(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestOpenConnLogsWithoutPassword(t *testing.T) {
	dir := initTestLogs(t)
	a := newConsoleRoot(t)
	prof := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(prof); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	if err := a.openConn(stored); err != nil {
		t.Fatal(err)
	}
	logs := readLogs(t, dir)
	if !strings.Contains(logs, `[conn]`) {
		t.Fatalf("conn log missing: %s", logs)
	}
	if !strings.Contains(logs, stored.Path) {
		t.Fatalf("conn log should mention the database path: %s", logs)
	}
}

func TestExecLogsSQLAndDuration(t *testing.T) {
	dir := initTestLogs(t)
	a := openForSelection(t)
	a.setActiveText("SELECT 1 AS x")
	a.setSelection(0, len([]rune("SELECT 1 AS x")))
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.runSQL()
	pollResult(t, a, tt)
	logs := readLogs(t, dir)
	if !strings.Contains(logs, `[exec]`) || !strings.Contains(logs, "SELECT 1 AS x") {
		t.Fatalf("exec log missing sql/tag: %s", logs)
	}
	// 成功执行不再打印结果统计（rows/affected/truncated）。
	for _, bad := range []string{"rows=", "affected=", "truncated="} {
		if strings.Contains(logs, bad) {
			t.Fatalf("exec log must not contain query results (%s): %s", bad, logs)
		}
	}
}

func TestTruncateLogSQL(t *testing.T) {
	short := "SELECT 1"
	if got := truncateLogSQL(short); got != short {
		t.Fatalf("short sql changed: %q", got)
	}
	long := strings.Repeat("字", 250)
	got := truncateLogSQL(long)
	if !strings.HasSuffix(got, "...") || len([]rune(strings.TrimSuffix(got, "..."))) != 200 {
		t.Fatalf("truncate: %d runes, suffix ok=%v", len([]rune(got)), strings.HasSuffix(got, "..."))
	}
}

func TestGuardViewRecoversPanic(t *testing.T) {
	dir := initTestLogs(t)
	a := newConsoleRoot(t)
	a.guardView(func() { panic("boom") })
	if !strings.Contains(a.consoleErr, "内部错误") {
		t.Fatalf("panic must surface as UI error, got %q", a.consoleErr)
	}
	logs := readLogs(t, dir)
	if !strings.Contains(logs, "boom") || !strings.Contains(logs, "stack") {
		t.Fatalf("panic not logged with stack: %s", logs)
	}
}

func TestSettingsDebugLogToggle(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.LogPrefsPath = filepath.Join(t.TempDir(), "logging.json")
	t.Cleanup(func() { app.SetDebugLogs(false) })
	tt := openSettingsSection(t, a, locales.SettingsDebugTitle())
	tt.Scroll(360, 300, 0, 500) // 健康检查在上方，滚到日志开关
	tt.Frame()
	if a.settings.LogPrefs.Debug || app.DebugEnabled() {
		t.Fatal("debug logging must default to off")
	}
	if err := tt.Click(locales.SettingsDebugLogs()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.LogPrefs.Debug || !app.DebugEnabled() {
		t.Fatalf("toggle did not enable debug logging: %+v enabled=%v", a.settings.LogPrefs, app.DebugEnabled())
	}
	prefs, warn := app.LoadLogPrefs(a.settings.LogPrefsPath)
	if warn != "" || !prefs.Debug {
		t.Fatalf("prefs not persisted: %+v, %q", prefs, warn)
	}
	if err := tt.Click(locales.SettingsDebugLogs()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.LogPrefs.Debug || app.DebugEnabled() {
		t.Fatal("second toggle must disable debug logging")
	}
	prefs, warn = app.LoadLogPrefs(a.settings.LogPrefsPath)
	if warn != "" || prefs.Debug {
		t.Fatalf("disabled pref not persisted: %+v, %q", prefs, warn)
	}
}

func TestDebugLogsConnectionStages(t *testing.T) {
	dir := initTestLogs(t)
	app.SetDebugLogs(true)
	t.Cleanup(func() { app.SetDebugLogs(false) })
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	a.closeAllSessions()
	logs := readLogs(t, dir)
	for _, want := range []string{
		"DEBUG [conn] dial stages",
		"DEBUG [conn] session installed",
		"DEBUG [conn] session closed",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in debug logs:\n%s", want, logs)
		}
	}
}

func TestDebugLogsExecutionDetails(t *testing.T) {
	dir := initTestLogs(t)
	app.SetDebugLogs(true)
	t.Cleanup(func() { app.SetDebugLogs(false) })
	a := openForSelection(t)
	a.setActiveText("SELECT 1 AS x")
	a.setSelection(0, len([]rune("SELECT 1 AS x")))
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.runSQL()
	pollResult(t, a, tt)
	logs := readLogs(t, dir)
	for _, want := range []string{
		"DEBUG [exec] statement start",
		"DEBUG [exec] statement done",
		"rows=1",
		"query=true",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in debug logs:\n%s", want, logs)
		}
	}
}

func TestDebugLogsCompletionContext(t *testing.T) {
	dir := initTestLogs(t)
	app.SetDebugLogs(true)
	t.Cleanup(func() { app.SetDebugLogs(false) })
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "调试补全")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	menuAt(t, a, "select * from |", "u")
	logs := readLogs(t, dir)
	for _, want := range []string{
		"DEBUG [catalog] tables load start",
		"DEBUG [catalog] completion",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in debug logs:\n%s", want, logs)
		}
	}
}

func TestDebugLogsAIContextBudget(t *testing.T) {
	dir := initTestLogs(t)
	app.SetDebugLogs(true)
	t.Cleanup(func() { app.SetDebugLogs(false) })
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(prof.ID, "AI 调试")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.session.Catalog.finish(prof.ID, []string{"users"}, nil, "")
	a.ai.TestProvider = &fakeAIProvider{events: []ai.Event{
		{Kind: ai.EventText, Text: "FROM users"},
		{Kind: ai.EventDone},
	}}
	a.ai.Prefs.Model = "fake"
	text := "select * from us"
	a.setActiveText(text)
	a.setSelection(len(text), len(text))
	a.requestAICompletion()
	logs := readLogs(t, dir)
	for _, want := range []string{
		"DEBUG [ai] context snapshot",
		"source=base",
		"DEBUG [ai] context budget",
		"task=completion",
		"tokens=",
		"limit=",
		"dropped_tables=0",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in AI debug logs:\n%s", want, logs)
		}
	}
}

func TestDebugSlowTreeBuildDetails(t *testing.T) {
	dir := initTestLogs(t)
	app.SetDebugLogs(true)
	t.Cleanup(func() { app.SetDebugLogs(false) })
	oldWindow, oldSlow := frameStatsWindow, slowTreeBuild
	frameStatsWindow, slowTreeBuild = 0, 0
	t.Cleanup(func() { frameStatsWindow, slowTreeBuild = oldWindow, oldSlow })
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 800, 600)
	tt.Frame()
	logs := readLogs(t, dir)
	for _, want := range []string{
		"DEBUG [ui] slow tree build",
		"index_us=",
		"scan_us=",
		"leaves_us=",
		"detail_us=",
		"post_us=",
		"other_us=",
		"gc=",
		"heap_mb=",
		"slow_row_us=",
		"slow_comment=",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in slow tree build:\n%s", want, logs)
		}
	}
}

func TestDebugTreeBuildStats(t *testing.T) {
	dir := initTestLogs(t)
	app.SetDebugLogs(true)
	t.Cleanup(func() { app.SetDebugLogs(false) })
	oldWindow := frameStatsWindow
	frameStatsWindow = 0
	t.Cleanup(func() { frameStatsWindow = oldWindow })
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 800, 600)
	tt.Frame()
	tt.Frame()
	logs := readLogs(t, dir)
	for _, want := range []string{
		"DEBUG [ui] tree build stats",
		"builds=",
		"window=",
		"state=",
		"avg_us=",
		"max_us=",
		"rows=",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in tree build stats:\n%s", want, logs)
		}
	}
}
