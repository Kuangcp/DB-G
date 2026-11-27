# 无头性能体检

`make perf` 跑一轮无头基准，把帧耗时、分位数与每帧分配写成 JSON；
`make perf-diff` 把两份报告并排对比。**v1 只记录数字，不做阈值告警，也不进 CI。**

## 怎么跑

```bash
make perf                          # 开发构建，报告写到 <AppConfigDir>/perf/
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

`make perf` 等价于 `DBG_PERF=1 go test ./ui -run 'Perf|FrameBudget' -p 1 -count 1 -v`。
普通 `make test` / `make ci` 不设置 `DBG_PERF`，不会写任何报告；5 万对象树与 12MB SQL
这类重场景只在 `DBG_PERF=1` 或 `DBG_PERF_OUT` 非空时执行，否则直接跳过。
即使某个预算断言失败，报告也会在测试结束时落盘，进程仍以非零码退出。

## 报告里有什么

- `env`：主机名、OS/架构、CPU 核数与型号、内存、Go 版本、git 短 revision、是否脏工作区、
  mygo 版本、是否发布构建、界面语言。跨机对比前先看这里。
- `cases[]`：每个场景一条，含 `suite/case/size/unit`、样本数、`p50Ms/p90Ms/p95Ms/p99Ms/maxMs`、
  每样本的 `allocsPerOp` 与 `bytesPerOp`（帧场景即每帧分配）、可选 `notes`。
- 耗时单位是浮点毫秒；`unit` 为 `frame`（一帧）或 `op`（一次调用）。

场景覆盖：编辑器输入/滚动/首帧/空帧/补全展开、结果网格空帧与滚动、5 万对象树滚动与搜索、
12MB SQL 切分/格式化/语句作用域、空档案与预置档案启动。

## 怎么读

1. **同一台机器、同一份代码连跑两次，几个百分点的漂移是噪声。**
2. 单机前后对比：变化 **< 10% 视为噪声**；连续两次同向变化再当信号。
   高分配/单次成本场景（大 SQL、启动）的 p50 更容易受 GC 与页缓存影响，至少跑两轮。
   表格一个用例一行，`p50`、`p95`、`p99`、`allocs` 各占一组 `A → B (Δ)` 列；`-c` 只给超过
   5% 的变化上色，避免几个百分点的噪声满屏颜色。
3. 跨主机：先看 `perf-diff` 的 `env differs` 提示；同机的 1 分钟负载相差 0.5 以上也会提示，
   这时大 SQL / 启动这类长任务没有可比性，等机器空闲重跑。CPU / Go 版本 / `gomaxprocs` 不同就只比
   分配次数与数量级，绝对耗时仅供参考。
4. p99 与 max 一起看：30 个样本时 p99 接近最大值，主要用来抓偶发长尾。
5. 跑之前关掉重负载；`make perf` 已经固定 `-p 1 -count 1`，避免并行包抢 CPU。
   报告头部有 1 分钟负载；`perf-diff` 在 CPU governor 不同时会提示，建议固定为 `performance`。
6. 采样方法已做的去噪：帧场景关闭 GC、计时循环内不调用 `ReadMemStats`（分配量单独采样）、
   先预热再计时、滚动来回进行（避免滚到底测到空操作）、首帧跑 10 个新实例取分位数、
   启动跑 5 个新根对象取中位数、便宜场景用 100+ 样本。编辑器输入呈双峰分布，p50 需要
   足够样本才稳定；一次性的 p50 波动大时优先看 p99。

现有 `perf_test.go` / `result_bench_test.go` 里的绝对预算仍由 `make test` 兜底；
`make perf` 的 JSON 用来观察趋势，不替代这些断言。

## 不在本次范围

真实窗口的输入到像素延迟、10 秒持续滚动 Jank、真实冷启动 TTI、驱动/网络/数据库服务端耗时
属于第二阶段；报告格式用 `kind` 字段预留了 `window`。
