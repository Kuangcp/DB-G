package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/engine"
)

func TestMonitorMenuOpensTab(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("监控"); err != nil {
		t.Fatal(err)
	}
	if a.tabs.ActiveMonitor != p.ID {
		t.Fatalf("monitor not opened: %+v", a.tabs.MonitorOrder)
	}
	tt.Frame()
	if !tt.HasText("监控") {
		t.Fatalf("monitor tab missing: %q", tt.Texts())
	}
}

func TestOpenMonitorTabOncePerConnection(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.openMonitorTab(p)
	a.openMonitorTab(p)
	if len(a.tabs.MonitorOrder) != 1 || a.tabs.ActiveMonitor != p.ID {
		t.Fatalf("order=%v active=%q", a.tabs.MonitorOrder, a.tabs.ActiveMonitor)
	}
	if a.activeTabKind() != tabMonitor {
		t.Fatalf("kind = %v", a.activeTabKind())
	}
}

func TestCloseActiveMonitorReturnsToConsole(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console failed")
	}
	a.openMonitorTab(p)
	a.closeMonitorTab(p.ID)
	if a.tabs.ActiveMonitor != "" || a.activeTabKind() != tabConsole {
		t.Fatalf("active monitor=%q kind=%v", a.tabs.ActiveMonitor, a.activeTabKind())
	}
}

func TestCleanupRemovedConnClosesMonitor(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.openMonitorTab(p)
	a.closeMonitorsOf(p.ID)
	if len(a.tabs.MonitorOrder) != 0 || a.tabs.ActiveMonitor != "" {
		t.Fatalf("monitor not closed: %+v", a.tabs)
	}
}

func TestActivateConsoleLeavesMonitor(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	a.openMonitorTab(p)
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console failed")
	}
	if a.tabs.ActiveMonitor != "" || a.activeTabKind() != tabConsole {
		t.Fatalf("monitor still active: %q kind=%v", a.tabs.ActiveMonitor, a.activeTabKind())
	}
}

type fakeMonitorSession struct {
	snap *engine.MonitorSnapshot
	err  error
}

func (s *fakeMonitorSession) Open(context.Context) error { return nil }
func (s *fakeMonitorSession) Close() error               { return nil }
func (s *fakeMonitorSession) Caps() engine.Capabilities  { return 0 }
func (s *fakeMonitorSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return nil, errors.New("not used")
}
func (s *fakeMonitorSession) MonitorSnapshot(context.Context) (*engine.MonitorSnapshot, error) {
	return s.snap, s.err
}

func TestMonitorRateAndReset(t *testing.T) {
	prev := monitorSample{At: time.Unix(100, 0), Values: map[string]float64{"queries": 100}}
	curr := monitorSample{At: time.Unix(102, 0), Values: map[string]float64{"queries": 160}}
	if got := monitorRate(prev, curr, "queries"); got != 30 {
		t.Fatalf("rate = %v", got)
	}
	reset := monitorSample{At: time.Unix(103, 0), Values: map[string]float64{"queries": 5}}
	if got := monitorRate(curr, reset, "queries"); got != 0 {
		t.Fatalf("reset rate = %v", got)
	}
	if got := monitorRate(curr, curr, "queries"); got != 0 {
		t.Fatalf("zero dt rate = %v", got)
	}
}

func TestMonitorMetricGroup(t *testing.T) {
	cases := map[string]monitorGroup{
		"bytes_received":       monitorGroupTraffic,
		"wal_bytes":            monitorGroupTraffic,
		"com_select":           monitorGroupStatements,
		"tup_inserted":         monitorGroupStatements,
		"slow_queries":         monitorGroupStatements,
		"innodb_reads":         monitorGroupStorage,
		"blks_hit":             monitorGroupStorage,
		"os_memory_used":       monitorGroupStorage,
		"file_size":            monitorGroupStorage,
		"something_unexpected": monitorGroupOther,
	}
	for key, want := range cases {
		if got := monitorMetricGroup(key); got != want {
			t.Errorf("monitorMetricGroup(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestMonitorPaneGroupsMetrics(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.snap = &engine.MonitorSnapshot{
		CapturedAt:  time.Now(),
		Connections: &engine.ConnStat{Total: 7, Active: 1, Max: 151},
		Extra: []engine.Metric{
			{Key: "bytes_received", Label: "Bytes received", Value: 87.9, Unit: "count"},
			{Key: "bytes_sent", Label: "Bytes sent", Value: 2308.2, Unit: "count"},
			{Key: "com_select", Label: "SELECT statements", Value: 1, Unit: "count"},
			{Key: "innodb_reads", Label: "InnoDB disk reads", Value: 0, Unit: "count"},
			{Key: "custom_key", Label: "Custom metric", Value: 1, Unit: "count"},
		},
	}
	tb.session, tb.samples = &fakeMonitorSession{}, []monitorSample{monitorSampleFromSnapshot(tb.snap)}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	for _, want := range []string{
		"核心指标", "流量", "语句", "存储", "其他指标",
		"Bytes received", "Bytes sent", "SELECT statements", "InnoDB disk reads", "Custom metric",
	} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	// 同一块里的指标排成一行多列，分组按顺序垂直排列。
	recv, _ := tt.Find("Bytes received")
	sent, _ := tt.Find("Bytes sent")
	if recv.Y != sent.Y || sent.X <= recv.X {
		t.Fatalf("traffic metrics not side by side: recv=%+v sent=%+v", recv, sent)
	}
	lastY := float32(-1)
	for _, group := range []string{"核心指标", "流量", "语句", "存储", "其他指标"} {
		r, ok := tt.Find(group)
		if !ok || r.Y <= lastY {
			t.Fatalf("group %q out of order: %+v", group, r)
		}
		lastY = r.Y
	}
}

func TestMonitorBackoff(t *testing.T) {
	want := []time.Duration{3 * time.Second, 6 * time.Second, 12 * time.Second, 30 * time.Second, 30 * time.Second}
	for i, w := range want {
		if got := monitorBackoff(i+1, 5*time.Second); got != w {
			t.Fatalf("backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
}

func TestMonitorPaneRendersSnapshot(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	fk := &fakeMonitorSession{snap: &engine.MonitorSnapshot{
		CapturedAt:  time.Now(),
		Version:     "16.2",
		Connections: &engine.ConnStat{Total: 12, Active: 3, Max: 100},
		Queries:     []engine.QueryStat{{PID: "8421", User: "app", Database: "orders", SQL: "select 1", Running: true, Elapsed: 2 * time.Second}},
		Extra:       []engine.Metric{{Key: "qps", Value: 12, Unit: "count", Counter: true}},
		Raw:         []engine.KeyValue{{Name: "max_connections", Value: "100"}},
	}}
	tb.session, tb.snap = fk, fk.snap
	tb.interval = 5 * time.Second
	tb.nextAt = time.Now().Add(time.Hour)
	tb.samples = []monitorSample{monitorSampleFromSnapshot(fk.snap)}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	for _, want := range []string{"12", "3", "16.2"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
}

func TestMonitorIntervalOffStopsScheduling(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.session, tb.snap = &fakeMonitorSession{}, &engine.MonitorSnapshot{CapturedAt: time.Now()}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	if !tb.nextAt.IsZero() {
		t.Fatalf("nextAt = %v, want zero while auto refresh off", tb.nextAt)
	}
	if tb.loading {
		t.Fatal("auto refresh off must not start a request")
	}
}

func TestMonitorProcessFilter(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.snap = &engine.MonitorSnapshot{Queries: []engine.QueryStat{
		{PID: "1", SQL: "select a", Running: true},
		{PID: "2", SQL: "select b", Running: false},
	}}
	tb.runningOnly = true
	if got := a.monitorVisibleQueries(tb); len(got) != 1 || got[0].PID != "1" {
		t.Fatalf("running filter = %+v", got)
	}
	tb.runningOnly, tb.processFilter = false, "select b"
	if got := a.monitorVisibleQueries(tb); len(got) != 1 || got[0].PID != "2" {
		t.Fatalf("search filter = %+v", got)
	}
}

func TestMonitorChartDegradesWithFewSamples(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.snap = &engine.MonitorSnapshot{CapturedAt: time.Now(), Connections: &engine.ConnStat{Total: 1}}
	tb.session = &fakeMonitorSession{snap: tb.snap}
	tb.samples = []monitorSample{{At: time.Now(), ConnTotal: 1}}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	if !tt.HasText("采集中") {
		t.Fatalf("chart placeholder missing: %q", tt.Texts())
	}
}

func TestMonitorTimeAxisLabels(t *testing.T) {
	base := time.Date(2026, 12, 3, 0, 19, 0, 0, time.UTC)
	short := monitorTimeScale(base, base.Add(30*time.Second)).Ticks(3)
	if len(short) == 0 {
		t.Fatal("no ticks for a 30s span")
	}
	for _, tick := range short {
		if _, err := time.Parse("15:04:05", tick.Label); err != nil {
			t.Fatalf("short-span tick %q is not HH:MM:SS", tick.Label)
		}
	}
	long := monitorTimeScale(base, base.Add(10*time.Minute)).Ticks(3)
	if len(long) == 0 {
		t.Fatal("no ticks for a 10m span")
	}
	for _, tick := range long {
		if _, err := time.Parse("15:04", tick.Label); err != nil {
			t.Fatalf("long-span tick %q is not HH:MM", tick.Label)
		}
	}
}

func TestMonitorChartHoverShowsLinkedValues(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	now := time.Date(2026, 12, 3, 0, 19, 0, 0, time.Local)
	for i := 0; i < 3; i++ {
		tb.samples = append(tb.samples, monitorSample{
			At: now.Add(time.Duration(i) * 5 * time.Second), ConnTotal: 7, ConnActive: 1,
			Values: map[string]float64{"queries": float64(100 + i*10)},
		})
	}
	tb.snap = &engine.MonitorSnapshot{CapturedAt: now.Add(10 * time.Second), Connections: &engine.ConnStat{Total: 7, Active: 1}}
	tb.session = &fakeMonitorSession{snap: tb.snap}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	title, ok := tt.Find("吞吐")
	if !ok {
		t.Fatalf("throughput chart title missing: %q", tt.Texts())
	}
	tt.Move(title.X+title.W/2, title.Y+80)
	tt.Frame()
	if !tb.hoverOn {
		t.Fatal("hovering a chart must set the shared cursor")
	}
	var throughput, sessions string
	for _, text := range tt.Texts() {
		switch {
		case strings.Contains(text, "QPS") && strings.Contains(text, " · "):
			throughput = text
		case strings.Contains(text, "连接 7") && strings.Contains(text, " · "):
			sessions = text
		}
	}
	if throughput == "" || sessions == "" {
		t.Fatalf("hover tooltips missing: throughput=%q sessions=%q texts=%q", throughput, sessions, tt.Texts())
	}
	timeOf := func(s string) string {
		if len(s) < 8 {
			return s
		}
		return s[:8]
	}
	if timeOf(throughput) != timeOf(sessions) {
		t.Fatalf("charts not synchronized: throughput=%q sessions=%q", throughput, sessions)
	}
	tt.Move(2, 2)
	tt.Frame()
	if tb.hoverOn {
		t.Fatal("leaving the charts must clear the shared cursor")
	}
}

func TestMonitorChartWithSamplesDoesNotPanic(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	now := time.Now()
	for i := 0; i < 3; i++ {
		tb.samples = append(tb.samples, monitorSample{
			At: now.Add(time.Duration(i) * 5 * time.Second), ConnTotal: i + 1, ConnActive: i,
			Values: map[string]float64{"connections_total": float64(i + 1)},
		})
	}
	tb.snap = &engine.MonitorSnapshot{CapturedAt: now.Add(10 * time.Second), Connections: &engine.ConnStat{Total: 3, Active: 2}}
	tb.session = &fakeMonitorSession{snap: tb.snap}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
}

type fakeKiller struct {
	fakeMonitorSession
	killed []string
}

func (s *fakeKiller) KillQuery(_ context.Context, id string) error {
	s.killed = append(s.killed, id)
	return nil
}

func TestMonitorKillRequiresConfirm(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	fk := &fakeKiller{fakeMonitorSession: fakeMonitorSession{snap: &engine.MonitorSnapshot{
		CapturedAt: time.Now(),
		Queries:    []engine.QueryStat{{ID: "42@1700000000000000", PID: "42", Running: true, Killable: true}},
	}}}
	tb.session = fk
	tb.snap = fk.snap
	tb.interval = 0
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	a.requestMonitorKill(tb, fk.snap.Queries[0])
	if len(fk.killed) != 0 {
		t.Fatal("kill must wait for confirmation")
	}
	if !tb.killOpen {
		t.Fatal("confirmation modal must open")
	}
	a.confirmMonitorKill(tb)
	if len(fk.killed) != 1 || fk.killed[0] != "42@1700000000000000" {
		t.Fatalf("killed = %v", fk.killed)
	}
	if tb.killOpen {
		t.Fatal("modal must close after confirm")
	}
}
