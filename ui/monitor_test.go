package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func TestMonitorMenuOpensTab(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("监控"); err != nil {
		t.Fatal(err)
	}
	if a.tabs.ActiveTemp != monitorTabID(p.ID) {
		t.Fatalf("monitor not opened: %+v", a.tabs.TempOrder)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("监控") {
		t.Fatalf("monitor tab missing: %q", tt.Texts())
	}
	if tt.HasText(locales.MonitorConnecting()) {
		t.Fatalf("monitor stuck connecting: %q", tt.Texts())
	}
}

func TestOpenMonitorTabOncePerConnection(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.openMonitorTab(p)
	a.openMonitorTab(p)
	if len(a.tabs.TempOrder) != 1 || a.tabs.ActiveTemp != monitorTabID(p.ID) {
		t.Fatalf("order=%v active=%q", a.tabs.TempOrder, a.tabs.ActiveTemp)
	}
	if a.activeMonitorTab() == nil {
		t.Fatal("monitor tab must be active")
	}
}

// 从监控切到控制台，再点回监控标签必须立即重画：activateMonitor 既要切
// ActiveTemp，也要 bump tabs，否则视图停留在控制台/旧临时标签。
func TestReactivateMonitorFromConsole(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(p.ID, "查询")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console failed")
	}
	a.openMonitorTab(p)
	if a.tabs.ActiveTemp != monitorTabID(p.ID) {
		t.Fatalf("monitor not active: %q", a.tabs.ActiveTemp)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("switch back to console failed")
	}
	if a.tabs.ActiveTemp != "" {
		t.Fatalf("console must leave the monitor tab: %q", a.tabs.ActiveTemp)
	}
	a.activateMonitor(p.ID)
	if a.tabs.ActiveTemp != monitorTabID(p.ID) {
		t.Fatalf("monitor not reactivated: %q", a.tabs.ActiveTemp)
	}
	// 不靠额外帧修补：标签条本身必须在这一步就标记监控为激活。
	active := false
	for _, it := range a.tabs.Strip.Peek() {
		if it.Kind == tabMonitor && it.ID == monitorTabID(p.ID) {
			active = it.Active
		}
	}
	if !active {
		t.Fatal("monitor tab must be marked active immediately after activation")
	}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if _, ok := tt.Find(locales.MonitorRefresh()); !ok {
		t.Fatalf("monitor pane not rendered after reactivation: %v", tt.Texts())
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
	if a.tempActive() {
		t.Fatalf("temp tab still active: %q", a.tabs.ActiveTemp)
	}
}

func TestCleanupRemovedConnClosesMonitor(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.openMonitorTab(p)
	a.closeMonitorsOf(p.ID)
	if a.monitorByID(monitorTabID(p.ID)) != nil || a.tabs.ActiveTemp != "" {
		t.Fatalf("monitor not closed: %+v", a.tabs.TempOrder)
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
	if a.tempActive() {
		t.Fatalf("monitor still active: %q", a.tabs.ActiveTemp)
	}
}

type fakeMonitorSession struct {
	snap      *engine.MonitorSnapshot
	err       error
	detail    *engine.MonitorDetail
	detailErr error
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

func (s *fakeMonitorSession) MonitorDetail(context.Context) (*engine.MonitorDetail, error) {
	return s.detail, s.detailErr
}

type countingMonitorSession struct {
	fakeMonitorSession
	calls int
}

func (s *countingMonitorSession) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error) {
	s.calls++
	return s.fakeMonitorSession.MonitorSnapshot(ctx)
}

// 进入监控页立即抓一次，再按 interval 周期抓取；再次进入也立即刷新。
func TestMonitorEnterFetchesImmediately(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.interval = 5 * time.Second
	sess := &countingMonitorSession{fakeMonitorSession: fakeMonitorSession{
		snap: &engine.MonitorSnapshot{CapturedAt: time.Now()},
	}}
	tb.session = sess
	id := monitorTabID(p.ID)
	a.tabs.TempTabs[id] = tb
	a.tabs.TempOrder = append(a.tabs.TempOrder, id)

	before := time.Now()
	a.activateMonitor(p.ID)
	if sess.calls != 1 {
		t.Fatalf("entering monitor must fetch once, calls=%d", sess.calls)
	}
	if tb.nextAt.Before(before.Add(4 * time.Second)) {
		t.Fatalf("next fetch must wait for interval, nextAt=%v", tb.nextAt)
	}

	rec, err := a.consoleMgr().Create(p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	a.activateConsole(rec.ID)
	a.activateMonitor(p.ID)
	if sess.calls != 2 {
		t.Fatalf("re-entering monitor must fetch again, calls=%d", sess.calls)
	}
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
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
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
		Raw:         []engine.RawValue{{Name: "max_connections", Value: "100"}},
	}}
	tb.session, tb.snap = fk, fk.snap
	tb.interval = 5 * time.Second
	tb.nextAt = time.Now().Add(time.Hour)
	tb.samples = []monitorSample{monitorSampleFromSnapshot(fk.snap)}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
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
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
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
	tb.setSnapshot(&engine.MonitorSnapshot{Queries: []engine.QueryStat{
		{PID: "1", SQL: "select a", Running: true},
		{PID: "2", SQL: "select b", Running: false},
	}})
	tb.runningSig.Set(true)
	if got := a.monitorVisibleQueries(tb); len(got) != 1 || got[0].PID != "1" {
		t.Fatalf("running filter = %+v", got)
	}
	tb.runningSig.Set(false)
	tb.processSig.Set("select b")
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
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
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
			MemoryBytes: 2048,
			Values:      map[string]float64{"queries": float64(100 + i*10)},
		})
	}
	tb.snap = &engine.MonitorSnapshot{
		CapturedAt:  now.Add(10 * time.Second),
		Connections: &engine.ConnStat{Total: 7, Active: 1},
		Memory:      &engine.MemStat{Used: 2048},
	}
	tb.session = &fakeMonitorSession{snap: tb.snap}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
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
	var throughput, sessions, memory string
	for _, text := range tt.Texts() {
		switch {
		case strings.Contains(text, "QPS") && strings.Contains(text, " · "):
			throughput = text
		case strings.Contains(text, "连接 7") && strings.Contains(text, " · "):
			sessions = text
		case strings.Contains(text, "内存") && strings.Contains(text, " · "):
			memory = text
		}
	}
	if throughput == "" || sessions == "" || memory == "" {
		t.Fatalf("hover tooltips missing: throughput=%q sessions=%q memory=%q texts=%q",
			throughput, sessions, memory, tt.Texts())
	}
	timeOf := func(s string) string {
		if len(s) < 8 {
			return s
		}
		return s[:8]
	}
	if timeOf(throughput) != timeOf(sessions) || timeOf(throughput) != timeOf(memory) {
		t.Fatalf("charts not synchronized: throughput=%q sessions=%q memory=%q", throughput, sessions, memory)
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
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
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
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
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

func TestMonitorChartRendersThroughput(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	now := time.Now()
	for i := 0; i < 4; i++ {
		tb.samples = append(tb.samples, monitorSample{
			At: now.Add(time.Duration(i) * 5 * time.Second), ConnTotal: i + 1, ConnActive: i,
			Values: map[string]float64{"queries": float64(100 + i*10)},
		})
	}
	tb.snap = &engine.MonitorSnapshot{
		CapturedAt:  now.Add(15 * time.Second),
		Connections: &engine.ConnStat{Total: 4, Active: 3},
		Extra:       []engine.Metric{{Key: "queries", Value: 130, Counter: true}},
	}
	tb.session = &fakeMonitorSession{snap: tb.snap}
	tb.interval, tb.nextAt = 0, time.Time{}
	tb.chartSel = []int{1}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	for _, want := range []string{"吞吐", "连接/会话"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
}

func TestMonitorChartSpecsKindSpecific(t *testing.T) {
	samples := []monitorSample{
		{At: time.Now(), Values: map[string]float64{"queries": 100, "com_select": 10}},
		{At: time.Now().Add(5 * time.Second), Values: map[string]float64{"queries": 120, "com_select": 12}},
	}
	tb := &monitorTab{
		profile: app.ConnProfile{Kind: "mysql"},
		samples: samples,
		snap:    &engine.MonitorSnapshot{Connections: &engine.ConnStat{Total: 2, Active: 1}},
	}
	specs := monitorChartSpecs(tb)
	if len(specs) != 3 {
		t.Fatalf("mysql chart specs = %+v", specs)
	}
	if specs[2].Title != "命令" {
		t.Fatalf("mysql extra chart = %+v", specs[2].Title)
	}
}

func TestRedisMonitorPanels(t *testing.T) {
	a := newConsoleRoot(t)
	p := app.ConnProfile{Name: "R", Kind: "redis", Host: "127.0.0.1", Port: 6379, Protocol: "standalone"}
	added, err := a.store.AddProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	tb := a.newMonitorTab(added)
	tb.interval = 0
	tb.session = &fakeMonitorSession{}
	uptime := time.Hour
	tb.snap = &engine.MonitorSnapshot{
		CapturedAt: time.Now(), Version: "7.2.0", Uptime: &uptime,
		Connections: &engine.ConnStat{Total: 3, Max: 100},
		Memory:      &engine.MemStat{Used: 2048},
	}
	tb.setDetail(&engine.MonitorDetail{
		Info: []engine.InfoSection{
			{Name: "Server", Values: []engine.RawValue{
				{Name: "redis_version", Value: "7.2.0"},
				{Name: "os", Value: "Linux"},
			}},
			{Name: "Clients", Values: []engine.RawValue{
				{Name: "connected_clients", Value: "3"},
			}},
		},
		Keyspaces: []engine.KeyspaceStat{{Database: "db0", Keys: 3, Expires: 1, AvgTTL: time.Second}},
		Slowlog: []engine.SlowlogEntry{{
			ID: 7, At: time.Unix(1700000000, 0), Duration: 2 * time.Millisecond,
			Args: []string{"GET", "user:1"}, Client: "127.0.0.1:5555",
		}},
	})
	id := monitorTabID(added.ID)
	a.tabs.TempTabs[id] = tb
	a.tabs.TempOrder = append(a.tabs.TempOrder, id)
	a.tabs.ActiveTemp = id

	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	for _, want := range []string{"服务信息", "redis_version", "7.2.0", "键空间统计", "db0", "慢日志", "GET user:1", "Redis INFO", "connected_clients"} {
		if !tt.HasText(want) {
			t.Fatalf("%q missing: %v", want, tt.Texts())
		}
	}
}

func TestMonitorOpenWatchdog(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.opening = true
	tb.openAt = time.Now().Add(-monitorOpenTimeout - time.Second)
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if tb.opening {
		t.Fatal("watchdog should clear opening")
	}
	if tb.openErr != locales.MonitorConnectTimeout() {
		t.Fatalf("openErr = %q", tb.openErr)
	}
	if !tt.HasText(locales.MonitorConnectTimeout()) {
		t.Fatalf("timeout not shown: %q", tt.Texts())
	}
}

// 采集中也画出真实标题的空白图，数据到达时标题与高度不会跳变。
func TestMonitorPlaceholderChartsWithRealTitles(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.profile.Kind = "postgres"
	tb.snap = &engine.MonitorSnapshot{
		CapturedAt:  time.Now(),
		Connections: &engine.ConnStat{Total: 1},
		Extra:       []engine.Metric{{Key: "xact_commit", Value: 1}, {Key: "tup_inserted", Value: 1}},
	}
	tb.session = &fakeMonitorSession{snap: tb.snap}
	tb.samples = []monitorSample{monitorSampleFromSnapshot(tb.snap)}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if !tt.HasText(locales.MonitorChartCollecting()) {
		t.Fatalf("collecting placeholder missing: %q", tt.Texts())
	}
	if !tt.HasText(locales.MonitorChartSessions()) {
		t.Fatalf("resolved chart title missing: %q", tt.Texts())
	}
}

// 首次采样失败时不能一直显示「连接中」：必须显示错误和重试入口。
func TestMonitorFirstSnapshotErrorShown(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.session = &fakeMonitorSession{}
	tb.err = "system.metrics: access denied"
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if !tt.HasText(locales.MonitorSnapshotFailed()) {
		t.Fatalf("snapshot error not shown: %q", tt.Texts())
	}
	if tt.HasText(locales.MonitorConnecting()) {
		t.Fatalf("must not keep showing connecting: %q", tt.Texts())
	}
}

func TestMonitorSnapshotWatchdog(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.session = &fakeMonitorSession{}
	tb.loading = true
	tb.loadAt = time.Now().Add(-monitorSnapshotTimeout - time.Second)
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if tb.loading {
		t.Fatal("watchdog should clear loading")
	}
	if tb.err != locales.MonitorSnapshotTimeout() {
		t.Fatalf("err = %q", tb.err)
	}
	if !tt.HasText(locales.MonitorSnapshotTimeout()) {
		t.Fatalf("snapshot timeout not shown: %q", tt.Texts())
	}
}

// 原始状态用固定高度表格（内部滚动），不再是一个自由增长的列表；
// 搜索框保持单行高度。
func TestMonitorRawStatusTable(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	p.Kind = "sqlite"
	tb := a.newMonitorTab(p)
	tb.setSnapshot(&engine.MonitorSnapshot{
		CapturedAt: time.Now(),
		Raw: []engine.RawValue{
			{Name: "file_size", Value: "16384"},
			{Name: "page_count", Value: "4"},
			{Name: "journal_mode", Value: "delete"},
		},
	})
	tb.session = &fakeMonitorSession{snap: tb.snap}
	tb.samples = []monitorSample{monitorSampleFromSnapshot(tb.snap)}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	for _, want := range []string{locales.MonitorRawName(), locales.MonitorRawValue(), "file_size", "16384", "journal_mode"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	input, ok := tt.Find(locales.MonitorRawSearch())
	if !ok {
		t.Fatalf("search input missing: %q", tt.Texts())
	}
	if input.H > 40 {
		t.Fatalf("search input too tall: %+v", input)
	}

	// 过滤后只剩匹配项。
	tb.rawSig.Set("page")
	tt.Frame()
	if tt.HasText("journal_mode") {
		t.Fatalf("filter did not drop rows: %q", tt.Texts())
	}
	if !tt.HasText("page_count") {
		t.Fatalf("filter dropped matching row: %q", tt.Texts())
	}
}

// 指标行按「Key : value」左对齐，值紧贴标签；分组最多 6 列、标题加粗放大。
func TestMonitorMetricLayout(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.snap = &engine.MonitorSnapshot{
		CapturedAt: time.Now(),
		Extra: []engine.Metric{
			{Key: "k1", Label: "Key one", Value: 1, Unit: "count"},
			{Key: "k2", Label: "Key two", Value: 2, Unit: "count"},
			{Key: "k3", Label: "Key three", Value: 3, Unit: "count"},
			{Key: "k4", Label: "Key four", Value: 4, Unit: "count"},
			{Key: "k5", Label: "Key five", Value: 5, Unit: "count"},
			{Key: "k6", Label: "Key six", Value: 6, Unit: "count"},
			{Key: "k7", Label: "Key seven", Value: 7, Unit: "count"},
		},
	}
	tb.session, tb.samples = &fakeMonitorSession{snap: tb.snap}, []monitorSample{monitorSampleFromSnapshot(tb.snap)}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.TempTabs[monitorTabID(p.ID)] = tb
	a.tabs.ActiveTemp = monitorTabID(p.ID)
	tt := newRootTester(t, a, 1600, 900)
	tt.Frame()

	// 前 6 个指标同一行，第 7 个换行。
	firsts := []string{"Key one", "Key two", "Key three", "Key four", "Key five", "Key six"}
	var rowY float32
	for i, label := range firsts {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q: %q", label, tt.Texts())
		}
		if i == 0 {
			rowY = r.Y
		} else if r.Y != rowY {
			t.Fatalf("%q not on the first row: y=%v want %v", label, r.Y, rowY)
		}
	}
	last, ok := tt.Find("Key seven")
	if !ok || last.Y <= rowY {
		t.Fatalf("7th metric should wrap to a new row: %+v", last)
	}

	// 「Key one : 1」：值与标签紧挨，不是推在最右。
	label, _ := tt.Find("Key one")
	value, ok := tt.Find("1")
	if !ok {
		t.Fatalf("missing value: %q", tt.Texts())
	}
	if value.X-label.X > 120 {
		t.Fatalf("value should sit next to its label: label=%+v value=%+v", label, value)
	}
}
