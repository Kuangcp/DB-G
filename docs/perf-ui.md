# 真实窗口渲染压测（perf-ui）

`perf-ui` 打开真实 mygo 窗口，在临时配置目录里依次驱动真实界面动作并解析
`MYGO_FRAME_STATS` 逐帧日志，写一份与无头体检同 schema 的 JSON；同一个
`perf-diff` 可直接对比，颜色规则一致。

```bash
make perf-ui                                  # 每个场景预热 1.5s + 测量 10s，总耗时约 50s
make perf-ui PERF_UI_DURATION=30s
make perf-ui PERF_CPUS=4-7 PERF_GOMAXPROCS=4
```

命令等价于：

```bash
CGO_ENABLED=0 GOMAXPROCS=4 taskset -c 0-3 go1.27 run . -perf-ui -perf-duration 10s
```

需要图形环境（`DISPLAY` 或 `WAYLAND_DISPLAY`）与 Linux 的 `taskset`；渲染走应用
当前默认路径。`-perf-duration` 是**每个交互场景**的测量时长（不含 1.5 秒预热）。

## 场景

| 场景 | 规模 | 动作 |
|---|---|---|
| `grid-scroll` | 10 万行 × 50 列结果网格（最大化结果区） | 每 16ms 滚动 40px，到边界反向 |
| `editor-typing` | 1.2 万行 SQL 编辑器 | 每 50ms 输入一个字符（每 10 个字符插入换行） |
| `editor-scroll` | 10 万行 / 12MB SQL 编辑器 | 每 16ms 滚动 400px，到边界反向 |
| `tree-scroll` | 10 连接 × 5000 表全部展开 | 每 16ms 滚动 240px，到边界反向 |

另外测三次一次性响应：

| 用例 | 含义 |
|---|---|
| `startup/cold-start` | 进程启动到第一帧结束；临时档案预置 10 连接 + 1 控制台 |
| `startup/editor-open-large` | 12MB SQL `SetText` + 光标定位到第一帧结束（不含文件 IO） |
| `startup/tree-load-50k` | 合成 5 万对象写入树并展开到第一帧结束（不含数据库拉取） |

## 文件位置

```text
<AppConfigDir>/perf-ui/<YYYYMMDD_HHMMSS>_<rev>_<host>.json   # 报告
<AppConfigDir>/perf-ui/tmp/<runID>_<rev>_<host>/            # 本次临时数据
  connections.json                                           # 10 个合成连接 + 1 个控制台
  consoles/…                                                 # 控制台临时正文
  frames.log                                                 # mygo 原始帧日志
```

开发构建同样落在 `db-g.dev/perf-ui/`，不会碰 `connections.json` 等用户数据。
临时目录保留下来便于排查；删除它不会影响报告。

## 指标

报告 `kind` 为 `window`，每个场景包含：

| suite / case | 含义 |
|---|---|
| `window/<scene>` | 整帧时间（build + layout + paint + present + other），`allocsPerOp`/`bytesPerOp` 是每帧分配；`jankPct` 是单帧 > 16.7ms（60Hz）的占比（为 0 时 JSON 省略，`jankThresholdMs` 存在即表示有统计），`jankThresholdMs` 记阈值 |
| `window/<scene>.paint` | CPU 绘制阶段 |
| `window/<scene>.interval` | 相邻帧结束时间间隔；`notes` 里有间隔中位数与 `>2x median` 比例 |
| `window-input/<scene>` | 每次事件投递到响应帧结束的延迟；`notes` 里记动作数与配对帧数 |

每个值仍是 p50/p90/p95/p99/max。场景前 1.5 秒预热不计入样本；连续滚动/输入期间
每帧投递一个动作，动作结束后用一次空更新排空队列并等响应帧落盘。`jankPct` 也会在
`perf-diff` 里作为 `jank` 列对比。

## 限制

- **输入到帧结束，不是输入到屏幕**：事件投递时间是我们调用 `Window.Update` 的时刻，
  帧结束时间来自 mygo 帧日志（present 提交后）。它包含排队、构建、布局、绘制与
  present 提交，不含显示器扫描输出/合成；严格 Input-to-Frame 需要 mygo 内部时间戳探针。
- `editor-typing` 直接调用编辑器 `Insert`（真实缓冲/布局/绘制），不含键盘事件分发与
  输入法合成；`grid-scroll` / `tree-scroll` 直接调用列表/滚动状态，等价于滚轮后的滚动，
  不含指针命中测试。
- 窗口受显示器刷新率节拍限制；`interval` 的 p50 基本就是显示器帧周期（60Hz≈16.7ms）。
- 对象树与结果网格是合成数据；冷启动的档案是预置的 10 连接 + 1 控制台，不含真实磁盘
  缓存与驱动加载。跨机只比数量级，同机先固定 CPU governor 与负载，并至少跑两次看是否同向。
- `make perf-ui` 不进 CI，也不写用户真实配置；只由开发者在本机执行。
