package ui

import (
	"runtime"
	"time"

	"db-g/app"
)

// frameStatsWindow 是调试日志聚合数据源树重建的窗口；测试可调小。
var frameStatsWindow = 5 * time.Second

// slowTreeBuild 是单次树重建超过多久就单独记一条明细；测试可调小。
var slowTreeBuild = 8 * time.Millisecond

// frameTimingState 收集调试日志开启期间的数据源树重建，定期输出一行汇总。
// mygo 的视图函数每个窗口只调用一次（后续重建由 Dynamic 完成），不能靠
// 包装视图函数统计每帧耗时；这里记录滚动跨块/状态变化触发的树重建，
// 配合 MYGO_FRAME_STATS 的帧分段耗时定位渲染阻塞。
type frameTimingState struct {
	treeSince  time.Time
	treeBuilds int
	treeWindow int // 滚动跨块
	treeState  int // 数据/展开状态变化
	treeTime   time.Duration
	treeMax    time.Duration
	treeSpan   int // 窗口覆盖的最大行数
}

// treeProbeState 记录调试日志开启时一次树构建的各段耗时，用来定位
// slow tree build 是花在索引、对象扫描还是单行构建上。只在主线程读写。
type treeProbeState struct {
	on       bool
	index    time.Duration // 连接/文件夹索引
	scan     time.Duration // 对象窗口扫描（totalRows 与可见区间）
	leaves   time.Duration // 对象行构建
	detail   time.Duration // 展开的表详情
	post     time.Duration // 延迟加载的 Post
	objs     int           // 扫描过的对象数
	rows     int           // 实际构建的对象行数
	slowRow  time.Duration // 最慢的一行
	slowName string
	slowLen  int // 最慢一行的注释字节数
}

// recordTreeBuild 记录一次数据源树重建，只在调试日志开启时调用。
func (a *root) recordTreeBuild(d time.Duration, cause string) {
	st := &a.frameStats
	now := time.Now()
	if st.treeSince.IsZero() {
		st.treeSince = now
	}
	st.treeBuilds++
	if cause == "window" {
		st.treeWindow++
	} else {
		st.treeState++
	}
	st.treeTime += d
	st.treeMax = max(st.treeMax, d)
	st.treeSpan = max(st.treeSpan, a.treeWindow.last-a.treeWindow.first)
	if d > slowTreeBuild {
		p := &a.treeProbe
		other := d - p.index - p.scan - p.leaves - p.post
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		app.LogDebug("ui", "slow tree build", "cause", cause,
			"us", d.Microseconds(),
			"first", a.treeWindow.first,
			"last", a.treeWindow.last,
			"rows", a.treeWindow.next,
			"index_us", p.index.Microseconds(),
			"scan_us", p.scan.Microseconds(),
			"leaves_us", p.leaves.Microseconds(),
			"detail_us", p.detail.Microseconds(),
			"post_us", p.post.Microseconds(),
			"other_us", other.Microseconds(),
			"gc", ms.NumGC,
			"heap_mb", ms.HeapAlloc>>20,
			"goroutines", runtime.NumGoroutine(),
			"objs", p.objs,
			"built", p.rows,
			"slow_row_us", p.slowRow.Microseconds(),
			"slow_row", p.slowName,
			"slow_comment", p.slowLen)
	}
	if now.Sub(st.treeSince) < frameStatsWindow {
		return
	}
	avg := time.Duration(0)
	if st.treeBuilds > 0 {
		avg = st.treeTime / time.Duration(st.treeBuilds)
	}
	app.LogDebug("ui", "tree build stats",
		"builds", st.treeBuilds,
		"window", st.treeWindow,
		"state", st.treeState,
		"avg_us", avg.Microseconds(),
		"max_us", st.treeMax.Microseconds(),
		"rows", st.treeSpan)
	st.treeBuilds, st.treeWindow, st.treeState = 0, 0, 0
	st.treeTime, st.treeMax, st.treeSpan = 0, 0, 0
	st.treeSince = now
}
