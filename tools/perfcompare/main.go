// Command perfcompare prints two headless performance reports side by side.
//
// Usage: go run ./tools/perfcompare A.json B.json
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"text/tabwriter"

	"db-g/metrics"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: perfcompare A.json B.json")
		os.Exit(2)
	}
	a, err := load(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "perfcompare:", err)
		os.Exit(1)
	}
	b, err := load(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "perfcompare:", err)
		os.Exit(1)
	}
	fmt.Print(compare(a, b))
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

// compare 把两份报告按 suite/case/size 并集对齐，输出耗时与分配的 A→B 及涨跌幅。
func compare(a, b *metrics.Report) string {
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)

	fmt.Fprintf(w, "A:\t%s\t%s\t%s\t%s\n", a.StartedAt, a.Env.Host, a.Env.GoVersion, a.Env.Revision)
	fmt.Fprintf(w, "B:\t%s\t%s\t%s\t%s\n", b.StartedAt, b.Env.Host, b.Env.GoVersion, b.Env.Revision)
	if diff := envDiff(a.Env, b.Env); diff != "" {
		fmt.Fprintf(w, "env differs:\t%s\n", diff)
	}
	fmt.Fprintln(w, "case\tsize\tp50 A→B\tp99 A→B\tallocs A→B")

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
	for _, k := range keys {
		ac, aok := am[k]
		bc, bok := bm[k]
		fmt.Fprintf(w, "%s/%s\t%d\t%s\t%s\t%s\n",
			k.suite, k.name, k.size,
			pair(aok, ac.P50Ms, bok, bc.P50Ms),
			pair(aok, ac.P99Ms, bok, bc.P99Ms),
			pairInt(aok, ac.AllocsPerOp, bok, bc.AllocsPerOp),
		)
	}
	w.Flush()
	return buf.String()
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
	if len(parts) == 0 {
		return ""
	}
	return join(parts, "; ")
}

func pair(aok bool, a float64, bok bool, b float64) string {
	if !aok || !bok {
		if aok {
			return fmt.Sprintf("%.2f → —", a)
		}
		if bok {
			return fmt.Sprintf("— → %.2f", b)
		}
		return "—"
	}
	return fmt.Sprintf("%.2f → %.2f (%s)", a, b, delta(a, b))
}

func pairInt(aok bool, a int64, bok bool, b int64) string {
	if !aok || !bok {
		if aok {
			return fmt.Sprintf("%d → —", a)
		}
		if bok {
			return fmt.Sprintf("— → %d", b)
		}
		return "—"
	}
	return fmt.Sprintf("%d → %d (%s)", a, b, delta(float64(a), float64(b)))
}

func delta(a, b float64) string {
	if a == 0 {
		if b == 0 {
			return "0%"
		}
		return "—"
	}
	p := (b - a) / a * 100
	if p > -0.5 && p < 0.5 {
		return "0%"
	}
	return fmt.Sprintf("%+.0f%%", p)
}

func join(parts []string, sep string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += sep
		}
		out += p
	}
	return out
}
