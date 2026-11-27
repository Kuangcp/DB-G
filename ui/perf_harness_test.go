package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"db-g/app"
	"db-g/metrics"
)

func TestHarnessRecordsCase(t *testing.T) {
	old := perfReport
	perfReport = metrics.NewReport("headless")
	t.Cleanup(func() { perfReport = old })

	res := perfCase(t, "unit", "noop", 42, 3, func() {})
	if res.P99 <= 0 {
		t.Fatalf("p99 = %v", res.P99)
	}
	if len(perfReport.Cases) != 1 {
		t.Fatalf("cases = %d", len(perfReport.Cases))
	}
	got := perfReport.Cases[0]
	if got.Suite != "unit" || got.Case != "noop" || got.Size != 42 || got.Samples != 3 || got.Unit != "frame" {
		t.Fatalf("case = %+v", got)
	}
}

func TestReportFileNameSanitizes(t *testing.T) {
	got := perfFileName("kcp-manjaro", "9f3c2ab")
	if !strings.HasSuffix(got, "_9f3c2ab_kcp-manjaro.json") {
		t.Fatalf("name = %q", got)
	}
	got = perfFileName("a b/c", "")
	if !strings.HasSuffix(got, "_unknown_a-b-c.json") {
		t.Fatalf("name = %q", got)
	}
}

func TestWriteToTempPath(t *testing.T) {
	old := perfReport
	perfReport = metrics.NewReport("headless")
	t.Cleanup(func() { perfReport = old })
	perfCase(t, "unit", "write", 0, 1, func() {})

	path := filepath.Join(t.TempDir(), "report.json")
	if err := perfWriteTo(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"suite": "unit"`) {
		t.Fatalf("report = %s", data)
	}
}

func TestWriteNoopWithoutReport(t *testing.T) {
	old := perfReport
	perfReport = nil
	t.Cleanup(func() { perfReport = old })

	path := filepath.Join(t.TempDir(), "report.json")
	if err := perfWriteTo(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("report should not be written without DBG_PERF, stat err = %v", err)
	}
}

func TestWriteToReportsError(t *testing.T) {
	old := perfReport
	perfReport = metrics.NewReport("headless")
	t.Cleanup(func() { perfReport = old })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := perfWriteTo(filepath.Join(blocker, "x.json")); err == nil {
		t.Fatal("want error for unwritable path")
	}
}

// perfReport 非空表示本轮带 DBG_PERF / DBG_PERF_OUT 跑，所有 perfCase 都会写进它。
var perfReport *metrics.Report

func perfEnabled() bool {
	return os.Getenv("DBG_PERF") != "" || os.Getenv("DBG_PERF_OUT") != ""
}

func perfInit() {
	if !perfEnabled() {
		return
	}
	rep := metrics.NewReport("headless")
	rep.Env.ReleaseBuild = app.ReleaseBuild()
	rep.Env.Locale = os.Getenv("MYGO_LOCALE")
	if rep.Env.Revision == "unknown" {
		// go test 的二进制不带 VCS 指纹，退回到 git 取当前提交。
		if out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output(); err == nil {
			if rev := strings.TrimSpace(string(out)); rev != "" {
				rep.Env.Revision = rev
			}
		}
	}
	perfReport = rep
}

// perfResult 是一次场景采样的分位数；测试用它做预算断言。
type perfResult struct {
	P50, P90, P99, Max time.Duration
}

// perfCase 采样 samples 次「一帧」，统计耗时与每帧分配。
func perfCase(t *testing.T, suite, name string, size, samples int, fn func()) perfResult {
	t.Helper()
	return perfCaseUnit(t, suite, name, "frame", size, samples, fn)
}

// perfCaseUnit 同 perfCase，但可指定 unit（"frame" 或 "op"）。
func perfCaseUnit(t *testing.T, suite, name, unit string, size, samples int, fn func()) perfResult {
	t.Helper()
	if samples <= 0 {
		samples = 1
	}
	times := make([]time.Duration, samples)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range samples {
		start := time.Now()
		fn()
		times[i] = time.Since(start)
	}
	runtime.ReadMemStats(&after)

	res := perfResult{
		P50: metrics.Median(times),
		P90: metrics.Pct(times, 0.90),
		P99: metrics.Pct(times, 0.99),
	}
	for _, d := range times {
		if d > res.Max {
			res.Max = d
		}
	}
	if perfReport != nil {
		perfReport.Add(metrics.Case{
			Suite:       suite,
			Case:        name,
			Size:        size,
			Unit:        unit,
			Samples:     samples,
			P50Ms:       float64(res.P50) / float64(time.Millisecond),
			P90Ms:       float64(res.P90) / float64(time.Millisecond),
			P99Ms:       float64(res.P99) / float64(time.Millisecond),
			MaxMs:       float64(res.Max) / float64(time.Millisecond),
			AllocsPerOp: int64(after.Mallocs-before.Mallocs) / int64(samples),
			BytesPerOp:  int64(after.TotalAlloc-before.TotalAlloc) / int64(samples),
		})
	}
	t.Logf("perf %s/%s size=%d p50=%v p99=%v", suite, name, size, res.P50, res.P99)
	return res
}

// perfOnce 是只跑一次的场景（首帧、启动），分位数等于单次值。
func perfOnce(t *testing.T, suite, name string, fn func()) perfResult {
	t.Helper()
	return perfCase(t, suite, name, 0, 1, fn)
}

// perfNotes 给最近一次同名用例补一条说明（文档、数据规模等）。
func perfNotes(t *testing.T, suite, name, notes string) {
	t.Helper()
	if perfReport == nil {
		return
	}
	for i := len(perfReport.Cases) - 1; i >= 0; i-- {
		c := &perfReport.Cases[i]
		if c.Suite == suite && c.Case == name {
			c.Notes = notes
			return
		}
	}
	t.Fatalf("perfNotes: case %s/%s not recorded", suite, name)
}

// perfGate 只放行重场景：-short 跳过，未开 DBG_PERF 也跳过。
func perfGate(t *testing.T) {
	t.Helper()
	skipPerf(t)
	if perfReport == nil {
		t.Skip("重场景基准只在 DBG_PERF=1 / DBG_PERF_OUT 下运行")
	}
}

// perfFileName 生成 <UTC 时间>_<rev>_<host>.json；主机名里的非法字符换成 '-'。
func perfFileName(host, rev string) string {
	if rev == "" {
		rev = "unknown"
	}
	if host == "" {
		host = "unknown"
	}
	var b strings.Builder
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return fmt.Sprintf("%s_%s_%s.json", time.Now().UTC().Format("20060102T150405Z"), rev, b.String())
}

// perfWriteTo 把当前报告写到指定路径；没有报告时什么也不做。
func perfWriteTo(path string) error {
	if perfReport == nil {
		return nil
	}
	perfReport.Finish()
	return perfReport.WriteJSON(path)
}

// perfWrite 在 TestMain 退出前落盘：DBG_PERF_OUT 优先，否则写应用配置目录的 perf/。
func perfWrite() {
	if perfReport == nil {
		return
	}
	path := os.Getenv("DBG_PERF_OUT")
	if path == "" {
		path = filepath.Join(app.AppConfigDir(), "perf", perfFileName(perfReport.Env.Host, perfReport.Env.Revision))
	}
	if err := perfWriteTo(path); err != nil {
		fmt.Fprintf(os.Stderr, "perf: write report: %v\n", err)
		return
	}
	fmt.Fprintf(os.Stderr, "perf: report written to %s\n", path)
}

func TestPerfInitFillsRevision(t *testing.T) {
	t.Setenv("DBG_PERF", "1")
	old := perfReport
	t.Cleanup(func() { perfReport = old })

	perfInit()
	if perfReport == nil {
		t.Fatal("perfInit should create a report when DBG_PERF is set")
	}
	if perfReport.Env.Revision == "" || perfReport.Env.Revision == "unknown" {
		t.Fatalf("revision = %q", perfReport.Env.Revision)
	}
}

type budgetT interface {
	Errorf(format string, args ...any)
}

// checkBudget 用 Errorf 而不是 Fatalf：某个规模超标不能中断后面的规模。
func checkBudget(t budgetT, label string, got, lim time.Duration) {
	if lim > 0 && got > lim {
		t.Errorf("%s %v exceeds %v", label, got, lim)
	}
}

type budgetRecorder struct {
	*testing.T
	failed int
}

func (b *budgetRecorder) Errorf(format string, args ...any) { b.failed++ }

func TestCheckBudgetUsesErrorf(t *testing.T) {
	rec := &budgetRecorder{T: t}
	checkBudget(rec, "x", 20*time.Millisecond, 10*time.Millisecond)
	if rec.failed != 1 {
		t.Fatalf("failed = %d, want 1", rec.failed)
	}
}
