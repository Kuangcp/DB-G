package ui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"db-g/locales"
)

type monitorSeries struct {
	Name   string
	Values []float64
}

type monitorChartSpec struct {
	title   string
	samples []monitorSample
	series  []monitorSeries
	format  func(float64) string
}

func monitorSeriesValues(samples []monitorSample, key string) []float64 {
	out := make([]float64, len(samples))
	for i, s := range samples {
		out[i] = s.Values[key]
	}
	return out
}

func monitorSeriesRate(samples []monitorSample, key string) []float64 {
	if len(samples) < 2 {
		return nil
	}
	out := make([]float64, len(samples)-1)
	for i := 1; i < len(samples); i++ {
		out[i-1] = monitorRate(samples[i-1], samples[i], key)
	}
	return out
}

func monitorHasKey(samples []monitorSample, key string) bool {
	for _, s := range samples {
		if _, ok := s.Values[key]; ok {
			return true
		}
	}
	return false
}

func (a *root) monitorCharts(c *ui.Context, t *monitorTab) {
	th := c.Theme()
	if len(t.samples) < 2 {
		ui.Text(c, locales.MonitorChartCollecting()).FontSize(11).TextColor(th.TextMuted)
		return
	}
	samples := t.samples
	rateSamples := samples[1:]
	var specs []monitorChartSpec

	if monitorHasKey(samples, "queries") {
		specs = append(specs, monitorChartSpec{
			title:   locales.MonitorChartThroughput(),
			samples: rateSamples,
			series:  []monitorSeries{{Name: locales.MonitorQPS(), Values: monitorSeriesRate(samples, "queries")}},
			format:  formatMonitorRate,
		})
	} else if monitorHasKey(samples, "xact_commit") || monitorHasKey(samples, "xact_rollback") {
		commit := monitorSeriesRate(samples, "xact_commit")
		rollback := monitorSeriesRate(samples, "xact_rollback")
		total := make([]float64, len(commit))
		for i := range commit {
			total[i] = commit[i] + rollback[i]
		}
		specs = append(specs, monitorChartSpec{
			title:   locales.MonitorChartThroughput(),
			samples: rateSamples,
			series:  []monitorSeries{{Name: locales.MonitorTPS(), Values: total}},
			format:  formatMonitorRate,
		})
	}

	var total, active []float64
	for _, s := range samples {
		total = append(total, float64(s.ConnTotal))
		active = append(active, float64(s.ConnActive))
	}
	if !allZero(total) || !allZero(active) {
		specs = append(specs, monitorChartSpec{
			title:   locales.MonitorChartSessions(),
			samples: samples,
			series: []monitorSeries{
				{Name: locales.MonitorConnections(), Values: total},
				{Name: locales.MonitorRunningQueries(), Values: active},
			},
			format: func(v float64) string { return fmt.Sprintf("%.0f", v) },
		})
	}

	if monitorAnyMemory(samples) {
		values := make([]float64, len(samples))
		for i, s := range samples {
			values[i] = float64(s.MemoryBytes)
		}
		specs = append(specs, monitorChartSpec{
			title:   locales.MonitorChartMemory(),
			samples: samples,
			series:  []monitorSeries{{Name: locales.MonitorMemory(), Values: values}},
			format:  func(v float64) string { return humanBytes(int64(v)) },
		})
	} else if monitorHasKey(samples, "cache_hit") {
		specs = append(specs, monitorChartSpec{
			title:   locales.MonitorCacheHit(),
			samples: samples,
			series:  []monitorSeries{{Name: locales.MonitorCacheHit(), Values: monitorSeriesValues(samples, "cache_hit")}},
			format:  func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
		})
	}

	if monitorHasKey(samples, "goroutines") {
		specs = append(specs, monitorChartSpec{
			title:   locales.MonitorChartGeneric(),
			samples: samples,
			series:  []monitorSeries{{Name: "goroutines", Values: monitorSeriesValues(samples, "goroutines")}},
			format:  func(v float64) string { return fmt.Sprintf("%.0f", v) },
		})
	}
	if len(specs) > 4 {
		specs = specs[:4]
	}
	if len(specs) == 0 {
		return
	}

	ui.Row(c).Gap(8).FillWidth().Children(func() {
		for _, spec := range specs {
			spec := spec
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, spec.title).FontSize(11).TextColor(th.TextMuted).SingleLine()
				a.monitorLineChart(c, spec)
			})
		}
	})
}

func (a *root) monitorLineChart(c *ui.Context, spec monitorChartSpec) {
	th := c.Theme()
	if len(spec.samples) < 2 || len(spec.series) == 0 {
		return
	}
	from := spec.samples[0].At
	to := spec.samples[len(spec.samples)-1].At
	if !to.After(from) {
		from = to.Add(-time.Second)
	}
	x := monitorTimeScale(from, to)
	hi := 0.0
	for _, series := range spec.series {
		for _, v := range series.Values {
			if v > hi {
				hi = v
			}
		}
	}
	if hi <= 0 {
		hi = 1
	}
	y := chart.NewLinear(0, hi).Nice(3)
	xs := make([]float32, len(spec.samples))
	for i, s := range spec.samples {
		xs[i] = x.At(s.At)
	}
	colors := []ui.Color{th.Accent, th.Success, th.Warning, th.Danger}
	label := func(_ chart.Side, tick chart.Tick) {
		ui.Text(c, tick.Label).NoWrap().FontSize(9).TextColor(th.TextMuted)
	}
	chart.Plot(c, chart.Axes{Left: y.Ticks(3), Bottom: x.Ticks(3), Label: label}, func(area ui.Element) {
		area.Draw(func(p *ui.Painter, r ui.Rect) {
			for _, tick := range y.Ticks(3) {
				p.Line(r.X, chart.Y(r, tick.At), r.X+r.W, chart.Y(r, tick.At), 1, th.Border)
			}
			for i, series := range spec.series {
				ys := make([]float32, len(series.Values))
				for j, v := range series.Values {
					ys[j] = y.At(v)
				}
				if len(ys) == 0 {
					continue
				}
				p.StrokePath(chart.Line(r, xs, ys, chart.CurveMonotone), 2, colors[i%len(colors)])
			}
		})
	}).Height(120).GapX(6).GapY(4)
}

// monitorTimeScale 用完整的时钟标签画横轴：跨度短时精确到秒，
// 否则到分钟；不要 chart 多尺度格式省略到只剩 ":15" 的片段。
func monitorTimeScale(from, to time.Time) chart.Time {
	x := chart.NewTime(from, to)
	if to.Sub(from) < 2*time.Minute {
		x.Format = func(t time.Time) string { return t.Format("15:04:05") }
	} else {
		x.Format = func(t time.Time) string { return t.Format("15:04") }
	}
	return x
}

func allZero(values []float64) bool {
	for _, v := range values {
		if v != 0 {
			return false
		}
	}
	return true
}

func monitorAnyMemory(samples []monitorSample) bool {
	for _, s := range samples {
		if s.MemoryBytes > 0 {
			return true
		}
	}
	return false
}
