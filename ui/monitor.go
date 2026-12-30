package ui

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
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
	wakeAt   time.Time // 已排定的唤醒；避免每次重建都新增一个定时器
	interval time.Duration
	failures int

	page       monitorPage
	sel        *ui.Signal[int]
	processSig *ui.Signal[string]
	runningSig *ui.Signal[bool]
	rawSig     *ui.Signal[string]
	procRows   *rowStore[engine.QueryStat]
	redisRaw   *rowStore[engine.RawValue]

	chartSel   []int
	chartSigs  []*ui.Signal[int]
	hoverOn    bool
	hoverOwner int
	hoverAt    time.Time
	hoverVer   *ui.Signal[int]

	killOpen   bool
	killTarget engine.QueryStat
	killing    bool
	sqlOpen    bool
	sqlTitle   string
	sqlText    string

	// Redis 专用明细。
	detail        *engine.MonitorDetail
	detailErr     string
	infoSig       *ui.Signal[string]
	redisServer   *rowStore[redisMonitorRow]
	redisKeyspace *rowStore[engine.KeyspaceStat]
	redisSlow     *rowStore[engine.SlowlogEntry]
	redisInfo     *rowStore[redisMonitorRow]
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
		connID:        p.ID,
		name:          name,
		profile:       p,
		interval:      5 * time.Second,
		sel:           ui.NewSignal(-1),
		processSig:    ui.NewSignal(""),
		runningSig:    ui.NewSignal(true),
		rawSig:        ui.NewSignal(""),
		infoSig:       ui.NewSignal(""),
		procRows:      newRowStore[engine.QueryStat](),
		redisRaw:      newRowStore[engine.RawValue](),
		redisServer:   newRowStore[redisMonitorRow](),
		redisKeyspace: newRowStore[engine.KeyspaceStat](),
		redisSlow:     newRowStore[engine.SlowlogEntry](),
		redisInfo:     newRowStore[redisMonitorRow](),
	}
}

func (a *root) monitorByID(id string) *monitorTab {
	t, _ := a.tabs.tempTabOf(id).(*monitorTab)
	return t
}

// openMonitorTab 打开或激活一个数据源的监控标签；不支持的数据源直接忽略。
func (a *root) openMonitorTab(p app.ConnProfile) {
	defer a.tabsChanged()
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
	// tabsVersion 驱动 consoleContent 在控制台/监控之间切换，并刷新标签条激活态；
	// 只刷新结果区的话从控制台点回监控标签不会重画。
	defer a.tabsChanged()
	defer a.resultChanged()
	id := monitorTabID(connID)
	t := a.monitorByID(id)
	if t == nil {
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
	a.edit.CellOpen, a.edit.PreviewOpen = false, false
	a.setDialogFlag(&a.grid.filterOpen, false)
	a.touchConsoleMRU("mon:" + id)
	// 进入监控页先取一次数据，再按 interval 周期抓取；已有会话时也立即刷新。
	if t.session == nil {
		a.ensureMonitorSession(t)
	} else if !t.loading {
		a.startMonitorRefresh(t)
	}
}

func (a *root) activeMonitorTab() *monitorTab {
	return a.monitorByID(a.tabs.ActiveTemp)
}

func (a *root) closeMonitorTab(connID string) {
	defer a.tabsChanged()
	a.closeMonitorTabID(monitorTabID(connID))
}

func (a *root) closeMonitorTabID(id string) {
	defer a.tabsChanged()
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
	defer a.tabsChanged()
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
		defer a.tempChanged()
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
		defer a.tempChanged()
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
		t.setSnapshot(snap)
		t.setDetail(detail)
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

// setSnapshot 应用一次快照，并把列表行合并进 Store。
func (t *monitorTab) setSnapshot(snap *engine.MonitorSnapshot) {
	t.snap = snap
	var (
		queries []engine.QueryStat
		raw     []engine.RawValue
	)
	if snap != nil {
		queries, raw = snap.Queries, snap.Raw
	}
	t.procRows.update(queries)
	t.redisRaw.update(raw)
}

// setDetail 应用 Redis 明细，并重算各表的数据源。
func (t *monitorTab) setDetail(detail *engine.MonitorDetail) {
	t.detail = detail
	var (
		keyspaces []engine.KeyspaceStat
		slow      []engine.SlowlogEntry
	)
	if detail != nil {
		keyspaces, slow = detail.Keyspaces, detail.Slowlog
	}
	t.redisServer.update(redisServerRows(detail))
	t.redisKeyspace.update(keyspaces)
	t.redisSlow.update(slow)
	t.redisInfo.update(redisInfoRows(detail, ""))
}
