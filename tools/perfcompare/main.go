// Command perfcompare prints two headless performance reports side by side.
//
// Usage: go run ./tools/perfcompare [-c] A.json B.json
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"db-g/app"
	"db-g/metrics"
)

const (
	colorRed   = "\x1b[31m"
	colorGreen = "\x1b[32m"
	colorReset = "\x1b[0m"
	// colorThreshold 是性能变化超过多少百分比才着色；更小的变化视为噪声。
	colorThreshold = 5.0
	// 回归门槛：p99 变慢超过 25%、alloc/op 增加超过 10% 时 -f 退出非零。
	failTimePct  = 25.0
	failAllocPct = 10.0
)

const usage = "usage: perfcompare [-c] [-f] [-d] A.json B.json\n  -f  回归超过阈值时退出 1（p99 +25%、allocs +10%）\n  -d  只给文件名时到 <配置目录>/perf 与 perf-ui 下查找"

func main() {
	color := false
	useReportDirs := false
	fail := false
	var files []string
	for _, arg := range os.Args[1:] {
		// make perf-diff ARGS=-c,-d 会把逗号分隔的开关作为单个参数传进来。
		toks := []string{arg}
		if strings.HasPrefix(arg, "-") && strings.Contains(arg, ",") {
			toks = strings.Split(arg, ",")
		}
		for _, tok := range toks {
			switch tok {
			case "-c", "--color":
				color = true
			case "-f", "--fail":
				fail = true
			case "-d", "--dirs":
				useReportDirs = true
			case "-h", "--help":
				fmt.Println(usage)
				return
			default:
				files = append(files, tok)
			}
		}
	}
	if len(files) != 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if useReportDirs {
		var err error
		for i := range files {
			if files[i], err = resolveReport(files[i], reportDirs()); err != nil {
				fmt.Fprintln(os.Stderr, "perfcompare:", err)
				os.Exit(1)
			}
		}
	}
	a, err := load(files[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "perfcompare:", err)
		os.Exit(1)
	}
	b, err := load(files[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "perfcompare:", err)
		os.Exit(1)
	}
	out, rows := compare(a, b, color)
	fmt.Print(out)
	if fail {
		if issues := regressions(rows); len(issues) > 0 {
			fmt.Fprintln(os.Stderr, "perfcompare: regression threshold exceeded:")
			for _, issue := range issues {
				fmt.Fprintln(os.Stderr, "  "+issue)
			}
			os.Exit(1)
		}
	}
}

// reportDirs 是性能报告可能落盘的目录：headless 基准写 perf/，窗口压测写 perf-ui/。
func reportDirs() []string {
	base := app.AppConfigDir()
	return []string{filepath.Join(base, "perf"), filepath.Join(base, "perf-ui")}
}

// resolveReport 把 -d 下的文件名解析成实际路径；带目录的现成路径直接使用。
func resolveReport(name string, dirs []string) (string, error) {
	if _, err := os.Stat(name); err == nil {
		return name, nil
	}
	tried := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		path := filepath.Join(dir, name)
		tried = append(tried, path)
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("找不到报告 %q；已查找 %s", name, strings.Join(tried, "、"))
}

func load(path string) (*metrics.Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r metrics.Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, nil
}

type caseKey struct {
	suite, name string
	size        int
}

// metricCell 是一个指标在 A/B 两份报告里的格式化值与变化率。
type metricCell struct {
	a, b, delta string
	pct         float64 // 无法比较时为 NaN
}

type caseRow struct {
	key    caseKey
	values []metricCell
}

type metricSpec struct {
	name string
	// value 返回该指标的数值、是否按毫秒显示，以及报告里是否有这一项
	// （旧报告的 p95 为零值，按缺失处理）。
	value func(c metrics.Case) (v float64, ms, known bool)
}

var metricSpecs = []metricSpec{
	{"p50", func(c metrics.Case) (float64, bool, bool) { return c.P50Ms, true, true }},
	{"p95", func(c metrics.Case) (float64, bool, bool) { return c.P95Ms, true, c.P95Ms > 0 }},
	{"p99", func(c metrics.Case) (float64, bool, bool) { return c.P99Ms, true, true }},
	{"allocs", func(c metrics.Case) (float64, bool, bool) { return float64(c.AllocsPerOp), false, true }},
}

// compare 把两份报告按 suite/case/size 并集对齐，一个用例一行，每个指标一组 A→B 列。
// color 为真时，变化超过 5% 的单元标红（变慢）或标绿（变快）。
func compare(a, b *metrics.Report, color bool) (string, []caseRow) {
	var out strings.Builder
	fmt.Fprintf(&out, "A: %s  host=%s  go=%s  rev=%s  load=%.2f\n", a.StartedAt, a.Env.Host, a.Env.GoVersion, a.Env.Revision, a.Env.LoadAvg1)
	fmt.Fprintf(&out, "B: %s  host=%s  go=%s  rev=%s  load=%.2f\n", b.StartedAt, b.Env.Host, b.Env.GoVersion, b.Env.Revision, b.Env.LoadAvg1)
	if diff := envDiff(a.Env, b.Env); diff != "" {
		fmt.Fprintf(&out, "env differs: %s\n", diff)
	}
	out.WriteString("\n")

	index := func(r *metrics.Report) map[caseKey]metrics.Case {
		m := make(map[caseKey]metrics.Case, len(r.Cases))
		for _, c := range r.Cases {
			m[caseKey{c.Suite, c.Case, c.Size}] = c
		}
		return m
	}
	am, bm := index(a), index(b)
	keys := make([]caseKey, 0, len(am)+len(bm))
	seen := map[caseKey]bool{}
	for k := range am {
		keys = append(keys, k)
		seen[k] = true
	}
	for k := range bm {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].suite != keys[j].suite {
			return keys[i].suite < keys[j].suite
		}
		if keys[i].name != keys[j].name {
			return keys[i].name < keys[j].name
		}
		return keys[i].size < keys[j].size
	})

	rows := make([]caseRow, 0, len(keys))
	for _, k := range keys {
		ac, aok := am[k]
		bc, bok := bm[k]
		vals := make([]metricCell, len(metricSpecs))
		for i, spec := range metricSpecs {
			av, ms, aknown := spec.value(ac)
			bv, _, bknown := spec.value(bc)
			avok, bvok := aok && aknown, bok && bknown
			p := pctOf(avok, av, bvok, bv)
			vals[i] = metricCell{
				a:     valueCell(avok, av, ms),
				b:     valueCell(bvok, bv, ms),
				delta: pctCell(p),
				pct:   p,
			}
		}
		rows = append(rows, caseRow{key: k, values: vals})
	}
	writeTable(&out, rows, color)
	return out.String(), rows
}

// regressions 按固定指标顺序取 p99 与 allocs/op 的变化率；NaN（缺用例）忽略。
func regressions(rows []caseRow) []string {
	const (
		p99Idx    = 2
		allocsIdx = 3
	)
	var issues []string
	for _, r := range rows {
		label := fmt.Sprintf("%s/%s size=%d", r.key.suite, r.key.name, r.key.size)
		if p := r.values[p99Idx].pct; !math.IsNaN(p) && p > failTimePct {
			issues = append(issues, fmt.Sprintf("%s p99 %+.1f%% > %.0f%%", label, p, failTimePct))
		}
		if p := r.values[allocsIdx].pct; !math.IsNaN(p) && p > failAllocPct {
			issues = append(issues, fmt.Sprintf("%s allocs/op %+.1f%% > %.0f%%", label, p, failAllocPct))
		}
	}
	return issues
}

// writeTable 逐列计算宽度后输出；颜色码在补齐之后插入，不参与宽度。
func writeTable(out *strings.Builder, rows []caseRow, color bool) {
	// 每个指标列内部对齐 A、B、变化率三段。
	aW := make([]int, len(metricSpecs))
	bW := make([]int, len(metricSpecs))
	dW := make([]int, len(metricSpecs))
	for i := range metricSpecs {
		aW[i], bW[i], dW[i] = 0, 0, len("—")
	}
	for _, r := range rows {
		for i, v := range r.values {
			aW[i] = max(aW[i], displayWidth(v.a))
			bW[i] = max(bW[i], displayWidth(v.b))
			dW[i] = max(dW[i], displayWidth(v.delta))
		}
	}
	colW := make([]int, len(metricSpecs))
	for i, spec := range metricSpecs {
		colW[i] = aW[i] + 7 + bW[i] + dW[i]
		colW[i] = max(colW[i], len(spec.name+" A → B (Δ)"))
	}

	labelW, sizeW := len("case"), len("size")
	for _, r := range rows {
		labelW = max(labelW, displayWidth(r.key.suite+"/"+r.key.name))
		sizeW = max(sizeW, displayWidth(fmt.Sprint(r.key.size)))
	}

	writeCols := func(cells []string, widths []int, paint func(int, string) string) {
		for i, c := range cells {
			if i > 0 {
				out.WriteString("  ")
			}
			pad := strings.Repeat(" ", widths[i]-displayWidth(c))
			s := c + pad
			if i > 0 {
				s = pad + c // 数字列右对齐
			}
			if paint != nil {
				s = paint(i, s)
			}
			out.WriteString(s)
		}
		out.WriteString("\n")
	}

	header := []string{"case", "size"}
	widths := []int{labelW, sizeW}
	for i, spec := range metricSpecs {
		header = append(header, spec.name+" A → B (Δ)")
		widths = append(widths, colW[i])
	}
	writeCols(header, widths, nil)
	sep := make([]string, len(widths))
	for i, w := range widths {
		sep[i] = strings.Repeat("-", w)
	}
	writeCols(sep, widths, nil)

	for _, r := range rows {
		cells := []string{r.key.suite + "/" + r.key.name, fmt.Sprint(r.key.size)}
		for i, v := range r.values {
			cells = append(cells, fmt.Sprintf("%*s → %*s  %*s", aW[i], v.a, bW[i], v.b, dW[i], v.delta))
		}
		writeCols(cells, widths, func(col int, s string) string {
			if !color || col < 2 {
				return s
			}
			v := r.values[col-2]
			if math.IsNaN(v.pct) || math.Abs(v.pct) <= colorThreshold {
				return s
			}
			if v.pct > 0 {
				return colorRed + s + colorReset
			}
			return colorGreen + s + colorReset
		})
	}
}

func displayWidth(s string) int {
	return utf8.RuneCountInString(s)
}

func valueCell(ok bool, v float64, ms bool) string {
	if !ok {
		return "—"
	}
	if ms {
		return fmt.Sprintf("%.3f ms", v)
	}
	return fmt.Sprint(int64(v))
}

func pctCell(p float64) string {
	if math.IsNaN(p) {
		return "—"
	}
	return fmt.Sprintf("%+.1f%%", p)
}

func pctOf(aok bool, a float64, bok bool, b float64) float64 {
	if !aok || !bok || a == 0 {
		return math.NaN()
	}
	return (b - a) / a * 100
}

func envDiff(a, b metrics.Env) string {
	var parts []string
	add := func(name string, av, bv any) {
		if fmt.Sprint(av) != fmt.Sprint(bv) {
			parts = append(parts, fmt.Sprintf("%s %v → %v", name, av, bv))
		}
	}
	add("host", a.Host, b.Host)
	add("CPU", a.CPUModel, b.CPUModel)
	add("numCPU", a.NumCPU, b.NumCPU)
	add("goVersion", a.GoVersion, b.GoVersion)
	add("cpuGovernor", a.CPUGovernor, b.CPUGovernor)
	if math.Abs(a.LoadAvg1-b.LoadAvg1) >= 0.5 {
		parts = append(parts, fmt.Sprintf("load1 %.2f → %.2f (system load differs)", a.LoadAvg1, b.LoadAvg1))
	}
	return strings.Join(parts, "; ")
}
