# 高危 SQL 影响行数估算设计

日期：2026-12-06
状态：设计稿，未实现。
关联：`ui/guard.go`、`ui/run.go`、`ui/modalstate.go`、`app/guard.go`、`ai/plan/plan.go`、
`engine/session.go`、`ui/sessions.go`、`Guide.md` 高危 SQL 章节。

## 1. 目标

高危 SQL 的确认框目前只展示规则命中原因，用户看不到「这条语句大概会动多少数据」。
本次在确认框里增加影响范围提示，帮助用户在「仍然执行」之前做判断：

1. 风险命中后**立即弹窗**，不等待任何数据库查询。
2. 弹窗内异步统计影响行数；统计期间显示 loading，**「仍然执行」禁用**。
3. 统计前先走 EXPLAIN 成本闸门：
   - 成本低 → 执行 COUNT 查询，显示目标表实际行数；
   - 成本高 → 不跑 COUNT，显示执行计划估算行数，并明确「无法精确估计」。
4. 统计默认 5 秒超时；超时/失败后「仍然执行」恢复可用，并提供「重试统计」。
5. 成本高或超时后，用户可主动点「仍然统计」，此时**不设超时**，仍可随时取消。
6. loading 期间可以取消关闭弹窗，取消会顺带取消正在执行的 EXPLAIN/COUNT。
7. 确认执行时使用弹窗打开时捕获的 SQL，避免等待期间文本变化导致估算与实际执行不一致。

## 2. 非目标

- 不做通用 SQL 改写器。只服务现有高危规则命中的语句。
- 不承诺精确影响行数。并发写入、LIMIT、级联、触发器、行级安全策略都会让实际结果偏离。
- 不改变硬阻断连接的行为：`GuardBlock` 连接仍然只提供「取消」，不提供「仍然执行」。
- 不改变 Redis 命令控制台的高危命令确认；命令式控制台不套 SQL 估算。
- 不在结果区、历史面板或日志里记录自动 COUNT 查询，避免污染用户历史。

## 3. 现状与切入点

当前流程：

- `ui/run.go` 的 `runSQL` / `runHistoryCommand` 调用 `app.CheckSQLRisks`，命中后设置
  `a.modal.GuardOpen`，弹窗只渲染 `GuardRisks`。
- `ui/guard.go` 的 `guardModal` 是同步确认框，没有异步状态。
- `app.CheckSQLRisks` 只命中以下规则：
  - `UPDATE` / `DELETE` 没有 `WHERE`；
  - `UPDATE` / `DELETE` 的 `WHERE` 是恒真表达式（`1=1`、`TRUE`、`'1'='1'`、`'A'='A'`）；
  - `DROP`；
  - `TRUNCATE`。
- `engine.PlanExplainer` + `ai/plan.Parse` 已经能统一解析各数据源 EXPLAIN。
- `ui/result.go` 的 `countResult` 已经能解析 COUNT 结果的各种数值类型。

关键结论：**现有高危规则命中的写语句都是「无有效过滤」的全表操作**，所以影响行数不需要
对任意 WHERE 做 SQL 重写，只需要目标表的行数：

| 风险 | 影响估算 |
|---|---|
| `UPDATE/DELETE` 无 WHERE 或恒真 WHERE | 目标表全表行数 |
| `TRUNCATE [TABLE] a, b` | 每个目标表全表行数 |
| `DROP TABLE a, b` | 每个目标表全表行数 |
| `DROP VIEW/INDEX/FUNCTION/TRIGGER/...` | 不涉及数据行 |
| `DROP DATABASE/SCHEMA` | 无法估计（对象不是单表） |
| 多表 UPDATE、MySQL 多表 DELETE、无法定位目标 | 无法估计 |

## 4. 总体方案

### 4.1 弹窗先出现

风险命中后只做纯解析（提取目标表），不发起任何 I/O：

1. `runSQL` 捕获本次要执行的 `ranges` 和每条 SQL 文本；
2. 收集 `SQLRisk`（带目标表信息）；
3. 设置 `GuardOpen = true`，记录 `GuardConnID`、`GuardKind`、`GuardRanges`、`GuardSQLs`；
4. 启动后台估算。

这样即使建连/EXPLAIN 很慢，用户也能立刻看到风险原因。

### 4.2 估算状态机

```mermaid
stateDiagram-v2
    [*] --> Open
    Open --> Connecting: 没有会话
    Connecting --> Loading: 建连成功
    Connecting --> Failed: 建连失败
    Open --> Loading: 已有会话
    Loading --> Done: 计划便宜 + COUNT 成功
    Loading --> Timeout: 5 秒预算用尽
    Loading --> Costly: 估算行数/成本超阈值
    Loading --> Failed: EXPLAIN/COUNT 报错
    Timeout --> Loading: 重试（不设超时）
    Costly --> Loading: 仍然统计（不设超时）
    Failed --> Loading: 重试
    Done --> [*]: 确认执行
    Timeout --> [*]: 确认执行 / 取消
    Costly --> [*]: 确认执行 / 取消
    Failed --> [*]: 确认执行 / 取消
    Loading --> [*]: 取消（cancel ctx）
    Connecting --> [*]: 取消
```

### 4.3 估算流水线

1. **取会话**
   - 已有 `sessionFor(connID)` → 直接进入估算；
   - 没有会话 → 自动后台建连（见 §5），建连成功后再进入估算；
   - 建连失败 → `Failed`，显示脱敏后的失败原因；「仍然执行」可用（执行时按现有流程再连一次）。
2. **EXPLAIN**
   - 对 COUNT 查询执行 EXPLAIN，而不是对原 DML：
     - `DROP/TRUNCATE` 没有统一的 EXPLAIN 语法；
     - COUNT 查询就是接下来可能要跑的负载，成本最有参考意义。
   - 复用 `engine.PlanExplainer.Explain(ctx, countSQL, engine.ExplainOptions{})`。
   - 复用 `ai/plan.Parse(kind, res.Columns, res.Rows)` 解析。
3. **成本闸门**
   - 估算行数取计划树中**最大的 `Rows`**，不能取根节点：
     - PostgreSQL 的 `COUNT(*)` 根节点 Aggregate 是 1 行；
     - 子节点 Seq Scan 的 `Plan Rows` 才是表行数；
     - MySQL 取 query_block 下的 table `rows`；
     - SQLite/rqlite 的 `EXPLAIN QUERY PLAN` 没有可靠行数，视为「行数未知」。
   - 计划成本复用 `planMaxCost` 的思路，取计划树最大 `Cost`。
   - 判定顺序：
     1. 行数已知且 `estimatedRows > guardImpactMaxRows` → `Costly`；
     2. 行数未知、成本已知且 `cost > guardImpactMaxCost` → `Costly`；
     3. 行数/成本都未知，或低于阈值 → 执行 COUNT。
4. **COUNT**
   - 在同一个 5 秒预算内执行 `SELECT COUNT(*) FROM <目标表>`。
   - 单表直接 COUNT；多表逐个 COUNT，共用预算。
   - 结果用现有 `countResult` 解析。
5. **结果写回**
   - 按 `seq` 校验弹窗仍打开且是同一轮估算，再写回状态；
   - 关闭弹窗、取消、重新估算都会递增 `seq`，迟到的结果直接丢弃。

## 5. 自动建连

用户已确认：未连接时自动建连再估算。

- 触发点仍属于「用户执行高危 SQL」，不是应用启动或页面初始化；
- 使用现有 `connectAsync(p, done)`，不新开连接逻辑；
- 建连预算沿用 `openTimeout = 5s`；
- 建连成功后，估算从新的 5 秒预算开始，因此最坏情况 loading 约 10 秒：
  - 文案区分「正在连接数据源…」与「正在统计影响行数（最多 5 秒）」；
- 建连失败：
  - `Failed`，显示 `app.ErrorText(err)` 或脱敏后的连接错误；
  - 不自动重试建连；用户可点「重试统计」再次走建连；
- 所有连接状态仍由现有 `session.Err` / 侧栏圆点管理，估算失败不额外写侧栏错误。

## 6. 成本闸门与阈值

常量放在 `ui/guard.go`，便于后续调整：

```go
const (
    guardImpactTimeout  = 5 * time.Second
    guardImpactMaxRows  = 100_000
    guardImpactMaxCost  = 100_000
)
```

- **主闸门是行数**，因为成本单位因数据库而异，行数更直观。
- 成本只在行数不可用时作为兜底。
- 行数和成本都拿不到时不拦 COUNT，直接带 5 秒超时试；超时本身就是最终闸门。
- EXPLAIN 不支持或解析失败：
  - 不阻断 COUNT；
  - 直接进入 COUNT 阶段，5 秒超时兜底；
  - 完成后显示实际行数，不显示成本信息。
- 5 秒预算覆盖 EXPLAIN + COUNT 整个估算流程，不是每个查询各 5 秒。
- 「重试统计」与「仍然统计」使用无 deadline 的 context，只保留取消能力。

## 7. 弹窗状态与交互

| 状态 | 弹窗内容 | 仍然执行 | 取消 |
|---|---|---|---|
| Connecting | Spinner +「正在连接数据源…」 | **禁用** | 可用 |
| Loading | Spinner +「正在统计影响行数（最多 5 秒）」 | **禁用** | 可用，取消查询 |
| Done | 每张目标表：`users：约 1,234 行`；总计 | 可用 | 可用 |
| Timeout | 「统计超时（5 秒）」+「重试统计」 | 可用 | 可用 |
| Costly | 「无法精确估计：执行计划成本过高」+「计划估算约 N 行」+「仍然统计」 | 可用 | 可用 |
| Failed | 「无法估计：<原因>」+「重试统计」 | 可用 | 可用 |
| Blocked | 「已阻断高危 SQL」，不启动估算 | 隐藏 | 可用 |

交互约定：

- Loading / Connecting 期间 `ui.PrimaryButton(...).Disabled(true)`，点击处理里再判一次
  `if loading { return }`，双保险。
- 「取消」始终可用；取消会 `cancel()` 当前 context、递增 `seq`、清空 `GuardSQL/Ranges`、
  关闭弹窗。
- 关闭弹窗的所有路径统一走 `closeGuard()`：取消按钮、Esc/遮罩关闭、确认执行、窗体重建。
- 确认执行只在非 loading 状态可用；执行使用捕获的 SQL：
  - 编辑器路径：`resetStmtRunsWithSQL(ranges, sqls)` + `startStmt`；
  - 命令历史路径：沿用 `GuardSQL` / `startCommandSQL`；
  - 不再调用会重新读编辑器的 `runSQLNow()`，避免文本变化绕过检查。
- 硬阻断连接不启动估算，直接展示风险；避免在只读提示场景里跑 COUNT。
- Redis 命令控制台保持现状：`GuardCommand = true` 时不显示影响行数区域。

### 7.1 多语句展示

- 按风险语句逐条列出，例如：
  - `语句 1（UPDATE users）：全表约 1,234 行`
  - `语句 2（DROP TABLE orders）：全表约 56 行`
- 同一张表在多个风险语句里出现时，只 COUNT 一次，展示层面复用结果。
- 目标表无法定位时，该条显示「无法估计」并给出原因，不影响其它表统计。
- 弹窗高度可略增；超过 5 条目标表时使用滚动区域，不把按钮挤出面板。

## 8. 并发、取消与线程约束

- 弹窗状态只在 UI 线程读写；后台估算通过 `runBackground` / `win.Update` 回投。
- 打开弹窗时捕获 `connID`、`kind`、`ranges`、`sqls`；后台不读 `activeConnID()`。
- 会话取用：
  - UI 线程先 `sessionFor(connID)`；
  - 后台只持有 `engine.Session` 接口，调用 `Explain` / `RunStatement(ctx, ...)`；
  - 不在后台刷新 LRU 或写 `root` 字段。
- 同一个 Session 上 COUNT 与用户其它语句串行；如果前面有语句在跑，COUNT 可能排队到
  5 秒超时，这是可接受行为，超时后用户可重试。
- 取消：
  - `context.CancelFunc` 存入 `modalState`；
  - `Explain` / `RunStatement` 都使用该 context，驱动通过 `QueryContext` 取消；
  - 关闭弹窗后即使后台返回，也因 `seq` 不匹配而丢弃。
- 不在估算期间启动第二条估算；重试前先取消旧 context。

## 9. 数据层改动

### 9.1 `app.SQLRisk` 增加目标信息

```go
type SQLRisk struct {
    Level   int
    Rule    string
    Message string
    Tables  []string // 目标表原始写法，如 `schema`.`users`
    Impact  ImpactKind
}

type ImpactKind uint8

const (
    ImpactUnknown ImpactKind = iota
    ImpactTableRows          // 需要统计目标表行数
    ImpactNoRows             // 不涉及数据行（DROP VIEW/INDEX 等）
)
```

- `checkStatementRisk` 已经拿到 token，顺手提取目标表，避免 UI 层二次解析。
- `UPDATE/DELETE`：取目标表 token，保留原始引号与 schema 限定。
- `DROP TABLE [IF EXISTS] a, b [CASCADE|RESTRICT]`：取逗号分隔的表名。
- `TRUNCATE [TABLE] a, b [RESTART IDENTITY] [CASCADE|RESTRICT]`：取表名。
- 其它 DROP：`ImpactNoRows` 或 `ImpactUnknown`。
- 语法无法安全定位（多表 UPDATE、MySQL 多表 DELETE）→ `ImpactUnknown`。

### 9.2 COUNT SQL 生成

新增 `app/guard_impact.go`（或放在 `app/guard.go`）：

```go
func GuardCountSQL(kind, table string, limit int64) (string, bool)
```

- 普通情况：

  ```sql
  SELECT COUNT(*) FROM <table>
  ```

- MySQL 的 `UPDATE/DELETE ... LIMIT n`：

  ```sql
  SELECT COUNT(*) FROM (SELECT 1 FROM <table> LIMIT n) AS dbg_guard_count
  ```

  结果表示「最多影响 n 行」；文案显示「≤ n」。
- 表名直接使用原始 token 文本，不重新拼引号，避免破坏方言引号规则。
- 不为 COUNT 查询做 `WHERE` 重写；现有规则下的 WHERE 要么不存在，要么恒真。

### 9.3 UI 状态

`ui/modalstate.go` 增加：

```go
GuardConnID string
GuardKind   string
GuardRanges []app.SQLStatement
GuardSQLs   []string
GuardImpact guardImpactState
```

```go
type guardImpactState struct {
    State     string // "" / "connecting" / "loading" / "done" / "timeout" / "costly" / "failed"
    Seq       uint64
    Cancel    context.CancelFunc
    Tables    []guardImpactTable
    Total     int64
    Estimated int64
    Cost      float64
    HasPlan   bool
    Err       string
}

type guardImpactTable struct {
    Name      string
    Rows      int64
    Estimated bool
    Err       string
}
```

- 不把 `context.CancelFunc` 以外的东西放到后台协程。
- 弹窗关闭时置空 `Cancel`，避免重复调用。

## 10. 边界与限制

- 并发写入：COUNT 与确认执行之间数据可能变化；文案使用「预计影响约 N 行」。
- `LIMIT`：只支持 MySQL 的 `UPDATE/DELETE ... LIMIT`，显示上限；`ORDER BY` 不影响行数。
- 级联/触发器/行级安全策略：COUNT 只统计目标表，文案注明「不含级联与触发器影响」。
- 视图/分区表/外部表：COUNT 可能失败或较慢；失败显示原因，超时显示超时。
- `DROP TABLE IF EXISTS` 中不存在的表：该表显示「表不存在」，其它表继续统计。
- `DROP DATABASE/SCHEMA`：不统计，显示「无法估计（对象不是单表）」。
- 多语句：逐条展示目标表；同一张表只统计一次。
- 硬阻断连接：不估算。
- Redis 命令控制台：不估算。
- 估算查询不写 SQL 历史、不写结果区、不触发分页/钉住逻辑。
- 日志只记 `exec` 标签下的估算结果/耗时/错误，不记 COUNT 全量 SQL；必要时只记目标表名。

## 11. 测试

### 11.1 纯函数测试

- 目标表提取：
  - `UPDATE users SET ...`
  - `DELETE FROM "users"`
  - ``UPDATE `schema`.`users` SET ...``
  - `DROP TABLE IF EXISTS a, b CASCADE`
  - `TRUNCATE TABLE a, b RESTART IDENTITY CASCADE`
  - `DROP VIEW v` → `ImpactNoRows`
  - `DROP DATABASE d` → `ImpactUnknown`
  - 多表 UPDATE / MySQL 多表 DELETE → `ImpactUnknown`
- COUNT SQL：
  - 普通表；
  - schema 限定/带引号；
  - MySQL `LIMIT`。

### 11.2 UI headless 测试

用 `a.session.BgRun` 卡住后台执行，断言：

- 弹窗立即出现，初始为 loading；
- loading 时「仍然执行」禁用，「取消」可用；
- 取消后 context 被取消，后台结果不再写回；
- 5 秒超时后「仍然执行」可用，「重试统计」出现；
- 重试不设 deadline（可通过注入的 context 检查）；
- 成本高时显示计划估算行数与「仍然统计」；
- 成功时显示每张表行数与总计；
- EXPLAIN 不支持时直接 COUNT；
- 确认执行只执行捕获的 SQL，不重新读编辑器；
- 多语句同一张表只 COUNT 一次。

### 11.3 命令

- `make ci`
- `make test`

## 12. 文档同步

- `Guide.md` 高危 SQL 章节补充：影响行数估算、成本闸门、5 秒超时、重试语义。
- `Readme.md` 功能概览补一行「高危 SQL 确认框显示影响范围」。
- `Roadmap.md` 如有相关条目，实现时再勾选；本设计稿不提前标记完成。

## 13. 决策记录

- 未连接时**自动后台建连**再估算；建连失败显示原因，「仍然执行」仍可用。
- 成本闸门以**估算行数 100,000**为主，**成本 100,000**为辅；两者都不可用时直接 COUNT，
  由 5 秒超时兜底。
- 成本高时**显示执行计划估算行数**，并允许用户点「仍然统计（不设超时）」。
- 超时后「仍然执行」可用，并可「重试统计（不设超时）」。
- loading 期间禁止确认，但允许取消；取消同时取消 EXPLAIN/COUNT。
- 硬阻断连接不估算；Redis 命令控制台保持现状；多语句逐条展示。

## 14. 实现顺序建议

1. `app/guard.go` + `app/guard_impact.go`：目标表提取、`ImpactKind`、COUNT SQL。
2. `ui/modalstate.go` + `ui/guard.go`：状态机、渲染、禁用/取消/重试。
3. `ui/run.go`：捕获 ranges/SQLs、自动建连、启动估算、确认后执行捕获语句。
4. `ui/sessions.go`：如需要，补充建连完成后的估算回调；不新增连接路径。
5. `locales/en.json` + `zh-Hans.json` + `catalog_gen.go`：新增文案。
6. 测试与文档同步。
