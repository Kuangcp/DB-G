# P7 启动健康检查与诊断设计

日期：2026-12-04
状态：已实现（见 §10 落地核对）
关联：`Roadmap.md` P7、`Guide.md` §12 设置、`app/log.go`、`ui/settings.go`

## 1. 目标

P7 只补「启动期」与「错误诊断」，不做新的数据源能力：

1. **本地健康检查**：启动时（以及设置页随时）检查配置目录、日志、连接库、密钥、外部
   SQL 文件、结果预算这些「坏了就难查」的地方，问题集中展示、可复制。
2. **连接可用性探测**：可选、后台、不建立会话；只做 TCP 可达 / 本地文件存在性检查，
   失败以「徽标降级 + 工具提示」呈现，不弹窗、不阻断启动。
3. **错误归类与诊断行**：超时 / 认证 / 网络 / 语法 / 权限 / 未知六类；一键复制脱敏诊断行。
4. **最近错误面板**：从当前日志文件尾部读 `WARN/ERROR` 行，设置页里直接看、复制、定位。
5. **结果集内存策略复查**：给出结论并写进文档。

## 2. 非目标

- 不改变「启动不连数据源」的约定：探测只做 TCP/文件检查，不握手、不认证、不装会话。
- 不做持续健康监控/轮询；探测只在启动（可关）和手动点击时发生。
- 不把探测失败当成「打开失败」：侧栏圆点仍只表示会话状态，探测结果只进 Tooltip 与设置页。
- 不引入外部监控依赖；全部本地文件与 `net.Dial`。

## 3. 本地健康检查

`app/health.go`：

```go
type HealthState uint8 // OK / Warn / Fail

type HealthItem struct {
    Key    string // 稳定 id（配置目录/日志/连接库/密钥/外部文件/结果预算）
    Label  string // 已本地化的短标签
    State  HealthState
    Detail string
}

type HealthReport struct {
    CheckedAt time.Time
    Items     []HealthItem
}

func RunHealthChecks(storePath, logPath string) HealthReport
func (r HealthReport) OK() bool          // 没有 Fail
func (r HealthReport) Text() string      // 可复制的多行报告（含版本/时间/平台）
```

检查项：

| 项 | 判定 |
|---|---|
| 配置目录 | 能建临时文件并删除；失败 → Fail |
| 日志 | 当前日志文件存在且可追加；目录不可写 → Fail |
| 连接库 | `LoadStore` 的 `Warning()` 非空 → Warn；连接/文件夹/控制台计数进 Detail |
| 密钥 | `secret.key` 不存在 → OK（无加密档）；大小 ≠ 32 → Fail；权限宽于 0600 → Warn |
| 外部 SQL 文件 | 已绑定但磁盘不存在的外部控制台数量 > 0 → Warn |
| 结果预算 | `results.json` 加载有警告 → Warn；否则 OK，Detail 写实际 MB/页大小 |

启动时在 `main.go` 里跑一次，只写日志（非 OK 项 `LogWarn`），不弹窗；设置页「重新检查」
重新跑。检查是纯文件操作，测试用 `t.TempDir()`。

## 4. 连接可用性探测

`app/probe.go`：

```go
type ProbeResult struct {
    OK      bool
    Latency time.Duration
    Err     string // 已脱敏单行
    At      time.Time
}

func ProbeConn(ctx context.Context, p ConnProfile) ProbeResult
```

- `sqlite`：`os.Stat(p.Path)`，空路径/不存在 → 失败。
- 其它：`net.Dialer.DialContext("tcp", host:port)`；端口为 0 时取
  `engine.Meta(kind).DefaultPort`。超时由调用方 `context.WithTimeout`（2s）控制。
- 错误经 `RedactDSN` 脱敏后单行化；日志只记 kind/name/耗时/ok。

### 4.1 启动探测（可关）

`app/healthprefs.go` 持久化 `health.json`：

```go
type HealthPrefs struct {
    ProbeOnStartup bool `json:"probeOnStartup"` // 默认 false
    ProbeCount     int  `json:"probeCount"`     // 默认 3，范围 1..10
}
```

`main.go` 在窗口就绪后：若开启，按 `LastUsedAt` 倒序取最多 `ProbeCount` 个连接，
后台顺序探测（同一时刻最多一个），结果写进 `ui` 的内存 map 并记日志。失败只体现为
侧栏 Tooltip：「探测失败：connection refused」。

### 4.2 手动探测

设置 → 调试 → 健康检查：每个连接一行（名称 + 最近结果 + 「探测」），另有「全部探测」。
探测在后台跑，完成后回投 UI 行；不建立会话、不刷新对象树。

## 5. 错误归类与诊断行

`app/diagnostic.go`：

```go
type ErrorClass string // timeout / auth / network / syntax / permission / unknown

func ClassifyError(err error) ErrorClass
func DiagnosticLine(p ConnProfile, err error) string
```

判定顺序（先结构化后文本）：

1. `errors.Is(err, context.DeadlineExceeded|os.ErrDeadlineExceeded)` 或 `net.Error.Timeout()`
   → `timeout`。
2. 文本包含 `access denied` / `authentication` / `password` / `28000` / `28P01`
   → `auth`。
3. 文本包含 `connection refused` / `no such host` / `network is unreachable` /
   `i/o timeout` / `broken pipe` / `connection reset` → `network`。
4. 文本包含 `syntax error` / `SQLSTATE 42` / `parse error` → `syntax`。
5. 文本包含 `permission denied` / `not authorized` / `42501` → `permission`。
6. 其余 `unknown`。

诊断行（单行、可复制、已脱敏）：

```
DB-G 1.0.2 | class=timeout | kind=postgres | target=db.example:5432 | db=app | err=context deadline exceeded
```

`target`：SQLite 用脱敏后的路径，其它用 `host:port`；密码/DSN 一律走 `RedactDSN`，
换行折叠成空格。UI 入口：顶栏错误行旁的「复制诊断」图标；设置页健康报告也有「复制报告」。

## 6. 日志面板与最近错误

`app/log.go` 追加：

```go
type LogEntry struct {
    Time    time.Time
    Level   LogLevel
    Tag     string
    Message string
    Raw     string
}

func LogPath() string // 当前启动的日志文件；未初始化返回 ""
func RecentLogErrors(path string, limit int) ([]LogEntry, error)
```

- 从文件尾部按 64 KiB 块倒读，最多回溯 1 MiB，按 `WARN/ERROR` 过滤，最新在前。
- 解析 `formatLogLine` 的固定前缀；解析失败的行跳过（第三方输出/半行）。
- 设置页「最近错误」：最近 10 条，`HH:MM:SS [tag] message`，单行 + Tooltip 原文，
  点击复制一行；「复制全部」复制多行；空态「当前日志没有错误」。
- 「打开日志目录」保留。

## 7. 结果集内存策略复查

结论：**保持** `engine.DefaultResultBudgetMB = 8`、`DefaultPageSize = 500`。

- 8 MB 是文本/字节总量上限，超限后停止加载并标记截断；500 行是首屏读取与分页粒度。
- 大结果已有「取更多」（派生表 `LIMIT/OFFSET`）与全量流式导出，不需要提高首屏上限。
- 真正需要的是可观测性：健康报告里显示「结果预算 8 MB / 每页 500 行」，用户改过
  `results.json` 后能立刻看到生效值。
- `Roadmap.md` 旧文里的「16MB」是笔误，统一为 8 MB。

## 8. 测试

- `app`：健康检查（可写/不可写、损坏连接库、密钥大小与权限、缺失外部文件、报告文本）、
  探测（本地 listener 成功/拒绝、sqlite 文件存在/缺失）、错误归类与脱敏诊断行、
  日志尾读（过滤级别、limit、最新在前、缺失文件）、`health.json` 读写与规范化。
- `ui`：设置页健康分区（检查项、最近错误、复制报告、探测按钮）、顶栏「复制诊断」、
  侧栏 Tooltip 带探测失败原因、启动探测只跑最近 N 个且不建会话。
- 全部不碰真实用户目录：用 `t.TempDir()` 与 `--config-path` 派生。

## 9. 文档同步

`Guide.md` 新增「启动健康检查」小节（检查项、探测语义、诊断行、最近错误）；
`Roadmap.md` P7 标完成并修正 16MB→8MB；`Readme.md` 功能概览补一行。

## 10. 落地核对

- `app/health.go`：`RunHealthChecks`（配置目录/日志/连接库/密钥/外部 SQL/结果预算）
  + `HealthReport.Text()`；启动时只记日志，设置页可重跑与复制。
- `app/probe.go`：`ProbeConn`（sqlite 文件 / 其它 TCP，2s 超时由调用方控制）。
- `app/diagnostic.go`：`ClassifyError` + `DiagnosticLine`（`RedactDSN` 脱敏）。
- `app/log.go`：`LogPath` + `RecentLogErrors`（尾读 1 MiB，最新在前）。
- `app/healthprefs.go` + `health.json`：启动探测开关与个数（默认关/3，范围 1–10）。
- UI：设置 → 调试新增健康检查区（检查项、探测、最近错误、结果预算）；顶栏错误行
  「复制诊断」；侧栏圆点 Tooltip 带探测失败原因；`main.go` 窗口就绪后按偏好探测。
- 行为与设计一致；未新增轮询、未改变「启动不连数据源」。
- 测试：`app/health_test.go`、`app/probe_test.go`、`app/diagnostic_test.go`、
  `app/healthprefs_test.go`、`app/log_test.go`（尾读）、`ui/settings_test.go`
  （健康分区 / 探测 / 复制报告 / 顶栏诊断）。
