# 侧栏对象树滚动与长注释性能优化

日期：2026-12-10
范围：`ui/sidebar.go`、`ui/objecttree.go`、`ui/objecttree_rows.go`、`ui/viewer.go`、
`ui/framestats.go`、`ui/deferred.go`、`ui/root.go`
触发场景：MySQL 单数据源 546 张表，展开「表」分组后滚动侧栏，界面明显卡顿。

本文记录现象、定位过程、改动与实测数据，便于以后遇到同类问题直接对照。

---

## 0. 结论速览

| 问题 | 根因 | 改动 | 验证 |
|---|---|---|---|
| 滚动侧栏卡顿 | 树写在 `ui.Dynamic` 里且读了 `a.treeScroll.Y()`，**每滚一个像素整棵树销毁重建** | `ui.DynamicOn` + 行窗口按 24 行块量化；块内滚动只平移已有行 | 546 表每次滚 100 DIP：帧 p99 8.5ms → 4.1ms，Nodes made/帧 443 → 147 |
| 悬浮长注释卡顿 | mygo tooltip 默认宽 320px，几 KB 中文注释排成几百行，**每次悬浮重排** | 注释超过 240 字符截断加 `…`（`commentTip`），完整内容看 DDL | 6KB 注释 tooltip 布局 142ms → 240 字约 1.8ms |
| 调试日志没有帧数据 | mygo 1.x 的 `View()` 每窗口只调用一次，旧统计挂在视图函数上，永远不会触发 | 改为按数据源树重建聚合 + 慢构建分段明细 | `tree build stats`、`slow tree build` 可在日志中看到 |

用户侧最终反馈：重启后操作流畅。剩余未闭环项见第 4 节。

---

## 1. 对象树滚动：每个像素一次整树重建

### 现象

- 546 张表展开后滚动侧栏，帧统计里 `Nodes made` 平均 500+、`Texts shaped` 平均 100+，
  `Reused` 几乎为 0。
- 无头复现（546 行、滚动 **0.5 DIP**）同样是每次滚动约 300 个节点、50 个文本重新创建，
  说明与表数量无关，只要滚动信号变化就会重建。

### 根因

`ui/sidebar.go` 里原来的结构：

```go
ui.ScrollView().TrackScroll(a.treeScroll).Children(func() {
    ui.Dynamic(func() {
        a.connVersion.Get()
        a.tabsVersion.Get()
        a.connTree() // 内部读 a.treeScroll.Y()
    })
})
```

`Dynamic` 采集依赖时把 `a.treeScroll.Y()` 也算进去了。mygo 的 `Dynamic` 重跑方式是把旧子树
整体退休、在新 group 里重建（不是原地 diff），于是**滚动信号每变一次，整棵侧栏树重新分配节点**。
行数越多，单帧分配与 GC 压力越大。

### 改动

1. 行窗口计算从 `connTree()` 挪到 `treeWindowKey()`，并量化：

```go
// 视口首行按 treeWindowBlock（24 行）向下取整；
// 窗口行数 = 视口行数 + 1 + 2*overscan + block，随首行整体平移。
w.first = max(0, int(y/rowH)-treeWindowOver)
w.first = w.first / treeWindowBlock * treeWindowBlock
w.last = w.first + int(h/rowH) + 1 + 2*treeWindowOver + treeWindowBlock
```

2. 侧栏改为两层动态区：

```go
ui.DynamicOn(a.treeWindowKey, func(w treeWindowState) {
    a.treeWindow = w
    ui.Dynamic(func() {                 // 数据/展开状态变化才重跑
        a.connVersion.Get()
        a.tabsVersion.Get()
        a.connTree(cause)
    })
})
```

- 窗口键相等时 memo 不通知，滚动不触发任何重建；`ScrollView` 只平移已构建的行。
- 跨块时才重建，且窗口整体前移/后移，占位高度由 `treeSpacer` 保持滚动范围准确。
- `connTree` 每次把 `a.treeWindow.next` 归零，避免状态重建时行号串位。

### 实测（546 表、headless Tester）

| 场景 | Nodes made/帧 | Texts shaped/帧 | 帧 p50 | 帧 p99 |
|---|---:|---:|---:|---:|
| 改前，滚 0.5 DIP | ~298 | ~49 | 1.10ms | 2.05ms |
| 改前，滚 24 DIP | ~360 | ~59 | 1.51ms | 2.83ms |
| 改后（block=24），滚 100 DIP | ~147 | ~21 | 0.36ms | 4.08ms |

`MYGO_FRAME_STATS=all` 的分阶段结果（124 个滚动帧）：

| 阶段 | p50 | p99 | max |
|---|---:|---:|---:|
| 整帧 | 0.20ms | 3.00ms | 4.20ms |
| layout | 0.00ms | 1.20ms | 3.90ms |
| paint | 0.10ms | 0.40ms | 0.40ms |

### 块大小的取舍

`treeWindowBlock` 决定「每跨多少行重建一次」，单次重建成本随窗口行数线性增长：

| block | Nodes made/帧（滚 100 DIP） | 帧 p50 | 帧 p99 |
|---:|---:|---:|---:|
| 8 | 443 | 1.65ms | 8.5ms |
| 16 | 221 | 0.78ms | 5.4ms |
| **24** | **147** | **0.36ms** | **4.1ms** |
| 32 | 121 | 0.31ms | 4.3ms |

取 24：p99 最低、单次重建仍有界。不要继续无限增大块，否则单次重建的行数和尖峰会一起变大。

### 常量

| 常量 | 值 | 含义 |
|---|---:|---|
| `treeWindowBlock` | 24 | 行窗口按块量化；块内滚动不重建 |
| `treeWindowOver` | 8 | 视口上下 overscan |
| `treeWindowMinRows` | 200 | 小于该行数的分组直接全建，不窗口化 |
| `objectFirstPage` / `objectPageSize` | 200 | 大库分页加载，避免全量对象进内存 |

---

## 2. 长注释 tooltip：320px 宽 × 几 KB 文本

### 根因

表/列注释走 mygo `Element.Tooltip`：

- 默认延迟 600ms（`mygo/ui/tooltip.go` 的 `tooltipDelay`），不需要再自造节流；
- 默认样式 `MaxWidth(320)`；
- 几 KB 的中文注释在 320px 下会排成几百行，**每次悬浮都重新排版**。

暖字体、同一会话内实测（headless，单次悬浮帧的 layout 时间）：

| 注释长度 | layout |
|---|---:|
| 50 字 | 0.34ms |
| 120 字 | 1.06ms |
| 240 字 | 1.80ms |
| 480 字 | 3.55ms |
| 1000 字 | 8.26ms |
| 6KB 中文 | 142ms |
| 53KB 中文 | 1294ms |

第一次显示 tooltip 还包含字体/图层预热成本（十几 ms），之后按内容线性增长；超过千字后增长明显加快。

### 改动

`ui/objecttree.go`：

```go
const tooltipCommentLimit = 240

// commentTip 截断过长的注释；按字节快速放行短文本，避免为每行分配 rune 切片。
func commentTip(s string) string { ... }
```

应用点：

- 对象行 `objectTooltip`（表/视图注释）；
- 展开表的列注释 tooltip；
- 索引条件（`Index.Predicate`）tooltip；
- 表视图结构页的列注释 tooltip。

完整注释仍可在 DDL 里查看。超过 240 字符时显示前 240 字符 + `…`。

---

## 3. 调试仪表修正：`View()` 只跑一次

### 发现

- 日志里开了「调试日志」却没有任何帧统计。
- mygo 1.x 的 `View` 文档明确：**视图函数每个窗口只调用一次**，之后的变化由 `Dynamic`/绑定驱动。
- 原 `ui/root_view.go` 把 `recordFrameBuild` 包在视图函数外层，因此只在首次挂载记一次，
  5 秒窗口永远到不了，日志不会输出。
- 单元测试因为把 `frameStatsWindow` 调成 0，首次调用就输出，掩盖了这个问题。

### 现在的日志

- 每 5 秒聚合一次**数据源树重建**：

```
DEBUG [ui] tree build stats builds=6 window=6 state=0 avg_us=1881 max_us=3662 rows=85
```

  - `window`：滚动跨块触发；`state`：数据/展开/选中导致；`rows`：窗口覆盖行数。
- 单次超过 `slowTreeBuild`（8ms）立即输出分段明细：

```
DEBUG [ui] slow tree build cause=window us=418311 first=48 last=133 rows=566
      index_us=… scan_us=… leaves_us=… detail_us=… post_us=… other_us=…
      gc=… heap_mb=… goroutines=… objs=… built=…
      slow_row_us=… slow_row=… slow_comment=…
```

判读：

| 字段大 | 说明 |
|---|---|
| `index_us` | `treeIndex()`：`ConnStore.List/Folders` 锁与拷贝 |
| `scan_us` | 对象窗口扫描：`totalRows` 与可见区间两趟循环（O(已加载对象数)） |
| `leaves_us` | 对象行构建；`detail_us` 是其中展开表详情的子集 |
| `post_us` | `deferUI` 的 `ui.Post`（GLib signal） |
| `other_us` | 总耗时减去以上：Go 调度、GC、外部阻塞 |
| `gc/heap_mb/goroutines` | 慢构建时的运行时快照，辅助判断 GC/内存压力 |
| `slow_row_us/slow_row/slow_comment` | 最慢的一行及其对象名/注释字节数 |

调试关闭时只多一次原子读（`app.DebugEnabled()`），不产生计时和日志开销。

---

## 4. 未闭环：加载/首滚时的一次 418ms 树构建

真实日志（546 张表刚加载完、首轮快速滚动）：

```
13:53:23.081 slow tree build cause=window us=10176  first=0  last=85  rows=566
13:53:24.614 slow tree build cause=window us=95880  first=24 last=109 rows=566
13:53:25.586 slow tree build cause=window us=418311 first=48 last=133 rows=566
13:53:32.. 后续构建回到 3–6ms
```

- 只构建 85 行，行数与耗时不成比例；之后相同行数的构建正常。
- 该时间段与页面加载结束重叠，怀疑是 GC/调度或外部阻塞，但**尚未用分段数据确认**。
- 该段日志是旧版探针（没有分段字段）留下的，不能归因于注释或行数。
- 之后补了第 3 节的分段探针；如果再次出现，先看 `other_us` 与 `gc/heap_mb`，
  再决定是否用 `GODEBUG=gctrace=1 make run 2>/tmp/gc.log` 对照 GC 暂停。

已做的兜底：树窗口按 24 行块量化，正常滚动不再触发重建；长注释 tooltip 截断。
用户重启后操作已流畅，该 418ms 未再复现。

---

## 5. 验证与回归

- `ui/objecttree_test.go`
  - `TestObjectTreeScrollRebuildsOnlyOnBlock`：块内滚动 `Nodes made` 必须为 0，
    跨块后视口行仍齐全。
  - `TestCommentTipTruncatesLongText`：240 字边界不截断，241 字截断加 `…`。
- `ui/logging_test.go`
  - `TestDebugTreeBuildStats`：5 秒聚合行字段齐全。
  - `TestDebugSlowTreeBuildDetails`：慢构建分段字段齐全。
- 性能基准：`DBG_PERF=1 go test ./ui -run TestObjectTreeScrollPerf -v`
  （10 连接 × 5000 表，p99 ≤ 12ms；改动后 p99 约 8.4ms，主要成本是 5 万对象的
  `objectDetailRows` 扫描）。
- 每次提交前照常跑 `make ci` 与 `make test`。

---

## 6. 复现与排查手册

```bash
# 1) 打开「设置 → 调试 → 调试日志」，操作后看侧栏树重建
grep -E "tree build stats|slow tree build" ~/.config/db-g.dev/logs/2026-12/*.log | tail

# 2) mygo 整帧分段（动画/布局/绘制/呈现），输出到 stderr
MYGO_FRAME_STATS=1 make run 2>/tmp/mygo-frames.log
grep "mygo: frame" /tmp/mygo-frames.log | tail

# 3) 怀疑 GC/调度时
GODEBUG=gctrace=1 make run 2>/tmp/gc.log
```

无头复现：

```bash
CGO_ENABLED=0 go test ./ui -run 'TestObjectTreeVirtualizes|TestObjectTreeScrollRebuildsOnlyOnBlock' -v
DBG_PERF=1 CGO_ENABLED=0 go test ./ui -run TestObjectTreeScrollPerf -v
```

---

## 7. 容易再踩的坑

1. **不要在 `Dynamic` 体里读滚动位置、窗口尺寸等高频信号**，否则每个像素都是整树重建；
   用 `DynamicOn` 把信号量化成低频键，或把高频部分放进独立的绑定。
2. mygo 1.x 的 `View()` 每窗口只调用一次；任何“每帧”统计都不能包在视图函数外层。
3. tooltip 不是免费的：默认 320px 宽，长文本排版成本随行数增长；注释类 tooltip 必须限长。
4. 树的虚拟化成本与「窗口行数」成正比，与总对象数无关；但 `scan_us` 仍与已加载对象数成正比，
   超大库（5000+）滚动跨块时主要花在扫描上。
5. inspector 的 `Average` 只统计最近 120 帧且包含加载/展开帧；判断滚动稳态看 `Last` 列。
6. 行窗口量化后，滚动块内的行节点保持复用；任何让窗口键额外变化的逻辑（尺寸抖动、主题、
   行高变化）都会重新引入重建。

---

## 8. 文件索引

| 文件 | 作用 |
|---|---|
| `ui/sidebar.go` | `treeWindowKey`、`DynamicOn` 两层动态区、`connTree(cause)` 计时入口 |
| `ui/objecttree_rows.go` | 对象分组窗口化、可见区间计算、行构建探针、列/索引 tooltip 截断 |
| `ui/objecttree.go` | `commentTip`、`objectTooltip`、窗口化常量 |
| `ui/viewer.go` | 结构页列注释 tooltip 截断 |
| `ui/framestats.go` | 树构建聚合、慢构建分段明细、`slowTreeBuild` 阈值 |
| `ui/root.go` / `ui/deferred.go` | 探针状态、`deferUI` 的 `Post` 计时 |
| `ui/root_view.go` | 删除挂在 `View()` 上的无效帧计时 |
| `ui/objecttree_test.go`、`ui/logging_test.go` | 滚动复用与日志字段回归测试 |
