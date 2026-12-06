package ui

import (
	"slices"
	"time"

	"db-g/app"
)

// frameStatsWindow 是一次帧耗时聚合的窗口；测试可调小。
var frameStatsWindow = 5 * time.Second

// frameTimingState 收集调试日志开启期间的视图构建耗时，定期输出分位数。
type frameTimingState struct {
	samples []time.Duration
	since   time.Time
}

// recordFrameBuild 记录一次视图构建耗时；窗口到达后排序并输出一行汇总。
// 只在调试日志开启时由 rootView 调用。
func (a *root) recordFrameBuild(d time.Duration) {
	st := &a.frameStats
	now := time.Now()
	if st.since.IsZero() {
		st.since = now
	}
	st.samples = append(st.samples, d)
	if now.Sub(st.since) < frameStatsWindow {
		return
	}
	samples := st.samples
	slices.Sort(samples)
	n := len(samples)
	over := 0
	for _, s := range samples {
		if s > 16*time.Millisecond {
			over++
		}
	}
	app.LogDebug("ui", "frame build stats", "frames", n,
		"p50_us", samples[(n-1)/2].Microseconds(),
		"p95_us", samples[(n-1)*95/100].Microseconds(),
		"max_us", samples[n-1].Microseconds(),
		"over_16ms", over)
	st.samples = st.samples[:0]
	st.since = now
}
