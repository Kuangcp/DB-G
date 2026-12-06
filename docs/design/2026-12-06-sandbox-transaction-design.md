# db-g 事务沙箱（长事务工作区）设计

> 状态：草案（未实现，未排期）。目标读者：后续实现者。
>
> 结论先行：需求有意义，但应做成 **opt-in 的事务沙箱**，不是「崩溃后可恢复的事务」。
> 数据库事务绑定在连接上，进程崩溃后数据库会随连接断开回滚；能恢复的只是「执行过哪些语句」，
> 不是事务本身。沙箱的定位是「交互式长事务 + 本地执行日志」，重启后只提供查看/载入/显式重放。

## 1. 结论与范围

### 1.1 值得做的场景

- 批量修数据：多轮 `UPDATE/DELETE/INSERT`，每轮看影响行数，随时 `SELECT` 校验。
- 迁移/演练：SQLite、PostgreSQL 支持事务内 DDL，可以整体回滚。
- 开发/测试库上的「先改着看，最后决定提交还是回滚」。

核心价值是 **read-your-writes**：同一个事务里的 `SELECT` 能看到自己尚未提交的修改；现有结果编辑是
「一次短事务提交」，做不到连续多轮修改后再统一决定。

### 1.2 明确不做

- 不做「重启后接上原事务」。没有连接就没有事务，见 §3。
- 不做常驻 sidecar 守护进程持有连接（唯一的「真恢复」路线，但成本与安全代价不值得，见 §14）。
- 不默认开启，不自动提交，不把沙箱结果共享给其他客户端。
- 不在 rqlite / ClickHouse 上提供；Redis 的 `MULTI/EXEC` 不是这个模型。
- 不在沙箱内放行 MySQL 隐式提交语句；不把「沙箱」当成绕过高危 SQL 拦截的手段。

## 2. 当前代码约束（实现前必须知道）

1. **每个数据源一个会话，驱动内部只有一条连接**：`ui/sessions.go` 的 `maxOpenSessions = 6`，
   所有 SQL 驱动的 `Open` 都 `SetMaxOpenConns(1)`。持有 `*sql.Tx` 后再用同一会话执行查询会
   等待那唯一连接，可能永久阻塞。
2. **`engine.Transactional` 只有 `Tx.Exec`**（`engine/session.go`），没有事务内查询。
   沙箱需要「查询也走事务」，否则 `SELECT` 看不到未提交修改。
3. **结果编辑自己开短事务**：`ui/editable.go` 的 `applyEditsSync()` 执行
   `Begin → ApplyOps → Commit`。沙箱内编辑必须并入沙箱事务，不能再独立提交。
4. **分页路径取当前会话**：`ui/result.go` 的翻页用 `a.activeSession()`；沙箱结果翻页必须路由回
   沙箱连接，否则看不到同一快照。
5. **rqlite / ClickHouse 没有事务**：`engine.Transactional` 未实现，UI 已有「交互事务不在本期」的
   文档结论（`Guide.md`）。
6. **查询超时/取消可能杀死事务**：`app/console.go` 的 `RunTimeout` 到期取消 context，
   `database/sql`/pgx 可能直接关闭连接。沙箱必须把这种情况判为 `expired`，不能假设还能继续用。

因此不能简单让用户手写 `BEGIN;`：连接固定为一条时它可能「碰巧」工作，但任何错误、取消、
元数据查询插入都会让事务状态不可控。必须由 UI/引擎显式管理。

## 3. 崩溃语义：为什么不能「接上」

| 场景 | 数据库行为 | 应用能做的 |
|---|---|---|
| 应用进程崩溃 | TCP 连接断开；PostgreSQL/MySQL 回滚当前事务；SQLite 下次打开时回滚未提交事务 | 本地日志记录已执行语句；重启后只提示，不恢复 |
| 网络中断/半死 | 服务端可能仍保留事务与锁，直到 keepalive / 超时 | 服务端事务超时 + 客户端超时兜底；日志保留 |
| 提交途中崩溃 | 提交结果未知，可能已提交也可能已回滚 | 日志标记 `committing`，重启提示人工核对 |
| 忘了提交/回滚 | 应用还活着：锁持续持有；数据库可能因空闲超时断开 | 客户端空闲/最长时长自动回滚；UI 持续显示未提交状态 |

结论：

- **数据库层面其实是安全的**：崩溃不会留下未提交的脏数据；真正的风险是锁悬挂和用户丢掉工作。
- **不能恢复事务，只能重放语句**。重放不是恢复：`NOW()`、自增 ID、`UPDATE ... SET n = n + 1`、
  并发修改都会让结果不同，因此绝不自动重放。
- 如果产品以后硬性要求「重启后继续同一个事务」，唯一路线是 sidecar 进程持有连接，应用重启后
  连回 sidecar；这会引入后台进程、凭据托管、单实例、崩溃清理等一整套问题，不在本设计范围。

## 4. 方案总览

```mermaid
flowchart LR
  UI[ui/root<br/>沙箱状态条 / 提交 / 回滚] --> ROUTE[按 runtimeID 路由执行]
  ROUTE --> SB[engine.SandboxSession<br/>独立连接 + 长事务]
  ROUTE --> MAIN[普通 Session<br/>其他控制台 / 对象树 / 补全]
  SB --> DB[(数据源)]
  MAIN --> DB
  UI --> LOG[app.SandboxJournal<br/>sandbox/*.json]
  LOG -. 崩溃后仅提示/载入 .-> UI
```

原则：

- **一个数据源同时只允许一个沙箱**，绑定发起它的控制台；其他控制台继续走主会话，只能看到已提交数据。
- 沙箱使用**独立连接**，不占用也不阻塞主会话；对象树、补全、DDL、AI 上下文仍走主会话。
- 沙箱连接不放进 `sessionState.Sessions`，单独放在新的 `sandboxState` 中，避免被 LRU 淘汰。
- 沙箱内的所有用户语句、编辑写入都走同一个事务；提交/回滚后释放连接。

### 4.1 生命周期

```mermaid
stateDiagram-v2
    [*] --> Idle
    Idle --> Active: 开始沙箱（独立连接 + BEGIN）
    Active --> Active: DML / SELECT（每条 SAVEPOINT）
    Active --> Committing: 提交
    Active --> RollingBack: 回滚 / 空闲超时 / 关闭
    Committing --> Closed: COMMIT 成功
    Committing --> Unknown: 崩溃或断线
    RollingBack --> Closed: ROLLBACK
    Active --> Stale: 进程崩溃（数据库已回滚）
    Stale --> Idle: 查看/载入语句后丢弃
    Unknown --> Idle: 人工核对
    Closed --> Idle
```

- `Active`：接受语句，持续刷新空闲计时。
- `Committing` / `RollingBack`：停止接受新语句；等待当前语句结束（或取消），再结束事务。
- `Unknown`：提交已发出但结果未知；不自动重试。
- `Stale`：重启后发现日志仍为活动状态；数据库里已没有事务。

## 5. 引擎契约与驱动实现

### 5.1 新增能力位

`engine/caps.go` 增加：

```go
CapSandbox // 数据源支持交互式长事务
```

只由 SQLite / MySQL / PostgreSQL 声明；rqlite / ClickHouse 不声明。UI 入口同时要求
`CapSandbox` 与运行时 `engine.Transactional` 检查，避免「能力位声明了但事务不可用」。

### 5.2 新增接口

```go
// TxRunner 是事务内可执行语句的最小能力；engine.Tx 可选实现。
type TxRunner interface {
    RunStatement(ctx context.Context, sql string) (*QueryResult, error)
}

// SandboxSession 是绑定一条独立连接的长事务会话。
// Open 在 BeginSandbox 时已完成；Close 关闭独立连接，未提交事务随连接回滚。
type SandboxSession interface {
    Session
    Commit(ctx context.Context) error
    Rollback(ctx context.Context) error
}

// Sandboxer 由支持沙箱的驱动实现。
type Sandboxer interface {
    BeginSandbox(ctx context.Context) (SandboxSession, error)
}
```

说明：

- `engine.Tx` 保持现有 `Exec/Commit/Rollback` 不变；结果编辑仍可用。沙箱要求的是
  `SandboxSession`，不是把 `Tx` 强行扩成 Session。
- `SandboxSession.Open` 返回 `nil`（已打开），`Close` 必须幂等；调用方仍需在错误路径 `Rollback`。
- 驱动可以选择暴露 `Stream` 等可选能力；MVP 不要求事务内全量导出。

### 5.3 驱动实现方式

每个支持沙箱的驱动：

1. 在 `openSession(p engine.Profile)` 中保存 `p`（或保存可重建连接的配置）。
2. 抽出 `openDB(profile) (*sql.DB, error)` 与 `applySchemaOnDB(ctx, db, schema)`，供 `Open` 与
   `BeginSandbox` 共用，避免 DSN/TLS/Params 逻辑漂移。
3. `BeginSandbox`：
   - `openDB` 新开连接，`SetMaxOpenConns(1)`，`PingContext`；
   - 应用当前 schema（PG `SET search_path` / MySQL `USE` / SQLite 无需）；
   - 设置服务端会话超时（见 §8）；
   - `BeginTx(ctx, nil)`；
   - 返回包装后的 `SandboxSession`。
4. 把现有 `RunStatement` 的查询/扫描逻辑抽成接受
   `interface { QueryContext; ExecContext }` 的 helper，让 `*sql.DB` 与 `*sql.Tx` 共用。
   保持现有行为：`isQueryLike` 判断、Exec 回退、页大小、结果预算、`HasMore`、进度回调、
   `maxCellBytes`、pgx 提前取消等。
5. 沙箱包装类内部用互斥锁串行化语句；与现有 `Session` 的并发契约一致。
6. 每条语句自动包 SAVEPOINT（见 §6），并在错误时 `ROLLBACK TO SAVEPOINT`。

SQLite 特别处理：

- `:memory:` 无法被第二个连接共享，`BeginSandbox` 直接返回用户错误：「内存数据库不支持沙箱」。
- 文件数据库第二个连接会引入文件级写锁；文档和 UI 都要提示其他连接可能被阻塞。
- 不要把 rqlite 的 `sqliteq` 包装误声明为 `Sandboxer`。

MySQL / PostgreSQL 的别名数据源（mariadb/tidb/timescaledb/neon/supabase）复用同一实现，
能力位随 `openSession` 一起声明，不需要另写 switch。

### 5.4 数据源支持矩阵

| 数据源 | 沙箱 | 说明 |
|---|---|---|
| SQLite | 支持 | 独立连接；文件写锁会阻塞其他写；`:memory:` 不支持 |
| PostgreSQL / TimescaleDB / Neon / Supabase | 支持 | 首选；支持事务性 DDL；可设 idle-in-transaction 超时 |
| MySQL / MariaDB / TiDB | 支持 DML | DDL、TRUNCATE 等隐式提交语句必须拦截 |
| rqlite | 不支持 | 无交互事务 |
| ClickHouse | 不支持 | 无事务 |
| Redis | 不适用 | `MULTI/EXEC` 是命令队列，不能边改边查 |

## 6. 事务语义与危险控制

### 6.1 每条语句一个 SAVEPOINT

- 名称由应用生成，例如 `dbg_sp_<seq>`；不暴露给用户。
- 执行前 `SAVEPOINT dbg_sp_n`；成功 `RELEASE SAVEPOINT`；失败 `ROLLBACK TO SAVEPOINT`，
  然后返回原始错误。
- PostgreSQL 必须在语句错误后回滚到 savepoint，否则整个事务进入 aborted 状态，后续语句全部失败。
- MySQL 的语句错误通常不终止事务，但死锁等错误可能回滚整个事务；savepoint 能覆盖常见情况，
  仍需检测「事务已失效」。
- SQLite 支持 savepoint，错误通常不终止事务。
- 若 savepoint 本身失败（事务已被服务端终止），把沙箱标记为 `expired`，提示回滚重开。

### 6.2 禁止的语句

所有方言：

- `BEGIN` / `START TRANSACTION` / `COMMIT` / `ROLLBACK` / `SAVEPOINT` / `RELEASE` / `END`
  —— 事务生命周期只能由 UI 控制。
- 用户手写 `SET autocommit`（MySQL）。

MySQL/MariaDB/TiDB：

- 所有隐式提交语句：`ALTER`、`CREATE`、`DROP`、`RENAME`、`TRUNCATE`、`GRANT`、`REVOKE`、
  `LOCK TABLES`、`UNLOCK TABLES`、`ANALYZE TABLE`、`OPTIMIZE TABLE`、`FLUSH` 等。
- 只放行 `SELECT` / `WITH` / `VALUES` / `EXPLAIN` / `DESCRIBE` / `SHOW` 与 DML
  （`INSERT` / `UPDATE` / `DELETE` / `REPLACE` / `MERGE`）。

PostgreSQL：

- 放行事务性 DDL，但拦截无法在事务内执行的语句：`VACUUM`、`CREATE INDEX CONCURRENTLY`、
  `CREATE DATABASE` / `DROP DATABASE`、`ALTER SYSTEM`、`REINDEX DATABASE`、`CLUSTER` 等。
- `SET` / `SET LOCAL` 可放行，但不要让它意外改变事务外状态（独立连接，影响有限）。

SQLite：

- 拦截 `VACUUM`、`PRAGMA journal_mode` 等不能在事务中执行或会改连接行为的语句。

分类器应放在 `app`（纯逻辑）或复用 `sql.LexCode`，不要在 UI 里散写字符串判断。
高危 SQL 拦截（`app.CheckSQLRisks`）仍然生效，沙箱不是绕过安全策略的通道。

### 6.3 结果编辑并入沙箱

- `ui/editable.go` 的 `applyEditsSync()` 先检查当前 runtime 是否属于活动沙箱：
  - 是：把 `BuildOps` 生成的参数化语句通过沙箱事务执行；整批用一个 savepoint；
    失败回滚到 savepoint；**不 Commit**。改动成为沙箱事务的一部分。
  - 否：保持现有「单事务提交」行为。
- 沙箱内「提交改动」按钮的语义要改为「写入沙箱事务」，避免用户以为已经落库。
- 提交/回滚沙箱后，清空相关编辑缓存并刷新结果。

### 6.4 查询超时、取消与事务失效

- `Console.RunTimeout` 的超时会取消 context；驱动可能关闭连接，事务随之结束。
- 沙箱捕获 `DeadlineExceeded` / `Canceled` / 连接错误后：
  - 标记 `expired`；
  - 尝试 `ROLLBACK`（可能失败）；
  - 关闭独立连接；
  - UI 显示「沙箱已结束（超时/断线），请重新开始」。
- 不允许在 `expired` 状态下继续执行或假装提交成功。

### 6.5 隔离与可见性

- 使用 `BeginTx(ctx, nil)`，不改变数据源默认隔离级别。
- 长事务可能持有旧快照（MySQL 默认可重复读），其他会话的新提交在沙箱内看不到；
  这是数据库语义，UI 需在首次开启时说明。
- 其他控制台通过主会话查询，只能看到已提交数据；它们可能与沙箱争锁。

## 7. UI 状态与执行路由

### 7.1 状态

在 `ui` 新增 `sandboxState`（放在 `root` 内，与 `sessionState` 并列）：

```go
type sandboxState struct {
    ByConsole map[string]*sandbox // consoleID → 沙箱
    ByConn    map[string]string   // connID → consoleID（MVP 一连接一个沙箱）
}

type sandbox struct {
    connID    string
    consoleID string
    sess      engine.SandboxSession
    startedAt time.Time
    lastUse   time.Time
    journal   *app.SandboxJournal
    busy      bool // 提交/回滚进行中
    expired   bool
}
```

- 沙箱只绑定**控制台**，不绑定表视图。
- 切换控制台/数据源不影响沙箱；关闭控制台、删除连接、退出应用会触发回滚。
- 其他控制台顶部可显示提示：「该数据源有未提交的沙箱事务（控制台 X）」。

### 7.2 执行路由

新增统一入口：

```go
func (a *root) execSessionFor(runtimeID string) engine.Session
```

- 若该运行时所属控制台有活动沙箱，返回沙箱会话；否则返回 `sessionFor(connID)`。
- 修改点：
  - `ui/run.go` 的 `startStmt`：不要直接 `sessionFor`，改用 `execSessionFor(run.runtimeID)`。
  - `ui/result.go` 的上一页/下一页：当前用 `a.activeSession()`，改为按 `currentRuntimeID()`
    路由；沙箱结束后翻页失效。
  - `ui/editable.go`：按 runtime 决定编辑写入路径。
  - `ui/grid.go` 的 `gridSession()`：确保编辑判定与写入看到的是同一个沙箱。
- **不要**改 `sessionFor` 本身：对象树、补全、DDL、元数据缓存、AI 上下文、连接探测都应继续用主会话。
- 表视图（`viewer.go`）始终走主会话，不提供沙箱。
- Explain / AI 诊断 MVP 走主会话；文档说明它们可能看不到未提交修改。后续可加「在沙箱内 EXPLAIN」。

### 7.3 交互

- 控制台工具条增加「沙箱」开关，只有 `CapSandbox` 且会话实现 `Transactional` 时显示。
- 开启时弹一次确认，说明：
  - 修改只有本控制台可见；
  - 会持有行锁，可能阻塞其他写入；
  - 空闲 N 分钟后自动回滚；
  - 崩溃后无法恢复，只能重放。
- 活动状态条常驻，显示：
  - `沙箱事务未提交`
  - 已执行语句数
  - 累计影响行数
  - 已持续时间
  - `提交` / `回滚`
  - 鼠标悬停显示锁与超时说明
- 提交前展示语句列表（SQL + 影响行数 + 时间）；回滚如果已有改动需二次确认。
- 关闭控制台/数据源/窗口时若有活动沙箱：弹窗「回滚并关闭 / 取消」。
- 所有新文案走 `locales/en.json` + `locales/zh-Hans.json`，禁止硬编码中文。

### 7.4 多语句与分页

- 一个控制台一次执行多条语句时，所有语句依次进入同一个沙箱事务。
- 某条失败后沿用现有「失败即停」；由于 savepoint，事务仍可继续，用户可修正后继续执行。
- 沙箱结果翻页走沙箱会话；提交/回滚后禁止继续翻页，只能重新执行。
- 沙箱结果的全量导出 MVP 只导出已加载行（`Tx` 不实现 `RowStreamer`）；后续可在沙箱包装上补
  `Stream`，确保导出也读到同一事务快照。

## 8. 超时与生命周期清理

### 8.1 客户端

新增 `app.SandboxPrefs`（`sandbox.json`）：

| 字段 | 默认 | 说明 |
|---|---|---|
| `idleTimeoutSec` | 600 | 无操作自动回滚；0 = 关闭自动回滚（不推荐） |
| `maxDurationSec` | 3600 | 沙箱最长存活时间；0 = 不限 |
| `warnBeforeSec` | 60 | 超时前多久提示 |

- 每次成功执行刷新 `lastUse`。
- 到 `idleTimeout` 或 `maxDuration`：尝试取消当前语句 → `ROLLBACK` → 关闭连接 → 标记日志。
- 提交/回滚进行中不启动新语句；`busy` 标志阻止重入。

### 8.2 服务端兜底

在独立沙箱连接上设置，不影响主会话：

- PostgreSQL：`SET idle_in_transaction_session_timeout = '<idle>'`（9.6+）。
- MySQL：`SET SESSION wait_timeout = <idle>`（受全局值上限约束）。
- SQLite：`PRAGMA busy_timeout = <ms>`。

服务端超时或断线后，下一次语句会报「事务已结束」；UI 标记 `expired`，按 §6.4 处理。

### 8.3 应用生命周期

- **退出应用**：先对活动沙箱同步尝试 `ROLLBACK`（5s 超时），再关闭会话；失败则保留日志。
- **关闭控制台 / 删除连接 / 修改连接目标**：先确认并回滚；删除连接时同时清理日志。
- **LRU**：
  - 沙箱连接不进入 `sessionState.Sessions`，不参与 `maxOpenSessions` 淘汰；
  - 沙箱活动期间把该数据源视为 `connBusy`，避免主会话被淘汰；
  - 一个数据源最多一个沙箱，额外只多一条连接。
- 应用被强杀：不执行清理；数据库随连接关闭回滚，日志保留。

## 9. 崩溃日志与重启 UX

### 9.1 位置与格式

- 目录：`<config>/db-g[.dev]/sandbox/`
- 文件名：`<connID>-<consoleID>-<startedAtUnix>.json`，避免崩溃文件互相覆盖。
- 权限：目录 `0700`，文件 `0600`；原子写（临时文件 + rename）。
- 不写密码、DSN、TLS 私钥；SQL 文本可能含字面量，按历史记录同级敏感信息对待。

```json
{
  "version": 1,
  "connID": "conn-id",
  "connName": "local-pg",
  "consoleID": "console-id",
  "profileFingerprint": "sha256(kind|host|port|database|user)",
  "startedAt": 1760000000,
  "updatedAt": 1760000123,
  "status": "active",
  "statements": [
    {
      "ord": 1,
      "sql": "update users set name = 'x' where id = 1",
      "isQuery": false,
      "affected": 1,
      "rows": 0,
      "durMS": 31,
      "at": 1760000010
    }
  ]
}
```

`status` 取值：

- `active`：事务进行中。
- `committing`：已发出 COMMIT，尚未记录结果。
- `committed` / `rolled_back`：终态（正常路径可删除文件）。
- `expired`：超时/断线/服务端终止。
- `unknown`：提交结果未知。

### 9.2 写入时机

- 每条语句成功后追加一条；失败语句可记录错误摘要，但不要把错误正文当结果。
- 提交前先写 `committing`，成功后写 `committed` 再删除。
- 回滚前写 `rolling_back`，成功后写 `rolled_back` 再删除。
- 正常终态文件可立即删除；保留策略只需覆盖「应用没机会清理」的场景。

### 9.3 启动扫描

启动时不连接任何数据源，只扫描 `sandbox/*.json`：

- `active` / `expired`：提示「上次沙箱事务未提交，数据库已回滚，无法恢复」。
  - 操作：查看语句 / 载入到控制台 / 丢弃。
  - **绝不自动执行**。
- `committing` / `unknown`：提示「上次提交结果未知，请核对数据」；展示语句和时间。
- `profileFingerprint` 与当前连接不匹配：提示连接目标已变化，只能查看/复制语句。
- 连接已删除：允许查看/复制，不能载入。
- 用户点「载入」只把 SQL 放进控制台（或新沙箱的初始文本），由用户显式执行。

### 9.4 为什么不做自动重放

- 语句可能非幂等：自增 ID、`NOW()`、计数增减、`INSERT ... SELECT`。
- 崩溃后到重启之间数据可能已被别人修改，重放会得到不同结果。
- 真正的「恢复」需要持有连接的 sidecar，不在本设计范围。

## 10. 分层与文件清单

| 层 | 文件 | 改动 |
|---|---|---|
| `engine/` | `caps.go` | 新增 `CapSandbox` 与名称 |
| | `session.go` 或新文件 `sandbox.go` | `TxRunner`、`SandboxSession`、`Sandboxer` |
| | `caps_test.go` / `session_test.go` | 能力位与接口契约测试 |
| `driver/internal/sqliteq/` | 查询 helper | 接受 `*sql.DB` / `*sql.Tx` 共用执行器 |
| `driver/sqlite/` | `sqlite.go` | `BeginSandbox`；文件路径复用、`:memory:` 拒绝 |
| `driver/postgres/` | `postgres.go` | `BeginSandbox`、savepoint、会话超时、PG 拦截表 |
| `driver/mysql/` | `mysql.go` | `BeginSandbox`、savepoint、MySQL 隐式提交拦截 |
| `app/` | 新 `sandbox.go` | 日志 DTO、读写、状态机、原子落盘 |
| | 新 `sandboxprefs.go` | `sandbox.json` |
| | `config_paths.go` | `Sandbox()` / `SandboxDir()` |
| `ui/` | 新 `sandbox.go` | `sandboxState`、启停、提交/回滚、超时、清理 |
| | `run.go` / `result.go` / `editable.go` / `grid.go` | 执行路由 |
| | `code.go` / `tabs.go` / `sidebar.go` | 入口、状态条、关闭确认 |
| | `settings.go` | 超时设置分区 |
| `locales/` | `en.json` / `zh-Hans.json` | 所有新文案 |
| `Readme.md` / `Guide.md` / `AGENTS.md` | 功能概览、操作说明、能力位表与生命周期约定 |

日志使用现有 `app.LogInfo/LogWarn/LogError`，新增 tag `sandbox`（记录 connID、consoleID、
语句数、影响行数；不记录 SQL 正文与凭据）。

## 11. 分阶段实施

### P0：引擎与驱动契约

- 增加 `CapSandbox`、`TxRunner`、`SandboxSession`、`Sandboxer`。
- 重构 SQLite / PostgreSQL / MySQL 的语句执行 helper，让事务能跑查询。
- 先做 SQLite 真库集成测试：沙箱内写后查询可见、主会话不可见、提交后可见、回滚后消失。
- 验收：不接 UI，纯 Go 测试可完成「BEGIN → 多条 DML/SELECT → COMMIT/ROLLBACK」。

### P1：UI 沙箱

- `sandboxState`、工具条入口、状态条、提交/回滚、关闭确认。
- `execSessionFor` 路由；多语句、翻页、编辑写入。
- headless 测试：状态切换、影响行数、翻页、编辑、关闭路径。
- 验收：SQLite 临时文件上完整走通「多轮修改 → 查询 → 提交/回滚」。

### P2：安全与超时

- savepoint、方言拦截表、查询取消/失效处理。
- 客户端空闲/最长时长、服务端会话超时。
- 退出、删除连接、LRU、连接目标变更的清理。
- 验收：PostgreSQL 错误语句后还能继续；MySQL DDL 被拒；超时后沙箱正确失效。

### P3：崩溃日志与重启 UX

- `app/sandbox.go` 日志、启动扫描、提示与载入/丢弃。
- `sandbox.json` 设置页。
- 验收：强杀应用后重启，数据库无未提交数据；日志可见；不自动重放。

### P4：文档与收尾

- `Readme.md` 功能概览、`Guide.md` 操作与限制、`AGENTS.md` 能力位/会话管理补充。
- 实现完成后划掉 `TODO.md` 中对应项；在此之前不要改该文件。

## 12. 验收与测试

必须覆盖：

1. 沙箱内 `UPDATE` 后 `SELECT` 看到修改；主会话看不到；提交后主会话可见；回滚后消失。
2. 多语句执行：每条影响行数正确；中途失败后事务仍可继续（savepoint）。
3. 沙箱内结果编辑：不独立提交，最终随沙箱一起提交/回滚。
4. 沙箱结果翻页：在事务内执行；提交/回滚后翻页失效。
5. MySQL：`ALTER TABLE` / `TRUNCATE` / `GRANT` 被拒绝；事务未结束。
6. PostgreSQL：错误语句后继续执行并成功提交；`VACUUM` / `CREATE INDEX CONCURRENTLY` 被拒绝。
7. SQLite：文件数据库可用；`:memory:` 明确拒绝；其他连接被锁时提示。
8. 查询超时/取消：沙箱标记 `expired`，不能继续提交。
9. 关闭控制台/删除连接/退出应用：事务回滚，连接关闭，无悬挂锁。
10. 崩溃/强杀后重启：数据库无未提交数据；日志提示；不自动执行。
11. 日志 `active` / `committing` / `unknown` 三种状态在启动时的不同提示。
12. rqlite / ClickHouse 不显示入口；Redis 不适用。
13. 一个数据源第二个沙箱入口被拒绝或聚焦已有沙箱。
14. 连接目标被修改后，旧日志不能直接载入到新目标。

测试策略：

- `engine` / `driver`：单元 + SQLite 真库；PostgreSQL/MySQL 用现有集成测试模式，无容器时 skip。
- `app`：日志读写、原子写、状态迁移、启动扫描。
- `ui`：headless tester + 临时 SQLite 文件；不碰真实用户配置。
- 最终执行 `make ci` 与 `make test`；真实 PG/MySQL 手工验收按 `Guide.md` 步骤。

## 13. 风险与取舍

| 风险 | 影响 | 缓解 |
|---|---|---|
| 长事务持锁/膨胀 | 阻塞其他写入、拖慢 vacuum/undo purge | opt-in、首次警告、空闲/最长超时、服务端兜底 |
| 额外连接 | 多占一个服务端连接 | 一数据源最多一个沙箱；不计入 LRU；UI 明示 |
| 查询超时杀连接 | 事务失效，用户白改 | 捕获后标记 `expired`，提示重开；不假装成功 |
| MySQL 隐式提交 | 事务悄悄结束 | 分类器拦截 DDL 等语句 |
| SQLite 文件锁 | 其他连接读写失败 | 文档提示、busy_timeout、建议 SQLite 沙箱用于本地 |
| 日志含敏感字面量 | 本机文件泄露 | 0600、原子写、不写凭据；按历史记录同级处理 |
| 多控制台可见性不一致 | 用户困惑 | 状态条 + 其他控制台提示；文档说明只读已提交 |
| 崩溃后重放不确定 | 数据被重复修改 | 不自动重放；只载入语句，由用户显式执行 |
| 沙箱内 EXPLAIN/导出不完整 | 功能缺失 | MVP 明确限制；后续补事务内 Stream/Explain |

## 14. 备选方案

### 14.1 离线变更集（生产更安全）

记录一组待执行 DML，先用 `SELECT`/`EXPLAIN` 估算影响，最后用一个**短事务**整体执行。

- 优点：持锁时间短，适合生产批处理。
- 缺点：做不到「边改边查询自己未提交的结果」，交互体验弱于长事务。
- 结论：可以作为后续第二种模式；沙箱的 journal 与语句分类器可复用。

### 14.2 Sidecar 事务守护进程（唯一真恢复路线）

本地常驻进程持有数据库连接和事务，应用重启后连回守护进程。

- 优点：字面意义上的「接上事务」。
- 缺点：后台进程、凭据托管、单实例/崩溃清理、安装与升级复杂度。
- 结论：不做；除非产品明确要求「重启不丢事务」。

### 14.3 SQLite 临时副本

把 SQLite 文件复制到临时路径，在副本上随便改，最后再把差异应用回原库。

- 优点：不锁原库。
- 缺点：无法生成通用差异；并发写入会冲突；只适用 SQLite。
- 结论：不做。

## 15. 待定问题（实现前确认）

1. 沙箱是否允许 PostgreSQL 事务性 DDL？本设计倾向允许，但首版也可只放行 DML。
2. 空闲/最长超时默认值是否按连接配置（而不是全局 `sandbox.json`）。
3. 是否允许一个数据源多个沙箱（每控制台一个）；本设计 MVP 限一个。
4. 沙箱内全量导出是否首版就要支持事务内流式读取。
5. 提交前的语句列表是否需要支持逐条勾选/重新执行（当前设计只做整体提交）。
6. 是否需要在数据源监控里标记沙箱连接（`application_name` / 会话备注）。
