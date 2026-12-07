# 整库导出/导入（DDL + INSERT）设计

- 日期：2026-12-07
- 状态：设计稿，待评审
- 关联：左侧数据源右键菜单、`app/export.go`、`engine` 可选能力、结果导出/导入弹窗

## 1. 目标与范围

在左侧数据源右键菜单增加两个动作：

- **导出整库 SQL…**：把关系型数据源导出为可直接重放的 SQL 脚本。
- **导入 SQL 文件…**：把 db-g 导出的 SQL 脚本（明文或加密）流式执行回目标库。

本期只启用四个驱动族：

| 驱动族 | 导出 | 导入 | 说明 |
|---|---|---|---|
| SQLite | 是 | 是 | 本地文件；单库 |
| rqlite | 是 | 是 | HTTP 上的 SQLite；无事务 |
| MySQL（含 MariaDB / TiDB） | 是 | 是 | 同协议族共用实现 |
| PostgreSQL（含 TimescaleDB / Neon / Supabase） | 是 | 是 | 同协议族共用实现 |
| ClickHouse | 否 | 否 | 本阶段不开启；`DriverMeta.Dump` 设 false |
| Redis | 否 | 否 | 命令式控制台，不产出 SQL |

导出能力：

- 内容三选一：**仅结构 DDL** / **仅数据 INSERT** / **结构 + 数据**。
- 选择保存路径；默认文件名 `<连接名>_<yyyyMMdd_HHmmss>.sql`。
- 可选 **AES 加密**：勾选后输入口令，文件落盘即密文。
- 流式写出：内存只保留当前行与小批量语句，不把整库读进内存。
- 显示进度（当前对象、已导出行数）、可取消；失败/取消不留下半截目标文件。
- 导出设置弹窗里按 schema/库勾选范围，支持「全选 / 全不选」；默认当前库/当前 schema。

导入能力：

- 选择文件；自动识别是否为加密转储，加密文件要求输入同一口令。
- 按方言切分语句并逐条执行；流式读取，不把整份 SQL 读进内存。
- 导入到当前连接/选中的目标 schema（SQLite 无 schema 选择）。
- 显示进度（已执行语句数、字节、行号）、可取消；失败时回滚当前事务（若存在）。
- 默认遇错停止；可选「忽略错误继续」（可能留下部分数据，需明确提示）。
- 成功后刷新对象树与元数据缓存，关闭该连接下可能失效的表视图标签。

### 非目标（v1 明确不做）

- 不是数据库备份/时间点快照：逐表读取，跨表写入可能落在不同时刻。需要强一致的场景后续再评估驱动级快照。
- 不导出用户/角色/权限、表空间、统计信息、扩展、注释等 `pg_dump`/`mysqldump` 的完整语义；只使用现有 `ObjectDDLer` 的能力，并明确其缺口。
- 不生成 `DROP` 语句；导入到空库/空 schema，已有同名对象会报错。
- 不做增量、断点续传、压缩。
- 不执行 `pg_dump` 的 `COPY ... FROM stdin`、psql 元命令（`\connect` 等）、MySQL 客户端 `source` 等外部工具语法。
- Redis、ClickHouse 不参与。

## 2. 关键决策

| 决策 | 选择 | 理由 |
|---|---|---|
| 实现方式 | 进程内用 `engine.Session` 生成/执行 SQL，不调用系统 `pg_dump`/`mysqldump` | 不依赖外部二进制、不把密码放到命令行、跨平台一致，且 rqlite/内置 SQLite 没有对应工具 |
| 是否复用现有结果导出 | 复用字面量/标识符引用与流式写出器，但新增独立的 `DumpOptions`/`DumpDB`/`ImportSQLFile` | 整库导出/导入与「结果集导出」生命周期、对象枚举、加密、进度都不同，硬塞会让两边都变复杂 |
| 数据读取 | 每张表显式列出可写列后 `SELECT`，再 `Stream` | 避免 `SELECT *` 带出生成列/隐藏列导致 INSERT 失败；同时保留大字段流式读取 |
| 会话 | 为导出/导入单独开一个临时 `engine.Session`，结束关闭 | 不占用 UI 的 LRU 会话，不阻塞控制台；避免导出途中被 LRU 关掉 |
| 加密 | 只接受口令：流式分块 AES-GCM，密钥由口令经 PBKDF2 派生 | 整库可能几 GB，不能像 `.dbg` 那样一次性 `Seal` 全文件；普通用户不需要自己生成 32 字节密钥 |
| 范围 | 弹窗里按 schema/库多选，带「全选 / 全不选」；默认当前库/当前 schema | “整库”在 MySQL/PG 里是实例下的多个库/schema，不能让用户猜 |
| 对象顺序 | 先序列/表/例程，再数据，最后物化视图/索引/触发器；数据表按外键依赖排序 | 触发器在数据之后创建避免重放时触发；索引在数据之后建更快；物化视图需要基表数据；外键顺序减少导入失败 |
| 失败策略（导出） | 任一关键对象 DDL/数据读取失败即中止并删除临时文件 | 静默产出缺表的转储比失败更危险；错误里带 schema/对象名 |
| 失败策略（导入） | 默认遇错停止；已开启的事务回滚；可选继续 | 默认不留下半套数据；继续模式明确标注风险 |
| DROP | 不生成 | 避免把破坏性语义藏进默认导出；导入到空库 |
| MySQL 例程/触发器 | 导出时用 `DELIMITER` 包裹 | `SHOW CREATE` 的例程体含分号，必须靠客户端分隔符切分；同时兼容 `mysql` CLI |
| rqlite 事务 | 导入时跳过 `BEGIN/COMMIT/ROLLBACK` 与 `PRAGMA foreign_keys` | rqlite 驱动明确不支持事务；逐条自动提交 |
| 写盘 | 同目录临时文件 + 成功后原子重命名；权限 0600 | 取消/失败不留下可被误用的半截 `.sql` |

## 3. 入口与交互

### 3.1 右键菜单

`ui/sidebar.go` 的 `connRow` 菜单增加两项，放在「刷新元数据」之前：

```text
监控（若支持）
────────────────
导出整库 SQL…        ← 仅 engine.DriverMeta.Dump == true 时显示
导入 SQL 文件…       ← 同上
刷新元数据
编辑连接
────────────────
复制数据源
删除
```

菜单项只在数据源静态元数据允许时出现；点击后如果尚未连上，先走现有 `connectAsync`（或临时会话）加载 schema 列表，再打开弹窗。导出/导入进行中这两项禁用。

### 3.2 导出弹窗

固定尺寸（AGENTS 弹窗约定），建议 `640×520`：

```text
┌──────────────────────────────────────────────────────────┐
│ 导出整库 SQL — 生产库 (PostgreSQL)                       │
│                                                          │
│ 范围                                                     │
│  ┌────────────────────────────────────────────────────┐  │
│  │ [x] public                                          │  │
│  │ [ ] analytics                                       │  │
│  │ [x] 全选  [ ] 全不选        （单 schema 时隐藏此区） │  │
│  └────────────────────────────────────────────────────┘  │
│                                                          │
│ 内容   [ 仅结构 ] [ 仅数据 ] [ 结构 + 数据 ]  ← 默认      │
│                                                          │
│ 文件   [/home/zk/dump/prod_20261207_101500.sql   ] [浏览]│
│                                                          │
│ 加密   [ ] 使用 AES 加密                                  │
│        口令 [••••••••••••••••••••] [显示]               │
│        提示：口令用于派生 AES-256 密钥；请妥善保管。       │
│                                                          │
│ 状态   （进度条 / 单行状态）                              │
│                                                          │
│                                 [取消]  [开始导出]         │
└──────────────────────────────────────────────────────────┘
```

- 范围列表来自 `engine.SchemaLister.Schemas`；SQLite 单库时隐藏，显示只读文件名。
- 「全选 / 全不选」直接操作所有 schema 勾选；至少选择一个才能开始。
- 内容切换只影响是否写 DDL / 是否读数据；「仅数据」时仍然枚举表。
- 浏览按钮走 `mygo.Dialog.Save`，过滤器按是否加密给 `.sql` / `.sql.enc`；保存框负责覆盖确认。
- 口令输入默认掩码，可切换显示；**不落盘、不写日志、不写 `export.json`**。
- 导出开始后：输入控件禁用，按钮变「取消」；状态行显示 `正在导出 3/27 张表 · users · 1,204,331 行`。
- 完成后：`已导出 27 张表、1,204,331 行 → /path`，提供「打开所在文件夹」（复用 `app.RevealPath`）。
- 失败：单行错误 + Tooltip 看全文；保留弹窗让用户改路径/口令重试。
- 导出中关窗：复用现有“导出进行中，确定退出？”确认逻辑，阻止误关。

### 3.3 导入弹窗

固定尺寸，建议 `640×480`：

```text
┌──────────────────────────────────────────────────────────┐
│ 导入 SQL 文件 — 生产库 (PostgreSQL)                      │
│                                                          │
│ 文件   [/home/zk/dump/prod_20261207_101500.sql.enc] [浏览]│
│ 类型   加密转储（DBGDUMP v1）                            │
│ 口令   [••••••••••••••••••••] [显示]                    │
│                                                          │
│ 目标   [ public                                  ▼]      │
│                                                          │
│ [ ] 忽略错误继续（可能留下部分数据）                      │
│                                                          │
│ ⚠ 将执行文件中的 SQL，可能创建/修改/删除对象与数据。       │
│   请确认文件来源可信；v1 不生成 DROP，目标库应为空。       │
│                                                          │
│ 状态   已执行 12,345 条语句 · 48.2 MiB / 120 MiB · 第 88201 行│
│                                                          │
│                                 [取消]  [开始导入]         │
└──────────────────────────────────────────────────────────┘
```

- 选择文件后读取前 8 字节：`DBGDUMP\0` 为加密转储，显示口令输入；否则显示「明文 SQL」，隐藏口令。
- 目标 schema 用单选下拉；SQLite 隐藏该行。默认当前 schema/库。
- 开始后输入控件禁用，按钮变「取消」；状态行按 200ms 节流更新。
- 成功后：`已执行 N 条语句（M 张表）`，关闭弹窗，刷新该连接对象树/元数据缓存。
- 失败：停在弹窗，显示语句序号/行号/数据库错误；默认事务已回滚。
- 导入中关窗：与导出共用“进行中，确定退出？”确认。

## 4. 能力门控

新增一个**静态**元数据位（连接前就能决定菜单是否显示）：

```go
// engine/meta.go
type DriverMeta struct {
    ...
    Dump bool // 支持整库 SQL 转储与导入（关系型驱动）
}
```

各驱动 `init()` 里设置：

| 驱动族 | `Dump` | 说明 |
|---|---|---|
| sqlite / rqlite | true | 共用 `sqliteq` 能力 |
| mysql / mariadb / tidb | true | `SHOW CREATE` + `Stream` |
| postgres / timescaledb / neon / supabase | true | 现有 `ObjectDDLIn` + `Stream` |
| clickhouse | false | 本阶段不开启 |
| redis | false | 命令式控制台，不产出 SQL |

点击菜单后再做一次运行时校验，缺能力时 `toastError` 并说明：

- 导出结构：`Caps().Has(CapObjects)` 且 `Caps().Has(CapObjectDDL)`，且 `DriverMeta.ObjectTypes` 中至少一个 `DDL == true`。
- 导出数据：`Caps().Has(CapObjects)` 且会话实现 `engine.RowStreamer`。
- 导入：`Caps().Has(CapObjects)`；需要能执行任意语句（`Session.RunStatement` 总是存在）。
- 两者都需要能枚举表（`SchemaObjectLister`）。

不在 UI 里写 `switch kind`；方言差异收在 `engine.Family` 与 `app` 的导出/导入实现里。

## 5. 分层与文件

```text
ui/sqlfile.go              导出/导入菜单入口、弹窗、加密检测、后台执行、进度/取消、关窗守卫
ui/sqlfile_test.go         导出/导入 headless 交互与 headless 执行测试
app/dump.go                DumpOptions、对象计划、SQL 文本生成、原子写文件
app/dump_crypt.go          分块 AES-GCM 写入器/读取器、口令派生
app/import.go              ImportOptions、流式执行、进度、事务/回滚
app/dump_test.go           导出纯逻辑测试
app/import_test.go         导入纯逻辑测试
app/dump_integration_test.go  导出 → 导入 SQLite 真实文件回放测试
sql/splitter.go            方言感知的流式 SQL 语句切分器
engine/meta.go             DriverMeta.Dump / TableDDLIncludesIndexes
engine/session.go          Column.Generated、SequenceValuer
driver/*                  实现 Generated 列、Dump 标记、PG 序列值
locales/en.json, zh-Hans.json + 生成 catalog
```

依赖方向保持：`ui -> app -> engine`；`app/*` 不 import `ui`/`mygo`。加密逻辑放 `app`（复用 `sync` 的 `KCV` 约定），不放 `ui`。SQL 切分器放 `sql` 叶子包，`app` 只消费。

### 5.1 导出接口

```go
// app/dump.go
type DumpMode int

const (
    DumpStructure DumpMode = iota // 仅结构
    DumpData                      // 仅数据
    DumpBoth                      // 结构 + 数据
)

type DumpOptions struct {
    Kind      string   // 数据源 kind，决定方言
    Schemas   []string // 显式选中的 schema/库；SQLite 传 [""]
    Mode      DumpMode
    BatchRows int      // 每条 INSERT 最多多少行；默认 500
    Passphrase string   // 空 = 不加密
}

type DumpProgress struct {
    Phase      string // "planning" / "structure" / "data" / "finishing"
    Schema     string
    Object     string
    ObjectKind engine.ObjectKind
    Index      int // 当前对象序号（从 1 开始）
    Total      int // 计划中的对象总数
    Tables     int // 数据阶段已完成表数
    TableTotal int
    Rows       int64
    Bytes      int64
}

type DumpResult struct {
    Tables int
    Rows   int64
    Bytes  int64
}

// WriteDumpFile 负责临时文件、加密包装、成功重命名、失败清理。
func WriteDumpFile(ctx context.Context, path string, sess engine.Session, opt DumpOptions,
    progress func(DumpProgress)) (DumpResult, error)

// DumpDB 写出到任意 io.Writer，供测试与未来“导出到流”复用。
func DumpDB(ctx context.Context, w io.Writer, sess engine.Session, opt DumpOptions,
    progress func(DumpProgress)) (DumpResult, error)
```

进度回调必须节流（≥200ms 或每 500 行一次），并且只在后台协程里调用；UI 用 `win.Update` 回投。

### 5.2 导入接口

```go
// app/import.go
type ImportOptions struct {
    Kind          string
    Schema        string // 目标 schema/库；空 = 当前
    Passphrase    string // 加密文件必填
    ContinueOnError bool // 默认 false
}

type ImportProgress struct {
    Statements int64
    Bytes      int64
    TotalBytes int64
    Line       int
    Tables     int
}

type ImportResult struct {
    Statements int64
    Bytes      int64
    Tables     int
    Failed     int
    Warnings   []string
}

// ImportSQLFile 自动识别明文/加密文件，流式切分并执行。
func ImportSQLFile(ctx context.Context, path string, sess engine.Session, opt ImportOptions,
    progress func(ImportProgress)) (ImportResult, error)
```

### 5.3 管线

```mermaid
flowchart LR
  A[临时文件 .part] --> B[分块 AES-GCM 写入器<br/>可选]
  B --> C[bufio 1 MiB]
  C --> D[SQL 转储写入器]
  D --> E[DDL 文本]
  D --> F[INSERT 文本]
  S[engine.Session] --> P[对象计划/列元数据]
  S --> R[RowStreamer.Stream]
  R --> D
```

```mermaid
flowchart LR
  F[SQL 文件] --> G{DBGDUMP 头?}
  G -->|是| H[AES-GCM 分块解密]
  G -->|否| I[明文]
  H --> J[sql.Splitter]
  I --> J
  J --> K[语句]
  K --> L[Session.RunStatement]
  L --> M[事务/回滚/进度]
```

- 不加密时跳过 B，直接 `bufio -> file`。
- 加密写入器内部按固定块加密；`bufio` 保证不会对每个小写入做一次 GCM。
- 统计写入字节用 `countingWriter`，进度直接取计数，不额外拷贝。
- 导入用 `countingReader` 统计读取字节，`sql.Splitter` 提供行号。

## 6. 导出对象计划与顺序

### 6.1 枚举

- 按选中 schema 逐类型枚举：`engine.ObjectsPageOf`（内置驱动都实现 `PagedObjectLister`），页大小 500；没有分页能力时退回 `ObjectsOf`。
- 只处理 `DriverMeta.ObjectTypes` 中声明且 `DDL == true` 的类型；`DDL == false` 的索引/对象不生成结构。
- 数据阶段只读 `ObjectTable`；视图/物化视图不重复导出数据（物化视图由 DDL 重建）。
- 跳过系统 schema：驱动 `Schemas` 已排除；若用户手填 schema 不存在，计划阶段报错。

计划阶段只保存对象名/所属表/签名等轻量字段，不保存 DDL 正文；DDL 在写出阶段逐个取，避免几万张表的 DDL 全驻内存。

### 6.2 DDL 顺序

| 阶段 | 对象类型 | 原因 |
|---|---|---|
| 1 | Sequence（PG） | 列默认值 `nextval` 依赖序列 |
| 2 | Table | 基表 |
| 3 | Function / Procedure | 视图、触发器可能引用 |
| 4 | View | 依赖表与函数 |
| 5 | Data（`INSERT`） | 只对 Table |
| 6 | Materialized View | `CREATE ... AS` 默认会填充数据，需基表数据已就绪 |
| 7 | Index | 数据之后建索引更快 |
| 8 | Trigger | 数据之后创建，重放时不会触发业务逻辑 |
| 9 | Event（MySQL） | 与数据无依赖，放最后 |

- **MySQL 族**：`SHOW CREATE TABLE` 已包含索引与约束，**不再输出** `ObjectIndex`，否则重复建索引。为此给 `DriverMeta` 增加 `TableDDLIncludesIndexes bool`，MySQL 族设 true；SQLite/PG 设 false。
- **PostgreSQL**：`ObjectIndex` 列表会包含主键索引；重建主键索引会与 `CREATE TABLE ... PRIMARY KEY` 冲突。写出索引前用 `IndexesOf` 取该表的索引元数据，跳过 `Primary == true` 的索引。SQLite 的 `sqlite_autoindex_*` 也跳过。
- **SQLite 族**：`sqlite_master.sql` 为 NULL 的自动索引直接跳过；表 DDL 中已内联的 `UNIQUE` 不应再以索引形式重复。
- 视图之间的依赖顺序无法从现有接口获得，按名称排序输出；依赖链断裂时导入会报清晰错误。
- 同一对象取 DDL 返回 `ErrDDLUnsupported`/`ErrDDLNotFound`：若是计划阶段明确不应输出的对象（如自动索引）则跳过；否则中止并提示对象名，不静默吞掉。

### 6.3 数据表顺序

- 用 `engine.ForeignKeysOf(ctx, sess, schema, table)`（四个驱动族都实现 `CapForeignKeys`）构建表依赖图。
- Kahn 拓扑排序，同层按名称稳定排序；保证父表先于子表。
- 有环时回退到名称序，并在文件头写入提示；MySQL/SQLite 的前缀已关闭外键检查，循环依赖仍可能失败，导入时报告具体表。
- 视图/物化视图不参与数据顺序。

### 6.4 PG 序列当前值

只建序列不 `setval` 会让重放后的自增主键从初始值开始，后续插入主键冲突。增加一个可选接口：

```go
// engine/session.go
type SequenceValue struct {
    Schema string
    Name   string
    Last   int64
    Called bool
}

type SequenceValuer interface {
    SequenceValues(ctx context.Context, schema string) ([]SequenceValue, error)
}
```

PostgreSQL 族实现（查 `pg_sequences.last_value` + `is_called`），数据阶段结束后输出：

```sql
SELECT pg_catalog.setval('"public"."users_id_seq"', 1204331, true);
```

MySQL 的 `AUTO_INCREMENT` 已在 `SHOW CREATE TABLE` 里；SQLite 的 `sqlite_sequence` 会因显式插入自动推进。

## 7. 数据读取与 SQL 生成

### 7.1 列

对每张表调用 `engine.ColumnsOf(ctx, sess, schema, table)` 取列名与类型：

- 只把**可写列**放进 `SELECT` 和 `INSERT` 列清单。
- `engine.Column` 增加 `Generated bool`，各驱动填充：
  - MySQL：`information_schema.COLUMNS.EXTRA` 含 `VIRTUAL GENERATED` / `STORED GENERATED`。
  - PostgreSQL：`information_schema.columns.is_generated = 'ALWAYS'`；`pg_attribute.attgenerated <> ''`。
  - SQLite：`PRAGMA table_xinfo` 的 `hidden` 非 0（生成列、虚拟表隐藏列）。
  - ClickHouse 不在本期范围。
- 这样也能正确导出 MySQL 8 的 INVISIBLE 列（显式列名，不依赖 `SELECT *`）。
- 列元数据取不到或为空时退回 `Stream` 的 `onColumns`，此时无法排除生成列，记一条警告（v1 仅在异常驱动上发生）。

读取 SQL：

```sql
SELECT "col1", "col2" FROM "schema"."table"
```

标识符统一 `engine.QuoteIdent(kind, name)`；schema 为空时只引用表名。不加 `ORDER BY`（大表排序代价高，转储不要求行序）。

### 7.2 字面量

现有 `app.QuoteValueForType` 对二进制 `[]byte` 直接输出 `NULL`，这是结果导出和整库导出都不能接受的。新增：

```go
// QuoteDumpValue 按列类型与方言生成可重放的字面量。
func QuoteDumpValue(kind, dbType string, v any) string
```

| 值/类型 | 生成 |
|---|---|
| `nil` | `NULL` |
| 文本 | 方言字符串字面量（复用 `engine.QuoteString`） |
| 二进制列（BLOB/BYTEA/VARBINARY/…） | SQLite/MySQL：`X'00ff'`；PostgreSQL：`'\x00ff'::bytea` |
| 非 UTF-8 但列不是二进制 | 按二进制字面量输出（宁可导入报类型错，也不静默变 `NULL`） |
| `time.Time` | 见 §7.3 |
| 整数 | 十进制 |
| 浮点 | `strconv.FormatFloat(..., 'g', -1, 64)`；`NaN/Inf` 按方言输出（PG `'NaN'::float8`，MySQL 需单独测试，不能静默变 `NULL`） |
| `bool` | `1` / `0` |

现有 `QuoteValueForType` 的二进制分支改为调用 `QuoteDumpValue`，结果导出同样受益；补现有 `app/export_test.go` 的二进制用例。

### 7.3 时间

- 时间列用 `Column.Type` 判断形态（`TimeShapeOf` 已支持 MySQL/PG/SQLite 声明）。
- 日期/时间/日期时间输出不带时区的文本；**时间戳带时区**（PG `timestamptz`）必须保留偏移，否则重放会改变时刻：
  - PostgreSQL：输出 `'2026-01-01 12:00:00+08'` 并让目标列按 `timestamptz` 解析；
  - MySQL：前置 `SET TIME_ZONE='+00:00';`，驱动 `parseTime=true`（默认 UTC）返回的 `time.Time` 统一按 UTC 输出；
  - SQLite/rqlite：按声明类型输出原文本。
- 这部分要有真实数据库回放测试；没有时区的 `timestamp` 不做时区推断。

### 7.4 INSERT 批量

- 每条 `INSERT INTO <qualified> (<cols>) VALUES (...), (...);` 最多 500 行（`BatchRows`），或累计约 4 MiB 提前 flush。
- 单行超过 4 MiB 时仍单独成句。
- 空表不写 INSERT。
- 批量减少语句解析开销；内存上限由“一批行 + 当前行”决定，不随表大小增长。
- 数据阶段整体包一层 `BEGIN; ... COMMIT;`（SQLite、MySQL、PostgreSQL），rqlite 不加。

### 7.5 方言前后缀

| 族 | 前缀 | 后缀 |
|---|---|---|
| sqlite | `PRAGMA foreign_keys=OFF;` | `PRAGMA foreign_keys=ON;` |
| rqlite | 无 | 无（rqlite 不支持连接级事务/PRAGMA 保证） |
| mysql 族 | `SET NAMES utf8mb4; SET FOREIGN_KEY_CHECKS=0; SET UNIQUE_CHECKS=0; SET SQL_MODE='NO_AUTO_VALUE_ON_ZERO'; SET TIME_ZONE='+00:00';` | 恢复 `FOREIGN_KEY_CHECKS` / `UNIQUE_CHECKS` |
| postgres 族 | `SET client_encoding='UTF8'; SET standard_conforming_strings=on; SET statement_timeout=0; SET check_function_bodies=false;` | 无（不提升权限、不改 `session_replication_role`） |

数据阶段（`DumpData`/`DumpBoth` 且存在表）再包 `BEGIN; ... COMMIT;`；结构阶段不包（MySQL DDL 会隐式提交）。rqlite 不包。

文件头写注释说明：生成时间、db-g 版本、数据源 kind/版本、模式、范围、**“逐表读取，非一致性快照”**；不写 host/user/密码。

### 7.6 MySQL 例程/触发器

`SHOW CREATE TRIGGER/FUNCTION/PROCEDURE/EVENT` 返回的语句体可能含分号。导出时：

```sql
DELIMITER $$
CREATE DEFINER=... TRIGGER ... BEGIN ...; END$$
DELIMITER ;
```

- 选择 DDL 中不出现的分隔符：优先 `$$`，冲突时依次尝试 `//`、`$dbg$`。
- 去掉 DDL 末尾原有分号后再接自定义分隔符，避免 `;$$`。
- 其他对象类型仍用普通 `;`。
- 导入器识别 `DELIMITER` 指令，且不会把它发给数据库。

## 8. 加密与文件格式

整库文件可能很大，不能用 `app/sealBundle` 的全量 `Seal`。定义可流式解析的容器：

```text
magic[8]   "DBGDUMP\0"
version[1] 1
flags[1]   保留，必须为 0
iter[4]    PBKDF2 迭代次数（大端，600000）
salt[16]   PBKDF2 盐
prefix[8]  随机 nonce 前缀
kcv[3]     Key Check Value（AES-ECB(0^16) 前 3 字节）
records:
  len[4]  密文长度（大端）
  cipher  AES-GCM(plaintext chunk)
```

- 每块明文 1 MiB；nonce = `prefix[8] || uint32be(chunkIndex)[4]`。
- AAD = 头部 + `uint32be(chunkIndex)` + `last`（1 字节）。最后一块 `last=1`，允许零长度明文块；这样截断/重排/尾块删除都会认证失败。
- 口令：非空；PBKDF2-HMAC-SHA256，16 字节随机盐，600,000 次迭代，32 字节密钥（与 `.dbg` 一致的强度）。不提供原始 32 字节密钥模式。
- `kcv` 用 `sync.KCV` 生成，导入时先校验，口令错误/文件损坏立即失败。
- 文件后缀 `.sql.enc`；明文是纯 SQL 文本。
- 口令只存在于 `ui` 状态与本次后台闭包；不写 `export.json`、不写日志、错误信息不回显口令。
- 写盘：`<path>.part-<pid>`，`0600`；成功 `Close` 后 `os.Rename`；任何错误/取消 `os.Remove`。

### 8.1 解密读取器

```go
// app/dump_crypt.go
func NewDecryptReader(r io.Reader, passphrase string) (io.Reader, error)
```

- 解析并校验头部；`kcv` 不匹配返回 `ErrWrongPassphrase`。
- 按块读取、认证、输出明文；任何一块长度/认证失败返回 `ErrCorruptDump`。
- 不把整个文件读入内存；导入侧只持有一个 1 MiB 块。

## 9. 导入：语句切分

新增 `sql.Splitter`（`sql` 是纯叶包，只依赖标准库）：

```go
type Statement struct {
    Text  string
    Line  int // 起始行号（1 基）
    Index int // 第几条（1 基）
}

type Splitter struct { ... }

func NewSplitter(kind string, r io.Reader) *Splitter
func (s *Splitter) Next() (Statement, error) // io.EOF 结束
```

### 9.1 规则

- 按 `engine.Family` 选择词法差异（复用 `sql.lexFlagsFor` 的能力）：
  - PostgreSQL：`$tag$...$tag$` 整体视为字符串，函数体里的分号不切；支持嵌套 `/* */`。
  - MySQL：字符串内 `\` 转义、`#` 行注释。
  - SQLite/rqlite：通用 SQL 引号；触发器体按 `BEGIN`/`CASE` 栈处理。
- 单/双引号、反引号、行注释、块注释内的分隔符不切。
- UTF-8 BOM 在文件开头剥离；按字节扫描，不破坏多字节字符。
- **MySQL `DELIMITER` 指令**：行首（语句外）识别 `DELIMITER <token>`，切换当前分隔符，不产生语句。db-g 导出的例程/触发器依赖它。
- **SQLite 触发器**：语句以 `CREATE ... TRIGGER` 开头时，`BEGIN`/`CASE` 入栈、`END` 出栈；栈非空时 `;` 不切。这样 `CREATE TRIGGER ... BEGIN ...; ... END;` 作为一个语句返回。
- **PostgreSQL**：`CREATE FUNCTION ... AS $$ ...; ... $$;` 由 dollar-quote 词法整体吞掉，无需块栈。
- 单条语句最大 64 MiB；超过报错（防止损坏文件导致 OOM）。正常导出的批量 INSERT 远小于此。
- 未闭合字符串/注释/dollar quote 在文件末尾报错，带行号。
- 不支持的语法（MySQL 例程体但无 `DELIMITER`、psql `COPY FROM stdin`、`\` 元命令）明确报错，不猜测。

### 9.2 测试

- 引号、反引号、双引号、`--`/`#`/`/* */`（含嵌套）内的分号。
- PostgreSQL dollar quote（含 `$function$`、`$1` 占位符不应误判）。
- MySQL 反斜杠转义、`DELIMITER` 切换、例程体。
- SQLite 触发器 `BEGIN...END` 与内部 `CASE...END`。
- BOM、空文件、只有注释、未闭合、超长语句、CRLF。

## 10. 导入：执行模型

### 10.1 文件识别与目标

- 打开文件后读取前 8 字节：
  - `DBGDUMP\0` → 加密转储，要求 `opt.Passphrase` 非空；用 `NewDecryptReader` 包一层。
  - 否则按明文 SQL；`Passphrase` 忽略。
- 目标 schema：`opt.Schema` 非空且会话实现 `engine.SchemaSwitcher` 时，执行前 `UseSchema(ctx, schema)`。SQLite/rqlite 无 schema，忽略。
- 目标库已有对象不由工具清理；`CREATE` 冲突按数据库错误处理。

### 10.2 逐条执行

- `sess.RunStatement(ctx, stmt.Text)`；结果丢弃（`SELECT` 只用于 `setval` 等副作用）。
- 事务控制语句（`BEGIN`、`START TRANSACTION`、`COMMIT`、`ROLLBACK`）：
  - MySQL/PostgreSQL/SQLite：原样执行并跟踪 `inTx`。
  - rqlite：跳过并记录 warning（rqlite 驱动 `Begin` 明确返回“不支持事务”）。
- 四个驱动族的会话都 `SetMaxOpenConns(1)`，因此文件中的 `BEGIN/COMMIT` 与后续语句落在同一连接；不要用连接池默认值。
- 统计 `CREATE TABLE` 数量作为「表数」；不解析完整 DDL。
- 语句间不自动加事务；依赖文件自身的 `BEGIN/COMMIT`（db-g 导出的数据段已包好）。

### 10.3 错误与回滚

- 默认 `ContinueOnError=false`：第一条失败即停止。
- 失败时若 `inTx`，用独立超时（5s）执行 `ROLLBACK`；回滚失败则把两个错误都报告。
- `ContinueOnError=true`：回滚当前事务后继续下一条；最终 `ImportResult.Failed > 0`，UI 明确显示「部分语句失败」。
- 取消（context canceled）：同失败处理；已提交的语句无法撤销。
- MySQL 的 DDL 会隐式提交，回滚只能覆盖当前事务内的 DML；文件头/弹窗提示这一点。
- 错误文案包含：语句序号、起始行号、`app.ErrorText(err)`；不记录完整 SQL 正文（可能含敏感数据），UI 只展示截断后的语句片段（如有需要）。

### 10.4 进度

- 读取字节 / 文件总字节（`os.Stat`）、已执行语句数、当前行号、已建表数。
- 每 200ms 或每 500 条语句回调一次；加密文件按密文字节计。
- 完成：`已执行 N 条语句（M 张表）`；失败：`第 N 条（第 L 行）失败：...`。

### 10.5 导入后刷新

- 成功（或部分成功）后：
  - `a.closeViewersOf(connID)`：对象可能已变更，关闭该连接的表视图/监控标签。
  - `a.refreshConnMeta(connID)`：清内存与磁盘元数据缓存。
  - `a.reloadTree()` / 展开该连接，重新拉对象树。
- 日志：`app.LogInfo("import", "sql", "conn", id, "statements", n, "tables", m, "bytes", b, "failed", f, "encrypted", bool, "duration", d)`；不记口令、不记 SQL 正文。

## 11. 并发、会话、取消

- UI 线程只做：收集弹窗字段、打开/关闭弹窗、把进度写回状态。
- 后台协程：
  1. 用 `engineProfile(p)` 打开**独立**会话（`engine.Open` + `Open(ctx)`，5s 超时）。
  2. `defer sess.Close()`。
  3. 导出调 `app.WriteDumpFile`；导入调 `app.ImportSQLFile`。
- 独立会话不进入 `a.session.Sessions`，不受 6 个 LRU 会话淘汰影响；导出/导入期间会临时多一条连接。
- 例外：SQLite `:memory:` 无法通过新会话看到同一份内存库，检测到 `kind == "sqlite" && path == ":memory:"` 时复用现有 `sessionFor(connID)`，不关闭。
- 取消：`context.WithCancel(context.Background())`，存进弹窗状态；取消按钮触发 `cancel()`。驱动 `Stream`/`RunStatement` 用 `QueryContext`/`ExecContext`，取消后返回错误。
- 导出失败/取消：删除 `.part`，状态显示错误；已完成的正式文件不受影响。
- 关窗守卫：`root` 的关闭处理同时检查结果导出、整库导出、整库导入，任一忙时弹确认。

## 12. 国际化

新增文案全部进 `locales/en.json`（源语言）与 `zh-Hans.json`，UI 只调生成的 `locales.Xxx()`。建议 key：

```text
connMenuDump                 导出整库 SQL…
connMenuImport               导入 SQL 文件…
dumpTitle                    导出整库 SQL — {name}
dumpScope                    范围
dumpScopeAll                 全选
dumpScopeNone                全不选
dumpContent                  内容
dumpModeStructure            仅结构
dumpModeData                 仅数据
dumpModeBoth                 结构 + 数据
dumpFile                     文件
dumpBrowse                   浏览…
dumpEncrypt                  使用 AES 加密
dumpPassphrase               口令
dumpPassphraseHint           口令用于派生 AES-256 密钥；请妥善保管
dumpShowKey                  显示
dumpHideKey                  隐藏
dumpStart                    开始导出
dumpCancel                   取消
dumpPlanning                 正在准备对象列表…
dumpProgress                 正在导出 {index}/{total} · {object} · {rows} 行
dumpDone                     已导出 {tables} 张表、{rows} 行 → {path}
dumpFailed                   导出失败：{err}
dumpNeedPassphrase           请输入加密口令
dumpNeedPath                 请选择保存路径
dumpNoSchemas                该数据源没有可导出的库/schema
dumpUnsupported              该数据源不支持整库 SQL 导出
dumpCloseConfirm             正在导出，确定退出？

importTitle                  导入 SQL 文件 — {name}
importKindEncrypted          加密转储（DBGDUMP v1）
importKindPlain              明文 SQL
importTarget                 目标
importContinueOnError        忽略错误继续（可能留下部分数据）
importWarning                将执行文件中的 SQL，可能创建/修改/删除对象与数据。请确认文件来源可信；v1 不生成 DROP，目标库应为空。
importStart                  开始导入
importCancel                 取消
importProgress               已执行 {statements} 条语句 · {bytes} / {total} · 第 {line} 行
importDone                   已执行 {statements} 条语句（{tables} 张表）
importFailed                 第 {index} 条（第 {line} 行）失败：{err}
importNeedPassphrase         请输入加密口令
importNeedFile               请选择 SQL 文件
importCloseConfirm           正在导入，确定退出？
```

带参数的 key 在源目录补 `@key.placeholders` 类型。

## 13. 测试

### 13.1 导出 `app` 单元测试

- 模式：仅结构不出现 `INSERT`；仅数据不出现 `CREATE TABLE`；结构+数据顺序正确（表 → INSERT → 索引/触发器）。
- 对象顺序：序列/表/视图/物化视图/索引/触发器；MySQL 不输出索引 DDL；PG 跳过主键索引；SQLite 跳过 `sqlite_autoindex_*`。
- 数据表顺序：外键依赖父表先出；环回退名称序。
- 标识符：schema 与表名含引号/中文/大写；`QuoteIdent` 正确。
- 字面量：引号、反斜杠、换行、NUL、非 UTF-8 二进制、`time.Time` 各形态。
- 生成列：`Generated=true` 不出现在 SELECT/INSERT 列表。
- 批量：超过 `BatchRows` 拆句；空表无语句。
- MySQL 例程：`DELIMITER` 包裹、分隔符冲突回退。
- 失败：DDL 错误、`Stream` 中途错误、`ctx` 取消，均返回错误且不留下目标文件。
- 加密：多块 round-trip；错误口令、截断尾块、篡改中间块、重排块、改 header 均失败。

### 13.2 导入 `app`/`sql` 单元测试

- `sql.Splitter`：§9.2 全部用例。
- 明文/加密：`DBGDUMP` 头识别；错误口令；截断/篡改。
- 执行：语句顺序、`CREATE TABLE` 计数、事务控制跟踪、错误回滚、`ContinueOnError`、取消。
- rqlite 桩：跳过 `BEGIN/COMMIT` 与 `PRAGMA foreign_keys` 并产生 warning。
- 空文件、只有注释、BOM、超长语句、未闭合语句。
- 目标 schema：`UseSchema` 只调用一次且只对支持切换的会话。

### 13.3 SQLite 集成回放（最强验收）

`app/dump_integration_test.go`：

1. 建临时 SQLite 文件：两张有外键的表、主键、唯一索引、普通索引、视图、触发器、BLOB、含引号/换行文本、生成列、`CASE` 触发器体。
2. 用真实 `sqlite` 驱动导出（明文与加密各一次）。
3. 用 `app.ImportSQLFile` 导入到新的 SQLite 文件（加密文件带口令）。
4. 比较表/索引/视图/触发器存在性、行数、关键列值；再插入一行验证自增/触发器行为。
5. 反向：导入一个会失败的语句，确认默认停止且当前事务回滚；`ContinueOnError` 时确认后续语句执行并返回 `Failed`。

### 13.4 UI headless

- Redis/ClickHouse 连接右键没有导出/导入项；PG/SQLite 有。
- 导出弹窗默认模式、范围全选/全不选、至少一个 schema、口令必填、加密开关。
- 导入弹窗选择加密文件后显示口令、明文文件隐藏口令；目标 schema 下拉；错误提示。
- 导出/导入中状态与取消按钮；完成后状态含路径/语句数。
- 关窗确认。

### 13.5 手动验收

- 本地 SQLite 文件；MySQL/PostgreSQL 用测试容器或用户库。
- 检查大表导出期间内存平稳、UI 可取消、取消后无 `.part` 残留。
- 导出后立即用 db-g 导入到新库；再用 `sqlite3`/`psql`/`mysql` 重放同一文件核对。
- 加密文件用错误口令应明确失败。

## 14. 实施阶段

1. **引擎契约**：`Column.Generated`、`DriverMeta.Dump`、`TableDDLIncludesIndexes`、`SequenceValuer`；各驱动填充与单元测试。
2. **导出核心（明文）**：`DumpOptions`、对象计划、DDL/数据写出、原子文件；先打通 SQLite，补集成回放。
3. **导出方言细节**：MySQL/PG 的前后缀、二进制/时间、索引去重、PG 序列值、MySQL `DELIMITER`；补纯逻辑测试。
4. **加密**：`app/dump_crypt.go` 写入器/读取器 + 格式测试；接入 `WriteDumpFile`。
5. **导入切分器**：`sql.Splitter` + 方言测试；先覆盖明文 SQLite。
6. **导入执行**：`app.ImportSQLFile`、事务/回滚、进度、加密识别、rqlite 跳过规则；补集成回放。
7. **UI**：右键菜单、导出/导入弹窗、schema 加载、后台执行、进度/取消/关窗守卫、导入后刷新；i18n 与 headless 测试。
8. **文档**：`Readme.md` 功能概览、`Guide.md` 数据源章节、`TODO.md` 勾选；跑 `make ci` 与 `make test`。

## 15. 风险与已知限制

| 风险/限制 | 说明 | 处理 |
|---|---|---|
| 非一致性快照 | 逐表读取，导出期间其他写入可能只进入部分表 | 文件头与弹窗提示；强一致留作驱动级快照后续 |
| PG DDL 不完整 | 现有 `ObjectDDLIn` 只重建列/类型/非空/默认/主键，缺外键、唯一约束、注释、identity、授权 | 文档明确；后续补 `pg_dump` 级元数据或专用导出器 |
| 视图依赖 | 无法获知视图间依赖，按名称输出 | 导入失败时报清晰对象名；后续按依赖排序 |
| 大事务 | 数据阶段整体 `BEGIN/COMMIT` 可能产生大 undo/WAL | 提供批量大小内部常量；失败可重试；后续可加“每表提交”选项 |
| 目标库已有对象 | v1 不生成 `DROP` | 导入到空库；后续加“先 DROP 同名对象”高级选项 |
| 权限 | 某些对象 DDL 需要额外权限 | 失败即中止并提示对象；不静默跳过 |
| 临时多一条连接 | 独立导出/导入会话不计入 LRU | 结束关闭；UI 可提示 |
| 超大数据 | 单表无 `ORDER BY`，依赖数据库 Cursor | `Stream` 流式读取；避免 `COUNT(*)` 预统计 |
| rqlite 无事务 | 驱动 `Begin` 明确不支持 | 导入跳过事务控制/PRAGMA；逐条提交，失败可能留下部分数据 |
| MySQL DDL 隐式提交 | 回滚不能撤销已执行的 DDL | 弹窗提示；导入到空库 |
| 第三方 MySQL 例程 | 没有 `DELIMITER` 时无法可靠切分例程体 | 明确报错；db-g 导出的文件带 `DELIMITER` |
| 外部 SQL 语法 | 不支持 `COPY ... FROM stdin`、psql 元命令、MySQL `source` | 明确报错，不猜测 |

## 16. 已定决策

1. **加密口令**：只接受口令，不接受原始 32 字节密钥；口令经 PBKDF2 派生 AES-256 密钥。
2. **范围选择**：导出设置弹窗内多选 schema/库，提供「全选 / 全不选」；默认当前库/当前 schema。
3. **DROP**：v1 不生成 `DROP` 语句；导入到空库/空 schema。
4. **连接**：接受导出/导入期间临时多一条数据库连接；结束后关闭。
5. **驱动范围**：先只开启 SQLite、rqlite、MySQL 族、PostgreSQL 族；ClickHouse/Redis 关闭 `Dump`。
6. **导入错误策略**：默认遇错停止并回滚当前事务；可选「忽略错误继续」。
7. **rqlite 事务**：由于驱动不支持事务，导入时跳过 `BEGIN/COMMIT/ROLLBACK` 与 `PRAGMA foreign_keys`，并在结果中提示。
