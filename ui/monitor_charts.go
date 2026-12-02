package ui

import (
	"fmt"
	"strings"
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
	// 所有图表共用同一时间轴，悬浮时的竖线才能对齐。
	from := t.samples[0].At
	to := t.samples[len(t.samples)-1].At
	if !to.After(from) {
		from = to.Add(-time.Second)
	}
	if len(t.chartSel) != len(specs) {
		t.chartSel = make([]int, len(specs))
		for i := range t.chartSel {
			t.chartSel[i] = -1
		}
		t.hoverOn = false
	}

	ui.Row(c).Gap(12).FillWidth().Padding(0, 14, 0, 14).Children(func() {
		for i, spec := range specs {
			i, spec := i, spec
			ui.Column(c).Grow(1).MinWidth(0).Gap(10).Children(func() {
				ui.Text(c, spec.title).FontSize(11).TextColor(th.TextMuted).SingleLine()
				a.monitorLineChart(c, t, i, spec, from, to)
			})
		}
	})
}

func (a *root) monitorLineChart(c *ui.Context, t *monitorTab, chartIndex int, spec monitorChartSpec, from, to time.Time) {
	th := c.Theme()
	if len(spec.samples) < 2 || len(spec.series) == 0 {
		return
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
	describe := func(i int) string {
		at := spec.samples[i].At.Format("15:04:05")
		parts := []string{at}
		for _, series := range spec.series {
			if i < len(series.Values) {
				parts = append(parts, series.Name+" "+spec.format(series.Values[i]))
			}
		}
		return strings.Join(parts, " · ")
	}
	label := func(_ chart.Side, tick chart.Tick) {
		ui.Text(c, tick.Label).NoWrap().FontSize(9).TextColor(th.TextMuted)
	}
	// 最后一个刻度贴着右边缘时标签会被滚动条裁掉，留出右侧一小段空白。
	bottom := x.Ticks(4)
	visible := bottom[:0]
	for _, tick := range bottom {
		if tick.At <= 0.9 {
			visible = append(visible, tick)
		}
	}
	chart.Plot(c, chart.Axes{Left: y.Ticks(3), Bottom: visible, Label: label}, func(area ui.Element) {
		if chart.Select(c, area, &t.chartSel[chartIndex], xs, describe) {
			if t.chartSel[chartIndex] >= 0 {
				t.hoverOn = true
				t.hoverOwner = chartIndex
				t.hoverAt = spec.samples[t.chartSel[chartIndex]].At
			} else if t.hoverOwner == chartIndex {
				t.hoverOn = false
			}
		}
		if t.hoverOn {
			hoverF := x.At(t.hoverAt)
			if hover := chart.Nearest(xs, hoverF); hover >= 0 {
				chart.RuleX(c, hoverF, 1).Background(th.TextMuted)
				for si, series := range spec.series {
					if hover < len(series.Values) {
						chart.Point(c, hoverF, y.At(series.Values[hover]), 6, 6).
							Radius(3).Background(colors[si%len(colors)])
					}
				}
				align := ui.Center
				switch {
				case hoverF < 0.25:
					align = ui.Start
				case hoverF > 0.75:
					align = ui.End
				}
				chart.Anchor(c, hoverF, 1, align, ui.Start, func() {
					ui.Text(c, describe(hover)).NoWrap().FontSize(10).Padding(2, 6).
						Background(th.Surface).BorderWidth(1).BorderColor(th.Border).Radius(4)
				})
			}
		}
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
	}).Height(150).GapX(6).GapY(6)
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
