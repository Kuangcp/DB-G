package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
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
	if _, err := time.Parse("20060102_150405", got[:15]); err != nil {
		t.Fatalf("name should start with local YYYYMMDD_HHMMSS: %q", got)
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

// perfWarmFrames 是帧场景的预热帧数：覆盖 100k 行编辑器的行实现与滚动缓存。
const perfWarmFrames = 64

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
	P50, P90, P95, P99, Max time.Duration
	Allocs                  int64 // 每次操作的分配次数（样本均值）
}

// perfCase 采样 samples 次「一帧」，统计耗时与每帧分配。
func perfCase(t *testing.T, suite, name string, size, samples int, fn func()) perfResult {
	t.Helper()
	return perfCaseUnit(t, suite, name, "frame", size, samples, fn)
}

// perfCaseUnit 同 perfCase，但可指定 unit（"frame" 或 "op"）。
func perfCaseUnit(t *testing.T, suite, name, unit string, size, samples int, fn func()) perfResult {
	t.Helper()
	warm := 3
	if unit == "frame" {
		warm = perfWarmFrames
	}
	return perfSample(t, suite, name, unit, size, samples, warm, func() func() { return fn })
}

// perfCaseSetup 在每个样本前调用 setup 准备一次新状态（不计时），只对返回的 step 计时。
// 用于 first-frame 这类不能在同一实例上重复预热的一次性成本。
func perfCaseSetup(t *testing.T, suite, name string, size, samples int, setup func() func()) perfResult {
	t.Helper()
	// 每个样本都是新编辑器：预热少量即可，64 次重建会让 100k 首帧基准跑十几秒。
	return perfSample(t, suite, name, "frame", size, samples, 3, setup)
}

func perfSample(t *testing.T, suite, name, unit string, size, samples int, warm int, prepare func() func()) perfResult {
	t.Helper()
	if samples <= 0 {
		samples = 1
	}
	// 预热：把运行时代码路径、分配器与页缓存先走热，再开始计时。
	// 帧场景还要把编辑器的行缓存/滚动区域热起来（100k 行前 ~20 帧是行实现的
	// 一次性成本，不能算进稳态手感预算）。
	for range warm {
		prepare()()
	}
	times := make([]time.Duration, samples)
	runtime.GC()
	// 计时循环里不调用 ReadMemStats：它本身会扰动下一帧的耗时（实测能把 p50 拉高一倍）。
	// 帧场景单次分配只有几百 KB，关闭 GC 可以去掉后台标记/清扫对中位数的干扰；
	// op 场景（大 SQL）单次分配可达数百 MB，保持 GC 开启，并在每个样本前做一次
	// 计时外 GC，避免不同样本落在 GC 周期的不同阶段。
	if unit == "frame" {
		defer debug.SetGCPercent(debug.SetGCPercent(-1))
		defer runtime.GC()
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for i := range samples {
		if unit == "op" {
			runtime.GC()
		}
		step := prepare()
		start := time.Now()
		step()
		times[i] = time.Since(start)
	}
	// 分配量单独在计时之外采样，避免 MemStats 干扰计时；每样本分配通常稳定，
	// 取前 5 个样本足够，重场景也不会把耗时翻倍。
	allocSamples := min(samples, 5)
	var mallocs, bytes uint64
	var before, after runtime.MemStats
	for range allocSamples {
		step := prepare()
		runtime.ReadMemStats(&before)
		step()
		runtime.ReadMemStats(&after)
		mallocs += after.Mallocs - before.Mallocs
		bytes += after.TotalAlloc - before.TotalAlloc
	}

	allocsPerOp := int64(mallocs) / int64(allocSamples)
	res := perfResult{
		P50:    metrics.Median(times),
		P90:    metrics.Pct(times, 0.90),
		P95:    metrics.Pct(times, 0.95),
		P99:    metrics.Pct(times, 0.99),
		Allocs: allocsPerOp,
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
			P95Ms:       float64(res.P95) / float64(time.Millisecond),
			P99Ms:       float64(res.P99) / float64(time.Millisecond),
			MaxMs:       float64(res.Max) / float64(time.Millisecond),
			AllocsPerOp: allocsPerOp,
			BytesPerOp:  int64(bytes) / int64(allocSamples),
		})
	}
	t.Logf("perf %s/%s size=%d samples=%d p50=%v p90=%v p99=%v", suite, name, size, samples, res.P50, res.P90, res.P99)
	return res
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
	return fmt.Sprintf("%s_%s_%s.json", time.Now().Format("20060102_150405"), rev, b.String())
}

// perfAggregateCases 把 -count=N 重复跑出的同名用例合并成一条：
// 各分位数与分配取 N 轮的中位数，Samples 累加，Rounds 记录轮数。
// 单轮结果原样保留；保留用例首次出现的顺序。
func perfAggregateCases() {
	if perfReport == nil || len(perfReport.Cases) == 0 {
		return
	}
	type key struct {
		suite, name string
		size        int
	}
	groups := map[key][]metrics.Case{}
	order := make([]key, 0, len(perfReport.Cases))
	for _, c := range perfReport.Cases {
		k := key{c.Suite, c.Case, c.Size}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], c)
	}
	if len(order) == len(perfReport.Cases) {
		return // 单轮，无需合并
	}
	merged := make([]metrics.Case, 0, len(order))
	for _, k := range order {
		cs := groups[k]
		out := cs[len(cs)-1] // Unit、Notes 等元信息取最后一轮
		out.Samples = 0
		out.Rounds = len(cs)
		for _, c := range cs {
			out.Samples += c.Samples
		}
		out.P50Ms = medianFloat(cs, func(c metrics.Case) float64 { return c.P50Ms })
		out.P90Ms = medianFloat(cs, func(c metrics.Case) float64 { return c.P90Ms })
		out.P95Ms = medianFloat(cs, func(c metrics.Case) float64 { return c.P95Ms })
		out.P99Ms = medianFloat(cs, func(c metrics.Case) float64 { return c.P99Ms })
		out.MaxMs = medianFloat(cs, func(c metrics.Case) float64 { return c.MaxMs })
		out.AllocsPerOp = medianInt(cs, func(c metrics.Case) int64 { return c.AllocsPerOp })
		out.BytesPerOp = medianInt(cs, func(c metrics.Case) int64 { return c.BytesPerOp })
		merged = append(merged, out)
	}
	perfReport.Cases = merged
}

func medianFloat(cs []metrics.Case, get func(metrics.Case) float64) float64 {
	vals := make([]float64, len(cs))
	for i, c := range cs {
		vals[i] = get(c)
	}
	slices.Sort(vals)
	return vals[len(vals)/2]
}

func medianInt(cs []metrics.Case, get func(metrics.Case) int64) int64 {
	vals := make([]int64, len(cs))
	for i, c := range cs {
		vals[i] = get(c)
	}
	slices.Sort(vals)
	return vals[len(vals)/2]
}

// perfWriteTo 把当前报告写到指定路径；没有报告时什么也不做。
func perfWriteTo(path string) error {
	if perfReport == nil {
		return nil
	}
	perfAggregateCases()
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

// checkAllocs 是分配量门槛：预算按实测均值留 30%–50% 余量，只允许向上调整。
func checkAllocs(t budgetT, label string, got, lim int64) {
	if lim > 0 && got > lim {
		t.Errorf("%s allocs/op = %d exceeds %d", label, got, lim)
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

func TestAggregateCasesUsesMedianAcrossRounds(t *testing.T) {
	old := perfReport
	perfReport = metrics.NewReport("headless")
	t.Cleanup(func() { perfReport = old })

	for _, p := range []float64{1, 3, 2} {
		perfReport.Add(metrics.Case{
			Suite: "editor", Case: "typing", Size: 3000, Unit: "frame", Samples: 10,
			P50Ms: p, P95Ms: p * 2, P99Ms: p * 3, MaxMs: p * 4,
			AllocsPerOp: int64(p * 10), BytesPerOp: int64(p * 100),
		})
	}
	perfAggregateCases()
	if len(perfReport.Cases) != 1 {
		t.Fatalf("cases = %d", len(perfReport.Cases))
	}
	got := perfReport.Cases[0]
	if got.Rounds != 3 || got.Samples != 30 {
		t.Fatalf("rounds/samples = %d/%d", got.Rounds, got.Samples)
	}
	if got.P50Ms != 2 || got.P95Ms != 4 || got.P99Ms != 6 || got.MaxMs != 8 {
		t.Fatalf("percentiles = %+v", got)
	}
	if got.AllocsPerOp != 20 || got.BytesPerOp != 200 {
		t.Fatalf("allocs = %d/%d", got.AllocsPerOp, got.BytesPerOp)
	}
}
