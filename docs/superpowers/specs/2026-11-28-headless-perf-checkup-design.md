# 无头性能体检设计（headless perf checkup）

日期：2026-11-28
状态：设计待评审
对应 TODO：`TODO.md` 的「# 性能基准」

## 1. 背景与目标

现在没有可感知的卡顿，担心的是**以后加功能把热路径拖慢而没人发现**。所以要的不是一次性的压测报告，
而是一条能定期复跑的体检流程：

- 跑一次得到一份**机器可读 + 人可读**的数字快照；
- 快照落在本机应用配置目录，不进 git，可以拷到另一台机器上并排看；
- 第一阶段**只记录数字，不做告警、不做 CI 门禁**（人自己看趋势，等基线稳了再谈阈值）；
- 先从**无头微基准**做起：不起真实窗口，用 mygo 的 `ui.Tester` 跑帧，覆盖编辑器、结果网格、对象树、
  大 SQL 解析和启动代理。

真实窗口压测（输入到像素延迟、10 秒持续滚动 P99/Jank、真实冷启动 TTI）是第二阶段，本设计只留好数据格式的扩展位。

## 2. 范围

### 2.1 v1 要做

1. `make perf`：跑一轮无头体检，产出一份 JSON。
2. JSON 位置：`<AppConfigDir>/perf/<UTC时间>_<rev7>_<host>.json`
   （`go test` 是开发构建，实际落在 `db-g.dev/perf/`；`DBG_PERF_OUT` 可覆盖到任意路径）。
3. 覆盖场景见 §5；每个场景记录 p50 / p90 / p99 / max、每帧分配（mallocs、bytes）。
4. `make perf-diff A=… B=…`：把两份 JSON 并排成表，标出涨跌幅；环境指纹不同时给提示。
5. `docs/perf.md`：怎么跑、怎么读、什么算噪声。

### 2.2 v1 不做

- 不接入 `make ci`，不做阈值告警、不做自动判红；
- 不建数据库、不上传、不做历史趋势图；
- 不替换现有 `perf_test.go` 里的绝对预算断言（它们仍在 `make test` 里兜底，防止离谱退步）；
- 不测驱动 / 网络 / 数据库服务端（那是另一类基准）；
- 不做真实窗口渲染压测（第二阶段）。

## 3. 怎么跑

```bash
make perf                        # 写一份报告到 <AppConfigDir>/perf/
make perf-diff A=a.json B=b.json # 并排对比两份报告
```

实现约定：

- `make perf` = `CGO_ENABLED=0 go1.27 test ./ui -run 'Perf|FrameBudget' -p 1 -count 1 -v`，
  并设 `DBG_PERF=1`。
- **重场景只在 `DBG_PERF` 下跑**：50k 对象树、12MB SQL 这几个用例（见 §5）在 `make test` 里直接
  `t.Skip`，避免把 `./ui` 套件从 ~25s 拖到几分钟、并给同一进程塞进几十 GB 分配。
  `make test` 仍保留现有的轻量预算用例；`make perf` 跑全部。
- 环境变量优先级：
  - `DBG_PERF_OUT=/abs/path.json`：写到指定文件（跨机拷贝、实验用）；
  - `DBG_PERF=1`：写到 `app.AppConfigDir()/perf/` 下按 §2.1 命名；
  - 都不设：只 `t.Logf`，**不写任何文件**（`make test` 绝不碰用户目录）。
- 报告在 `ui` 包 `TestMain` 里、`m.Run()` 之后统一落盘，所以**即使某个预算断言失败，报告也会写出来**；
  进程退出码保留失败语义。
- 路径由测试侧用 `app.AppConfigDir()` 计算，Makefile 不重复实现目录规则。

## 4. 报告格式（schema v1）

```json
{
  "schema": 1,
  "kind": "headless",
  "startedAt": "2026-11-28T10:30:00Z",
  "durationMs": 94211,
  "env": {
    "host": "kcp-manjaro",
    "os": "linux",
    "arch": "amd64",
    "numCPU": 12,
    "gomaxprocs": 12,
    "cpuModel": "Intel(R) Core(TM) i5-10400F CPU @ 2.90GHz",
    "totalMemMB": 32000,
    "goVersion": "go1.27.3",
    "revision": "9f3c2ab",
    "dirty": false,
    "mygoVersion": "v0.4.8",
    "releaseBuild": false,
    "locale": "zh-Hans"
  },
  "cases": [
    {
      "suite": "editor",
      "case": "typing",
      "size": 100000,
      "unit": "frame",
      "samples": 30,
      "p50Ms": 0.84,
      "p90Ms": 0.97,
      "p99Ms": 1.21,
      "maxMs": 2.3,
      "allocsPerOp": 1820,
      "bytesPerOp": 143360,
      "notes": "docBytes=12582912"
    }
  ]
}
```

字段约定：

- 耗时统一用**浮点毫秒**，方便人直接读 JSON；`unit` 说明单位是 `frame`（一帧）还是 `op`（一次调用）。
- `allocsPerOp` / `bytesPerOp` 在帧场景里就是「每帧分配」；用 `runtime.MemStats` 的
  `Mallocs` / `TotalAlloc` 差值除以样本数得到。
- `env.revision` / `dirty` / `goVersion` / 依赖版本取自 `debug.ReadBuildInfo()`（`go test` 默认带 VCS 信息）；
  `cpuModel` 在 Linux 读 `/proc/cpuinfo`，其他平台留空，不因此失败。
- `kind` 预留给第二阶段：`"headless"` / `"window"`。

## 5. 场景清单（v1）

样本数默认 30（100k 规模的编辑器场景用 20）；每个用例先预热若干帧再采样。

| suite | case | 规模 | 测什么 |
|---|---|---|---|
| editor | typing | 3k / 12k / 100k 行 | 敲一个键 + 一帧的墙钟时间 |
| editor | scroll | 3k / 12k / 100k 行 | 滚动一屏 + 一帧 |
| editor | first-frame | 3k / 12k / 100k 行 | `SetActive` 后第一帧（一次性成本） |
| editor | steady-frame | 3k / 12k / 100k 行 | 预热 5 帧后的空帧 |
| editor | completion-open | 3k / 12k / 100k 行 + 2000 候选 | 补全面板展开时敲键 |
| result-grid | steady-frame | 100k 行 × 50 列 | 结果网格空帧 |
| result-grid | scroll | 100k 行 × 50 列 | 网格滚动一屏 |
| tree | scroll | 5 万对象（10 组 × 5000，全部展开） | 对象树滚动 |
| tree | search-typing | 同上 | 在搜索框逐字输入（过滤 5 万对象） |
| sql | split | ≈12MB（10 万行 `sql.BuildSQL`） | `app.SplitStatements` |
| sql | format | 同上 | SQL 格式化 |
| sql | statement-scope | ≈12MB，光标在文档中部 | `sql.StatementScope`（64KB 窗口上界守卫，不是按文档大小缩放） |
| startup | empty-store | 空 store（`t.TempDir()`） | `newRootWithStore` + 首帧（冷启动地板） |
| startup | seeded-store | 10 连接 / 20 控制台（各 ~50 行）/ 200 条历史 | 同上，接近真实档案 |

说明：

- 100k 行 `sql.BuildSQL(100000)` 约 12MB，同时充当「打开 10MB SQL 文件」场景。
- 树场景**不连数据库**：直接填充 `treeState.Data` / `Counts` / `Expand`，测的是渲染与过滤，
  不含驱动加载；驱动侧耗时不在本设计范围。
- 树的规模按应用可达形态铺：`objectMaxLoaded` 是每组 5000，所以用 10 组 × 5000，而不是单组 5 万
  （后者只有直接写 `tree.Data` 才能造出来，不代表真实回归）。
- `sql/statement-scope` 只验证「窗口有界」这条性质；12MB 下每次按键的真实开销由 `editor/typing`
  的 100k 行场景覆盖。报告的 `notes` 里记 `docBytes` 和光标偏移。
- 现有 `TestResultGridFrameBudget`（100k×50）复用为 result-grid/steady-frame。
- `startup/*` 只覆盖「进程内建 UI 状态 + 首帧」，mygo 窗口创建/GPU 初始化不计入；
  真实冷启动放第二阶段。两个 startup 用例各只跑 1 次，不进 p99。

## 6. 实现落点

| 文件 | 改动 |
|---|---|
| `metrics/report.go`（新） | `Report` / `Env` / `Case` 结构、`NewReport`、`Add`、`WriteJSON`、环境采集。叶子包，只用标准库。 |
| `ui/perf_harness_test.go`（新，仅测试） | 全局收集器、`perfCase(...)` 采样与分配计量、`perfWrite()` 落盘与命名。 |
| `ui/i18n_test.go` | `TestMain` 在 `m.Run()` 后调用 `perfWrite()`。 |
| `ui/perf_test.go` | 现有用例改用 `perfCase` 上报；新增 tree / grid scroll / startup。 |
| `ui/result_bench_test.go` | 同上，接入上报。 |
| `tools/perfcompare/main.go`（新） | 读两份 JSON，并排打印 p50/p99/分配与涨跌幅；环境不一致时提示。 |
| `Makefile` | `perf`、`perf-diff` 两个目标。 |
| `docs/perf.md`（新） | 使用与判读说明。 |

`metrics` 只做数据容器与统计，不 import `app`（分层硬约束）；配置目录与文件名由 `ui` 测试侧组装。

## 7. 噪声与判读

- **先只记录，不告警**：同一台机器连跑两次本身会漂几个百分点。
- 单机前后两次对比：变化 **< 10% 视为噪声**；连续两次同向变化再当成信号。
- 跨主机对比：先看 `env`（CPU 型号、核数、Go 版本、`gomaxprocs`）。CPU 不同就只比
  「分配次数/数量级」，绝对耗时只作参考。`perf-diff` 会明确提示。
- p99 与 max 一起看：样本 30 个时 p99 接近最大值，主要用来抓「偶发长尾」。
- 跑之前关掉重负载；`make perf` 固定 `-p 1 -count 1`，避免并行包抢 CPU。

## 8. 与 TODO 四项指标的关系

| TODO 指标 | v1 覆盖 | 第二阶段 |
|---|---|---|
| 输入到像素延迟 | 无头「按键/滚动 + 一帧」墙钟时间（代理） | 真实窗口 Input-to-Frame |
| 帧时间长尾 P95/P99 | 每场景 p90/p99/max | 10 秒持续滚动的 Jank Rate |
| 每帧堆分配 | `allocsPerOp` / `bytesPerOp` | 同左，叠加 GC 停顿 |
| TTI / 大数据切换 | startup 代理、12MB SQL、5 万对象树 | 真实冷启动到可交互、真实连库切库 |

## 9. 风险与取舍

- **无头 ≠ 真实体感**：CPU 光栅与真实 GPU 合成不同，绝对值不能当用户体感；只看趋势（`docs/spike-results.md`
  已有同样结论）。
- **写用户目录**：默认不写，只有显式 `DBG_PERF=1` / `DBG_PERF_OUT` 才落盘；测试路径仍用 `t.TempDir()`。
- **预算断言可能让 `make perf` 非零退出**：这是有意的（离谱退步要看见），报告照样落盘。
- **首次运行没有基线**：第一份 JSON 就是基线，`perf-diff` 从第二次开始有意义。
- **树/网格场景是合成数据**：不代表真实数据的字符串长度分布；先看趋势，后续可加真实采样。
- **样本量有限**：30 个样本对 p99 的估计偏粗；先够用，后面需要更细的长尾再看第二阶段。
- **现有预算偏紧**：实测 `TestEditorTypingPerf` 在整包运行时 p99 到过 12.32ms（预算 12ms），
  单独跑是 10.0ms。本次按「实测 p99 × 1.5」把所有现有预算复核一遍，避免 `make test` 偶发红。

## 10. 已定的实现取舍

这些是设计阶段拍板的细节，实现时按此执行，不再另议：

1. **断言不中断采样**：每个规模先 `Add` 进报告，再断言；断言用 `t.Errorf` 而不是 `t.Fatalf`，
   这样 3k 失败时 12k/100k 仍会跑完并写进报告。失败语义（退出码）不变。
2. **重场景门控**：tree / 12MB SQL 用例只在 `DBG_PERF=1`（或 `DBG_PERF_OUT`）时执行，否则 `t.Skip`；
   `make test` 不跑它们。
3. **startup 用 `newRootWithStore` + 临时 store**：绝不碰 `DefaultStorePath()`；跑空 store 与
   预置档案（10 连接 / 20 控制台 / 200 条历史）两个用例，各一次。
4. **树按可达形态铺**：10 组 × 5000 对象、全部展开，符合 `objectMaxLoaded` 的分页上限。
5. **statement-scope 只守窗口上界**：固定光标在 12MB 文档中部，`notes` 记 `docBytes` 与 offset；
   不声称它能随文档大小缩放。
6. **环境指纹失败不阻断**：`cpuModel` 读不到就留空；`debug.ReadBuildInfo()` 拿不到 VCS 信息就写 `unknown`。
7. **现有预算按实测 p99 × 1.5 复核**：本次一并调整 `perf_test.go` 里的 `perfBudget` / `steadyFrameLimit`，
   并在注释里写明复核日期与实测值，避免 `make test` 因机器噪声偶发红。

