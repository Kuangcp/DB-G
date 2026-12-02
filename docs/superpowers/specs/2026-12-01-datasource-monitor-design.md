# 数据源监控仪表盘设计

日期：2026-12-01
状态：方案已拍板（1A / 2A / 3A / 4B），待实现
关联：`engine/session.go`（会话串行契约）、`ui/viewer.go`（临时标签先例）、`ui/consolestate.go`（标签状态）

## 1. 背景与目标

为每个数据源提供一个**监控仪表盘标签**，放在控制台的多标签区域，与 SQL 控制台、表视图标签并列：

- 连接数、运行中查询、CPU、内存、运行时长等运行状态；
- **每秒速率与趋势**：QPS/TPS、流量、连接/运行中查询、内存等最近 300 个样本的折线图；
- **原始状态表**：把驱动拿到的状态键值折叠展示，支持搜索；
- 运行中查询列表（用户 / 库 / 状态 / 等待 / 持续时间 / SQL），可切换「全部会话」；
- 对可见查询执行 **Kill Query**（取消当前查询，不断开连接）；
- 仪表盘是**临时标签**：不写 `connections.json` / `consoles/`，应用退出即丢；
- 一个连接一个仪表盘标签，重复打开只激活已有标签。

明确不做：告警阈值、跨数据源汇总、宿主机指标代理、查询执行计划分析、批量取消/断连。

## 2. 已拍板决策

| 编号 | 决策 |
|---|---|
| 1A | PostgreSQL / MySQL 的 CPU、PostgreSQL 的内存显示「该数据源不支持」，不引入 `/proc` 或宿主机代理 |
| 2A | Kill 只取消当前查询（PG `pg_cancel_backend`、MySQL `KILL QUERY`、CH `KILL QUERY`），保留连接；执行前二次确认 |
| 3A | v1 完整做 PostgreSQL / MySQL / ClickHouse；rqlite / SQLite 做降级面板（无查询列表、无 kill） |
| 4B | v1 做当前值卡片 + 最近 300 个样本的趋势图 + 查询表（原 4A「只做当前值」升级） |

默认交互：

- 入口：侧栏连接行右键「监控」；
- 刷新：标签可见时自动刷新，间隔可选「关闭 / 1s / 2s / 5s / 10s」，默认 5s；切走即停；
  失败按 3s → 6s → 12s → 30s 退避，手动刷新重置；工具条提供手动刷新；
- 页面分「概览 / 进程」两段：概览看卡片、趋势图和原始状态，进程看完整会话表与 Kill；
- 查询列表展示当前账号可见的会话，默认只看运行中，可切全部；能标记「本客户端」的尽量标记；
- 关闭标签、删除连接、修改连接目标、同步刷新时关闭仪表盘并释放监控连接。

## 3. 约束与调研结论

### 3.1 不能复用控制台会话

`engine.Session` 的契约是**同一会话内的 `RunStatement` 串行**：

- `driver/mysql/mysql.go`、`driver/postgres/postgres.go`、`driver/clickhouse/clickhouse.go`
  的 `RunStatement` 都先 `s.mu.Lock()`；
- 一个慢查询正在跑时，监控快照会排在它后面；
- `KILL` 若也走同一会话，会排在受害者之后，永远发不出去。

**结论：仪表盘持有一个专用的 `engine.Session`**，用同一个 `engine.Profile` 独立打开一条连接，
不进入 `sessions` 的 LRU 池，关闭标签时 `Close()`。监控连接自身会出现在服务端查询列表里，
快照按 `pg_backend_pid()` / `CONNECTION_ID()` / 自身 `query_id` 排除。

### 3.2 各数据源能拿到的指标

以目标服务器版本和账号权限为准；可选查询失败时该卡片降级，不影响整页。

| 指标 | PostgreSQL | MySQL | ClickHouse | rqlite | SQLite |
|---|---|---|---|---|---|
| 连接数 | `pg_stat_activity` + `max_connections` | `SHOW GLOBAL STATUS` | `system.metrics` | `/status` 尽力解析 | 无 |
| 运行中查询 | `pg_stat_activity` | `SHOW FULL PROCESSLIST` | `system.processes` | 无 | 仅本连接 |
| CPU | **SQL 不可见** | **SQL 不可见** | `system.asynchronous_metrics`（版本相关） | `/status` 尽力解析 | 无 |
| 内存 | **SQL 不可见** | `sys.memory_global_total`（失败则省略） | `MemoryTracking` + `OSMemory*` | Go runtime 堆（非数据库内存） | 文件/页面统计 |
| Kill | `pg_cancel_backend(pid)` | `KILL QUERY <id>` | `KILL QUERY WHERE query_id=…` | 无 | 无 |
| 附加 | 事务/元组/缓存命中/死锁/临时文件/WAL | QPS/流量/慢查询/InnoDB 命中 | QPS/合并/磁盘 | Raft、队列、goroutine | page_count / journal |

**PG/MySQL 的 CPU 与 PG 的内存没有可靠的 SQL 来源**，这是 1A 的直接原因。不要在 UI 里用
`100 - idle` 之类猜测值冒充真实使用率。

**速率化展示**：`Questions`、`xact_commit`、`Bytes_received` 这类值是累计计数器，不能直接当
瞬时值展示。驱动在 `Metric` 上标记 `Counter`，UI 用相邻样本差值计算每秒速率；计数器回退
（服务器重启/重置）按 0 处理。驱动同时返回 `Raw []KeyValue`，供概览底部折叠表格使用。

### 3.3 测试环境

仓库没有内置真实 PostgreSQL / MySQL / ClickHouse 实例；现有集成测试用环境变量
（`DB_G_PG_*` / `DB_G_MYSQL_*` / `DB_G_CK_*` / `RQLITE_URL`）按需开启。
监控 SQL 的字段差异必须靠真机集成测试验收；CI 覆盖纯映射、降级逻辑与 UI 无头测试。

## 4. 范围

### 4.1 v1 要做

1. `engine` 增加监控契约与 `DriverMeta.Monitor` 标记；快照带 `Raw` 原始状态与 `Metric.Counter`。
2. PostgreSQL 完整实现：连接数、全部/运行中会话、等待事件、Kill、速率与附加指标。
3. MySQL 完整实现：连接数、`SHOW FULL PROCESSLIST`、Kill、内存（best-effort）、速率与附加指标。
4. ClickHouse 完整实现：连接数、运行查询、Kill、内存、CPU（best-effort）、速率与原始指标。
5. rqlite / SQLite 降级面板：能解析多少显示多少，明确标注「不支持」的区块。
6. 新标签类型：打开 / 激活 / 关闭 / 最近使用切换 / 连接清理。
7. 概览 / 进程分段；服务器身份头；卡片；最近 300 个样本的趋势图；可折叠/可搜索的原始状态表。
8. 可配置刷新间隔（关闭 / 1 / 2 / 5 / 10s，默认 5s）、失败退避、手动刷新、错误保留上一帧。
9. 进程表：搜索、排序、仅运行中/全部会话切换、完整 SQL 预览、本客户端弱化、Kill 二次确认。
10. 国际化文案（en 源 + zh-Hans）、日志 tag `monitor`、无头测试。

### 4.2 v1 明确不做

- 告警阈值、监控数据落盘、导出监控快照；
- 批量取消查询、终止会话/断开连接；
- 一次性打开多个同连接仪表盘（一个连接一个）；
- 宿主机代理、扩展安装、`/proc` 读取；
- 后台常驻轮询（标签不可见不轮询）；
- 超过 300 个样本的长历史、跨数据源汇总；
- 对未知版本做复杂的特性探测矩阵：首版用「查询失败即降级」，仅 PG `wait_event` 缺失做一次回退。

## 5. engine 契约

新增 `engine/monitor.go`：

```go
// Monitorer 是可选能力接口：由监控标签专用会话实现。
// 实现必须只使用本会话自己的连接，不得与其他调用方共享串行锁。
type Monitorer interface {
    MonitorSnapshot(ctx context.Context) (*MonitorSnapshot, error)
}

// QueryKiller 是可选能力接口：取消一条服务端可见的查询。
type QueryKiller interface {
    KillQuery(ctx context.Context, id string) error
}

type ConnStat struct {
    Total  int // 当前连接数
    Active int // 正在执行查询的连接数
    Max    int // 上限；0 = 未知/无限制
}

type CPUStat struct {
    Percent float64 // 0–100；未知为 0
    Load1   float64 // 可选：1 分钟负载
    HasLoad bool
}

type MemStat struct {
    Used   int64  // 字节
    Total  int64  // 字节；0 = 未知
    Source string // "server" | "os" | "process" | "file"；仅用于解释口径
}

type QueryStat struct {
    ID         string // 驱动内稳定句柄，仅用于 KillQuery；不展示
    PID        string // 服务端进程/连接 id，展示用
    User       string
    Database   string
    Client     string
    State      string
    Command    string // MySQL：Command；其他驱动可空
    Wait       string // PG：wait_event_type:wait_event；其他驱动可空
    SQL        string
    StartedAt  time.Time
    Elapsed    time.Duration
    Running    bool    // 当前是否在执行（UI「仅运行中」筛选用）
    CPUPct     float64 // 0 = 未知
    MemBytes   int64   // 0 = 未知
    Own        bool    // 来自本客户端（best-effort）
    Killable   bool    // 当前账号有权限且驱动支持
}

// Metric 是数据源专有的附加指标。Key 是稳定键，UI 能识别就本地化，否则原样展示 Label。
type Metric struct {
    Key     string
    Label   string
    Value   float64
    Text    string
    Unit    string // "count" | "bytes" | "seconds" | "percent" | "text"
    Counter bool   // true = 累计计数器，UI 用相邻样本差值算速率
}

// KeyValue 是原始状态表的一行，展示服务器返回的键值原文。
type KeyValue struct {
    Name  string
    Value string
}

type MonitorSnapshot struct {
    CapturedAt   time.Time
    Version      string
    Uptime       *time.Duration
    Connections  *ConnStat
    CPU          *CPUStat
    Memory       *MemStat
    Queries      []QueryStat
    Extra        []Metric
    Raw          []KeyValue // 原始状态/计数；概览底部折叠表，搜索由 UI 做
    Warnings     []string   // 诊断用原文（驱动/服务器返回），UI 折叠显示
    QueriesTruncated bool    // 超过行数上限，只返回了前 N 条
}
```

`DriverMeta` 增加：

```go
Monitor bool // 是否有监控仪表盘入口（不需要先建连即可判断）
```

**`Metric.Key` 约定**（驱动与 UI 的稳定契约）：

- MySQL：`queries`（`Queries`，没有则 `Questions`）、`bytes_received`、`bytes_sent`、
  `com_select/insert/update/delete`、`slow_queries`、`innodb_read_requests`、`innodb_reads`；
  全部为 `Counter`。UI 派生 `qps = rate(queries)`、流量 = `rate(bytes_*)`。
- PostgreSQL：`xact_commit`、`xact_rollback`、`tup_inserted/updated/deleted/fetched/returned`、
  `blks_hit`、`blks_read`、`deadlocks`、`temp_files`、`wal_bytes`；全部为 `Counter`。
  UI 派生 `tps = rate(xact_commit) + rate(xact_rollback)`、缓存命中率用原始计数器比例。
- ClickHouse：`memory_tracking`、`tcp_connections`、`query_running` 为仪表；
  `queries` 等能拿到的累计项标 `Counter`，拿不到就省略。
- 未知 Key：UI 原样展示 `Metric.Label` 与 `Value`，不画趋势。

标记：PostgreSQL / MySQL / ClickHouse / rqlite / SQLite 均为 `true`；前三个实现
`QueryKiller`，后两个不实现。

**为什么用 `DriverMeta.Monitor` 而不是 `Capabilities` 位**：侧栏要在**未建连**时决定是否显示
「监控」入口，而 `Capabilities` 必须打开会话才能读到。Kill 权限是运行期信息，放在快照的
`QueryStat.Killable`；UI 在入口出现后仍通过 `Monitorer` / `QueryKiller` 断言实际实现。

`engine/monitor_test.go` 覆盖：元数据标记、快照零值语义、Kill id 解析函数的边界
（如果 id 解析放在 engine 辅助函数里）。

## 6. 驱动实现

每个驱动增加 `driver/<kind>/monitor.go`。监控 SQL 必须是**只读**且带 `LIMIT`；
Kill 语句只拼接经过校验的 id，不拼接 SQL 文本。

### 6.1 PostgreSQL

快照：

```sql
SELECT
  count(*) AS total,
  count(*) FILTER (WHERE state = 'active') AS active,
  current_setting('max_connections')::int AS max_conns,
  extract(epoch FROM (now() - pg_postmaster_start_time()))::bigint AS uptime_s
FROM pg_stat_activity
WHERE pid <> pg_backend_pid();
```

查询列表：

```sql
SELECT pid, usename, datname,
       coalesce(host(client_addr), 'local') AS client,
       application_name,
       state,
       coalesce(nullif(wait_event_type, '') || ':' || wait_event, wait_event_type, '') AS wait,
       coalesce(query_start, xact_start, backend_start) AS started,
       extract(epoch FROM (now() - coalesce(query_start, xact_start, backend_start))) AS elapsed_s,
       query
FROM pg_stat_activity
WHERE pid <> pg_backend_pid()
ORDER BY elapsed_s DESC NULLS LAST
LIMIT 501;
```

- 连接数卡片：total / active / max。
- CPU、内存不返回，UI 显示「不支持」。
- 会话表：默认 UI 只看 `state = 'active'`；可切「全部会话」查看 idle / idle in transaction。
  `Running = state = 'active'`，`Wait` 取 `wait_event_type:wait_event`；`Killable` 只在 `Running` 时为 true。
- PG < 9.6 没有 `wait_event*` 列：首次遇到「列不存在」时回退到
  `CASE WHEN waiting THEN 'Lock' ELSE '' END AS wait` 的旧 SQL，并记住回退版本。
- Extra（`Counter=true` 的加 *）：事务提交/回滚*（`pg_stat_database`）、元组读写*、
  缓存命中率（`blks_hit / (blks_hit + blks_read)`）、死锁*、临时文件*、WAL 字节*、
  当前库大小、连接上限。
- Raw：`pg_settings` 选出的关键配置 + `pg_stat_database` 当前库行；UI 折叠展示。
- Own：构造 DSN 时若用户未指定 `application_name`，补 `application_name=db-g`；
  快照里 `application_name = 'db-g'` 标记。用户自带 DSN 时不强行改写，Own 保持 false。
- Kill：

```sql
SELECT pg_cancel_backend(pid)
FROM pg_stat_activity
WHERE pid = $1
  AND query_start = to_timestamp($2::double precision / 1000000)
```

`ID` 编码为 `"<pid>@<query_start unix micros>"`；先校验 `pid > 0`、时间非零。
即使查询已结束或已换新查询，条件不匹配时返回 0 行，UI 提示「查询已结束」而不是误杀。
需要 `pg_signal_backend` 或超级用户权限；无权限时报服务器原文。

### 6.2 MySQL

快照：

```sql
SHOW GLOBAL STATUS; -- 取 Threads_connected / Threads_running / Uptime / Questions
SELECT @@max_connections;
```

查询列表：

```sql
SHOW FULL PROCESSLIST;
SELECT CONNECTION_ID(); -- 监控连接自己的 id，结果里剔除
```

- 连接数：`Threads_connected` / `Threads_running`；Uptime 转 duration。
- 会话表：`SHOW FULL PROCESSLIST` 一次拿全部会话（`FULL` 防止 `Info` 截断）；
  `Running = Command <> 'Sleep' && INFO IS NOT NULL`；`Command` 原样展示。
  结果里剔除 `CONNECTION_ID()` 自身，再按 `TIME DESC` 排序并截断到 500。
- 内存（best-effort）：

```sql
SELECT total_allocated FROM sys.memory_global_total;
```

  失败则再试 `performance_schema.memory_summary_global_by_event_name` 的
  `SUM(CURRENT_NUMBER_OF_BYTES_USED)`；两者都失败就省略内存卡片并记录 warning。
- CPU 不返回。
- Extra（`Counter=true` 的加 *）：`Queries/Questions`*、`Bytes_received/sent`*、`Com_select/insert/update/delete`*、
  `Slow_queries`*、`Innodb_buffer_pool_read_requests/reads`*、`Threads_connected/running`。
- Raw：完整 `SHOW GLOBAL STATUS` 键值 + 关键 `SHOW GLOBAL VARIABLES`（`version`、`max_connections`）。
- Own（best-effort）：连接参数未指定 `connectionAttributes` 时补
  `program_name:db-g`；快照额外查一次：

```sql
SELECT PROCESSLIST_ID
FROM performance_schema.session_connect_attrs
WHERE ATTR_NAME = 'program_name' AND ATTR_VALUE = 'db-g';
```

  查询失败就忽略，Own 全部 false。不要把这个查询拼进主查询，避免 performance_schema
  关闭/权限不足时整页失败。
- Kill：`ID` 必须是纯数字，`KILL QUERY <id>`。MySQL 的语义是取消该连接上当前语句；
  同一连接在两帧之间开始新语句存在理论竞态，确认弹窗展示 SQL 片段，刷新后旧行消失。
- 无 `PROCESS` / `CONNECTION_ADMIN` 权限时，只能看到自己的连接；这是服务器行为，原样呈现。

### 6.3 ClickHouse

快照：

```sql
SELECT metric, value
FROM system.metrics
WHERE metric IN (
  'Query', 'TCPConnection', 'HTTPConnection', 'MySQLConnection',
  'PostgreSQLConnection', 'InterserverConnection', 'MemoryTracking'
);

SELECT metric, value
FROM system.asynchronous_metrics
WHERE metric IN (
  'OSMemoryTotal', 'OSMemoryAvailable', 'OSMemoryFree',
  'OSUserTimeNormalized', 'OSSystemTimeNormalized',
  'OSIdleTimeNormalized', 'OSIOWaitTimeNormalized',
  'LoadAverage1'
);
```

- 连接数：`TCPConnection + HTTPConnection + MySQLConnection + PostgreSQLConnection + InterserverConnection`；
  active：`Query`。
- 内存：`MemoryTracking` 作为已用；`OSMemoryTotal - OSMemoryAvailable` 作为宿主机已用（如果拿得到）。
- CPU：优先 `OSUserTimeNormalized + OSSystemTimeNormalized`（百分比，直接展示）；
  没有则用 `LoadAverage1` 显示负载，不冒充 CPU 百分比。真机验收时按目标版本校准。
- 查询列表：

```sql
SELECT query_id, user, address, current_database, elapsed,
       memory_usage, query_start_time, client_name, query
FROM system.processes
WHERE is_initial_query
  AND query_id != '<本监控查询的 query_id>'
ORDER BY elapsed DESC
LIMIT 501;
```

  监控查询通过 `SETTINGS query_id = 'dbg-monitor-...'` 固定 id，并从列表排除；
  若服务器不支持该写法，退化为按 `query_id <> ''` 过滤。截断到 500。
- Extra（`Counter=true` 的加 *）：`Query`、连接数、`MemoryTracking`、`OSMemory*`、CPU/负载；
  `system.metrics` / `system.asynchronous_metrics` 的原始键值同时放进 `Raw`。
- Own：**v1 不标记**。`client_name` / `client_version` 由 clickhouse-go 固定写入
  （`ClientInfo` 不在 DSN 里暴露），无法可靠区分 db-g 与其他 clickhouse-go 客户端；
  不为了标记去改驱动全局握手。监控连接自身仍通过固定 `query_id` 排除。
- Kill：

```sql
KILL QUERY WHERE query_id = '<id>' SYNC
```

  id 只允许 `[A-Za-z0-9_-]{1,128}`，否则拒绝；不把原 SQL 拼进 kill 语句。

### 6.4 rqlite（降级）

- `remote.client.Status(ctx)` 取 `/status` 的原始 JSON，按官方 schema 尽力解析；
- 能拿到就展示：节点/Raft 状态、读/写队列、goroutine 数、Go heap、存储大小；
- 不提供查询列表与 Kill，不提供连接数/CPU；
- 解析不到的字段直接跳过，不报错；`/status` 失败才算快照失败。

### 6.5 SQLite（降级）

- 文件大小（`os.Stat`）；
- `PRAGMA page_count` / `page_size` / `freelist_count` / `journal_mode`；
- 不提供连接数、运行查询、Kill；
- 面板标题写明「本地 SQLite 没有服务端监控」，避免用户误以为功能坏了。

## 7. 监控会话生命周期

```go
type monitorSample struct {
    At         time.Time
    Values     map[string]float64 // 计数器/仪表原始值，用于速率与图表
    ConnTotal  int
    ConnActive int
}

type monitorPage int // overview / processes

type monitorTab struct {
    connID    string
    profile   app.ConnProfile
    session   engine.Session // 专用监控连接；独立于 sessions LRU
    opening   bool
    openErr   string

    snap      *engine.MonitorSnapshot
    samples   []monitorSample // 最近 300 个；速率与趋势图共用
    loading   bool
    err       string
    seq       uint64 // 请求轮次，旧结果作废
    nextAt    time.Time
    interval  time.Duration // 0 = 关闭自动刷新；可选 1/2/5/10s
    failures  int           // 连续失败次数，用于退避

    page          monitorPage
    sel           int
    runningOnly   bool
    rawFilter     string
    processFilter string
}
```

- 打开标签：创建 `monitorTab`，后台 `engine.Open(engineProfile(p))` + `sess.Open(ctx 5s)`，
  再断言 `Monitorer`；完成后 `win.Update` 装回。打开失败可重试，不弹顶栏，使用页内错误。
- **不走 `connectAsync`**：仪表盘不建普通会话、不预载对象树；侧栏圆点仍只表示控制台会话状态，
  页面内单独显示监控连接状态。
- 标签不可见时不轮询；再次激活且数据超过当前间隔就立即拉一帧。
- 刷新间隔：`0`（关闭）/ 1 / 2 / 5 / 10 秒，默认 5 秒；改动只影响本标签，不落盘。
  关闭只停自动轮询；首次打开和手动刷新仍会拉一帧。
- 失败退避：连续失败按 3s → 6s → 12s → 30s 增长；手动刷新或成功一次后重置。
  自动刷新失败不会每次 tick 都新建监控连接。
- 每次快照 `context.WithTimeout(ctx, 5*time.Second)`；同一标签同时最多一个 in-flight 请求。
- `samples` 最多保留 300 个；每次成功快照追加，超出丢弃最旧的。
- `closeMonitorTab`：`seq++`、取消在途 context、`session.Close()`，从 `MonitorTabs` / `MonitorOrder` 移除。
- 连接删除、目标变更、同步刷新、主动断开：调用 `closeMonitorsOf(connID)`；
  与现有 `closeViewersOf` / `closeSession` 同一批清理点。
- LRU 淘汰普通会话**不影响**监控会话；监控会话不占 `maxOpenSessions` 名额。

## 8. UI 设计

### 8.1 活动标签模型

当前标签只有控制台 / 表视图两种（`ActiveConsole` / `ActiveViewer`）。v1 不重写整个标签系统，
只把「当前活动的是哪一类」收敛成谓词，避免第三套平行分支继续扩散：

```go
type tabKind int

const (
    tabConsole tabKind = iota
    tabViewer
    tabMonitor
)

func (a *root) activeTabKind() tabKind // monitor > viewer > console
func (a *root) monitorActive() bool
func (a *root) activeTabKey() string   // consoleID / "vw:<id>" / "mon:<connID>"
```

所有原来写 `a.viewerActive()` 的「控制台专属动作」判断改成 `a.activeTabKind() == tabConsole`，
至少覆盖：标题栏错误/外部文件提示、快捷键作用域、执行/格式化/AI 入口、结果区工具栏。
`activateConsole` / `activateViewer` 进入前先 `leaveMonitor()`；`activateMonitor` 进入前先
`leaveViewer()` 并把控制台网格指针存回 `ConsoleGrid`。

### 8.2 标签行与面板

- 标签位置：控制台之后、表视图之后（`MonitorOrder` 单独维护顺序）。
- 外观：`iconActivity` + 连接名；Tooltip「监控 · 数据源名」；激活样式复用控制台标签。
- 右键菜单：`刷新`、`关闭`；没有重命名/拖拽，与表视图一致。
- 左右布局的标签面板增加对应行（图标 + 连接名），搜索过滤复用 `tabMatchesFilter`。
- `Ctrl+Tab` 的 MRU 使用 `mon:<connID>`，与 `c:` / `vw:` 并列。
- 关闭激活的监控标签：`ActiveMonitor=""`，内容回到原控制台；原控制台不存在则空态。

### 8.3 内容区

```
┌ 标签：控制台A │ 控制台B │ ▦ users │ ◉ 监控 · 生产库                       ┐
├ 身份头：[PG 图标] 生产库  PostgreSQL 16.2      [5s ▾]  ⟳ 刷新   × 关闭    ┤
├ 分段：〔概览｜进程〕                                                      ┤
│                                                                            │
│ 概览：                                                                     │
│ ┌ QPS 128 ┬ 连接 12 / 100 ┬ 运行中 3 ┬ 缓存命中 99.2% ┬ 内存 — ┐          │
│ └ 流量 1.2 MB/s ┴ 慢查询 4 ┴ 死锁 0 ┴ 运行时长 3d ┘                      │
│ ┌ 吞吐趋势 ─────────────┐ ┌ 连接/运行中 ────────────┐                    │
│ │  ／＼   ／＼            │ │  ── 12  ── 3            │                    │
│ └───────────────────────┘ └────────────────────────┘                    │
│ ▸ 原始状态 (628)   搜索…                                                  │
│                                                                            │
│ 进程：                                                                     │
│ [搜索…]  [仅运行中 ✓]  共 3 条 / 500+          [终止选中查询]              │
│ PID  用户   库     状态   等待    持续     来源        SQL                 │
│ 8421 app    order  active ClientIO 12.4s  10.0.0.5  SELECT …              │
└ 页脚：只显示前 500 条 / 警告                                              ┘
```

- 内容区整体替换编辑器 + 结果分屏；`connBar` 保留但隐藏只对控制台生效的按钮。
- 身份头：`connKindIcon` + 连接名 + `Version`（无版本时省略）；不新增品牌图。
- 卡片使用 `Text` + `TextMuted` + `Theme.Accent`；`nil` 指标显示 `—` + Tooltip「该数据源不提供」。
- 趋势图用 mygo `ui/chart`（无新依赖）：最多 4 张、2×2 折线卡，数据来自 `samples`（最多 300）；
  共享一个选中索引，悬停/方向键在同一个时间点画竖线与提示框。
  少于 2 个样本时显示「采集中…」，不画假线；图表高度固定，避免页面跳动。
- 原始状态：折叠面板 + 搜索框；`Raw` 按名称排序，值单行，Tooltip 看全文。
- 进程表优先用 mygo `ui.Table`（虚拟化 + 列排序）；顶部搜索框过滤所有列；
  「仅运行中」默认开启，用 `QueryStat.Running` 过滤；`Own` 行弱化并加「本客户端」标记。
- SQL 列单行截断；点击/右键「查看完整 SQL」打开只读弹窗，可复制；不把 SQL 写入日志。
- 空态：无会话 → 「当前没有运行中的会话」；未连接 → 「连接中… / 重试」；
  rqlite/SQLite → 显示可用卡片 + 「该数据源不支持会话列表」。
- 错误：快照失败时保留上一帧数据并置灰，顶部显示 Danger 横幅 + 「重试」；
  Kill 失败用 `toastError`，内容用服务器原文，不二次包装。

### 8.4 刷新与 Kill 流程

```mermaid
flowchart TD
    A[监控标签可见] --> B{自动刷新已关闭?}
    B -- 是 --> D[等待手动刷新]
    B -- 否 --> C{到达 nextAt?}
    C -- 否 --> D2[排帧到 nextAt]
    C -- 是 --> E[后台 Snapshot 5s 超时]
    E --> F{成功?}
    F -- 是 --> G[替换快照 追加样本 重置失败计数]
    F -- 否 --> H[保留旧数据 标灰 失败计数+1]
    H --> I[退避 3s/6s/12s/30s]
    G --> J[按当前间隔排下一帧]
    I --> J
```

Kill 流程：

1. 选中行或右键「终止查询」→ 打开确认弹窗；
2. 弹窗展示 PID、用户、库、持续时间和 SQL 摘要；
3. 确认后后台 `KillQuery(ctx, id)`，5s 超时；
4. 成功：立即刷新快照，`toast` 提示已发送取消；
5. 失败/目标已结束：显示服务器原文，刷新快照；
6. 每次 Kill 都要求确认；批量取消/终止会话不在 v1。

### 8.5 键盘

| 键 | 监控标签内行为 |
|---|---|
| `F5` / `Ctrl+R` | 手动刷新（若键位表已有动作则复用，不新抢键） |
| `Ctrl+Tab` | 最近标签切换（含监控标签） |
| `Ctrl+P` | 命令面板可搜到已打开的监控标签 |
| 执行 / 保存 / 格式化 / AI / 复制单元格 | 不生效；注意先判作用域再消费键 |

## 9. 状态与数据流

- 所有 UI 状态读写只在主线程；`Snapshot` / `KillQuery` 在后台协程，结果用
  `win.Update(func(){…})` 回投。
- headless 测试（`a.win == nil`）同步执行，保证可断言。
- `seq` 在每次打开/刷新/关闭时递增；回调只在 `seq` 匹配且标签仍存在时生效。
- 快照是不可变值：UI 只替换整块 `t.snap`，不做字段级并发写。
- 每次成功快照追加 `monitorSample`：`At`、`Extra` 里所有数值（计数器与仪表都保留原始值）、
  `Connections.Total/Active`；最多 300 个，超出丢最旧。
- 速率只在渲染时计算，不写回快照：
  `rate = (curr[key] - prev[key]) / (curr.At - prev.At)`；`dt <= 0` 或差值 < 0（计数器重置）→ 0。
  `Metric.Counter=false` 的仪表值直接展示，不做差值。
- 轮询截止时间 `nextAt` 存在标签上；`c.After` 只在可见、未关闭自动刷新且没有 in-flight 时排下一次。
- 连接打开失败同样进入退避：不要每帧重试 `engine.Open`。

## 10. 持久化

不落盘：

- 仪表盘标签、快照、样本环、刷新间隔、选中行、筛选条件全部在内存；
- 不写 `connections.json`、`consoles/`、`meta/`；
- 不记录监控历史，不缓存查询文本。

## 11. 日志

新增 tag `monitor`：

- `open` / `close`：连接 id、名称、耗时、错误；
- `snapshot` 失败：连接 id、驱动 kind、错误原文（不含 SQL、密码、DSN）；
- `kill`：连接 id、目标 id（驱动句柄，不记录被终止 SQL）、结果；
- 不记录查询正文、用户输入、密码。

## 12. 国际化

`locales/en.json` 先补，`zh-Hans.json` 同步。预计约 55 个 key，至少覆盖：

- 入口与标签：`monitorMenuOpen`、`monitorTabTooltip`、`monitorTabTitle`；
- 工具条：`monitorRefresh`、`monitorAutoRefresh`、`monitorIntervalOff`、`monitorIntervalSeconds`、
  `monitorLastUpdated`、`monitorClose`、`monitorOverview`、`monitorProcesses`；
- 卡片：`monitorQPS`、`monitorTPS`、`monitorConnections`、`monitorRunningQueries`、`monitorCPU`、
  `monitorMemory`、`monitorCacheHit`、`monitorTrafficIn`、`monitorTrafficOut`、`monitorSlowQueries`、
  `monitorDeadlocks`、`monitorTempFiles`、`monitorWALRate`、`monitorUptime`、`monitorVersion`、
  `monitorUnsupported`、`monitorMemorySourceServer`、`monitorMemorySourceOS`、
  `monitorMemorySourceProcess`、`monitorMemorySourceFile`；
- 图表/原始状态：`monitorChartThroughput`、`monitorChartSessions`、`monitorChartMemory`、
  `monitorChartCollecting`、`monitorRawStatus`、`monitorRawSearch`、`monitorRawEmpty`；
- 进程表：`monitorPID`、`monitorUser`、`monitorDatabase`、`monitorState`、`monitorWait`、
  `monitorCommand`、`monitorElapsed`、`monitorClient`、`monitorSQL`、`monitorOwn`、
  `monitorNoQueries`、`monitorRunningOnly`、`monitorAllSessions`、`monitorTruncated`、
  `monitorViewSQL`、`monitorCopySQL`；
- Kill：`monitorKill`、`monitorKillSelected`、`monitorKillConfirmTitle`、`monitorKillConfirmBody`、
  `monitorKillSent`、`monitorAlreadyFinished`；
- 状态：`monitorConnecting`、`monitorConnectFailed`、`monitorSnapshotFailed`、`monitorRetry`、
  `monitorLocalOnly`、`monitorWarnings`。

`Metric.Label` / `Warnings` 是服务器或驱动原文（数据），不翻译；已知 `Metric.Key`
（如 `qps`、`cache_hit`、`transactions`、`deadlocks`）由 UI 映射到 catalog。

## 13. 影响面

| 文件 | 改动 |
|---|---|
| `engine/monitor.go`（新） | 快照/查询/Kill 类型与接口（含 `Raw`、`Counter`、`Wait/Command/Running`） |
| `engine/meta.go` | `DriverMeta.Monitor` |
| `driver/{postgres,mysql,clickhouse,rqlite,sqlite}/monitor.go`（新） | 各驱动实现与原始状态/计数器 |
| `driver/{postgres,mysql,clickhouse}` 连接参数 | `application_name` / `connectionAttributes` best-effort |
| `ui/consolestate.go` | `MonitorTabs` / `MonitorOrder` / `ActiveMonitor` |
| `ui/monitor.go`（新） | 标签状态、轮询/退避、概览/进程、Kill 弹窗 |
| `ui/monitor_metrics.go`（新） | 样本环、速率计算、卡片/图表格式化（纯函数，可单测） |
| `ui/monitor_charts.go`（新） | mygo `ui/chart` 折线图 |
| `ui/{root,tabs,shortcuts,deferred,grid,titlebar,sync_settings,sidebar,run}.go` | 第三标签类型接入与清理 |
| `ui/icons_gen.go` 生成链 | 在 `tools/lucideicons/main.mjs` 加 `activity` / `gauge` 等 |
| `locales/{en,zh-Hans}.json` + `catalog_gen.go` | 文案 |
| `Guide.md` / `Readme.md` / `Roadmap.md` | 功能说明与路线图状态 |
| 测试 | `engine` 单测、驱动映射/集成测试、`ui` 无头测试 |

## 14. 测试与验收

### 14.1 engine / 驱动

- `DriverMeta.Monitor` 注册测试：五个数据源都为 true；未链接驱动时 `Meta` 不可见。
- 快照映射纯函数：给模拟的服务端行，验证连接数、duration、Own、Killable、`Running/Wait/Command`、
  `Raw`、截断标志。
- PostgreSQL / MySQL / ClickHouse：环境变量门控的集成测试，至少验证：
  - 快照不报错且返回自身监控连接之外的查询；
  - MySQL 快照不包含监控连接自己的 `CONNECTION_ID()`；
  - 启动一个 `pg_sleep` / `SLEEP()` / `sleep()` 长查询，快照能看见；
  - `KillQuery` 后长查询在超时内结束；
  - 无权限账号下快照仍成功，Kill 返回服务器错误。
- 速率函数：相邻样本差值、`dt <= 0`、计数器回退（差值 < 0）都返回 0；仪表值不做差值。
- rqlite：用现有 fake `/status` 节点测试字段解析与缺字段降级。
- MySQL `KILL QUERY` id 必须拒绝非数字；CH query_id 必须拒绝非法字符。

### 14.2 UI 无头测试

- 右键连接 →「监控」→ 出现新标签，内容区显示身份头、卡片与空会话表。
- 快照回调：有效数据渲染 PID/用户/SQL；`nil` 指标显示「不支持」；`Raw` 折叠表可搜索。
- 概览/进程分段切换；「仅运行中」默认过滤 `Running=false`，关闭后显示全部。
- 趋势图：0/1 个样本显示「采集中…」；≥2 个样本渲染折线，不 panic。
- 刷新间隔：切到关闭后不再排帧；失败退避序列 3/6/12/30；手动刷新重置。
- 进程表：搜索、排序、完整 SQL 弹窗、复制；`Own` 行弱化。
- Kill：选中行 → 工具条按钮可用 → 弹窗确认 → 调用 fake killer → 刷新；取消不调用。
- 关闭标签 / 删除连接 / 修改目标：监控会话 `Close` 被调用，标签消失。
- 第三标签类型不吞控制台快捷键：监控标签里按 `Ctrl+Enter` 不执行 SQL；
  切回控制台后 `Ctrl+Enter` 正常。
- `Ctrl+Tab` 在控制台、表视图、监控标签之间轮转。

### 14.3 命令

```bash
make ci
make test
# 真机（可选）
DB_G_PG_HOST=… go test ./driver/postgres -run Monitor -v
DB_G_MYSQL_HOST=… go test ./driver/mysql -run Monitor -v
DB_G_CK_HOST=… go test ./driver/clickhouse -run Monitor -v
```

## 15. 成本与阶段

| 阶段 | 内容 | 估算 |
|---|---|---|
| 1 | `engine` 契约 + `DriverMeta.Monitor` + `Raw/Counter` + 测试骨架 | 0.5 人日 |
| 2 | PostgreSQL 实现 + 会话/等待/原始状态 + 真机集成测试 | 1–1.25 人日 |
| 3 | MySQL 实现 + `SHOW FULL PROCESSLIST`/自身排除 + 真机集成测试 | 0.75–1 人日 |
| 4 | ClickHouse 实现 + 原始指标 + 真机集成测试 | 0.75 人日 |
| 5 | UI 第三标签类型 + 身份头 + 概览/进程 + 进程表 UX | 2–2.5 人日 |
| 6 | 速率/样本环/趋势图（mygo `ui/chart`） | 1–1.5 人日 |
| 7 | rqlite / SQLite 降级面板 | 0.5–1 人日 |
| 8 | i18n、日志、文档、`make ci` / `make test` 收尾 | 0.5 人日 |

总计约 **8–10 人日**，约 2800–3500 行含测试。趋势图比原计划多 1–1.5 人日；
批量取消/终止会话延后，不在此估算内。

## 16. 风险

1. **真机字段差异**：PG/MySQL/CH 版本不同，`wait_event`、`system.asynchronous_metrics` 的 CPU 指标、
   MySQL `sys.memory_global_total`、`performance_schema.session_connect_attrs` 都可能缺失。
   对策：每块可选查询独立 best-effort，失败只降级该卡片；PG `wait_event` 做一次旧 SQL 回退。
2. **权限差异**：非 `pg_monitor` / `PROCESS` / `KILL QUERY` 账号只能看到部分或无法 Kill。
   对策：`Killable` 按行/权限返回，失败展示服务器原文。
3. **Kill 误杀竞态**：MySQL 按连接 id 取消当前语句；两帧之间换语句可能取消新语句。
   对策：确认弹窗展示 SQL 摘要；PG 用 `pid + query_start` 条件；CH 用唯一 `query_id`。
4. **第三标签类型的遗漏点**：历史上的快捷键抢键问题说明标签判断容易漏。
   对策：先收敛 `activeTabKind()`，用无头测试覆盖控制台/表视图/监控三种状态下的快捷键与关闭路径。
5. **连接数翻倍**：监控会话是额外连接；PG `max_connections` 紧张时可能打不开。
   对策：页内明确错误、可重试、失败退避；关闭标签立即释放；不后台常驻。
6. **速率误判**：计数器重置/样本时间倒退会产生负速率或尖峰。
   对策：`dt <= 0` 与负差值都归零；图表只画有效样本。
7. **图表开销**：300 个样本 × 多序列在每帧重建可能浪费；必要时用 `chart.MinMax` 降采样。
   对策：只在样本变化时重建图表元素；固定高度；少于 2 个样本不画。

## 17. 验收标准

- 侧栏右键任一支持的数据源能打开监控标签；同一连接重复打开只激活。
- PostgreSQL / MySQL / ClickHouse：能看到连接数、会话、等待、Kill 生效；QPS/TPS 等计数器以速率展示；
  能显示的支持 CPU/内存，不支持的显示「不支持」而不是假数据。
- 概览有身份头、卡片、至少 2 张趋势图、可搜索的原始状态表；进程有搜索、排序、仅运行中切换、
  完整 SQL 预览与本客户端标记。
- MySQL 快照不包含监控连接自身；PostgreSQL/ClickHouse 同样排除自身。
- rqlite / SQLite：打开后显示可用指标，并明确标注不支持的区块，不报错、不空白。
- 标签不可见时不轮询；关闭标签/删除连接后监控连接关闭；刷新间隔可关闭，失败退避。
- 无头测试与 `make ci` / `make test` 全绿；真机集成测试按环境变量可跑。
