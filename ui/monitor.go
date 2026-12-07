package ui

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

const monitorSessionLimit = 500

// monitorOpenTimeout 是监控独立会话建连的看门狗：底层驱动拨号可能不理会 Open
// 的 context，超时后先把界面从「连接中」挪到可重试的错误态。
const monitorOpenTimeout = 12 * time.Second

// monitorSnapshotTimeout 是单次采样看门狗，防止驱动忽略 context 时一直停在采集中。
const monitorSnapshotTimeout = 12 * time.Second

type monitorPage int

const (
	monitorOverview monitorPage = iota
	monitorProcesses
)

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// monitorTab 是一个数据源的临时监控标签；不落盘，一个连接一个。
type monitorTab struct {
	connID  string
	name    string
	profile app.ConnProfile

	session engine.Session
	opening bool
	openAt  time.Time
	openErr string

	snap     *engine.MonitorSnapshot
	samples  []monitorSample
	loading  bool
	loadAt   time.Time
	err      string
	seq      uint64
	nextAt   time.Time
	interval time.Duration
	failures int

	page          monitorPage
	sel           int
	runningOnly   bool
	rawFilter     string
	rawList       legacyListState
	processFilter string
	list          legacyListState

	chartSel   []int
	hoverOn    bool
	hoverOwner int
	hoverAt    time.Time

	killOpen   bool
	killTarget engine.QueryStat
	killing    bool
	sqlOpen    bool
	sqlTitle   string
	sqlText    string

	// Redis 专用明细。
	detail       *engine.MonitorDetail
	detailErr    string
	serverList   legacyListState
	keyspaceList legacyListState
	slowlogList  legacyListState
	infoList     legacyListState
	infoFilter   string
}

func monitorTabID(connID string) string { return "mon|" + connID }

func (t *monitorTab) tempID() string     { return monitorTabID(t.connID) }
func (t *monitorTab) tempConnID() string { return t.connID }

func (a *root) newMonitorTab(p app.ConnProfile) *monitorTab {
	name := p.Name
	if name == "" {
		name = p.ID
	}
	return &monitorTab{
		connID:      p.ID,
		name:        name,
		profile:     p,
		interval:    5 * time.Second,
		runningOnly: true,
		sel:         -1,
	}
}

func (a *root) monitorByID(id string) *monitorTab {
	t, _ := a.tabs.TempTabs[id].(*monitorTab)
	return t
}

// openMonitorTab 打开或激活一个数据源的监控标签；不支持的数据源直接忽略。
func (a *root) openMonitorTab(p app.ConnProfile) {
	defer a.bumpTabs()
	meta, ok := engine.Meta(p.Kind)
	if !ok || !meta.Monitor {
		return
	}
	if a.tabs.TempTabs == nil {
		a.tabs.TempTabs = map[string]tempTab{}
	}
	id := monitorTabID(p.ID)
	t := a.monitorByID(id)
	if t == nil {
		t = a.newMonitorTab(p)
		a.tabs.TempTabs[id] = t
		a.tabs.TempOrder = append(a.tabs.TempOrder, id)
		app.LogInfo("monitor", "open", "conn", p.Name, "kind", p.Kind)
	}
	a.activateMonitor(p.ID)
}

// activateMonitor 切到监控标签；监控标签不拥有编辑器/结果网格。
func (a *root) activateMonitor(connID string) {
	defer a.bumpResult()
	id := monitorTabID(connID)
	if a.monitorByID(id) == nil {
		return
	}
	if a.tabs.ActiveTemp == id {
		return
	}
	if a.viewerActive() {
		a.leaveViewer()
	}
	a.tabs.ActiveTemp = id
	if a.tabs.ConsoleGrid == nil {
		a.tabs.ConsoleGrid = newGridState()
	}
	a.grid = a.tabs.ConsoleGrid
	a.stopInlineEdit()
	a.edit.CellOpen, a.edit.PreviewOpen, a.grid.filterOpen = false, false, false
	a.touchConsoleMRU("mon:" + id)
}

func (a *root) monitorActive() bool { return a.activeMonitorTab() != nil }

func (a *root) activeMonitorTab() *monitorTab {
	return a.monitorByID(a.tabs.ActiveTemp)
}

func (a *root) closeMonitorTab(connID string) {
	defer a.bumpTabs()
	a.closeMonitorTabID(monitorTabID(connID))
}

func (a *root) closeMonitorTabID(id string) {
	defer a.bumpTabs()
	t := a.monitorByID(id)
	if t == nil {
		return
	}
	t.seq++
	if t.session != nil {
		_ = t.session.Close()
		t.session = nil
	}
	delete(a.tabs.TempTabs, id)
	for i, v := range a.tabs.TempOrder {
		if v == id {
			a.tabs.TempOrder = append(a.tabs.TempOrder[:i], a.tabs.TempOrder[i+1:]...)
			break
		}
	}
	if a.tabs.ActiveTemp == id {
		a.tabs.ActiveTemp = ""
		if a.tabs.ConsoleGrid == nil {
			a.tabs.ConsoleGrid = newGridState()
		}
		a.grid = a.tabs.ConsoleGrid
	}
	app.LogInfo("monitor", "close", "conn", t.name)
}

// closeMonitorsOf 关闭某个数据源的全部监控标签（删连接/改目标/同步刷新时用）。
func (a *root) closeMonitorsOf(connID string) {
	defer a.bumpTabs()
	for _, id := range append([]string(nil), a.tabs.TempOrder...) {
		if t := a.monitorByID(id); t != nil && t.connID == connID {
			a.closeMonitorTabID(id)
		}
	}
}

func (a *root) ensureMonitorSession(t *monitorTab) {
	if t == nil || t.session != nil || t.opening {
		return
	}
	t.opening = true
	t.openAt = time.Now()
	t.openErr = ""
	seq := t.seq
	app.LogInfo("monitor", "session open", "conn", t.name, "kind", t.profile.Kind,
		"host", t.profile.Host, "port", t.profile.Port, "protocol", t.profile.Protocol)

	var (
		sess engine.Session
		err  error
	)
	a.runBackground(func() {
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		sess, err = engine.Open(engineProfile(t.profile))
		if err != nil {
			sess = nil
		} else if err = sess.Open(ctx); err != nil {
			_ = sess.Close()
			sess = nil
		} else if _, ok := sess.(engine.Monitorer); !ok {
			_ = sess.Close()
			sess = nil
			err = engine.ErrUnsupported
		}
		if err != nil {
			app.LogWarn("monitor", "session open failed", "conn", t.name, "kind", t.profile.Kind,
				"elapsed", time.Since(started).Round(time.Millisecond), "err", app.ErrorText(err))
			return
		}
		app.LogInfo("monitor", "session opened", "conn", t.name, "kind", t.profile.Kind,
			"elapsed", time.Since(started).Round(time.Millisecond))
	}, func() {
		if a.monitorByID(monitorTabID(t.connID)) != t || t.seq != seq {
			if sess != nil {
				_ = sess.Close()
			}
			return
		}
		t.opening = false
		t.openAt = time.Time{}
		if err != nil {
			t.openErr = app.ErrorText(err)
			t.failures++
			if t.interval > 0 {
				t.nextAt = time.Now().Add(monitorBackoff(t.failures, t.interval))
			}
			return
		}
		t.session = sess
		t.openErr = ""
		t.failures = 0
		a.startMonitorRefresh(t)
	})
}

func (a *root) startMonitorRefresh(t *monitorTab) {
	if t == nil {
		return
	}
	if t.interval > 0 {
		t.nextAt = time.Now().Add(t.interval)
	}
	a.refreshMonitor(t)
}

func (a *root) refreshMonitor(t *monitorTab) {
	if t == nil || t.loading {
		return
	}
	if t.session == nil {
		a.ensureMonitorSession(t)
		return
	}
	mon, ok := t.session.(engine.Monitorer)
	if !ok {
		t.err = app.ErrorText(engine.ErrUnsupported)
		return
	}
	t.loading = true
	t.loadAt = time.Now()
	t.seq++
	seq := t.seq
	first := len(t.samples) == 0
	detailer, _ := t.session.(engine.MonitorDetailer)
	var (
		snap      *engine.MonitorSnapshot
		detail    *engine.MonitorDetail
		detailErr error
		err       error
	)
	a.runBackground(func() {
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		snap, err = mon.MonitorSnapshot(ctx)
		if err == nil && detailer != nil {
			detail, detailErr = detailer.MonitorDetail(ctx)
		}
		if err != nil {
			app.LogWarn("monitor", "snapshot failed", "conn", t.name, "kind", t.profile.Kind,
				"elapsed", time.Since(started).Round(time.Millisecond), "err", app.ErrorText(err))
			return
		}
		if first {
			app.LogInfo("monitor", "first snapshot", "conn", t.name, "kind", t.profile.Kind,
				"elapsed", time.Since(started).Round(time.Millisecond))
		}
	}, func() {
		if a.monitorByID(monitorTabID(t.connID)) != t || t.seq != seq {
			return
		}
		t.loading = false
		t.loadAt = time.Time{}
		if err != nil {
			t.err = app.ErrorText(err)
			t.failures++
			if t.interval > 0 {
				t.nextAt = time.Now().Add(monitorBackoff(t.failures, t.interval))
			}
			return
		}
		t.err = ""
		t.failures = 0
		t.snap = snap
		t.detail = detail
		t.detailErr = ""
		if detailErr != nil {
			t.detailErr = app.ErrorText(detailErr)
		}
		t.samples = append(t.samples, monitorSampleFromSnapshot(snap))
		if len(t.samples) > monitorSampleLimit {
			t.samples = t.samples[len(t.samples)-monitorSampleLimit:]
		}
		if t.interval > 0 {
			t.nextAt = time.Now().Add(t.interval)
		}
	})
}

func (a *root) monitorPane() {
	c := ui.Current()
	t := a.activeMonitorTab()
	if t == nil {
		return
	}
	defer a.monitorKillModal(t)
	defer a.monitorSQLModal(t)
	now := c.Now()
	if t.opening && !t.openAt.IsZero() && now.Sub(t.openAt) > monitorOpenTimeout {
		// 驱动拨号可能不理会 Open 的 context：先作废这次建连并给出可重试的错误，
		// 迟到的结果由 seq 不匹配的回调负责关掉会话。
		t.opening, t.openAt = false, time.Time{}
		t.seq++
		t.openErr = locales.MonitorConnectTimeout()
		t.failures++
		if t.interval > 0 {
			t.nextAt = time.Now().Add(monitorBackoff(t.failures, t.interval))
		}
		app.LogWarn("monitor", "session open watchdog", "conn", t.name, "kind", t.profile.Kind)
	}
	if t.loading && !t.loadAt.IsZero() && now.Sub(t.loadAt) > monitorSnapshotTimeout {
		t.loading, t.loadAt = false, time.Time{}
		t.seq++
		t.err = locales.MonitorSnapshotTimeout()
		t.failures++
		if t.interval > 0 {
			t.nextAt = time.Now().Add(monitorBackoff(t.failures, t.interval))
		}
		app.LogWarn("monitor", "snapshot watchdog", "conn", t.name, "kind", t.profile.Kind)
	}
	if t.session == nil && !t.opening && (t.openErr == "" || (!t.nextAt.IsZero() && now.After(t.nextAt))) {
		a.ensureMonitorSession(t)
	}

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(8)).Children(func() {
		a.monitorHeader(t)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.opening || (t.session == nil && t.openErr == "") {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				ui.Text(locales.MonitorConnecting()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			})
			a.monitorPlaceholderCharts(t)
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.openErr != "" {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(locales.MonitorConnectFailed()+": "+t.openErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger), style.SingleLine(true))
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes t.openErr, t.failures, t.nextAt, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.MonitorRetry()).OnClick(func() {
					t.openErr, t.failures, t.nextAt = "", 0, time.Time{}
					a.ensureMonitorSession(t)
				})
			})
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.err != "" {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(locales.MonitorSnapshotFailed()+": "+t.err).Style(style.FontSize(12), style.TextColor(style.Palette.Danger), style.SingleLine(true))
				ui.Spacer()
				ui.Button(locales.MonitorRetry()).OnClick(func() {
					t.failures = 0
					a.startMonitorRefresh(t)
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.snap == nil {
			if t.err == "" {
				ui.Text(locales.MonitorConnecting()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
			a.monitorPlaceholderCharts(t)
			return
		}
		if t.profile.Kind == "redis" {
			a.monitorOverview(t)
			return
		}
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.Segmented(ptrSignal((*int)(&t.page)), locales.MonitorOverview(), locales.MonitorProcesses())) {
			// 切换分段只改本地状态。
		}
		switch t.page {
		case monitorOverview:
			a.monitorOverview(t)
		default:
			a.monitorProcesses(t)
		}
	})

	if t.session != nil && t.interval > 0 && !t.loading && !now.Before(t.nextAt) {
		a.startMonitorRefresh(t)
	}
	if t.interval > 0 {
		if d := time.Until(t.nextAt); d > 0 {
			// TODO(mygo 1.0): c.After(d, func(){}) asked for a frame later; c.After(d, fn, func(){}) runs fn then (returning a cancel func): change state in fn
			c.After(d, func() {})
		}
	}
	if t.opening && !t.openAt.IsZero() {
		if d := time.Until(t.openAt.Add(monitorOpenTimeout)); d > 0 {
			// TODO(mygo 1.0): c.After(d, func(){}) asked for a frame later; c.After(d, fn, func(){}) runs fn then (returning a cancel func): change state in fn
			c.After(d, func() {})
		}
	}
	if t.loading && !t.loadAt.IsZero() {
		if d := time.Until(t.loadAt.Add(monitorSnapshotTimeout)); d > 0 {
			// TODO(mygo 1.0): c.After(d, func(){}) asked for a frame later; c.After(d, fn, func(){}) runs fn then (returning a cancel func): change state in fn
			c.After(d, func() {})
		}
	}
}

func (a *root) monitorHeader(t *monitorTab) {
	ui.Row().Style(style.Height(30), style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if icon := connKindIcon(t.profile.Kind); icon != nil {
			// TODO(mygo 1.0): .TextColor(connKindColor(t.profile.Kind)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon).Style(style.FontSize(16), style.TextColor(connKindColor(t.profile.Kind)))
		}
		ui.Text(t.name).Style(style.FontSize(14), style.FontWeight(style.Bold))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.snap != nil && t.snap.Version != "" {
			ui.Text(t.snap.Version).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}
		ui.Spacer()
		ui.MenuButton(monitorIntervalLabel(t.interval), func(menu *ui.Menu) {
			for _, d := range []time.Duration{0, time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second} {
				// TODO(mygo 1.0): this handler changes t.interval, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				menu.Item(monitorIntervalLabel(d)).Checked(t.interval == d).OnClick(func() {
					t.interval = d
					t.failures = 0
					if d == 0 {
						t.nextAt = time.Time{}
					} else {
						t.nextAt = time.Now().Add(d)
					}
				})
			}
		})
		// TODO(mygo 1.0): this handler changes t.failures, t.openErr, t.nextAt, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		iconButtonPlain(iconRefresh, locales.MonitorRefresh(), style.Palette.TextMuted).OnClick(func() {
			t.failures = 0
			if t.session == nil {
				t.openErr, t.nextAt = "", time.Time{}
				a.ensureMonitorSession(t)
			} else {
				a.startMonitorRefresh(t)
			}
		})
		iconButtonPlain(iconClose, locales.TabMenuClose(), style.Palette.TextMuted).OnClick(func() {
			a.deferUI(func() { a.closeMonitorTab(t.connID) })
		})
	})
}

func (a *root) monitorOverview(t *monitorTab) {
	ui.ScrollView().Style(style.Grow(1)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(10), style.Padding(8, 0, 16, 0)).Children(func() {
			a.monitorCards(t)
			a.monitorCharts(t)
			if t.profile.Kind == "redis" {
				a.monitorRedisPanels(t)
			} else {
				a.monitorRawStatus(t)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(t.snap.Warnings) > 0 {
				warn := strings.Join(t.snap.Warnings, "; ")
				ui.Text(locales.MonitorWarnings()+": "+warn).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(warn)
			}
		})
	})
}

func (a *root) monitorCards(t *monitorTab) {
	snap := t.snap
	if snap == nil {
		return
	}
	latest, hasLatest := monitorLatestSample(t.samples)
	prev := monitorPreviousSample(t.samples)
	used := map[string]bool{
		"connections_total": true, "connections_active": true,
		"threads_connected": true, "threads_running": true,
		"queries": true, "xact_commit": true, "xact_rollback": true, "cache_hit": true,
	}
	grouped := make([][]monitorMetric, monitorGroupCount)
	add := func(group monitorGroup, label, value, tip string) {
		grouped[group] = append(grouped[group], monitorMetric{label: label, value: value, tip: tip})
	}

	if hasLatest {
		if _, ok := latest.Values["queries"]; ok && prev != nil {
			add(monitorGroupOverview, locales.MonitorQPS(), formatMonitorRate(monitorRate(*prev, latest, "queries")), "")
		}
		_, hasCommit := latest.Values["xact_commit"]
		_, hasRollback := latest.Values["xact_rollback"]
		if (hasCommit || hasRollback) && prev != nil {
			add(monitorGroupOverview, locales.MonitorTPS(), formatMonitorRate(monitorRate(*prev, latest, "xact_commit")+monitorRate(*prev, latest, "xact_rollback")), "")
		}
	}
	if snap.Connections != nil {
		value := fmt.Sprintf("%d", snap.Connections.Total)
		if snap.Connections.Max > 0 {
			value = fmt.Sprintf("%d / %d", snap.Connections.Total, snap.Connections.Max)
		}
		add(monitorGroupOverview, locales.MonitorConnections(), value, "")
		if t.profile.Kind != "redis" {
			add(monitorGroupOverview, locales.MonitorRunningQueries(), fmt.Sprintf("%d", snap.Connections.Active), "")
		}
	}
	if snap.CPU == nil {
		add(monitorGroupOverview, locales.MonitorCPU(), "—", locales.MonitorUnsupported())
	} else if snap.CPU.Percent > 0 {
		add(monitorGroupOverview, locales.MonitorCPU(), fmt.Sprintf("%.1f%%", snap.CPU.Percent), "")
	} else if snap.CPU.HasLoad {
		add(monitorGroupOverview, locales.MonitorCPU(), fmt.Sprintf("load %.2f", snap.CPU.Load1), "")
	}
	if snap.Memory == nil {
		add(monitorGroupOverview, locales.MonitorMemory(), "—", locales.MonitorUnsupported())
	} else {
		value := humanBytes(snap.Memory.Used)
		if snap.Memory.Total > 0 {
			value += " / " + humanBytes(snap.Memory.Total)
		}
		add(monitorGroupOverview, locales.MonitorMemory(), value, "")
	}
	if m, ok := monitorExtra(snap, "cache_hit"); ok {
		add(monitorGroupOverview, locales.MonitorCacheHit(), fmt.Sprintf("%.1f%%", m.Value), "")
	}
	if snap.Uptime != nil {
		add(monitorGroupOverview, locales.MonitorUptime(), formatMonitorDuration(*snap.Uptime), "")
	}
	for _, m := range snap.Extra {
		if used[m.Key] {
			continue
		}
		add(monitorMetricGroup(m.Key), m.Label, monitorMetricValue(t, m), "")
	}

	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		for group := monitorGroup(0); group < monitorGroupCount; group++ {
			if len(grouped[group]) == 0 {
				continue
			}
			monitorMetricSection(monitorGroupTitle(group), grouped[group])
		}
	})
}

// monitorGroup 是概览页指标块的类型；同类指标放在同一个表格里。
type monitorGroup int

const (
	monitorGroupOverview monitorGroup = iota
	monitorGroupTraffic
	monitorGroupStatements
	monitorGroupStorage
	monitorGroupOther
	monitorGroupCount
)

type monitorMetric struct {
	label, value, tip string
}

// monitorMetricGroup 按指标键把驱动返回的附加指标归到展示分组。
// 未知键落到「其他指标」，新驱动不用改这里也能显示。
func monitorMetricGroup(key string) monitorGroup {
	switch key {
	case "bytes_received", "bytes_sent", "wal_bytes":
		return monitorGroupTraffic
	case "queries", "com_select", "com_insert", "com_update", "com_delete", "slow_queries",
		"xact_commit", "xact_rollback", "deadlocks", "temp_files":
		return monitorGroupStatements
	case "innodb_read_requests", "innodb_reads", "innodb_buffer_pool_bytes_data",
		"database_size", "file_size", "freelist_count":
		return monitorGroupStorage
	}
	switch {
	case strings.HasPrefix(key, "tup_"):
		return monitorGroupStatements
	case strings.HasPrefix(key, "blks_"),
		strings.HasPrefix(key, "os_memory_"),
		strings.HasPrefix(key, "page_"):
		return monitorGroupStorage
	}
	return monitorGroupOther
}

func monitorGroupTitle(group monitorGroup) string {
	switch group {
	case monitorGroupTraffic:
		return locales.MonitorGroupTraffic()
	case monitorGroupStatements:
		return locales.MonitorGroupStatements()
	case monitorGroupStorage:
		return locales.MonitorGroupStorage()
	case monitorGroupOther:
		return locales.MonitorGroupOther()
	default:
		return locales.MonitorGroupOverview()
	}
}

// monitorMetricSection 把一个分组画成块：标题 + 最多六列的左对齐「Key : value」。
func monitorMetricSection(title string, metrics []monitorMetric) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(8), style.Gap(6), style.Background(style.Palette.
		Surface), style.BorderWidth(1), style.BorderColor(style.Palette.
		Border), style.Radius(6)).
		Children(func() {
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(style.Bold))
			ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(6, style.Fr(1))), style.GapX(16), style.GapY(6)).Children(func() {
				for _, metric := range metrics {
					ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Baseline)).Children(func() {
						label := ui.Text(metric.label).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						ui.Text(":").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
						value := ui.Text(metric.value).Style(style.FontSize(13), style.FontWeight(style.Bold), style.SingleLine(true))
						if metric.tip != "" {
							label.Tooltip(metric.tip)
							value.Tooltip(metric.tip)
						}
					})
				}
			})
		})
}

func monitorLatestSample(samples []monitorSample) (monitorSample, bool) {
	if len(samples) == 0 {
		return monitorSample{}, false
	}
	return samples[len(samples)-1], true
}

func monitorPreviousSample(samples []monitorSample) *monitorSample {
	if len(samples) < 2 {
		return nil
	}
	return &samples[len(samples)-2]
}

func monitorMetricValue(t *monitorTab, m engine.Metric) string {
	if m.Counter {
		prev := monitorPreviousSample(t.samples)
		if prev == nil || len(t.samples) == 0 {
			return "—"
		}
		return formatMonitorRate(monitorRate(*prev, t.samples[len(t.samples)-1], m.Key))
	}
	if m.Text != "" {
		return m.Text
	}
	switch m.Unit {
	case "bytes":
		return humanBytes(int64(m.Value))
	case "percent":
		return fmt.Sprintf("%.1f%%", m.Value)
	case "seconds":
		return formatMonitorDuration(time.Duration(m.Value * float64(time.Second)))
	case "count":
		return fmt.Sprintf("%.0f", m.Value)
	default:
		return fmt.Sprintf("%.1f", m.Value)
	}
}

func monitorExtra(s *engine.MonitorSnapshot, key string) (engine.Metric, bool) {
	if s == nil {
		return engine.Metric{}, false
	}
	for _, m := range s.Extra {
		if m.Key == key {
			return m, true
		}
	}
	return engine.Metric{}, false
}

func (a *root) monitorRawStatus(t *monitorTab) {
	ui.Column().Style(style.Gap(4)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(locales.MonitorRawStatus()).Style(style.FontSize(12), style.FontWeight(style.Bold))
			ui.Textf("%d", len(t.snap.Raw)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		})
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep t.rawFilter in a *ui.Signal and pass it
		ui.TextInput(ptrSignal(&t.rawFilter)).Placeholder(locales.MonitorRawSearch()).
			Label(locales.MonitorRawSearch()).Style(style.Padding(3, 6), style.Radius(4), style.Width(style.Fill))
		filter := strings.ToLower(strings.TrimSpace(t.rawFilter))
		rows := make([]engine.RawValue, 0, len(t.snap.Raw))
		for _, kv := range t.snap.Raw {
			if filter != "" && !strings.Contains(strings.ToLower(kv.Name+" "+kv.Value), filter) {
				continue
			}
			rows = append(rows, kv)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(rows) == 0 {
			ui.Text(locales.MonitorUnsupported()).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			return
		}
		// 与 Redis INFO 表一致：表格固定高度、内部滚动，避免外层滚动区被长列表撑开。
		cols := []ui.TableColumn{
			{Title: locales.MonitorRawName(), Width: 260},
			{Title: locales.MonitorRawValue()},
		}
		// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: legacyTable(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
		legacyTable(&t.rawList, cols, len(rows), func(row, col int) {
			if row < 0 || row >= len(rows) {
				return
			}
			kv := rows[row]
			text := kv.Name
			if col == 1 {
				text = kv.Value
			}
			ui.Text(text).Style(style.FontSize(12), style.SingleLine(true)).Tooltip(text)
		}).Style(style.Height(420), style.Margin(0, redisTableRightGap, 0, 0))
	})
}

func (a *root) monitorProcesses(t *monitorTab) {
	rows := a.monitorVisibleQueries(t)
	if t.sel >= len(rows) {
		t.sel = -1
	}
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep t.processFilter in a *ui.Signal and pass it
		ui.TextInput(ptrSignal(&t.processFilter)).Placeholder(locales.MonitorFilter()).Style(style.Padding(3, 6), style.Radius(4), style.Width(style.Fill), style.Height(style.Fill))
		// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep t.runningOnly in a *ui.Signal and pass it
		ui.Checkbox(ptrSignal(&t.runningOnly), locales.MonitorRunningOnly()).Label(locales.MonitorRunningOnly())
		ui.Spacer()
		ui.Textf("%d", len(rows)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
	})
	var selected engine.QueryStat
	hasSelected := t.sel >= 0 && t.sel < len(rows)
	if hasSelected {
		selected = rows[t.sel]
	}
	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Button(locales.MonitorKillSelected()).
			Disabled(!hasSelected || !selected.Killable || t.killing).OnClick(func() {
			a.requestMonitorKill(t, selected)
		})
		// TODO(mygo 1.0): this handler changes t.sqlText, t.sqlTitle, t.sqlOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(locales.MonitorViewSQL()).
			Disabled(!hasSelected || selected.SQL == "").OnClick(func() {
			t.sqlText, t.sqlTitle, t.sqlOpen = selected.SQL, selected.PID, true
		})
		ui.Spacer()
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(rows) == 0 {
		ui.Text(locales.MonitorNoQueries()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(6))
		return
	}
	t.list.Selected = &t.sel
	cols := []ui.TableColumn{
		{Title: locales.MonitorPID(), Width: 70, Sortable: true},
		{Title: locales.MonitorUser(), Width: 90, Sortable: true},
		{Title: locales.MonitorDatabase(), Width: 100, Sortable: true},
		{Title: locales.MonitorState(), Width: 90, Sortable: true},
		{Title: locales.MonitorWait(), Width: 100, Sortable: true},
		{Title: locales.MonitorCommand(), Width: 80, Sortable: true},
		{Title: locales.MonitorElapsed(), Width: 70, Sortable: true},
		{Title: locales.MonitorClient(), Width: 120, Sortable: true},
		{Title: locales.MonitorSQL(), Sortable: false},
	}
	// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: legacyTable(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
	legacyTable(&t.list, cols, len(rows), func(row, col int) {
		q := rows[row]
		color := style.Palette.Text
		if q.Own {
			color = style.Palette.Accent
		}
		cell := func(text string) {
			ui.Text(text).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true))
		}
		switch col {
		case 0:
			cell(q.PID)
		case 1:
			cell(q.User)
		case 2:
			cell(q.Database)
		case 3:
			cell(q.State)
		case 4:
			cell(q.Wait)
		case 5:
			cell(q.Command)
		case 6:
			cell(formatMonitorDuration(q.Elapsed))
		case 7:
			cell(q.Client)
		case 8:
			text := ui.Text(q.SQL).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true))
			if q.SQL != "" {
				text.Tooltip(q.SQL)
			}
		}
	}).Style(style.Grow(1))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t.snap.QueriesTruncated {
		ui.Text(locales.MonitorTruncated(monitorSessionLimit)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
	}
}

func (a *root) monitorVisibleQueries(t *monitorTab) []engine.QueryStat {
	if t.snap == nil {
		return nil
	}
	filter := strings.ToLower(strings.TrimSpace(t.processFilter))
	out := make([]engine.QueryStat, 0, len(t.snap.Queries))
	for _, q := range t.snap.Queries {
		if t.runningOnly && !q.Running {
			continue
		}
		if filter != "" {
			text := strings.ToLower(strings.Join([]string{
				q.PID, q.User, q.Database, q.State, q.Wait, q.Command, q.Client, q.SQL,
			}, " "))
			if !strings.Contains(text, filter) {
				continue
			}
		}
		out = append(out, q)
	}
	monitorSortQueries(out, t.list.Sort)
	return out
}

func monitorIntervalLabel(d time.Duration) string {
	if d <= 0 {
		return locales.MonitorIntervalOff()
	}
	return locales.MonitorIntervalSeconds(int(d / time.Second))
}

func monitorSortQueries(rows []engine.QueryStat, order *ui.SortOrder) {
	if order == nil || len(rows) < 2 {
		return
	}
	compare := func(a, b engine.QueryStat) int {
		switch order.Column {
		case locales.MonitorPID():
			ai, aerr := strconv.Atoi(a.PID)
			bi, berr := strconv.Atoi(b.PID)
			if aerr == nil && berr == nil {
				switch {
				case ai < bi:
					return -1
				case ai > bi:
					return 1
				}
				return 0
			}
			return strings.Compare(a.PID, b.PID)
		case locales.MonitorUser():
			return strings.Compare(a.User, b.User)
		case locales.MonitorDatabase():
			return strings.Compare(a.Database, b.Database)
		case locales.MonitorState():
			return strings.Compare(a.State, b.State)
		case locales.MonitorWait():
			return strings.Compare(a.Wait, b.Wait)
		case locales.MonitorCommand():
			return strings.Compare(a.Command, b.Command)
		case locales.MonitorElapsed():
			switch {
			case a.Elapsed < b.Elapsed:
				return -1
			case a.Elapsed > b.Elapsed:
				return 1
			}
			return 0
		case locales.MonitorClient():
			return strings.Compare(a.Client, b.Client)
		}
		return 0
	}
	sort.SliceStable(rows, func(i, j int) bool {
		cmp := compare(rows[i], rows[j])
		if order.Descending {
			return cmp > 0
		}
		return cmp < 0
	})
}

func (a *root) requestMonitorKill(t *monitorTab, q engine.QueryStat) {
	if t == nil || q.ID == "" || !q.Killable {
		return
	}
	t.killTarget = q
	t.killOpen = true
}

func (a *root) confirmMonitorKill(t *monitorTab) {
	if t == nil || t.killing {
		return
	}
	t.killOpen = false
	killer, ok := t.session.(engine.QueryKiller)
	if !ok {
		a.toastError(locales.MonitorUnsupported())
		return
	}
	target := t.killTarget
	t.killing = true
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = killer.KillQuery(ctx, target.ID)
	}, func() {
		if a.monitorByID(monitorTabID(t.connID)) != t {
			return
		}
		t.killing = false
		if err != nil {
			if ue, ok := engine.AsUserError(err); ok && ue.Code == engine.ErrQueryGone {
				a.toastInfo(locales.MonitorAlreadyFinished())
			} else {
				a.toastError(app.ErrorText(err))
			}
		} else {
			a.toastInfo(locales.MonitorKillSent())
		}
		a.startMonitorRefresh(t)
	})
}

func (a *root) monitorKillModal(t *monitorTab) {
	if !t.killOpen {
		return
	}

	target := t.killTarget
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep t.killOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&t.killOpen, func() {
		ui.Text(locales.MonitorKillConfirmTitle()).Style(style.FontWeight(style.Bold))
		ui.Text(locales.MonitorKillConfirmBody()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		ui.Textf("%s: %s   %s@%s", locales.MonitorPID(), target.PID, target.User, target.Database).
			Style(style.FontSize(12), style.SingleLine(true))
		sqlText := target.SQL
		if sqlText == "" {
			sqlText = "—"
		}
		ui.Text(sqlText).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(sqlText)
		ui.Spacer()
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes t.killOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				t.killOpen = false
			})
			ui.PrimaryButton(locales.MonitorKill()).OnClick(func() {
				a.confirmMonitorKill(t)
			})
		})
	})
}

func (a *root) monitorSQLModal(t *monitorTab) {
	c := ui.Current()
	if !t.sqlOpen {
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep t.sqlOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&t.sqlOpen, func() {
		ui.Text(locales.MonitorSQLTitle() + " — " + t.sqlTitle).Style(style.FontWeight(style.Bold))
		ui.ScrollView().Style(style.Height(260)).Children(func() {
			ui.Text(t.sqlText).Style(style.Font("monospace"), style.FontSize(12))
		})
		ui.Spacer()
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button(locales.MonitorCopySQL()).OnClick(func() {
				c.WriteClipboard(t.sqlText)
				a.toastInfo(locales.ViewerCopied())
			})
			// TODO(mygo 1.0): this handler changes t.sqlOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				t.sqlOpen = false
			})
		})
	})
}
