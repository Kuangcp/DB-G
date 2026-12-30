# 无头性能体检

`make perf` 绑定一个 CPU 核连跑多轮无头基准，把各轮分位数的中位数、分配与轮数写成 JSON；
`make perf-diff` 把两份报告并排对比。**默认只记录数字，不做阈值告警，也不进 CI。**

## 怎么跑

```bash
make perf                                      # 绑定 0-3 号 CPU 跑 3 轮（约 3 分钟）
make perf PERF_ROUNDS=5                        # 更多轮次
make perf PERF_CPUS=4-7 PERF_GOMAXPROCS=4      # 换一组核（GOMAXPROCS 应与核数一致）
make perf-diff A=old.json B=new.json
make perf-diff A=old.json B=new.json ARGS=-c   # 变色：变化 >5% 的单元变慢标红、变快标绿

# 指定输出文件（跨机拷贝、临时实验）
# 文件名默认是本地时间：<YYYYMMDD>_<HHMMSS>_<rev>_<host>.json
DBG_PERF_OUT=/tmp/db-g-perf.json CGO_ENABLED=0 go1.27 test ./ui -run 'Perf|FrameBudget' -p 1 -count 1 -v
```

开发构建的配置目录是 `db-g.dev`：

```bash
ls -1t "${XDG_CONFIG_HOME:-$HOME/.config}/db-g.dev/perf" | head
```

`make perf` 等价于 `GOMAXPROCS=4 taskset -c 0-3 DBG_PERF=1 go test ./ui -run 'Perf|FrameBudget' -p 1 -count 3 -v`
（需要 Linux 的 `taskset`）。绑定 4 个逻辑 CPU（两个物理核）而不是单核：帧场景是单线程，
但大 SQL 的 `op` 场景有 GC 并行，单核会把 GC 串行化，既慢又不稳定。每个用例每轮完整采样，`-count=3` 结束后合并：
分位数、每样本分配取 3 轮的中位数，`samples` 是三轮样本总数，`rounds=3`。
普通 `make test` / `make ci` 不设置 `DBG_PERF`，不会写任何报告；5 万对象树与 12MB SQL
这类重场景只在 `DBG_PERF=1` 或 `DBG_PERF_OUT` 非空时执行，否则直接跳过。
即使某个预算断言失败，报告也会在测试结束时落盘，进程仍以非零码退出。

## 报告里有什么

- `env`：主机名、OS/架构、CPU 核数与型号、内存、Go 版本、git 短 revision、是否脏工作区、
  mygo 版本、是否发布构建、界面语言。跨机对比前先看这里。
- `cases[]`：每个场景一条，含 `suite/case/size/unit`、`samples`、`rounds`、
  `p50Ms/p90Ms/p95Ms/p99Ms/maxMs`、
  每样本的 `allocsPerOp` 与 `bytesPerOp`（帧场景即每帧分配）、可选 `notes`。
- 耗时单位是浮点毫秒；`unit` 为 `frame`（一帧）或 `op`（一次调用）。

场景覆盖：编辑器输入/滚动/首帧/空帧/补全展开、结果网格空帧与滚动、5 万对象树滚动与搜索、
12MB SQL 切分/格式化/语句作用域、空档案与预置档案启动。

## 怎么读

1. **同一台机器、同一份代码连跑两次，几个百分点的漂移是噪声。**
2. 单机前后对比：变化 **< 10% 视为噪声**；连续两次同向变化再当信号。
   默认 3 轮已经取中位数；大 SQL/启动仍建议在机器空闲时复跑，并对照报告顶部的 `load1`。
   表格一个用例一行，`p50`、`p95`、`p99`、`allocs` 各占一组 `A → B (Δ)` 列；`-c` 只给超过
   5% 的变化上色，避免几个百分点的噪声满屏颜色。
3. 跨主机：先看 `perf-diff` 的 `env differs` 提示；同机的 1 分钟负载相差 0.5 以上也会提示，
   这时大 SQL / 启动这类长任务没有可比性，等机器空闲重跑。CPU / Go 版本 / `gomaxprocs` 不同就只比
   分配次数与数量级，绝对耗时仅供参考。
4. p99 与 max 只作长尾粗信号：`p99` 在 200 个样本时接近第 2 慢的样本，容易被调度与短时负载污染；
   要判断真实卡顿劣化，优先看连续多次 `make perf` 是否同向变差，或改用「超过阈值的慢帧比例」。
5. 跑之前关掉重负载；`make perf` 已经用 `taskset` 绑定 0-3 号 CPU、`GOMAXPROCS=4`、`-p 1`，
   避免并行包和 CPU 迁移抢核。
   报告头部有 1 分钟负载；`perf-diff` 在 CPU governor 不同时会提示，建议固定为 `performance`。
6. 采样方法已做的去噪：帧场景关闭 GC、计时循环内不调用 `ReadMemStats`（分配量单独采样）、
   先预热再计时、滚动来回进行（避免滚到底测到空操作）、首帧跑 20 个新实例、
   启动跑 20 个新根对象、便宜场景用 200+ 样本，并连跑 3 轮取各轮分位数的中位数。
   编辑器输入与空帧呈双峰分布，p50 需要足够样本；尾部指标波动大时以多次运行是否同向为准。

现有 `perf_test.go` / `result_bench_test.go` 里的绝对预算在 `make perf` 中断言（`make test`
通过 `-skip 'Perf$|FrameBudget$'` 跳过这些用例）；`make perf` 的 JSON 用来观察趋势，不替代这些断言。

## 真实窗口

真实渲染窗口压测见 [`docs/perf-ui.md`](perf-ui.md)：`make perf-ui` 打开真实窗口，
依次跑结果网格滚动、编辑器连续输入、12MB SQL 滚动、5 万对象树滚动，并测进程冷启动到首帧、
打开 12MB SQL 与加载 5 万对象的一次性响应；结果写 `<AppConfigDir>/perf-ui/`，临时配置单独放在
`perf-ui/tmp/`，报告可直接用同一个 `perf-diff` 对比（含每帧分配与 `jank` 列）。
报告格式用 `kind` 字段区分 `headless` / `window`。输入延迟口径是「事件投递到响应帧结束」，
不含显示器扫描输出；详见 `docs/perf-ui.md` 的限制一节。
