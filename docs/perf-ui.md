# 真实窗口渲染压测（perf-ui）

`perf-ui` 打开真实 mygo 窗口，连续重建并渲染 1280×800 的编辑器 + 10 万行结果网格，
解析 mygo 的 `MYGO_FRAME_STATS` 逐帧日志，写一份与无头体检同 schema 的 JSON。
用同一个 `perf-diff` 对比，颜色规则也一致。

```bash
make perf-ui                                  # 预热 2s + 测量 15s
make perf-ui PERF_UI_DURATION=30s
make perf-ui PERF_CPUS=4-7 PERF_GOMAXPROCS=4
```

命令等价于：

```bash
CGO_ENABLED=0 GOMAXPROCS=4 taskset -c 0-3 go1.27 run . -perf-ui -perf-duration 15s
```

需要图形环境（`DISPLAY` 或 `WAYLAND_DISPLAY`）与 Linux 的 `taskset`；不开 GPU 模式以外
的任何特殊分支，渲染走应用当前默认路径。

## 文件位置

```text
<AppConfigDir>/perf-ui/<YYYYMMDD_HHMMSS>_<rev>_<host>.json   # 报告
<AppConfigDir>/perf-ui/tmp/<runID>_<rev>_<host>/            # 本次临时数据
  connections.json
  consoles/…                                                 # 控制台临时正文
  frames.log                                                 # mygo 原始帧日志
```

开发构建同样落在 `db-g.dev/perf-ui/`，不会碰 `connections.json` 等用户数据。
临时目录保留下来便于排查；删除它不会影响报告。

## 指标

报告 `kind` 为 `window`，`cases` 包含：

| case | 含义 |
|---|---|
| `window/frame` | 整帧时间（build + layout + paint + present + other），mygo 日志口径 |
| `window/build` | 视图重建 |
| `window/layout` | 布局 |
| `window/paint` | CPU 绘制 |
| `window/present` | 提交到窗口 |
| `window/interval` | 相邻帧结束时间的间隔；`notes` 里有 `jank(>2x median)` 比例 |

每个值仍是 p50/p90/p95/p99/max，`allocsPerOp`/`bytesPerOp` 取自 mygo 每帧日志里的
分配统计。前 2 秒预热不计入样本。

## 限制

- 这是**渲染帧成本**与帧间隔抖动，不是严格的「输入事件到像素」延迟；输入注入与
  帧提交时间戳不在 mygo 公共 API 里。需要更严格的输入延迟时应做第二阶段专用探针。
- 窗口受显示器刷新率节拍限制；`interval` 的 p50 基本就是显示器帧周期（60Hz≈16.7ms）。
- 包管理器/系统主题、GPU 驱动、窗口合成器都会影响结果；跨机只比数量级，同机先固定
  CPU governor 与负载，并至少跑两次看是否同向。
- `make perf-ui` 不进 CI，也不写用户真实配置；只由开发者在本机执行。
