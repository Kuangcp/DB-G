package metrics

import (
	"math"
	"sort"
)

// MetricDelta 是一个指标在两份报告里的值。AOK/BOK 报告该指标是否存在于
// 对应报告：旧报告的 p95 可能缺省，缺失的用例整行都不参与变化率。
type MetricDelta struct {
	Name    string
	A       float64
	B       float64
	AOK     bool
	BOK     bool
	Ms      bool
	Percent bool
	Pct     float64 // 变化率；缺少任一侧时为 NaN
}

// CaseDelta 是同一 suite/case/size 在两份报告里的指标对比。
type CaseDelta struct {
	Suite   string
	Case    string
	Size    int
	Metrics []MetricDelta
}

// CompareReports 按 suite/case/size 取并集对齐两份报告，返回按 suite、
// case、size 排序的对比行；指标顺序固定为 p50、p95、p99、allocs、jank。
func CompareReports(a, b *Report) []CaseDelta {
	type key struct {
		suite, name string
		size        int
	}
	index := func(r *Report) map[key]Case {
		m := make(map[key]Case)
		if r == nil {
			return m
		}
		for _, c := range r.Cases {
			m[key{c.Suite, c.Case, c.Size}] = c
		}
		return m
	}
	am, bm := index(a), index(b)
	keys := make([]key, 0, len(am)+len(bm))
	seen := make(map[key]bool, len(am)+len(bm))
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

	out := make([]CaseDelta, 0, len(keys))
	for _, k := range keys {
		ac, aok := am[k]
		bc, bok := bm[k]
		jank := metricDelta("jank", false, ac.JankPct, aok && ac.JankThresholdMs > 0, bc.JankPct, bok && bc.JankThresholdMs > 0)
		jank.Percent = true
		out = append(out, CaseDelta{
			Suite: k.suite,
			Case:  k.name,
			Size:  k.size,
			Metrics: []MetricDelta{
				metricDelta("p50", true, ac.P50Ms, aok, bc.P50Ms, bok),
				metricDelta("p95", true, ac.P95Ms, aok && ac.P95Ms > 0, bc.P95Ms, bok && bc.P95Ms > 0),
				metricDelta("p99", true, ac.P99Ms, aok, bc.P99Ms, bok),
				metricDelta("allocs", false, float64(ac.AllocsPerOp), aok, float64(bc.AllocsPerOp), bok),
				jank,
			},
		})
	}
	return out
}

// metricDelta 组装一个指标的 A/B 值与变化率。
func metricDelta(name string, ms bool, av float64, aok bool, bv float64, bok bool) MetricDelta {
	d := MetricDelta{Name: name, A: av, B: bv, AOK: aok, BOK: bok, Ms: ms, Pct: math.NaN()}
	if aok && bok && av != 0 {
		d.Pct = (bv - av) / av * 100
	}
	return d
}
