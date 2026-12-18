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
	// Duration 是预热之后的测量时长；预热固定 2 秒。
	Duration time.Duration
}

const (
	windowPerfWarmup = 2 * time.Second
	windowLogLayout  = "2006/01/02 15:04:05.000000"
)

var (
	windowFrameRE = regexp.MustCompile(`mygo: frame \d+ took ([0-9.]+) ms:.*?\blayout ([0-9.]+)(?: \([^)]*\))?, paint ([0-9.]+)(?: \([^)]*\))?, present ([0-9.]+)`)
	windowBuildRE = regexp.MustCompile(`\bbuild ([0-9.]+)`)
	windowAnimRE  = regexp.MustCompile(`\banimation ([0-9.]+)`)
	windowAllocRE = regexp.MustCompile(`meanwhile the process made (?:about )?([0-9]+) allocations, ([0-9.]+) KB`)
)

type windowFrame struct {
	at                         time.Time
	total, build, anim, layout time.Duration
	paint, present             time.Duration
	allocs                     int64
	bytes                      int64
}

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
		if at, err := time.Parse(windowLogLayout, line[:len(windowLogLayout)]); err == nil {
			f.at = at
		}
	}
	if a := windowAllocRE.FindStringSubmatch(line); a != nil {
		f.allocs, _ = strconv.ParseInt(a[1], 10, 64)
		if kb, err := strconv.ParseFloat(a[2], 64); err == nil {
			f.bytes = int64(kb * 1024)
		}
	}
	c.frames = append(c.frames, f)
}

func (c *frameLogCollector) snapshot(since time.Time) []windowFrame {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]windowFrame, 0, len(c.frames))
	for _, f := range c.frames {
		if f.at.IsZero() || f.at.Before(since) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// RunWindowPerf 打开真实窗口，持续重建界面并渲染，解析 mygo 帧统计后写 JSON。
// 结果在 <AppConfigDir>/perf-ui/，临时配置在 perf-ui/tmp/<runID>/，不碰用户数据。
func RunWindowPerf(opts WindowPerfOptions) error {
	if opts.Duration <= 0 {
		opts.Duration = 15 * time.Second
	}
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
	a.con.SetOutcome(windowPerfResult(100_000, 50), "")
	a.code.SetActive("perf", sql.BuildSQL(12_000))
	total := len([]rune(a.code.Text()))
	a.code.SetSelection(total, total)

	mygo.App.SetName("db-g.perf-ui")
	var (
		win      *mygo.Window
		measure  time.Time
		quitOnce sync.Once
	)
	quit := func() {
		quitOnce.Do(func() { mygo.App.Quit() })
	}
	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "db-g perf-ui",
			Width:   1280,
			Height:  800,
			Content: mygoUI.View(a.View),
		})
		a.Attach(win)
		// 前 2 秒作为预热，不计入统计。
		measure = time.Now().Add(windowPerfWarmup)
		go func() {
			ticker := time.NewTicker(16 * time.Millisecond)
			defer ticker.Stop()
			deadline := measure.Add(opts.Duration)
			for now := range ticker.C {
				if now.After(deadline) {
					break
				}
				// 1.0 的视图只构建一次，空 Update 没有失效区域就不会出帧；
				// 每帧 bump 外壳/结果版本，持续重建编辑器与结果区。
				win.Update(func() {
					a.bumpLayout()
					a.resultChanged()
				})
			}
			time.Sleep(250 * time.Millisecond) // 最后一帧落盘
			quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		return err
	}
	frames := collector.snapshot(measure)
	if len(frames) < 10 {
		return fmt.Errorf("perf-ui: only %d frames captured", len(frames))
	}
	report := windowPerfReport(env, frames)
	report.Env.ReleaseBuild = app.ReleaseBuild()
	report.Env.Locale = os.Getenv("MYGO_LOCALE")
	report.Finish()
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

func windowPerfReport(env metrics.Env, frames []windowFrame) *metrics.Report {
	rep := metrics.NewReport("window")
	rep.Env = env
	total := make([]time.Duration, len(frames))
	anim := make([]time.Duration, len(frames))
	layout := make([]time.Duration, len(frames))
	paint := make([]time.Duration, len(frames))
	present := make([]time.Duration, len(frames))
	intervals := make([]time.Duration, 0, len(frames)-1)
	var allocs, bytes int64
	for i, f := range frames {
		total[i], anim[i], layout[i] = f.total, f.anim, f.layout
		paint[i], present[i] = f.paint, f.present
		allocs += f.allocs
		bytes += f.bytes
		if i > 0 && !frames[i-1].at.IsZero() && !f.at.IsZero() {
			if d := f.at.Sub(frames[i-1].at); d > 0 && d < time.Second {
				intervals = append(intervals, d)
			}
		}
	}
	n := int64(len(frames))
	rep.Add(windowCase("frame", "frame", total, allocs/n, bytes/n, len(frames), ""))
	rep.Add(windowCase("frame", "animation", anim, 0, 0, len(frames), ""))
	rep.Add(windowCase("frame", "paint", paint, 0, 0, len(frames), ""))
	rep.Add(windowCase("frame", "present", present, 0, 0, len(frames), ""))
	rep.Add(windowCase("frame", "layout", layout, 0, 0, len(frames), ""))
	note := ""
	if len(intervals) > 0 {
		med := metrics.Median(intervals)
		jank := 0
		for _, d := range intervals {
			if d > 2*med {
				jank++
			}
		}
		note = fmt.Sprintf("frame interval p50=%s; jank(>2x median)=%.1f%%", med, float64(jank)*100/float64(len(intervals)))
	}
	rep.Add(windowCase("frame", "interval", intervals, 0, 0, len(intervals), note))
	return rep
}

func windowCase(suite, name string, ds []time.Duration, allocs, bytes int64, samples int, notes string) metrics.Case {
	c := metrics.Case{
		Suite:       suite,
		Case:        name,
		Unit:        "frame",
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
