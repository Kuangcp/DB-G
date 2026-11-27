// Command perfcompare prints two headless performance reports side by side.
//
// Usage: go run ./tools/perfcompare [-c] A.json B.json
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"

	"db-g/metrics"
)

const (
	colorRed   = "\x1b[31m"
	colorGreen = "\x1b[32m"
	colorReset = "\x1b[0m"
	// colorThreshold 是性能变化超过多少百分比才着色；更小的变化视为噪声。
	colorThreshold = 5.0
)

func main() {
	color := false
	var files []string
	for _, arg := range os.Args[1:] {
		switch arg {
		case "-c", "--color":
			color = true
		case "-h", "--help":
			fmt.Println("usage: perfcompare [-c] A.json B.json")
			return
		default:
			files = append(files, arg)
		}
	}
	if len(files) != 2 {
		fmt.Fprintln(os.Stderr, "usage: perfcompare [-c] A.json B.json")
		os.Exit(2)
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
	fmt.Print(compare(a, b, color))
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

type row struct {
	key    caseKey
	metric string
	a, b   string
	delta  string
	pct    float64 // 无变化率时为 NaN
}

// compare 把两份报告按 suite/case/size 并集对齐，输出 A、B 与变化率三列表格。
// color 为真时，变化超过 5% 的单元标红（变慢）或标绿（变快）。
func compare(a, b *metrics.Report, color bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "A: %s  host=%s  go=%s  rev=%s\n", a.StartedAt, a.Env.Host, a.Env.GoVersion, a.Env.Revision)
	fmt.Fprintf(&out, "B: %s  host=%s  go=%s  rev=%s\n", b.StartedAt, b.Env.Host, b.Env.GoVersion, b.Env.Revision)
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

	var rows []row
	for _, k := range keys {
		ac, aok := am[k]
		bc, bok := bm[k]
		rows = append(rows,
			row{key: k, metric: "p50", a: msCell(aok, ac.P50Ms), b: msCell(bok, bc.P50Ms), delta: pctCell(aok, ac.P50Ms, bok, bc.P50Ms), pct: pctOf(aok, ac.P50Ms, bok, bc.P50Ms)},
			row{key: k, metric: "p90", a: msCell(aok, ac.P90Ms), b: msCell(bok, bc.P90Ms), delta: pctCell(aok, ac.P90Ms, bok, bc.P90Ms), pct: pctOf(aok, ac.P90Ms, bok, bc.P90Ms)},
			row{key: k, metric: "p99", a: msCell(aok, ac.P99Ms), b: msCell(bok, bc.P99Ms), delta: pctCell(aok, ac.P99Ms, bok, bc.P99Ms), pct: pctOf(aok, ac.P99Ms, bok, bc.P99Ms)},
			row{key: k, metric: "max", a: msCell(aok, ac.MaxMs), b: msCell(bok, bc.MaxMs), delta: pctCell(aok, ac.MaxMs, bok, bc.MaxMs), pct: pctOf(aok, ac.MaxMs, bok, bc.MaxMs)},
			row{key: k, metric: "allocs", a: intCell(aok, ac.AllocsPerOp), b: intCell(bok, bc.AllocsPerOp), delta: pctCellInt(aok, ac.AllocsPerOp, bok, bc.AllocsPerOp), pct: pctOfInt(aok, ac.AllocsPerOp, bok, bc.AllocsPerOp)},
			row{key: k, metric: "bytes", a: intCell(aok, ac.BytesPerOp), b: intCell(bok, bc.BytesPerOp), delta: pctCellInt(aok, ac.BytesPerOp, bok, bc.BytesPerOp), pct: pctOfInt(aok, ac.BytesPerOp, bok, bc.BytesPerOp)},
		)
	}
	writeTable(&out, rows, color)
	return out.String()
}

// writeTable 先算各列宽度再补齐，最后给变化率单元上色；颜色码不参与宽度计算。
func writeTable(out *strings.Builder, rows []row, color bool) {
	header := []string{"case", "size", "metric", "A", "B", "change"}
	widths := make([]int, len(header))
	for i, h := range header {
		widths[i] = len(h)
	}
	cells := make([][]string, len(rows))
	for i, r := range rows {
		cells[i] = []string{
			r.key.suite + "/" + r.key.name,
			fmt.Sprint(r.key.size),
			r.metric,
			r.a,
			r.b,
			r.delta,
		}
		for j, c := range cells[i] {
			if w := displayWidth(c); w > widths[j] {
				widths[j] = w
			}
		}
	}
	// 数字列右对齐，文本列左对齐。
	right := func(col int) bool { return col == 1 || col >= 3 }
	writeRow := func(cs []string, paint func(int, string) string) {
		for j, c := range cs {
			if j > 0 {
				out.WriteString("  ")
			}
			pad := strings.Repeat(" ", widths[j]-displayWidth(c))
			s := c + pad
			if right(j) {
				s = pad + c
			}
			if paint != nil {
				s = paint(j, s)
			}
			out.WriteString(s)
		}
		out.WriteString("\n")
	}
	writeRow(header, nil)
	for _, w := range widths {
		out.WriteString(strings.Repeat("-", w))
		out.WriteString("  ")
	}
	out.WriteString("\n")
	for i, r := range rows {
		writeRow(cells[i], func(col int, s string) string {
			if !color || col != 5 || math.IsNaN(r.pct) || math.Abs(r.pct) <= colorThreshold {
				return s
			}
			if r.pct > 0 {
				return colorRed + s + colorReset
			}
			return colorGreen + s + colorReset
		})
		// 同一用例的三个指标之间留一点空隙，便于按用例阅读。
		if i+1 < len(rows) && (rows[i+1].key != r.key) {
			out.WriteString("\n")
		}
	}
}

func displayWidth(s string) int {
	// 目前单元格只用 ASCII；保留函数以便未来处理宽字符。
	return len(s)
}

func msCell(ok bool, v float64) string {
	if !ok {
		return "—"
	}
	return fmt.Sprintf("%.3f ms", v)
}

func intCell(ok bool, v int64) string {
	if !ok {
		return "—"
	}
	return fmt.Sprint(v)
}

func pctCell(aok bool, a float64, bok bool, b float64) string {
	p := pctOf(aok, a, bok, b)
	if math.IsNaN(p) {
		return "—"
	}
	return fmt.Sprintf("%+.1f%%", p)
}

func pctCellInt(aok bool, a int64, bok bool, b int64) string {
	p := pctOfInt(aok, a, bok, b)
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

func pctOfInt(aok bool, a int64, bok bool, b int64) float64 {
	if !aok || !bok || a == 0 {
		return math.NaN()
	}
	return (float64(b) - float64(a)) / float64(a) * 100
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
	return strings.Join(parts, "; ")
}
