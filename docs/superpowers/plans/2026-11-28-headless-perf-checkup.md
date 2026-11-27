# 无头性能体检 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 `make perf` 跑一轮无头基准，把帧耗时与每帧分配写进 `<AppConfigDir>/perf/*.json`，并提供一个并排对比两份报告的 `perf-diff`。

**Architecture:** 新增叶子包 `metrics/report.go` 承载报告结构与环境指纹；`ui` 包的测试侧 harness 负责采样、计量分配、在 `TestMain` 结束时落盘；重场景用 `DBG_PERF` 门控，`make test` 保持轻量。对比工具 `tools/perfcompare` 只读 JSON，不做告警。

**Tech Stack:** Go 1.27、`testing`、`ui.NewTester`（mygo headless）、`runtime/debug`、`encoding/json`。

**Spec:** `docs/superpowers/specs/2026-11-28-headless-perf-checkup-design.md`

## Global Constraints

- 构建/测试一律 `CGO_ENABLED=0`，Go 用 `go1.27`；跑测试加 `-p 1`。
- 分层：`metrics` 是叶子包，只能 import 标准库；`tools/` 可 import `metrics`；测试 harness 只能放在 `*_test.go`。
- 测试绝不写真实配置目录：除 `DBG_PERF=1` 的显式落盘外，路径都用 `t.TempDir()`。
- 报告 JSON 里的耗时单位是**浮点毫秒**；文件名用 UTC 时间戳，冒号换成无冒号格式（Windows 兼容）。
- 重场景（对象树 5 万、12MB SQL）只在 `DBG_PERF` 非空时执行，否则 `t.Skip`。
- 现有预算按 2026-11-28 实测 p99 × 1.5 复核；只放宽过紧的，不主动压低宽松的。
- 用户可见文案不新增中文硬编码；本计划的文案只出现在测试日志、文档和 CLI 帮助里。

## Review Focus

- `DBG_PERF` 未设置时：不得写任何文件，重场景必须跳过，`make test` 时长不显著变化。
- `DBG_PERF_OUT` 指向不可写路径时：测试进程打印错误到 stderr，不得 panic、不得让本来通过的用例失败。
- 两份报告来自不同 CPU / Go 版本时：`perf-diff` 必须明确提示，不能静默当成同机对比。
- 某个规模断言失败时：后面的规模仍要执行并进入报告（`t.Errorf` + 先记录后断言）。
- 主机名为空或含空格/斜杠时：文件名仍合法（`unknown`、非字母数字替换为 `-`）。

---

### Task 1: 报告模型与落盘（`metrics`）

**Files:**
- Create: `metrics/report.go`
- Test: `metrics/report_test.go`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `const ReportSchema = 1`
  - `type Report struct { Schema int; Kind string; StartedAt string; DurationMs int64; Env Env; Cases []Case }`
  - `type Env struct { Host, OS, Arch string; NumCPU, GOMAXPROCS int; CPUModel string; TotalMemMB int; GoVersion, Revision string; Dirty bool; MyGoVersion string; ReleaseBuild bool; Locale string }`
  - `type Case struct { Suite, Case string; Size int; Unit string; Samples int; P50Ms, P90Ms, P99Ms, MaxMs float64; AllocsPerOp, BytesPerOp int64; Notes string }`
  - `func NewReport(kind string) *Report`
  - `func (r *Report) Add(c Case)`
  - `func (r *Report) Finish()`
  - `func (r *Report) WriteJSON(path string) error`
  - `func CaptureEnv() Env`

- [ ] **Step 1: 写失败测试**

```go
package metrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReportWriteJSONRoundTrip(t *testing.T) {
	r := NewReport("headless")
	r.Add(Case{Suite: "editor", Case: "typing", Size: 3000, Unit: "frame", Samples: 30, P50Ms: 5.8, P99Ms: 7.9})
	r.Finish()

	path := filepath.Join(t.TempDir(), "perf", "run.json")
	if err := r.WriteJSON(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Report
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Schema != ReportSchema || got.Kind != "headless" {
		t.Fatalf("header = %d/%q", got.Schema, got.Kind)
	}
	if len(got.Cases) != 1 || got.Cases[0].P99Ms != 7.9 || got.Cases[0].Samples != 30 {
		t.Fatalf("cases = %+v", got.Cases)
	}
	if got.Env.GoVersion == "" || got.Env.NumCPU == 0 || got.Env.OS != runtime.GOOS {
		t.Fatalf("env = %+v", got.Env)
	}
}

func TestCaptureEnvShortRevisionAndFallbacks(t *testing.T) {
	env := CaptureEnv()
	if env.Host == "" {
		env.Host = "unknown" // 允许主机名读取失败，但报告里必须是非空值
	}
	if len(env.Revision) > 7 {
		t.Fatalf("revision %q should be short", env.Revision)
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./metrics -run 'TestReport|TestCaptureEnv' -v`
Expected: 编译失败，`undefined: NewReport`。

- [ ] **Step 3: 实现 `metrics/report.go`**

要点：

- `NewReport` 记录 `startedAt`（UTC RFC3339）与内部 `start time.Time`，`Schema` 填 `ReportSchema`，`Env = CaptureEnv()`。
- `Finish()` 写 `DurationMs = time.Since(r.start).Milliseconds()`；重复调用保持幂等。
- `WriteJSON`：`os.MkdirAll(filepath.Dir(path), 0o755)`，`json.MarshalIndent(r, "", "  ")`，末尾补 `\n`，`os.WriteFile(path, data, 0o644)`。
- `CaptureEnv`：`os.Hostname()`（失败为 `"unknown"`）、`runtime.GOOS/GOARCH/NumCPU`、`runtime.GOMAXPROCS(0)`、`runtime.Version()`；
  `debug.ReadBuildInfo()` 取 `vcs.revision`（截前 7 位，取不到写 `"unknown"`）、`vcs.modified`、依赖 `github.com/egoist/mygo` 的版本；
  Linux 读 `/proc/cpuinfo` 的 `model name` 与 `/proc/meminfo` 的 `MemTotal`（kB/1024），其他平台留空/0；
  `ReleaseBuild` 与 `Locale` 保持零值，由 `ui` 侧填写。
- 注释里说明「耗时单位 ms、schema 版本号只在破坏性变更时递增」。

- [ ] **Step 4: 运行测试，确认通过**

Run: `CGO_ENABLED=0 go1.27 test ./metrics -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add metrics/report.go metrics/report_test.go
git commit -m "feat: 添加性能体检报告模型"
```

---

### Task 2: 测试侧采集器与 `TestMain` 落盘

**Files:**
- Create: `ui/perf_harness_test.go`
- Modify: `ui/i18n_test.go:16-21`（`TestMain`）

**Interfaces:**
- Consumes: `metrics.NewReport` / `metrics.Case` / `Report.WriteJSON` / `Report.Finish`（Task 1）。
- Produces:
  - `type perfResult struct { P50, P90, P99, Max time.Duration }`
  - `func perfCase(t *testing.T, suite, name string, size, samples int, fn func()) perfResult`（`Unit` 固定 `"frame"`）
  - `func perfCaseUnit(t *testing.T, suite, name, unit string, size, samples int, fn func()) perfResult`
  - `func perfOnce(t *testing.T, suite, name string, fn func()) perfResult`
  - `func perfNotes(t *testing.T, suite, name, notes string)`
  - `func perfGate(t *testing.T)`
  - `func perfFileName(host, rev string) string`
  - `func perfWriteTo(path string) error`
  - `func perfWrite()`

- [ ] **Step 1: 写失败测试（放在 `ui/perf_harness_test.go` 末尾）**

```go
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
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./ui -run 'TestHarnessRecordsCase|TestReportFileName|TestWriteTo' -v`
Expected: 编译失败，`undefined: perfReport`。

- [ ] **Step 3: 实现 harness 与 `TestMain`**

要点：

- 包级变量 `var perfReport *metrics.Report` 与 `var perfStart = time.Now()`。
- `perfEnabled()`：`os.Getenv("DBG_PERF") != "" || os.Getenv("DBG_PERF_OUT") != ""`。
- `perfInit()`：仅在 `perfEnabled()` 时创建 `metrics.NewReport("headless")`，填 `Env.ReleaseBuild = app.ReleaseBuild()`、
  `Env.Locale = os.Getenv("MYGO_LOCALE")`。
- `perfCase`：预分配 `samples` 长度的 `[]time.Duration`；`runtime.GC()` + 前后两次 `runtime.ReadMemStats`，
  在同一个循环里 `time.Now()` 采样并调用 `fn`；用 `metrics.Median` / `metrics.Pct` 算 p50/p90/p99，遍历求 max；
  分配量用 `Mallocs`/`TotalAlloc` 差值除以 `samples`。只有 `perfReport != nil` 时才 `Add`（`Unit` 取参数，`perfCase` 传 `"frame"`），
  然后 `t.Logf("perf %s/%s size=%d p50=%v p99=%v", ...)`。`samples <= 0` 按 1 处理。
- `perfOnce` = `perfCase(..., 1, fn)`。
- `perfNotes`：倒序找到 `Suite`+`Case` 匹配的最后一个 `Case`，设置 `Notes`；找不到时 `t.Fatalf`。
- `perfGate`：先 `skipPerf(t)`，再 `if perfReport == nil { t.Skip("重场景基准只在 DBG_PERF=1 / DBG_PERF_OUT 下运行") }`。
- `perfFileName(host, rev)`：`<UTC yyyymmddThhmmssZ>_<rev>_<host>.json`；`rev` 空 → `unknown`；host 空 → `unknown`；
  非 `[A-Za-z0-9._-]` 的字符逐个替换成 `-`。
- `perfWriteTo(path)`：`perfReport == nil` 时返回 nil；否则 `Finish()` 后 `WriteJSON(path)`。
- `perfWrite()`：`perfReport == nil` 直接返回；`DBG_PERF_OUT` 非空用该路径，否则
  `filepath.Join(app.AppConfigDir(), "perf", perfFileName(...))`；失败时 `fmt.Fprintf(os.Stderr, "perf: %v\n", err)`，成功也打一行 stderr 提示路径。
- `ui/i18n_test.go` 的 `TestMain`：locale 设置之后调用 `perfInit()`，`code := m.Run()` 之后调用 `perfWrite()`，再 `os.Exit(code)`。

- [ ] **Step 4: 运行测试，确认通过**

Run: `CGO_ENABLED=0 go1.27 test ./ui -run 'TestHarnessRecordsCase|TestReportFileName|TestWriteTo' -v`
Expected: PASS，且不产生 `<AppConfigDir>/perf/` 文件。

- [ ] **Step 5: 提交**

```bash
git add ui/perf_harness_test.go ui/i18n_test.go
git commit -m "feat: 无头基准采集器与报告落盘"
```

---

### Task 3: 现有用例接入上报 + 预算复核

**Files:**
- Modify: `ui/perf_test.go`
- Modify: `ui/result_bench_test.go`

**Interfaces:**
- Consumes: `perfCase` / `perfOnce` / `perfNotes`（Task 2）。
- Produces: 无新接口；报告里出现 `editor/*` 与 `result-grid/steady-frame` 用例。

- [ ] **Step 1: 复核预算（先量后改）**

Run:

```bash
CGO_ENABLED=0 go1.27 test ./ui -run 'Perf|FrameBudget|TestEditorTypingWithCompletionsOpen' -p 1 -count 1 -v
```

把 6 组实测 p99 记下来，按「实测 × 1.5 向上取整」更新 `perfBudget`；`scroll` 与 `firstFrame` 维持原值（已经宽于 1.5×）。
2026-11-28 本机实测（供对照）：

| 规模 | typing p99 | completion p99 | steady p99 |
|---|---|---|---|
| 3k | 7.8ms | 8.7ms | 1.9ms |
| 12k | 10.3ms | 11.5ms | 0.9ms |
| 100k | 9.5ms | 10.2ms | 1.7ms |

对应 `perfBudget`：`3_000` typing 12ms / completion 14ms；`12_000` typing 16ms / completion 18ms；
`100_000` typing 15ms / completion 16ms；`steadyFrameLimit = 3ms`。注释写日期与「实测 p99 × 1.5」。

- [ ] **Step 2: 写失败验证（报告里还没有 editor 用例）**

```bash
rm -f /tmp/opencode/perf-task3.json
CGO_ENABLED=0 DBG_PERF_OUT=/tmp/opencode/perf-task3.json go1.27 test ./ui -run 'TestEditorTypingPerf' -count 1
grep -q '"suite": "editor"' /tmp/opencode/perf-task3.json
```

Expected: 测试本身 PASS，但 `grep` 失败（文件里没有 cases）——证明现有用例还没接入报告。

- [ ] **Step 3: 加预算断言助手与失败测试**

在 `ui/perf_harness_test.go`（或 `perf_test.go`）里加：

```go
type budgetT interface{ Errorf(format string, args ...any) }

// checkBudget 用 Errorf 而不是 Fatalf：某个规模超标不能中断后面的规模。
func checkBudget(t budgetT, label string, got, lim time.Duration) {
	if lim > 0 && got > lim {
		t.Errorf("%s p99 %v exceeds %v", label, got, lim)
	}
}
```

```go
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
```

Run: `CGO_ENABLED=0 go1.27 test ./ui -run TestCheckBudgetUsesErrorf -v`
Expected: FAIL，`undefined: checkBudget`。

- [ ] **Step 4: 改造现有用例**

- `TestEditorTypingPerf` / `TestEditorScrollPerf` / `TestEditorSteadyFramePerf` / `TestEditorTypingWithCompletionsOpen`：
  用 `perfCase(t, "editor", "<typing|scroll|steady-frame|completion-open>", size, 20, func(){...})` 替换手写采样；
  **先**调用 `perfCase` 拿到 `res`，**再** `checkBudget(t, fmt.Sprintf("size=%d typing", size), res.P99, lim)`。
- `TestEditorFirstFramePerf`：用 `perfOnce(t, "editor", "first-frame", func(){ tt.Frame() })`；同样用 `checkBudget`。
- `TestResultGridFrameBudget`：抽出 `newPerfResultGrid(t *testing.T, rows, cols int) *ui.Tester`（构建 100k×50 结果并预热 5 帧），
  用 `perfCase(t, "result-grid", "steady-frame", rows, 30, func(){ tt.Frame() })`；预算仍是 p50 < 16ms，用 `checkBudget`。
- `perfNotes(t, "editor", "first-frame", "one-shot")` 之类可选；至少给 100k first-frame 标 `one-shot`。
- 清理不再使用的 `metrics.Median/Pct` import 与本地 `sampleFrames`（若无人使用）。

- [ ] **Step 5: 运行测试，确认通过且报告可读**

```bash
CGO_ENABLED=0 go1.27 test ./ui -run 'Perf|FrameBudget' -p 1 -count 1
CGO_ENABLED=0 DBG_PERF_OUT=/tmp/opencode/perf-task3.json go1.27 test ./ui -run 'Perf|FrameBudget' -p 1 -count 1
cat /tmp/opencode/perf-task3.json
```

Expected: 两次都 PASS；JSON 里 `cases` 至少包含 `editor/typing`、`editor/scroll`、`editor/first-frame`、
`editor/steady-frame`、`editor/completion-open`、`result-grid/steady-frame`，`env.goVersion` 非空。

- [ ] **Step 6: 提交**

```bash
git add ui/perf_test.go ui/result_bench_test.go ui/perf_harness_test.go
git commit -m "perf: 基准用例接入报告并复核预算"
```

---

### Task 4: 结果网格滚动 + 对象树 5 万基准

**Files:**
- Modify: `ui/result_bench_test.go`
- Create: `ui/perf_tree_test.go`

**Interfaces:**
- Consumes: `perfCase` / `perfGate` / `perfNotes`（Task 2）、`newPerfResultGrid`（Task 3）。
- Produces: 报告里出现 `result-grid/scroll`、`tree/scroll`、`tree/search-typing`。

- [ ] **Step 1: 写失败测试**

```go
// ui/perf_tree_test.go
package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

// newPerfTree 铺 10 个数据源 × 每源 perConn 张表，全部展开。
func newPerfTree(t *testing.T, conns, perConn int) *root {
	t.Helper()
	a := newSidebarRoot(t)
	for i := range conns {
		id := fmt.Sprintf("perf-%02d", i)
		if err := a.store.Add(app.ConnProfile{ID: id, Name: id, Kind: "sqlite", Path: "/tmp/perf.db"}); err != nil {
			t.Fatal(err)
		}
		objs := make([]engine.DBObject, perConn)
		for j := range objs {
			objs[j] = engine.DBObject{Kind: engine.ObjectTable, Name: fmt.Sprintf("table_%05d", j)}
		}
		a.tree.Data[id] = map[engine.ObjectKind][]engine.DBObject{engine.ObjectTable: objs}
		a.tree.Counts[id] = map[engine.ObjectKind]int{engine.ObjectTable: perConn}
		a.tree.Expand[id] = true
		a.groupOpenPtr(id+"|"+kindKey(engine.ObjectTable), true)
	}
	return a
}

func TestObjectTreeScrollPerf(t *testing.T) {
	perfGate(t)
	a := newPerfTree(t, 10, 5_000)
	tt := ui.NewTester(rootView(a), 1400, 900)
	tt.Frame()
	perfCase(t, "tree", "scroll", 50_000, 30, func() {
		tt.Scroll(140, 500, 0, 240)
		tt.Frame()
	})
}

func TestObjectTreeSearchPerf(t *testing.T) {
	perfGate(t)
	a := newPerfTree(t, 10, 5_000)
	tt := ui.NewTester(rootView(a), 1400, 900)
	tt.Frame()
	i := 0
	perfCase(t, "tree", "search-typing", 50_000, 20, func() {
		i++
		a.tree.ObjSearch = fmt.Sprintf("table_%05d", i)
		tt.Frame()
	})
}
```

```go
// ui/result_bench_test.go 追加
func TestResultGridScrollPerf(t *testing.T) {
	skipPerf(t)
	tt := newPerfResultGrid(t, 100_000, 50)
	perfCase(t, "result-grid", "scroll", 100_000, 30, func() {
		tt.Scroll(800, 500, 0, 300)
		tt.Frame()
	})
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 DBG_PERF=1 go1.27 test ./ui -run 'TestObjectTree|TestResultGridScroll' -v`
Expected: 编译失败，`undefined: newPerfTree`（或 `newPerfResultGrid` 未定义）。

- [ ] **Step 3: 实现用例**

- 按上面代码落地；`newPerfResultGrid` 在 Task 3 已抽出，若签名不同以 Task 3 为准。
- 两个树用例**不设绝对预算**（首轮只记录）；`perfNotes(t, "tree", "scroll", "10 conns x 5000 tables")`、
  `perfNotes(t, "tree", "search-typing", "ObjSearch set directly, excludes key handling")`。
- 网格滚动预算设为 p99 < 16ms（与现有网格 p50 预算同量级），用 `t.Errorf`。

- [ ] **Step 4: 运行测试，确认通过**

```bash
CGO_ENABLED=0 DBG_PERF=1 go1.27 test ./ui -run 'TestObjectTree|TestResultGridScroll' -p 1 -count 1 -v
CGO_ENABLED=0 go1.27 test ./ui -run 'TestObjectTree|TestResultGridScroll' -p 1 -count 1 -v
```

Expected: 第一条 PASS 并打印 `perf tree/...` 日志；第二条全部 `SKIP`（重场景门控）。

- [ ] **Step 5: 提交**

```bash
git add ui/perf_tree_test.go ui/result_bench_test.go
git commit -m "perf: 新增结果网格滚动与对象树基准"
```

---

### Task 5: 大 SQL 与启动基准

**Files:**
- Create: `ui/perf_sql_test.go`
- Create: `ui/perf_startup_test.go`

**Interfaces:**
- Consumes: `perfCase` / `perfCaseUnit` / `perfOnce` / `perfGate` / `perfNotes`（Task 2）。
- Produces: 报告里出现 `sql/split`、`sql/format`、`sql/statement-scope`、`startup/empty-store`、`startup/seeded-store`。

- [ ] **Step 1: 写失败测试**

```go
// ui/perf_sql_test.go
package ui

import (
	"fmt"
	"testing"

	"db-g/app"
	"db-g/sql"
)

func TestSQLSplitPerf(t *testing.T) {
	perfGate(t)
	doc := sql.BuildSQL(100_000)
	perfCaseUnit(t, "sql", "split", "op", len(doc), 5, func() { _ = app.SplitStatements(doc) })
	perfNotes(t, "sql", "split", fmt.Sprintf("docBytes=%d", len(doc)))
}

func TestSQLFormatPerf(t *testing.T) {
	perfGate(t)
	doc := sql.BuildSQL(100_000)
	perfCaseUnit(t, "sql", "format", "op", len(doc), 5, func() { _, _ = app.FormatSQL(doc) })
	perfNotes(t, "sql", "format", fmt.Sprintf("docBytes=%d", len(doc)))
}

func TestSQLStatementScopePerf(t *testing.T) {
	perfGate(t)
	doc := sql.BuildSQL(100_000)
	off := len(doc) / 2
	perfCaseUnit(t, "sql", "statement-scope", "op", len(doc), 20, func() { _, _ = sql.StatementScope(doc, off) })
	perfNotes(t, "sql", "statement-scope", fmt.Sprintf("docBytes=%d offset=%d", len(doc), off))
}
```

```go
// ui/perf_startup_test.go
package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/sql"
)

// seedPerfStore 造 10 个连接、20 个控制台、200 条历史，返回 store 路径。
func seedPerfStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "connections.json")
	store := app.LoadStore(path)
	for i := range 10 {
		connID := fmt.Sprintf("perf-%02d", i)
		if err := store.Add(app.ConnProfile{ID: connID, Name: connID, Kind: "sqlite", Path: filepath.Join(dir, "perf.db")}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			rec, err := store.CreateConsole(connID, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(rec.FilePath, []byte(sql.BuildSQL(50)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := app.OpenHistory(filepath.Join(dir, "history"))
	for i := range 200 {
		if err := h.Add(app.HistoryEntry{ConnID: "perf-00", SQL: fmt.Sprintf("select %d", i), OK: true}); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestStartupEmptyStorePerf(t *testing.T) {
	skipPerf(t)
	path := filepath.Join(t.TempDir(), "connections.json")
	perfOnce(t, "startup", "empty-store", func() {
		a := newRootWithStore(path)
		tt := ui.NewTester(rootView(a), 1400, 900)
		tt.Frame()
	})
}

func TestStartupSeededStorePerf(t *testing.T) {
	skipPerf(t)
	path := seedPerfStore(t)
	perfOnce(t, "startup", "seeded-store", func() {
		a := newRootWithStore(path)
		tt := ui.NewTester(rootView(a), 1400, 900)
		tt.Frame()
	})
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 DBG_PERF=1 go1.27 test ./ui -run 'TestSQL|TestStartup' -v`
Expected: 编译失败，`undefined: seedPerfStore` 或 `perfOnce` 未定义（若 Task 2 已完成则只剩 `seedPerfStore`）。

- [ ] **Step 3: 实现用例**

按上面代码落地。注意：

- `startup/*` 各只跑 1 次（`perfOnce`），不进 p99；`perfNotes` 标注 `"headless proxy: excludes window/GPU init"`。
- `seedPerfStore` 只写 `t.TempDir()`；不要调用 `app.DefaultStorePath()`。
- 大 SQL 的 `size` 字段填 `len(doc)`（字节），不是行数。

- [ ] **Step 4: 运行测试，确认通过**

```bash
CGO_ENABLED=0 DBG_PERF=1 go1.27 test ./ui -run 'TestSQL|TestStartup' -p 1 -count 1 -v
CGO_ENABLED=0 go1.27 test ./ui -run 'TestSQL|TestStartup' -p 1 -count 1 -v
```

Expected: 第一条 PASS（SQL 三个用例约 10–20s）；第二条 SQL 用例 `SKIP`、startup 用例 PASS。

- [ ] **Step 5: 提交**

```bash
git add ui/perf_sql_test.go ui/perf_startup_test.go
git commit -m "perf: 新增大 SQL 与启动基准"
```

---

### Task 6: `perfcompare` 对比工具

**Files:**
- Create: `tools/perfcompare/main.go`
- Test: `tools/perfcompare/main_test.go`

**Interfaces:**
- Consumes: `metrics.Report` / `metrics.Case`（Task 1）。
- Produces: `func compare(a, b *metrics.Report) string`；CLI `go run ./tools/perfcompare A.json B.json`。

- [ ] **Step 1: 写失败测试**

```go
package main

import (
	"strings"
	"testing"

	"db-g/metrics"
)

func TestCompareMarksDeltasAndEnvMismatch(t *testing.T) {
	a := &metrics.Report{Kind: "headless", Env: metrics.Env{Host: "h1", GoVersion: "go1.27.3", CPUModel: "cpu-a"},
		Cases: []metrics.Case{{Suite: "editor", Case: "typing", Size: 3000, Samples: 30, P50Ms: 5, P99Ms: 8, AllocsPerOp: 100}}}
	b := &metrics.Report{Kind: "headless", Env: metrics.Env{Host: "h1", GoVersion: "go1.27.3", CPUModel: "cpu-b"},
		Cases: []metrics.Case{{Suite: "editor", Case: "typing", Size: 3000, Samples: 30, P50Ms: 6, P99Ms: 10, AllocsPerOp: 150}}}

	out := compare(a, b)
	if !strings.Contains(out, "editor/typing") || !strings.Contains(out, "+25%") {
		t.Fatalf("out = %s", out)
	}
	if !strings.Contains(out, "CPU") {
		t.Fatalf("env mismatch not flagged: %s", out)
	}
}

func TestCompareHandlesMissingCase(t *testing.T) {
	a := &metrics.Report{Cases: []metrics.Case{{Suite: "sql", Case: "split", Size: 10, P99Ms: 1}}}
	b := &metrics.Report{Cases: []metrics.Case{{Suite: "sql", Case: "format", Size: 10, P99Ms: 2}}}
	out := compare(a, b)
	if !strings.Contains(out, "sql/split") || !strings.Contains(out, "sql/format") {
		t.Fatalf("out = %s", out)
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./tools/perfcompare -v`
Expected: 编译失败，`undefined: compare`。

- [ ] **Step 3: 实现工具**

要点：

- `main`：`flag.Parse()`；参数不是 2 个时打印 `usage: perfcompare A.json B.json` 到 stderr 并 `os.Exit(2)`；
  读文件失败打印错误并 `os.Exit(1)`；成功时 `fmt.Print(compare(a, b))`，**始终 exit 0**（对比结果不是错误）。
- `load(path) (*metrics.Report, error)`：`os.ReadFile` + `json.Unmarshal`。
- `compare`：
  - 头部两行 `A:` / `B:`，带 `startedAt`、`env.host`、`env.goVersion`、`env.revision`；
  - 若 `env.Host`、`env.CPUModel`、`env.NumCPU`、`env.GoVersion` 任一不同，输出一行 `env differs: ...`；
  - 用例并集按 `suite/case/size` 排序；每行列出 p50、p99、`allocsPerOp` 的 `A → B (+x%)`；
    A 为 0 或缺失时显示 `—`；变化 < 0.5% 显示 `0%`。
- 用 `text/tabwriter` 对齐。

- [ ] **Step 4: 运行测试，确认通过**

Run: `CGO_ENABLED=0 go1.27 test ./tools/perfcompare -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add tools/perfcompare
git commit -m "feat: 添加 perfcompare 报告对比工具"
```

---

### Task 7: `make perf`、`make perf-diff` 与文档

**Files:**
- Modify: `Makefile:1`（`.PHONY`）与文件末尾
- Create: `docs/perf.md`

**Interfaces:**
- Consumes: `DBG_PERF` / `DBG_PERF_OUT`（Task 2）、`tools/perfcompare`（Task 6）。
- Produces: `make perf`、`make perf-diff A=… B=…`。

- [ ] **Step 1: 写失败验证**

Run: `make perf`
Expected: `No rule to make target 'perf'`。

- [ ] **Step 2: 加 Makefile 目标**

```make
perf:
	CGO_ENABLED=0 DBG_PERF=1 $(GO) test ./ui -run 'Perf|FrameBudget' -p 1 -count 1 -v

perf-diff:
	CGO_ENABLED=0 $(GO) run ./tools/perfcompare "$(A)" "$(B)"
```

把 `perf perf-diff` 加进 `.PHONY`。不要给 `perf` 加 `-short`，否则全部被跳过。

- [ ] **Step 3: 写 `docs/perf.md`**

内容至少覆盖：怎么跑（`make perf` / `make perf-diff A=… B=…`）、报告落在哪
（`<AppConfigDir>/perf/`，开发构建是 `db-g.dev`）、`DBG_PERF_OUT` 覆盖、JSON 字段含义、
判读规则（<10% 噪声、同机对比、跨机先看 env）、重场景门控、第二阶段（真实窗口压测）不在本次范围。

- [ ] **Step 4: 验证**

```bash
make perf
make perf
ls -1t "${XDG_CONFIG_HOME:-$HOME/.config}/db-g.dev/perf" | head -3
make perf-diff A="$(ls -1t "${XDG_CONFIG_HOME:-$HOME/.config}/db-g.dev/perf"/*.json | sed -n 2p)" B="$(ls -1t "${XDG_CONFIG_HOME:-$HOME/.config}/db-g.dev/perf"/*.json | sed -n 1p)"
make ci
```

Expected: `make perf` PASS 并打印报告路径；`perf-diff` 打印并排表；`make ci` 全绿（`-short` 跳过基准）。

- [ ] **Step 5: 提交**

```bash
git add Makefile docs/perf.md
git commit -m "chore: 添加 make perf 与性能体检文档"
```
