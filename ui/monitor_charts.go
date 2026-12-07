package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"db-g/locales"
)

type monitorSeries struct {
	Name   string
	Values []float64
}

type monitorChartSpec struct {
	Title    string
	Samples  []monitorSample
	Series   []monitorSeries
	Format   func(float64) string
	FixedMax float64 // 0 = 自动；百分比类固定 0–100
}

// monitorChartHeight 是绘图区高度；占位图与正式图必须一致，数据到达时才不会跳。
const monitorChartHeight float32 = 150

func monitorSeriesValues(samples []monitorSample, key string) []float64 {
	out := make([]float64, len(samples))
	for i, s := range samples {
		out[i] = s.Values[key]
	}
	return out
}

func monitorSeriesRate(samples []monitorSample, key string) []float64 {
	out := make([]float64, len(samples))
	for i := range out {
		out[i] = math.NaN()
	}
	for i := 1; i < len(samples); i++ {
		out[i] = monitorRate(samples[i-1], samples[i], key)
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

func monitorAnyMemory(samples []monitorSample) bool {
	for _, s := range samples {
		if s.MemoryBytes > 0 {
			return true
		}
	}
	return false
}

func monitorAnyCPU(samples []monitorSample) bool {
	for _, s := range samples {
		if s.HasCPU {
			return true
		}
	}
	return false
}

func (a *root) monitorCharts(t *monitorTab) {
	if len(t.samples) < 2 {
		a.monitorPlaceholderCharts(t)
		return
	}
	specs := monitorChartSpecs(t)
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
	if len(t.chartSigs) != len(specs) {
		t.chartSigs = make([]*ui.Signal[int], len(specs))
		for i := range t.chartSigs {
			t.chartSigs[i] = ui.NewSignal(t.chartSel[i])
		}
	}
	if t.hoverVer == nil {
		t.hoverVer = ui.NewSignal(0)
	}

	ui.Row().Style(style.Gap(12), style.Width(style.Fill), style.Padding(0, 14, 0, 14)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, spec := range specs {
			i, spec := i, spec
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(10)).Children(func() {
				// 标题与图例压在一起，和下方绘图区之间留出间距，
				// 避免纵轴顶端刻度贴到图例上。
				ui.Column().Style(style.Gap(3)).Children(func() {
					a.monitorChartHeader(spec)
					a.monitorChartLegend(spec)
				})
				a.monitorLineChart(t, i, spec, from, to)
			})
		}
	})
}

// monitorPlaceholderCharts 在还没有两个采样点时画空白图，占住正式图表的高度，
// 避免数据到达时页面跳动。有一个采样点时用真实图表标题与数量；连接中的第一帧
// 按数据源类型给出常见图表。
func (a *root) monitorPlaceholderCharts(t *monitorTab) {
	titles := monitorChartPlaceholderTitles(t.profile.Kind)
	if specs := monitorChartSpecs(t); len(specs) > 0 {
		titles = titles[:0]
		for _, spec := range specs {
			titles = append(titles, spec.Title)
		}
	}
	ui.Row().Style(style.Gap(12), style.Width(style.Fill), style.Padding(0, 14, 0, 14)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, title := range titles {
			title := title
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(10)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(title).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1))
					ui.Text(locales.MonitorChartCollecting()).Style(style.FontSize(10), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				})
				ui.Box().Style(style.Width(style.Fill), style.Height(monitorChartHeight), style.Radius(4), style.Background(style.Palette.Surface))
			})
		}
	})
}

// monitorChartPlaceholderTitles 是连接/采集阶段按数据源类型预估的图表标题。
func monitorChartPlaceholderTitles(kind string) []string {
	switch kind {
	case "mysql", "mariadb", "tidb":
		return []string{
			locales.MonitorChartThroughput(), locales.MonitorChartSessions(),
			locales.MonitorChartMemory(), locales.MonitorChartCommands(),
		}
	case "postgres", "timescaledb", "neon", "supabase":
		return []string{
			locales.MonitorChartTransactions(), locales.MonitorChartSessions(),
			locales.MonitorChartMemory(), locales.MonitorChartTuples(),
		}
	case "clickhouse":
		return []string{locales.MonitorChartCPU(), locales.MonitorChartSessions()}
	case "redis":
		return []string{locales.MonitorChartSessions(), locales.MonitorChartMemory()}
	case "sqlite":
		return []string{locales.MonitorChartSessions(), locales.MonitorChartPages()}
	case "rqlite":
		return []string{
			locales.MonitorChartSessions(), locales.MonitorChartMemory(),
			locales.MonitorChartGeneric(),
		}
	}
	return []string{locales.MonitorChartSessions()}
}

func (a *root) monitorChartHeader(spec monitorChartSpec) {
	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Text(spec.Title).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1))
		if len(spec.Series) == 1 {
			ui.Text(monitorSeriesLast(spec.Series[0], spec.Format)).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true))
		}
	})
}

func (a *root) monitorChartLegend(spec monitorChartSpec) {
	c := ui.Current()
	th := c.Theme()
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		for i, series := range spec.Series {
			// TODO(mygo 1.0): .Background(monitorSeriesColor(i, th)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(monitorSeriesColor(i, th)))
			ui.Text(series.Name+" "+monitorSeriesLast(series, spec.Format)).Style(style.FontSize(10), style.TextColor(style.Palette.
				TextMuted), style.SingleLine(true))
		}
	})
}

func monitorChartSpecs(t *monitorTab) []monitorChartSpec {
	samples := t.samples
	if len(samples) == 0 || t.snap == nil {
		return nil
	}
	var specs []monitorChartSpec
	add := func(spec monitorChartSpec) {
		if spec.Title == "" || len(spec.Series) == 0 {
			return
		}
		spec.Samples = samples
		specs = append(specs, spec)
	}

	// 吞吐：MySQL 用 queries，PostgreSQL 用事务提交/回滚速率。
	if monitorHasKey(samples, "queries") {
		add(monitorChartSpec{
			Title:  locales.MonitorChartThroughput(),
			Series: []monitorSeries{{Name: locales.MonitorQPS(), Values: monitorSeriesRate(samples, "queries")}},
			Format: formatMonitorRate,
		})
	} else if monitorHasKey(samples, "xact_commit") || monitorHasKey(samples, "xact_rollback") {
		add(monitorChartSpec{
			Title: locales.MonitorChartTransactions(),
			Series: []monitorSeries{
				{Name: locales.MonitorCommit(), Values: monitorSeriesRate(samples, "xact_commit")},
				{Name: locales.MonitorRollback(), Values: monitorSeriesRate(samples, "xact_rollback")},
			},
			Format: formatMonitorRate,
		})
	}

	if t.snap.Connections != nil {
		total := make([]float64, len(samples))
		active := make([]float64, len(samples))
		for i, s := range samples {
			total[i], active[i] = float64(s.ConnTotal), float64(s.ConnActive)
		}
		series := []monitorSeries{{Name: locales.MonitorConnections(), Values: total}}
		if t.profile.Kind != "redis" {
			series = append(series, monitorSeries{Name: locales.MonitorRunningQueries(), Values: active})
		}
		add(monitorChartSpec{
			Title:  locales.MonitorChartSessions(),
			Series: series,
			Format: formatMonitorCount,
		})
	}

	if monitorAnyMemory(samples) {
		values := make([]float64, len(samples))
		for i, s := range samples {
			values[i] = float64(s.MemoryBytes)
		}
		add(monitorChartSpec{
			Title:  locales.MonitorChartMemory(),
			Series: []monitorSeries{{Name: locales.MonitorMemory(), Values: values}},
			Format: formatMonitorBytes,
		})
	} else if monitorHasKey(samples, "cache_hit") {
		add(monitorChartSpec{
			Title:    locales.MonitorCacheHit(),
			Series:   []monitorSeries{{Name: locales.MonitorCacheHit(), Values: monitorSeriesValues(samples, "cache_hit")}},
			Format:   formatMonitorPercent,
			FixedMax: 100,
		})
	}

	switch t.profile.Kind {
	case "mysql", "mariadb", "tidb":
		if monitorHasKey(samples, "com_select") {
			add(monitorChartSpec{
				Title: locales.MonitorChartCommands(),
				Series: []monitorSeries{
					{Name: "SELECT", Values: monitorSeriesRate(samples, "com_select")},
					{Name: "INSERT", Values: monitorSeriesRate(samples, "com_insert")},
					{Name: "UPDATE", Values: monitorSeriesRate(samples, "com_update")},
					{Name: "DELETE", Values: monitorSeriesRate(samples, "com_delete")},
				},
				Format: formatMonitorRate,
			})
		} else if monitorHasKey(samples, "bytes_received") {
			add(monitorChartSpec{
				Title: locales.MonitorChartTraffic(),
				Series: []monitorSeries{
					{Name: locales.MonitorIn(), Values: monitorSeriesRate(samples, "bytes_received")},
					{Name: locales.MonitorOut(), Values: monitorSeriesRate(samples, "bytes_sent")},
				},
				Format: formatMonitorBytesRate,
			})
		}
	case "postgres", "timescaledb", "neon", "supabase":
		if monitorHasKey(samples, "tup_inserted") {
			add(monitorChartSpec{
				Title: locales.MonitorChartTuples(),
				Series: []monitorSeries{
					{Name: locales.MonitorInserted(), Values: monitorSeriesRate(samples, "tup_inserted")},
					{Name: locales.MonitorUpdated(), Values: monitorSeriesRate(samples, "tup_updated")},
					{Name: locales.MonitorDeleted(), Values: monitorSeriesRate(samples, "tup_deleted")},
				},
				Format: formatMonitorRate,
			})
		}
	case "clickhouse":
		if monitorAnyCPU(samples) {
			values := make([]float64, len(samples))
			for i, s := range samples {
				values[i] = s.CPUPercent
			}
			add(monitorChartSpec{
				Title:    locales.MonitorChartCPU(),
				Series:   []monitorSeries{{Name: locales.MonitorCPU(), Values: values}},
				Format:   formatMonitorPercent,
				FixedMax: 100,
			})
		} else if monitorHasKey(samples, "connections_active") {
			add(monitorChartSpec{
				Title:  locales.MonitorChartQueries(),
				Series: []monitorSeries{{Name: locales.MonitorRunningQueries(), Values: monitorSeriesValues(samples, "connections_active")}},
				Format: formatMonitorCount,
			})
		}
	case "rqlite":
		if monitorHasKey(samples, "goroutines") {
			add(monitorChartSpec{
				Title:  locales.MonitorChartGeneric(),
				Series: []monitorSeries{{Name: "goroutines", Values: monitorSeriesValues(samples, "goroutines")}},
				Format: formatMonitorCount,
			})
		}
	case "sqlite":
		if monitorHasKey(samples, "page_count") {
			add(monitorChartSpec{
				Title:  locales.MonitorChartPages(),
				Series: []monitorSeries{{Name: locales.MonitorChartPages(), Values: monitorSeriesValues(samples, "page_count")}},
				Format: formatMonitorCount,
			})
		}
	}

	if len(specs) < 4 && monitorHasKey(samples, "goroutines") && t.profile.Kind != "rqlite" {
		add(monitorChartSpec{
			Title:  locales.MonitorChartGeneric(),
			Series: []monitorSeries{{Name: "goroutines", Values: monitorSeriesValues(samples, "goroutines")}},
			Format: formatMonitorCount,
		})
	}
	if len(specs) > 4 {
		specs = specs[:4]
	}
	return specs
}

func (a *root) monitorLineChart(t *monitorTab, chartIndex int, spec monitorChartSpec, from, to time.Time) {
	c := ui.Current()
	th := c.Theme()
	samples := spec.Samples
	if len(samples) < 2 || len(spec.Series) == 0 {
		return
	}
	x := monitorTimeScale(from, to)
	hi := spec.FixedMax
	if hi <= 0 {
		for _, series := range spec.Series {
			for _, v := range series.Values {
				if !math.IsNaN(v) && !math.IsInf(v, 0) && v > hi {
					hi = v
				}
			}
		}
	}
	if hi <= 0 {
		hi = 1
	}
	y := chart.NewLinear(0, hi)
	if spec.FixedMax <= 0 {
		y = y.Nice(3)
	}
	xs := make([]float32, len(samples))
	for i, s := range samples {
		xs[i] = x.At(s.At)
	}
	colors := monitorSeriesColors(th)
	describe := func(i int) string {
		if i < 0 || i >= len(samples) {
			return ""
		}
		var b strings.Builder
		b.WriteString(monitorTimeLabel(samples[i].At))
		for _, series := range spec.Series {
			if i >= len(series.Values) {
				continue
			}
			b.WriteString(" · ")
			b.WriteString(series.Name)
			b.WriteString(" ")
			b.WriteString(monitorFormatValue(spec.Format, series.Values[i]))
		}
		return b.String()
	}
	label := func(_ chart.Side, tick chart.Tick) {
		ui.Text(tick.Label).Style(style.NoWrap(true), style.FontSize(9), style.TextColor(style.Palette.TextMuted))
	}
	// 最后一个刻度贴着右边缘时标签会被滚动条裁掉，留出右侧一小段空白。
	bottom := x.Ticks(4)
	visible := bottom[:0]
	for _, tick := range bottom {
		if tick.At <= 0.9 {
			visible = append(visible, tick)
		}
	}
	chart.Plot(chart.Axes{Left: y.Ticks(3), Bottom: visible, Label: label}, func(area ui.Element) {
		sig := t.chartSigs[chartIndex]
		chart.Select(area, chart.Selection{Index: sig, Xs: func() []float32 { return xs }, Describe: describe})
		ui.Watch(func() int { return sig.Get() }, func(i, _ int) {
			if i >= 0 && i < len(samples) {
				t.hoverOn, t.hoverOwner, t.hoverAt = true, chartIndex, samples[i].At
			} else if t.hoverOwner == chartIndex {
				t.hoverOn = false
			}
			t.chartSel[chartIndex] = i
			t.hoverVer.Update(func(n int) int { return n + 1 })
		})
		ui.Dynamic(func() {
			t.hoverVer.Get()
			if !t.hoverOn {
				return
			}

			hoverF := x.At(t.hoverAt)
			if hover := chart.Nearest(xs, hoverF); hover >= 0 {
				chart.RuleX(hoverF, 1).Style(style.Background(style.Palette.TextMuted))
				for si, series := range spec.Series {
					if hover >= len(series.Values) || math.IsNaN(series.Values[hover]) {
						continue
					}
					chart.Point(hoverF, y.At(series.Values[hover]), 6, 6).
						Style(style.Radius(3), style.Background(colors[si%len(colors)]))
				}
				align := style.Center
				switch {
				case hoverF < 0.25:
					align = style.Start
				case hoverF > 0.75:
					align = style.End
				}
				chart.Anchor(hoverF, 1, align, style.Start, func() {
					ui.Text(describe(hover)).Style(style.NoWrap(true), style.FontSize(10), style.Padding(2, 6), style.Background(style.Palette.
						Surface), style.BorderWidth(1), style.BorderColor(style.Palette.
						Border), style.Radius(4))
				})
			}
		})
		area.Draw(func(p *ui.Painter, r ui.Rect) {
			for _, tick := range y.Ticks(3) {
				p.Line(r.X, chart.Y(r, tick.At), r.X+r.W, chart.Y(r, tick.At), 1, style.Palette.Border)
			}
			for i, series := range spec.Series {
				ys := make([]float32, len(series.Values))
				for j, v := range series.Values {
					ys[j] = y.At(v)
				}
				if len(ys) < 2 {
					continue
				}
				color := colors[i%len(colors)]
				if len(spec.Series) == 1 {
					p.FillPath(chart.Area(r, xs, nil, ys, chart.CurveMonotone), color.Alpha(0.12))
				}
				p.StrokePath(chart.Line(r, xs, ys, chart.CurveMonotone), 2, color)
			}
		})
	}).Style(style.Height(monitorChartHeight), style.GapX(6), style.GapY(6))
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

func monitorSeriesLast(series monitorSeries, format func(float64) string) string {
	for i := len(series.Values) - 1; i >= 0; i-- {
		if !math.IsNaN(series.Values[i]) && !math.IsInf(series.Values[i], 0) {
			return monitorFormatValue(format, series.Values[i])
		}
	}
	return "—"
}

func monitorFormatValue(format func(float64) string, v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "—"
	}
	if format == nil {
		return fmt.Sprintf("%.1f", v)
	}
	return format(v)
}

func monitorSeriesColors(th *ui.Theme) []style.Color {
	return []style.Color{th.Accent, th.Success, th.Warning, th.Danger}
}

func monitorSeriesColor(i int, th *ui.Theme) style.Color {
	colors := monitorSeriesColors(th)
	return colors[i%len(colors)]
}

func monitorTimeLabel(t time.Time) string {
	if time.Since(t) > time.Hour {
		return t.Format("01-02 15:04")
	}
	return t.Format("15:04:05")
}

func formatMonitorCount(v float64) string {
	return fmt.Sprintf("%.0f", v)
}

func formatMonitorPercent(v float64) string {
	return fmt.Sprintf("%.1f%%", v)
}

func formatMonitorBytes(v float64) string {
	return humanBytes(int64(v))
}

func formatMonitorBytesRate(v float64) string {
	return humanBytes(int64(v)) + "/s"
}
