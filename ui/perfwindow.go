package ui

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	mygoUI "github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/metrics"
	"db-g/sql"
)

// WindowPerfOptions 设置真实窗口压测的时长与数据目录。
type WindowPerfOptions struct {
	// Duration 是每个交互场景预热之后的测量时长。
	Duration time.Duration
	// StartedAt 是进程入口记录的开始时间；为空时读 /proc 或退回到窗口创建时间。
	StartedAt time.Time
}

const (
	windowPerfWarmup   = 1500 * time.Millisecond
	windowPerfSettle   = 250 * time.Millisecond
	windowPerfScrollIn = 16 * time.Millisecond // 接近 60Hz 的连续滚动/滚轮事件节拍
	windowPerfTypeIn   = 50 * time.Millisecond // 20 键/秒的连续输入
	windowPerfGridStep = 40
	windowPerfTreeStep = 240
	windowPerfEditStep = 400
	// windowJankThreshold 是掉帧判定阈值：单帧耗时超过 60Hz 帧周期（16.7ms）。
	windowJankThreshold = 16700 * time.Microsecond
	windowLogLayout     = "2006/01/02 15:04:05.000000"
)

var (
	windowFrameRE = regexp.MustCompile(`mygo: frame \d+ took ([0-9.]+) ms:.*?\blayout ([0-9.]+)(?: \([^)]*\))?, paint ([0-9.]+)(?: \([^)]*\))?, present ([0-9.]+)`)
	windowBuildRE = regexp.MustCompile(`\bbuild ([0-9.]+)`)
	windowAnimRE  = regexp.MustCompile(`\banimation ([0-9.]+)`)
	windowAllocRE = regexp.MustCompile(`meanwhile the process made (?:about )?([0-9]+) allocations, ([0-9.]+) KB`)
	windowGCRE    = regexp.MustCompile(`GC: ([0-9]+) cycles ended`)
)

type windowFrame struct {
	at                         time.Time
	total, build, anim, layout time.Duration
	paint, present             time.Duration
	allocs, bytes              int64
	gc                         int
}

func (f windowFrame) start() time.Time { return f.at.Add(-f.total) }

// frameLogCollector 解析 mygo 的 MYGO_FRAME_STATS 日志，同时把原始行转发出去。
type frameLogCollector struct {
	mu     sync.Mutex
	buf    []byte
	frames []windowFrame
}

func (c *frameLogCollector) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buf = append(c.buf, p...)
	for {
		i := bytes.IndexByte(c.buf, '\n')
		if i < 0 {
			break
		}
		line := string(c.buf[:i])
		c.buf = c.buf[i+1:]
		c.parse(line)
	}
	return len(p), nil
}

func (c *frameLogCollector) parse(line string) {
	m := windowFrameRE.FindStringSubmatch(line)
	if m == nil {
		return
	}
	ms := func(s string) time.Duration {
		f, _ := strconv.ParseFloat(s, 64)
		return time.Duration(f * float64(time.Millisecond))
	}
	f := windowFrame{
		total:   ms(m[1]),
		layout:  ms(m[2]),
		paint:   ms(m[3]),
		present: ms(m[4]),
	}
	// 1.0 的帧日志没有独立的 build 阶段，从 animation/layout 里单独取。
	if b := windowBuildRE.FindStringSubmatch(line); b != nil {
		f.build = ms(b[1])
	}
	if a := windowAnimRE.FindStringSubmatch(line); a != nil {
		f.anim = ms(a[1])
	}
	if len(line) >= len(windowLogLayout) {
		if at, err := time.ParseInLocation(windowLogLayout, line[:len(windowLogLayout)], time.Local); err == nil {
			f.at = at
		}
	}
	if a := windowAllocRE.FindStringSubmatch(line); a != nil {
		f.allocs, _ = strconv.ParseInt(a[1], 10, 64)
		if kb, err := strconv.ParseFloat(a[2], 64); err == nil {
			f.bytes = int64(kb * 1024)
		}
	}
	if g := windowGCRE.FindStringSubmatch(line); g != nil {
		f.gc, _ = strconv.Atoi(g[1])
	}
	c.frames = append(c.frames, f)
}

func (c *frameLogCollector) snapshotRange(from, to time.Time) []windowFrame {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]windowFrame, 0, len(c.frames))
	for _, f := range c.frames {
		if f.at.IsZero() || f.at.Before(from) || f.at.After(to) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// firstFrameAfter 等待一帧结束时间不早于 after 的帧。
func (c *frameLogCollector) firstFrameAfter(after time.Time, timeout time.Duration) (windowFrame, bool) {
	return c.waitFrame(timeout, func(f windowFrame) bool {
		return !f.at.Before(after)
	})
}

// firstFrameStartAfter 等待一帧开始时间不早于 after 的帧：用于区分
// 事件投递时已经在渲染的旧帧和随后响应输入的新帧。
func (c *frameLogCollector) firstFrameStartAfter(after time.Time, timeout time.Duration) (windowFrame, bool) {
	return c.waitFrame(timeout, func(f windowFrame) bool {
		return !f.start().Before(after)
	})
}

func (c *frameLogCollector) waitFrame(timeout time.Duration, match func(windowFrame) bool) (windowFrame, bool) {
	deadline := time.Now().Add(timeout)
	for {
		c.mu.Lock()
		for _, f := range c.frames {
			if f.at.IsZero() {
				continue
			}
			if match(f) {
				c.mu.Unlock()
				return f, true
			}
		}
		c.mu.Unlock()
		if time.Now().After(deadline) {
			return windowFrame{}, false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type windowPerfSeed struct {
	connID    string
	consoleID string
}

// seedWindowPerfStore 在临时数据目录里铺 10 个连接与 1 个控制台，冷启动与
// 对象树场景都基于这份档案，绝不碰用户真实配置。
func seedWindowPerfStore(storePath, dataDir string) (windowPerfSeed, error) {
	dbPath := filepath.Join(dataDir, "perf.db")
	f, err := os.Create(dbPath)
	if err != nil {
		return windowPerfSeed{}, err
	}
	_ = f.Close()
	st := app.LoadStore(storePath)
	for i := range 10 {
		p := app.ConnProfile{
			ID:   fmt.Sprintf("perf-%02d", i),
			Name: fmt.Sprintf("perf-%02d", i),
			Kind: "sqlite",
			Path: dbPath,
		}
		if _, err := st.AddProfile(p); err != nil {
			return windowPerfSeed{}, err
		}
	}
	files := app.ConsoleFiles{Dir: st.ConsolesDir(), Store: st}
	mgr := app.NewConsoleManager(st, files)
	rec, err := mgr.Create("perf-00", "perf")
	if err != nil {
		return windowPerfSeed{}, err
	}
	mgr.SetText(rec.ID, "SELECT 1;")
	if err := mgr.Flush(rec.ID); err != nil {
		return windowPerfSeed{}, err
	}
	return windowPerfSeed{connID: "perf-00", consoleID: rec.ID}, nil
}

type windowStartupResult struct {
	name  string
	size  int
	dur   time.Duration
	notes string
}

type windowScenarioResult struct {
	name       string
	size       int
	duration   time.Duration
	frames     []windowFrame
	pairFrames []windowFrame
	actions    []time.Time
	notes      string
}

type windowPerfOutcome struct {
	scenarios []windowScenarioResult
	startups  []windowStartupResult
	err       error
}

// RunWindowPerf 打开真实窗口，依次跑连续滚动/输入场景并写 JSON 报告。
// 结果在 <AppConfigDir>/perf-ui/，临时配置在 perf-ui/tmp/<runID>/，不碰用户数据。
func RunWindowPerf(opts WindowPerfOptions) error {
	if opts.Duration <= 0 {
		opts.Duration = 10 * time.Second
	}
	runStarted := time.Now()
	if err := os.Setenv("MYGO_FRAME_STATS", "all"); err != nil {
		return err
	}
	base := filepath.Join(app.AppConfigDir(), "perf-ui")
	runID := time.Now().Format("20060102_150405")
	env := metrics.CaptureEnv()
	if env.Revision == "unknown" {
		if out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output(); err == nil {
			if rev := strings.TrimSpace(string(out)); rev != "" {
				env.Revision = rev
			}
		}
	}
	dataDir := filepath.Join(base, "tmp", runID+"_"+env.Revision+"_"+safeName(env.Host))
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	storePath := filepath.Join(dataDir, "connections.json")
	seed, err := seedWindowPerfStore(storePath, dataDir)
	if err != nil {
		return fmt.Errorf("perf-ui: seed store: %w", err)
	}

	collector := &frameLogCollector{}
	logFile, err := os.Create(filepath.Join(dataDir, "frames.log"))
	if err != nil {
		return err
	}
	defer logFile.Close()
	oldWriter, oldFlags := log.Writer(), log.Flags()
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(io.MultiWriter(os.Stderr, logFile, collector))
	defer func() {
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
	}()

	a := newRootWithStore(storePath)
	if a.tabs.ActiveConsole == "" && seed.consoleID != "" {
		a.activateConsole(seed.consoleID)
	}

	mygo.App.SetName("db-g.perf-ui")
	var (
		win      *mygo.Window
		quitOnce sync.Once
	)
	quit := func() {
		quitOnce.Do(func() { mygo.App.Quit() })
	}
	done := make(chan windowPerfOutcome, 1)
	finish := func(out windowPerfOutcome) {
		select {
		case done <- out:
		default:
		}
		quit()
	}
	processStart := perfProcessStart(opts.StartedAt)
	mygo.App.WhenReady(func() {
		createdAt := time.Now()
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "db-g perf-ui",
			Width:   1280,
			Height:  800,
			Content: mygoUI.View(a.View),
		})
		a.Attach(win)
		go func() {
			finish(runWindowPerfScenarios(a, win, collector, processStart, createdAt, opts.Duration))
		}()
	})
	// 兜底：窗口创建/渲染卡死时也要退出，不能挂住命令行。
	maxRun := 30*time.Second + 4*(windowPerfWarmup+opts.Duration+2*time.Second)
	watchdog := time.AfterFunc(maxRun, func() {
		finish(windowPerfOutcome{err: fmt.Errorf("perf-ui: timed out after %s", maxRun)})
	})
	runErr := mygo.App.Run()
	watchdog.Stop()
	if runErr != nil {
		return runErr
	}
	var out windowPerfOutcome
	select {
	case out = <-done:
	case <-time.After(2 * time.Second):
		return fmt.Errorf("perf-ui: no outcome recorded")
	}
	if out.err != nil {
		return out.err
	}
	report := windowPerfReport(env, out.scenarios, out.startups)
	report.Env.ReleaseBuild = app.ReleaseBuild()
	report.Env.Locale = os.Getenv("MYGO_LOCALE")
	report.StartedAt = runStarted.UTC().Format(time.RFC3339)
	report.DurationMs = time.Since(runStarted).Milliseconds()
	path := os.Getenv("DBG_PERF_UI_OUT")
	if path == "" {
		path = filepath.Join(base, runID+"_"+report.Env.Revision+"_"+safeName(report.Env.Host)+".json")
	}
	if err := report.WriteJSON(path); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "perf-ui: report written to %s (data in %s)\n", path, dataDir)
	return nil
}

func runWindowPerfScenarios(a *root, win *mygo.Window, collector *frameLogCollector, processStart, createdAt time.Time, duration time.Duration) windowPerfOutcome {
	fail := func(err error) windowPerfOutcome { return windowPerfOutcome{err: err} }
	first, ok := collector.firstFrameAfter(createdAt, 10*time.Second)
	if !ok {
		return fail(fmt.Errorf("perf-ui: no first frame within 10s"))
	}
	coldStart := first.at.Sub(processStart)
	if processStart.IsZero() || coldStart <= 0 {
		coldStart = first.at.Sub(createdAt)
	}
	startups := []windowStartupResult{{
		name:  "cold-start",
		dur:   coldStart,
		notes: "process start → first frame end; seeded 10 connections + 1 console",
	}}
	time.Sleep(windowPerfSettle)

	do := func(fn func()) error {
		done := make(chan struct{})
		win.Update(func() {
			defer close(done)
			fn()
		})
		select {
		case <-done:
			return nil
		case <-time.After(5 * time.Second):
			return fmt.Errorf("perf-ui: UI callback timed out")
		}
	}
	// syncChange 等一次会改动界面的更新真正落到下一帧；空 Update 不会让
	// mygo 记帧日志（没有脏区就不画），所以这里必须配合状态改动使用。
	syncChange := func(fn func()) error {
		at := time.Now()
		if err := do(fn); err != nil {
			return err
		}
		if _, ok := collector.firstFrameStartAfter(at, 3*time.Second); !ok {
			return fmt.Errorf("perf-ui: no frame after UI change")
		}
		return nil
	}
	runScenario := func(name string, size int, interval time.Duration, action func()) (windowScenarioResult, error) {
		// 预热：先把动作产生的回调排空，再等最后一帧落下，避免预热帧混进测量。
		warmLast := driveWindowPerf(win, interval, windowPerfWarmup, nil, action)
		if err := do(func() {}); err != nil {
			return windowScenarioResult{}, err
		}
		if !warmLast.IsZero() {
			_, _ = collector.firstFrameStartAfter(warmLast, time.Second)
		}
		start := time.Now()
		var actions []time.Time
		lastAction := driveWindowPerf(win, interval, duration, &actions, action)
		if err := do(func() {}); err != nil {
			return windowScenarioResult{}, err
		}
		end := time.Now()
		if !lastAction.IsZero() {
			if f, ok := collector.firstFrameStartAfter(lastAction, 3*time.Second); ok {
				end = f.at
			}
		}
		frames := collector.snapshotRange(start, end)
		pairFrames := collector.snapshotRange(start, time.Now())
		if len(frames) < 3 {
			return windowScenarioResult{}, fmt.Errorf("perf-ui: %s captured only %d frames", name, len(frames))
		}
		return windowScenarioResult{
			name:       name,
			size:       size,
			duration:   duration,
			frames:     frames,
			pairFrames: pairFrames,
			actions:    actions,
		}, nil
	}

	var connIDs []string
	if err := do(func() {
		for _, p := range a.store.List() {
			connIDs = append(connIDs, p.ID)
		}
	}); err != nil {
		return fail(err)
	}
	if len(connIDs) < 10 {
		return fail(fmt.Errorf("perf-ui: seeded store has %d connections, want 10", len(connIDs)))
	}

	var scenarios []windowScenarioResult

	// 1. 结果网格：100k × 50，最大化结果区后连续滚动。
	if err := syncChange(func() {
		rt := a.runtimeFor(a.tabs.ActiveConsole)
		rt.SetOutcome(windowPerfResult(100_000, 50), "")
		a.resultsHidden = false
		a.resultsIntroHidden = false
		a.resultsMaximized = true
		a.bumpResultsDock()
		a.resultChanged()
	}); err != nil {
		return fail(err)
	}
	missing := false
	if err := do(func() { missing = a.grid.table == nil }); err != nil {
		return fail(err)
	}
	if missing {
		return fail(fmt.Errorf("perf-ui: result grid table was not built"))
	}
	var gridDir float32 = windowPerfGridStep
	gridRes, err := runScenario("grid-scroll", 100_000, windowPerfScrollIn, func() {
		if a.grid.table == nil {
			return
		}
		if !a.grid.table.Rows.ScrollBy(gridDir) {
			gridDir = -gridDir
		}
	})
	if err != nil {
		return fail(err)
	}
	gridRes.notes = "100k x 50 result grid, maximized, continuous scroll"
	scenarios = append(scenarios, gridRes)

	// 恢复编辑器/结果分屏，供后面的编辑器场景使用。
	if err := syncChange(func() {
		a.resultsMaximized = false
		a.bumpResultsDock()
		a.resultChanged()
	}); err != nil {
		return fail(err)
	}

	// 2. 编辑器连续输入：12k 行 SQL，每 50ms 敲一个字符。
	typingDoc := sql.BuildSQL(12_000)
	if err := syncChange(func() {
		a.code.SetText(typingDoc)
		total := len([]rune(typingDoc))
		a.code.SetSelection(total, total)
	}); err != nil {
		return fail(err)
	}
	typed := 0
	typingRes, err := runScenario("editor-typing", 12_000, windowPerfTypeIn, func() {
		typed++
		if typed%10 == 0 {
			a.code.Insert("\n")
		} else {
			a.code.Insert("a")
		}
	})
	if err != nil {
		return fail(err)
	}
	typingRes.notes = "12k-line SQL editor, one character every 50ms (state insert, excludes key dispatch)"
	scenarios = append(scenarios, typingRes)

	// 3. 打开 12MB SQL 的一次性响应，再连续滚动 100k 行文档。
	largeDoc := sql.BuildSQL(100_000)
	openAt := time.Now()
	if err := do(func() {
		a.code.SetText(largeDoc)
		total := len([]rune(largeDoc))
		a.code.SetSelection(total, total)
	}); err != nil {
		return fail(err)
	}
	openFrame, ok := collector.firstFrameStartAfter(openAt, 5*time.Second)
	if !ok {
		return fail(fmt.Errorf("perf-ui: no frame after opening 12MB SQL"))
	}
	startups = append(startups, windowStartupResult{
		name:  "editor-open-large",
		size:  100_000,
		dur:   openFrame.at.Sub(openAt),
		notes: "12MB SQL SetText+select → first frame end; excludes file IO",
	})
	var edMax float64
	if err := do(func() {
		st := a.code.state
		if st.Buffer != nil {
			edMax = st.LineTop(st.Buffer.LineCount()-1) - st.ViewportHeight() + 20
		}
	}); err != nil {
		return fail(err)
	}
	if edMax <= 0 {
		return fail(fmt.Errorf("perf-ui: editor not laid out (max scroll %.1f)", edMax))
	}
	var edDir float64 = 1
	edRes, err := runScenario("editor-scroll", 100_000, windowPerfScrollIn, func() {
		st := a.code.state
		if st.Buffer == nil {
			return
		}
		y := st.ScrollY() + edDir*float64(windowPerfEditStep)
		if y >= edMax {
			y = edMax
			edDir = -1
		} else if y <= 0 {
			y = 0
			edDir = 1
		}
		st.SetScrollY(y)
	})
	if err != nil {
		return fail(err)
	}
	edRes.notes = "100k-line (12MB) SQL editor, continuous scroll"
	scenarios = append(scenarios, edRes)

	// 4. 对象树：10 连接 × 5000 表全部展开；先量一次首帧响应，再连续滚动。
	treeObjs := make([]engine.DBObject, 5000)
	for j := range treeObjs {
		treeObjs[j] = engine.DBObject{Kind: engine.ObjectTable, Name: fmt.Sprintf("table_%05d", j)}
	}
	treeAt := time.Now()
	if err := do(func() {
		for _, id := range connIDs[:10] {
			a.tree.setDataAt(id, map[engine.ObjectKind][]engine.DBObject{engine.ObjectTable: treeObjs})
			a.tree.setCountsAt(id, map[engine.ObjectKind]int{engine.ObjectTable: len(treeObjs)})
			a.tree.setConnExpanded(id, true)
			a.tree.setOpen(id+"|"+kindKey(engine.ObjectTable), true)
		}
		a.connChanged()
	}); err != nil {
		return fail(err)
	}
	treeFrame, ok := collector.firstFrameStartAfter(treeAt, 5*time.Second)
	if !ok {
		return fail(fmt.Errorf("perf-ui: no frame after loading 50k tree objects"))
	}
	startups = append(startups, windowStartupResult{
		name:  "tree-load-50k",
		size:  50_000,
		dur:   treeFrame.at.Sub(treeAt),
		notes: "synthetic 10x5000 objects set+expand → first frame end; excludes DB fetch",
	})
	var treeMax float32
	if err := do(func() { treeMax = a.treeScroll.MaxY() }); err != nil {
		return fail(err)
	}
	if treeMax <= 0 {
		return fail(fmt.Errorf("perf-ui: object tree not scrollable (maxY %.1f)", treeMax))
	}
	var treeDir float32 = 1
	treeRes, err := runScenario("tree-scroll", 50_000, windowPerfScrollIn, func() {
		maxY := a.treeScroll.MaxY()
		if maxY <= 0 {
			maxY = treeMax
		}
		y := a.treeScroll.Y() + treeDir*windowPerfTreeStep
		if y >= maxY {
			y = maxY
			treeDir = -1
		} else if y <= 0 {
			y = 0
			treeDir = 1
		}
		a.treeScroll.ScrollTo(0, y)
	})
	if err != nil {
		return fail(err)
	}
	treeRes.notes = "10 connections x 5000 tables expanded, synthetic data, continuous scroll"
	scenarios = append(scenarios, treeRes)

	return windowPerfOutcome{scenarios: scenarios, startups: startups}
}

// driveWindowPerf 以 interval 节拍把 action 投到 UI 线程；actions 非 nil 时
// 记录每次投递时刻，用于算「事件到帧结束」的延迟。返回最后一次投递时刻。
func driveWindowPerf(win *mygo.Window, interval, duration time.Duration, actions *[]time.Time, action func()) time.Time {
	var last time.Time
	if duration <= 0 {
		return last
	}
	deadline := time.Now().Add(duration)
	timer := time.NewTimer(duration)
	ticker := time.NewTicker(interval)
	defer timer.Stop()
	defer ticker.Stop()
	for {
		select {
		case <-timer.C:
			return last
		case <-ticker.C:
			if !time.Now().Before(deadline) {
				continue
			}
			last = time.Now()
			if actions != nil {
				*actions = append(*actions, last)
			}
			win.Update(action)
		}
	}
}

// pairInputLatency 把每次事件投递匹配到投递后开始的第一帧，返回该帧结束
// 时间减去投递时间的分布；帧开始时间用日志结束时间减整帧耗时估算。
func pairInputLatency(frames []windowFrame, actions []time.Time) []time.Duration {
	if len(frames) == 0 || len(actions) == 0 {
		return nil
	}
	out := make([]time.Duration, 0, len(actions))
	j := 0
	for _, act := range actions {
		for j < len(frames) && frames[j].start().Before(act) {
			j++
		}
		if j >= len(frames) {
			break
		}
		if d := frames[j].at.Sub(act); d >= 0 {
			out = append(out, d)
		}
	}
	return out
}

// windowPerfReport 把场景采样整理成报告；纯函数便于单测。
func windowPerfReport(env metrics.Env, scenarios []windowScenarioResult, startups []windowStartupResult) *metrics.Report {
	rep := metrics.NewReport("window")
	rep.Env = env
	for _, st := range startups {
		rep.Add(windowCase("startup", st.name, st.size, "op", []time.Duration{st.dur}, 0, 0, 1, st.notes))
	}
	for _, sc := range scenarios {
		n := len(sc.frames)
		if n == 0 {
			continue
		}
		total := make([]time.Duration, n)
		paint := make([]time.Duration, n)
		layout := make([]time.Duration, n)
		present := make([]time.Duration, n)
		intervals := make([]time.Duration, 0, n-1)
		var allocs, bytes, gc int64
		jank := 0
		for i, f := range sc.frames {
			total[i], paint[i], layout[i], present[i] = f.total, f.paint, f.layout, f.present
			allocs += f.allocs
			bytes += f.bytes
			gc += int64(f.gc)
			if f.total > windowJankThreshold {
				jank++
			}
			if i > 0 {
				if d := f.at.Sub(sc.frames[i-1].at); d > 0 && d < time.Second {
					intervals = append(intervals, d)
				}
			}
		}
		notes := fmt.Sprintf("duration=%s; GC cycles=%d; layout p50=%.3fms, paint p50=%.3fms, present p50=%.3fms",
			sc.duration, gc,
			metrics.Median(layout).Seconds()*1000,
			metrics.Median(paint).Seconds()*1000,
			metrics.Median(present).Seconds()*1000)
		if sc.notes != "" {
			notes = sc.notes + "; " + notes
		}
		frameCase := windowCase("window", sc.name, sc.size, "frame", total, allocs/int64(n), bytes/int64(n), n, notes)
		frameCase.JankPct = float64(jank) * 100 / float64(n)
		frameCase.JankThresholdMs = float64(windowJankThreshold) / float64(time.Millisecond)
		rep.Add(frameCase)
		rep.Add(windowCase("window", sc.name+".paint", sc.size, "frame", paint, 0, 0, n, ""))
		if len(intervals) > 0 {
			med := metrics.Median(intervals)
			ijank := 0
			for _, d := range intervals {
				if d > 2*med {
					ijank++
				}
			}
			note := fmt.Sprintf("frame interval p50=%s; >2x median=%.1f%%", med, float64(ijank)*100/float64(len(intervals)))
			rep.Add(windowCase("window", sc.name+".interval", sc.size, "frame", intervals, 0, 0, len(intervals), note))
		}
		if lats := pairInputLatency(sc.pairFrames, sc.actions); len(lats) > 0 {
			note := fmt.Sprintf("actions=%d paired=%d; dispatch→frame end (present submitted), excludes scanout", len(sc.actions), len(lats))
			rep.Add(windowCase("window-input", sc.name, sc.size, "op", lats, 0, 0, len(lats), note))
		}
	}
	return rep
}

func windowCase(suite, name string, size int, unit string, ds []time.Duration, allocs, bytes int64, samples int, notes string) metrics.Case {
	c := metrics.Case{
		Suite:       suite,
		Case:        name,
		Size:        size,
		Unit:        unit,
		Samples:     samples,
		AllocsPerOp: allocs,
		BytesPerOp:  bytes,
		Notes:       notes,
	}
	if len(ds) == 0 {
		return c
	}
	c.P50Ms = metrics.Median(ds).Seconds() * 1000
	c.P90Ms = metrics.Pct(ds, 0.90).Seconds() * 1000
	c.P95Ms = metrics.Pct(ds, 0.95).Seconds() * 1000
	c.P99Ms = metrics.Pct(ds, 0.99).Seconds() * 1000
	maxDur := ds[0]
	for _, d := range ds {
		if d > maxDur {
			maxDur = d
		}
	}
	c.MaxMs = maxDur.Seconds() * 1000
	return c
}

// perfProcessStart 返回进程启动的大致墙钟时间（Linux 读 /proc，其他平台退回 fallback）。
func perfProcessStart(fallback time.Time) time.Time {
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return fallback
	}
	uptime, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return fallback
	}
	age, ok := procStartAge(string(stat), string(uptime))
	if !ok {
		return fallback
	}
	return time.Now().Add(-age)
}

// procStartAge 从 /proc/self/stat 的 starttime（第 22 字段，USER_HZ=100）与
// /proc/uptime 计算进程已经运行了多久。
func procStartAge(stat, uptime string) (time.Duration, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(stat[i+1:])
	if len(fields) <= 19 {
		return 0, false
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	upFields := strings.Fields(uptime)
	if len(upFields) == 0 {
		return 0, false
	}
	upSec, err := strconv.ParseFloat(upFields[0], 64)
	if err != nil {
		return 0, false
	}
	ageSec := upSec - float64(ticks)/100
	if ageSec < 0 {
		ageSec = 0
	}
	return time.Duration(ageSec * float64(time.Second)), true
}

func safeName(s string) string {
	if s == "" {
		return "unknown"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// windowPerfResult 造一份只在窗口压测里使用的大结果。
func windowPerfResult(rows, cols int) *engine.QueryResult {
	r := &engine.QueryResult{IsQuery: true, Columns: make([]string, cols), Rows: make([][]any, rows)}
	labels := make([]any, cols)
	for j := range r.Columns {
		r.Columns[j] = fmt.Sprintf("col_%02d", j)
		labels[j] = fmt.Sprintf("col_%02d_value", j)
	}
	for i := range r.Rows {
		row := make([]any, cols)
		copy(row, labels)
		r.Rows[i] = row
	}
	return r
}
