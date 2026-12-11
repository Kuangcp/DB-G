# DuckDB 数据源支持设计

- 日期：2026-12-11
- 状态：已按 sidecar 插件实现（`plugins/duckdb`）；驱动/目录/方言/计划/流式/序列
  推进已落地。第 3 节的共享库由插件包的 `lib/` 携带，而非本体 `resources/`。
- 关联：插件化方案见 `docs/superpowers/specs/2026-12-11-plugin-architecture-design.md`。
- 目标读者：db-g 驱动、UI、打包发布维护者

## 1. 结论与范围

DuckDB 可以作为本地文件数据源接入，交互形态与 SQLite 接近：连接弹窗选文件（或
`:memory:`）、SQL 控制台、对象树、表/视图/索引/序列、DDL、列目录、表统计、外键、执行
计划、整库导出/导入。

但有一个硬约束必须先解决：**官方 `duckdb-go` 依赖 CGO，而 db-g 强制
`CGO_ENABLED=0`**。因此不能直接使用官方驱动，采用运行时加载 `libduckdb` 的
purego 驱动（`github.com/fpt/go-pduckdb`）。这决定了发布包必须携带对应平台的
DuckDB 共享库，详见第 3 节。

### 1.1 本期目标

- 新建/编辑连接：本地 `.duckdb` 文件与 `:memory:`；支持连接参数、查询超时、测试连接。
- SQL 控制台：执行、取消排队、分页结果、结果预算、多语句、导出。
- 对象树：`table` / `view` / `index` / `sequence`；schema 切换；对象 DDL。
- 表视图：数据页、结构页（列/索引）、DDL 页；`Ctrl+Enter` 刷新。
- 能力位：对象、列、索引、取更多、DDL、统计、外键、执行计划、EXPLAIN ANALYZE。
- 整库导出/导入（复用 `app.DumpDB` / `app.ImportSQLFile`）。
- SQL 补全、格式化、切分与高风险 SQL 规则识别 DuckDB 方言。
- 全平台发布：Linux amd64、Windows amd64、macOS universal。

### 1.2 本期明确不做

| 能力 | 原因 |
|---|---|
| 结果网格直接编辑 | 上游驱动参数化 `Exec` 的 `RowsAffected` 不可靠（fpt/go-pduckdb #23），提交前无法保证“影响行数 = 1”。先只读，修好后再开 `CapEditableResult`。 |
| 监控仪表盘 | DuckDB 没有可枚举的运行中查询/会话目录，进程页无法做完整；本期 `Monitor: false`。 |
| 触发器对象 | DuckDB 2.0 才提供 `duckdb_triggers()`；本期对象树不含 trigger，避免 1.5 运行时直接报错。 |
| ATTACH 的多数据库浏览 | UI 现有 schema 维度只有一层；本期只浏览 `current_database()`，`ATTACH` 的库不进入树。 |
| MotherDuck / 远程 DuckDB | 不属于本地文件数据源。 |
| 扩展管理界面 | 扩展安装/加载仍通过 SQL 完成。 |

## 2. 驱动选型与可行性验证

### 2.1 候选

| 方案 | CGO | 结论 |
|---|---|---|
| `github.com/duckdb/duckdb-go/v2` | 必需 | 违反 `CGO_ENABLED=0`，且 Windows/macOS 交叉构建需要 C 工具链，排除。 |
| `github.com/fpt/go-pduckdb` v0.4.0 | 不需要 | 使用 purego 在运行时 `dlopen` `libduckdb`；与现有构建约束一致，采用。 |
| DuckDB WASM + wazero | 不需要 | 生态不成熟，性能与类型支持不可控，不作为生产路径。 |
| 调用 `duckdb` CLI 子进程 | 不需要 | 无事务/结果类型/取消语义，且要求用户另装 CLI，排除。 |

`go-pduckdb` 要求 Go ≥ 1.25（项目是 1.27）和 purego ≥ v0.11；它自带
`database/sql` 驱动，注册名 `duckdb`。

### 2.2 已验证事实

在本机用临时模块验证：

```bash
CGO_ENABLED=0 go get github.com/fpt/go-pduckdb@v0.4.0
CGO_ENABLED=0 go build ./...
```

- 编译通过，二进制不链接 DuckDB。
- `sql.Open("duckdb", ":memory:")` 本身不加载库，返回 nil。
- 没有 `libduckdb` 时，第一次真正的 `Ping`/语句返回：
  `failed to load DuckDB library from any standard location`。
- 因此驱动注册可以在 `init()` 里无条件执行；`TestAllConnKindsLinked` 不会因为开发机
  没装共享库而失败。缺库必须在 `Open` 里用 `PingContext` 暴露，并映射成可本地化的
  用户错误。

### 2.3 运行时版本

发布包固定携带 **DuckDB 2.0.0 LTS** 共享库；驱动支持 2.0.x，1.5.x 做尽力兼容：

- `SELECT version()` 取版本，`ServerInfo.Version` 去掉前缀 `v`。
- 低于 2.0 时记一条 WARN，不阻断连接；仅 `duckdb_columns().is_generated` 这类 2.0
  才有的列按版本降级（`Generated=false`）。
- 共享库 ABI 由 C API 保证稳定，但驱动仍可能遇到版本差异；所有版本判断集中在
  `driver/duckdb`，不要散落到 UI。

## 3. 共享库分发与查找

### 3.1 为什么必须随包分发

DuckDB 不是纯 Go 实现。`go-pduckdb` 只提供胶水，运行时必须有：

- Linux：`libduckdb.so`（glibc 构建）
- macOS：`libduckdb.dylib`（官方提供 universal 构建）
- Windows：`duckdb.dll`

让用户自己装系统库对桌面客户端不可接受；发布包必须自带。

### 3.2 资源布局

利用 mygo 的平台资源目录约定（见 mygo `docs/distribution.md`）：

```
resources/
  linux-amd64/duckdb/libduckdb.so
  windows-amd64/duckdb/duckdb.dll
  darwin/duckdb/libduckdb.dylib        # 官方 universal 共享库
  duckdb/LICENSE                        # DuckDB MIT 许可证
```

- 打包后统一落在 `App.Path(PathResources)` 下：
  - Linux/Windows：可执行文件旁的 `duckdb/` 目录；
  - macOS：`DB-G.app/Contents/Resources/duckdb/`。
- mygo 会自动签名 macOS 资源里的 Mach-O 库；`duckdb/LICENSE` 随包分发。
- 二进制不进 Git：`.gitignore` 忽略 `resources/*/duckdb/*.so` / `*.dylib` / `*.dll`。
- 本地开发不强制下载；开发机可装系统包、设 `DUCKDB_LIBRARY_PATH`，或跑
  `make duckdb-lib`（新增目标，按当前平台下载固定版本到 resources）。

### 3.3 查找顺序

`driver/duckdb` 不能 import mygo，因此按可执行文件位置和当前工作目录探测，纯标准库：

1. 用户显式设置的 `DUCKDB_LIBRARY_PATH`：原样交给 go-pduckdb，不再覆盖。
2. macOS：`<exeDir>/../Resources/duckdb/libduckdb.dylib`。
3. `<exeDir>/duckdb/<libname>`（Linux/Windows 打包布局）。
4. 开发布局：`<cwd>/resources/<GOOS>-<GOARCH>/duckdb/<libname>`，再
   `<cwd>/resources/duckdb/<libname>`。
5. 都没有时交给 go-pduckdb 的系统路径查找（`/usr/local/lib`、`/opt/homebrew/lib` 等）。

找到后在一次性的 `sync.Once` 里 `os.Setenv("DUCKDB_LIBRARY_PATH", path)`，必须在第一次
`sql.Open` 前完成。找不到时不提前失败，让 `PingContext` 返回上游错误，再翻译成
`ErrDuckDBLibraryMissing`。

### 3.4 发布流水线

`.github/workflows/release.yml` 在 `go tool mygo build` 前下载固定版本资产并校验
SHA-256：

- Linux：`duckdb-shared-libs-linux-amd64.tar.gz` → `resources/linux-amd64/duckdb/`
- Windows：`duckdb-shared-libs-windows-amd64.tar.gz` → `resources/windows-amd64/duckdb/`
- macOS：`duckdb-shared-libs-osx-universal.tar.gz` → `resources/darwin/duckdb/`

需要同步修改：

- `mygo.json` 的 Linux `comment` 与项目描述，加入 DuckDB。
- `docs/release.md` 记录固定版本、校验值、升级步骤。
- `packaging/install.sh` 不需要改（归档整体解包）。
- 升级 DuckDB 时只改版本号与校验值，驱动侧只更新兼容性测试。

### 3.5 体积与运行时依赖

共享库会让每个安装包增加数十 MB，更新归档同样变大。发布前记录实际体积并写入
`docs/release.md`。Linux 共享库依赖系统 `libstdc++`/`libgcc`；Windows 可能需要
VC++ 运行库；这些与用户系统有关，缺库时的原始动态链接错误要原样保留并附上安装提示。

## 4. 驱动结构

```
driver/duckdb/
  duckdb.go      # Register、Profile→DSN、Open/Close、ServerInfo、元数据
  session.go     # RunStatement、query/exec、分页与预算、Stream、Explain
  catalog.go     # schema/对象/列/索引/DDL/统计/外键
  params.go      # 连接参数 → DSN query string、默认设置
  library.go     # 共享库探测与 DUCKDB_LIBRARY_PATH
  duckdb_test.go # 无库单测
  integration_test.go // 有库集成测试，缺库 skip
```

### 4.1 注册元数据

```go
engine.Register("duckdb", engine.DriverMeta{
    Order: 12, Label: "DuckDB",
    NoDatabase: true,      // 单数据库，不显示“数据库”输入
    LocalFile: true,       // 新增：路径型数据源
    AllowMissingFile: true,// 新增：打开时允许创建新库文件
    DSNOptions: true,      // 新增：连接弹窗显示“连接参数”
    QuoteIdent: engine.QuoteIdentFunc("duckdb"),
    Monitor: false,
    Dump: true,
    ObjectTypes: []engine.ObjectType{
        {Kind: engine.ObjectTable, DDL: true},
        {Kind: engine.ObjectView, DDL: true},
        {Kind: engine.ObjectIndex, DDL: true},
        {Kind: engine.ObjectSequence, DDL: true},
    },
}, openSession)
```

`Order: 12` 放在 SQLite（10）与 rqlite（15）之间。`NoDatabase` 与 rqlite 语义一致；
DuckDB 的 schema 仍由 `SchemaLister`/`SchemaSwitcher` 提供。

### 4.2 DSN 与连接参数

`engine.Profile.DSN` 就是数据库文件路径（与 SQLite 一致），支持 `:memory:`。

- 用户参数走 `engine.Params`（`key=value`，空格/`&`/换行分隔），转成
  `url.Values.Encode()` 拼在路径后：
  `game.duckdb?threads=4&access_mode=READ_ONLY`。
- 路径本身含 `?` 时明确报错，避免被 go-pduckdb 当成设置分隔符（Linux 文件名可出现）。
- 默认追加安全设置，用户参数可覆盖：
  - `autoinstall_known_extensions=false`：不在执行 SQL 时静默联网安装扩展；
  - `autoload_known_extensions` 保持 DuckDB 默认；
  - `allow_unsigned_extensions` 保持默认 false。
- 不默认 `access_mode=READ_ONLY`；用户需要只读时自己传。
- 不自动设置时区、线程数或内存上限，保持 DuckDB CLI 行为。

### 4.3 会话

```go
type session struct {
    db      *sql.DB
    path    string
    name    string // 底栏显示：文件名或 memory
    version string
}
```

- `Open`：
  1. `locateLibrary()`（只设置一次环境变量）；
  2. `sql.Open("duckdb", dsn)`；
  3. `SetMaxOpenConns(1)`、`SetMaxIdleConns(1)`、`SetConnMaxIdleTime(0)`；
  4. `PingContext`（此时才会加载共享库/打开文件，错误在这里暴露）；
  5. 查询 `version()` 与 `current_database()`。
- 只保留一个连接：DuckDB 单文件写入需要单写者；`:memory:` 的库也随连接存活，
  连接池一旦换连接数据就丢了。不要用会话级互斥锁代替连接池限制，让
  `database/sql` 在等待连接时响应 context。
- `Close` 直接关闭 `*sql.DB`；即使 `Open` 失败也允许调用。
- `ServerInfo`：数据库名用文件基名（`:memory:` → `memory`），版本去掉 `v` 前缀。
- 事务接口本期不实现（`CapEditableResult` 未开，没人用）；等结果编辑开启时再补
  `Begin`/`Commit`/`Rollback`。

### 4.4 执行语义

`RunStatement` 按首关键字区分查询与执行：

- 查询：`SELECT`、`WITH`、`VALUES`、`FROM`（DuckDB 支持 FROM 开头）、`TABLE`、
  `PRAGMA`、`EXPLAIN`、`DESCRIBE`、`SHOW`、`SUMMARIZE`、`CALL`、`PIVOT`、`UNPIVOT`。
- 其余走 `ExecContext`，返回 `Affected`。
- 查询读取逻辑与 `sqliteq` 对齐，但不复用 `sqliteq`（目录 SQL 完全不同）：
  - 列名 + `ColumnTypes()`；
  - 每行 `Scan` 到 `[]any`，字符串/字节超过 1 MiB 截断并置 `Truncated`；
  - 按 `engine.PageSize(ctx)` 读取，读满一页置 `HasMore`；
  - 按 `engine.ResultBudget(ctx)` 统计预算；每 64 行上报 `QueryProgress`；
  - 每行检查 `ctx.Err()`，取消后立刻返回。
- `Stream`（`engine.RowStreamer`）供整库导出：不设行数预算，但仍检查 context 和
  单元格上限。
- 已知限制：go-pduckdb 只在语句开始前检查 context，**执行中的查询无法中断**。
  UI 的查询超时会让调用方先返回，但 DuckDB 仍在后台跑，直到驱动返回前该会话的
  唯一连接不会释放。设计上：
  - 排队等待由 `database/sql` 按 context 取消；
  - 执行中记录 WARN（`exec` tag，含耗时与语句首关键字，不记完整 SQL 之外的敏感值）；
  - 在 `Guide.md` 说明取消/超时的行为；
  - 后续优先推动上游暴露 `duckdb_interrupt`，或 fork 一个最小补丁，不在本期做。

### 4.5 执行计划

- `Explain(ctx, sql, opts)`：
  - 普通：`EXPLAIN <sql>`；
  - Analyze：`EXPLAIN ANALYZE <sql>`，仅允许 SELECT 类语句。
- 结果列是 `explain_key` / `explain_value`，取 `physical_plan` 行交给
  `ai/plan.Parse("duckdb", …)`。
- `ai/plan` 新增 `parseDuckDB`：按 `╭─ Operator ─╮` / `│ key: value │` 解析物理计划树，
  识别 `~N rows` 估算与 `Table:`/`Projections:`/`Filters:` 等字段；解析失败返回错误，
  UI 已有回退到原始结果的路径。
- `CapExplainAnalyze` 打开；DuckDB 支持 `EXPLAIN ANALYZE`。

## 5. 能力位

| 能力位 | 本期 | 说明 |
|---|---|---|
| `CapObjects` | ✅ | `duckdb_tables/views/indexes/sequences` |
| `CapColumns` | ✅ | `duckdb_columns` + `duckdb_constraints` 补主键 |
| `CapIndexes` | ✅ | `duckdb_indexes`；列名从 `sql` 尽力解析 |
| `CapFetchMore` | ✅ | 派生表 `LIMIT/OFFSET` |
| `CapObjectDDL` | ✅ | 各 `duckdb_*` 的 `sql` 列 |
| `CapObjectStats` | ✅ | 估算行数/列数/索引数 + 数据库级大小 |
| `CapForeignKeys` | ✅ | `duckdb_constraints` 的 `FOREIGN KEY` |
| `CapExplain` | ✅ | 物理计划 |
| `CapExplainAnalyze` | ✅ | `EXPLAIN ANALYZE` |
| `CapEditableResult` | ❌ | 上游 `RowsAffected` 参数化 bug，见 1.2 |
| `CapKeys` / `CapKeyEdit` | ❌ | 非键值数据源 |
| 监控 `DriverMeta.Monitor` | ❌ | 无查询目录，见 1.2 |

## 6. 元数据查询

所有查询都参数化，并统一过滤：

```sql
database_name = current_database()
AND NOT internal          -- 适用时
AND schema_name = ?       -- schema 为空时用 current_schema()
```

### 6.1 Schema

```sql
SELECT schema_name
FROM duckdb_schemas()
WHERE database_name = current_database() AND NOT internal
ORDER BY schema_name
```

`main` 是默认用户 schema；`information_schema` / `pg_catalog` 被 `internal` 过滤。

### 6.2 对象计数与分页

```sql
-- 表
SELECT COUNT(*) FROM duckdb_tables()
WHERE database_name = current_database() AND schema_name = ? AND NOT internal;

SELECT table_name, comment FROM duckdb_tables()
WHERE database_name = current_database() AND schema_name = ? AND NOT internal
ORDER BY table_name LIMIT ? OFFSET ?;

-- 视图
SELECT COUNT(*) FROM duckdb_views()
WHERE database_name = current_database() AND schema_name = ? AND NOT internal;

SELECT view_name, comment FROM duckdb_views()
WHERE database_name = current_database() AND schema_name = ? AND NOT internal
ORDER BY view_name LIMIT ? OFFSET ?;

-- 索引
SELECT COUNT(*) FROM duckdb_indexes()
WHERE database_name = current_database() AND schema_name = ?;

SELECT index_name, table_name, comment FROM duckdb_indexes()
WHERE database_name = current_database() AND schema_name = ?
ORDER BY index_name LIMIT ? OFFSET ?;

-- 序列
SELECT COUNT(*) FROM duckdb_sequences()
WHERE database_name = current_database() AND schema_name = ?;

SELECT sequence_name, comment FROM duckdb_sequences()
WHERE database_name = current_database() AND schema_name = ?
ORDER BY sequence_name LIMIT ? OFFSET ?;
```

- 索引对象的 `Owner` 填 `table_name`，对象树才能显示“所属表”。
- 临时对象也在 `duckdb_*` 里，会出现在当前会话的树中；这是用户可见的真实对象。
- 触发器、函数、宏本期不枚举。

### 6.3 列

```sql
SELECT c.column_name,
       c.data_type,
       c.is_nullable,
       c.comment,
       c.is_generated,          -- < 2.0 时用 FALSE
       COALESCE((
         SELECT TRUE FROM duckdb_constraints() k
         WHERE k.database_name = c.database_name
           AND k.schema_name = c.schema_name
           AND k.table_name = c.table_name
           AND k.constraint_type = 'PRIMARY KEY'
           AND list_contains(k.constraint_column_names, c.column_name)
         LIMIT 1
       ), FALSE) AS is_pk
FROM duckdb_columns() c
WHERE c.database_name = current_database()
  AND c.schema_name = ?
  AND c.table_name = ?
ORDER BY c.column_index
```

`Generated` 用于整库导出时跳过生成列；2.0 以下没有该列，按版本降级为 `FALSE`。

### 6.4 索引列

`duckdb_indexes()` 只给 `CREATE INDEX` 的 `sql`，没有列数组。`IndexesIn`：

- `Name`、`Unique`、`Primary` 从 `duckdb_indexes` 取；
- `Columns` 从 `sql` 最后一个括号内解析简单标识符列表（支持双引号与逗号）；
- 表达式索引/解析失败时 `Columns` 留空，结构页仍显示索引名与唯一性，不伪造列。

### 6.5 DDL

```sql
SELECT sql FROM duckdb_tables()
WHERE database_name = current_database() AND schema_name = ? AND table_name = ?;
-- views / indexes / sequences 同理，按对象名 +（索引还要 table_name = Owner）过滤
```

- `sql` 为 NULL 或空时返回 `engine.ErrDDLNotFound`。
- 表 DDL 可能不带 schema 前缀；`SchemaSwitcher.UseSchema` 用
  `USE "schema"`，导出/导入在目标 schema 设置生效后执行。
- `TableDDLIncludesIndexes` 保持 false：DuckDB 的 `CREATE TABLE` 不包含二级索引。

### 6.6 统计

```sql
SELECT estimated_size, column_count, index_count
FROM duckdb_tables()
WHERE database_name = current_database() AND schema_name = ? AND table_name = ?;

SELECT total_blocks, free_blocks, block_size, database_size,
       wal_size, memory_usage, memory_limit
FROM pragma_database_size()
WHERE database_name = current_database();
```

- `Rows` = `estimated_size`；`Columns` = `column_count`。
- DuckDB 没有按表字节统计：`DataBytes` / `IndexBytes` 留空，不把整库大小冒充表大小。
- `ExactRowsSQL` = `SELECT COUNT(*) FROM <schema>.<table>`，只展示不执行。
- `Extra` 使用新键：`statDuckDBDatabaseBytes`、`statDuckDBBlockSize`、
  `statDuckDBMemoryUsage`、`statDuckDBMemoryLimit`、`statDuckDBIndexCount`。
  UI 的 `statLabel`/`isByteStat` 补映射，未知键仍原样显示。
- `database_size`/`wal_size`/`memory_*` 是 human-readable 字符串，二进制大小优先用
  `total_blocks * block_size`；解析失败时放进 `Extra` 原文。

### 6.7 外键

```sql
SELECT constraint_column_names, referenced_table, referenced_column_names
FROM duckdb_constraints()
WHERE database_name = current_database()
  AND schema_name = ?
  AND table_name = ?
  AND constraint_type = 'FOREIGN KEY'
```

`LIST` 由驱动返回 `[]any`，在 Go 侧按位置 zip 成 `engine.ForeignKey`；`RefSchema` 填
当前 schema。只服务 AI 上下文的一跳扩展，不进对象树热路径。

## 7. SQL 方言接入

### 7.1 engine

- `engine.Family("duckdb")` 保持独立（默认返回自身即可，不加别名）。
- `engine.QuoteIdent` 已对非 MySQL/ClickHouse 用双引号，无需改。
- `DriverMeta` 新增：
  - `LocalFile bool`：路径型数据源（SQLite、DuckDB）；
  - `AllowMissingFile bool`：Open 可创建文件（DuckDB）；
  - `DSNOptions bool`：连接弹窗显示“连接参数”（DuckDB）。
- 新增错误码 `ErrDuckDBLibraryMissing`，`app.ErrorText` 翻译成可操作提示。

### 7.2 sql 包（纯叶层）

- `sql/words.go`：新增 `"duckdb"` 词表：
  - 关键字：`attach`、`detach`、`copy`、`pivot`、`unpivot`、`summarize`、`describe`、
    `macro`、`qualify`、`sample`、`using`、`install`、`load`、`export`、`import` 等；
  - 类型：`hugeint`、`uhugeint`、`utinyint`、`usmallint`、`uinteger`、`ubigint`、
    `decimal`、`varchar`、`blob`、`uuid`、`json`、`interval`、`list`、`struct`、`map`、
    `enum`、`array`、`union`；
  - 函数：`unnest`、`range`、`list_value`、`struct_pack`、`read_csv`、`read_parquet`、
    `read_json`、`parquet_scan`、`glob`、`string_split`、`regexp_matches`、`epoch_ms` 等。
- `sql/lex.go`：`duckdb` 开 `heredoc`（`$tag$…$tag$`）；不把反斜杠当转义，不把 `#`
  当注释。
- `sql/splitter.go`：`familyOfKind("duckdb")` 返回 `"duckdb"`，并让 dollar quote
  分支接受 `postgres` 与 `duckdb`；DuckDB 没有 SQLite 的触发器体栈需求。
- `sql.NormalizeKind` 不新增别名。

### 7.3 AI

- `ai/prompt.go` 的 `dialectName` 增加 `duckdb` → `DuckDB`。
- `ai/plan/plan.go` 增加 `case "duckdb": return parseDuckDB(columns, rows)`。
- 提示词里的方言说明补一句：DuckDB 支持 `QUALIFY`、`PIVOT`、`read_parquet` 等，但
  不要建议依赖未安装扩展。

### 7.4 导出/整库导出

- `app/export.go`：
  - `QuoteDumpValue` 的 bool 分支把 `duckdb` 归入 `TRUE`/`FALSE`；
  - `dumpFloat` 的 NaN/Inf 用 `'NaN'::DOUBLE` / `'Infinity'::DOUBLE`；
  - `binaryLiteral` 走默认 `X'…'`（DuckDB 支持）；
  - 字符串引号保持只双写单引号（与 PG/SQLite 相同）。
- `app/dump.go`：
  - `writePreamble` / `writeFooter` 对 `duckdb` 输出空串（不设置 MySQL/PG 专属变量）；
  - `qualifiedName` 对 `duckdb` 输出 `"schema"."table"`，与 SQLite 的无 schema 行为区分；
  - `dumpUsesTransaction("duckdb")` 为 true；
  - 序列在 `dumpPreKinds` 中，先建序列再建表，默认值可重放。

`app.DumpDB` 现在把序列推进硬编码成 PostgreSQL 的
`SELECT pg_catalog.setval(...)`。DuckDB 需要
`ALTER SEQUENCE <seq> RESTART WITH <n>`，因此增加一个可选接口，不动现有 PG 行为：

```go
// SequenceRestorer 是可选能力接口：返回把序列推进到 v 的方言 SQL。
// 不实现时沿用 PostgreSQL 的 setval 语句。
type SequenceRestorer interface {
    RestoreSequenceSQL(v SequenceValue) string
}
```

`app.DumpDB` 优先用 `SequenceRestorer`，返回空串才回退到 `setval`。DuckDB 实现：
`last_value` 非 NULL 时输出 `ALTER SEQUENCE "schema"."seq" RESTART WITH <last+increment>`。
序列值来自：

```sql
SELECT sequence_name, last_value, increment_by
FROM duckdb_sequences()
WHERE database_name = current_database() AND schema_name = ?
  AND last_value IS NOT NULL
ORDER BY sequence_name;
```

生成列/identity 的显式写入要在集成测试里确认：DuckDB 若拒绝往 identity 列写显式值，
导出时对该列加 `OVERRIDING SYSTEM VALUE`（若 DuckDB 支持）或跳过该列并依赖序列重置；
不允许静默产出导入必失败的脚本。

## 8. App/UI 接入

### 8.1 用元数据替代 `Kind == "sqlite"`

新增元数据后，把所有“路径型数据源”的判断收敛到 `meta.LocalFile`：

- `app/conn_profiles.go`：路径校验；存在时必须是普通文件，缺失时仅
  `AllowMissingFile` 放行，并检查父目录存在。
- `app/probe.go`：本地文件探测；缺失但允许创建时检查父目录，不创建文件。
- `ui/conn_form.go`：
  - 路径 + 浏览按钮（DuckDB 过滤器 `.duckdb` / `.ddb` / `.db`）；
  - 显示连接参数（`DSNOptions`），隐藏 Host/Port/User/Password/Database/TLS；
  - 切换数据源类型时清空不适用的字段。
- `ui/sidebar.go`：`connKindDefaults` 增加 DuckDB 条目，保证纯 UI 测试也有兜底。
- `ui/resultfooter.go`：底栏数据库名在 `ServerInfo` 为空时回退到路径基名。
- `ui/sqlfile.go`：`:memory:` 复用当前会话；无 schema 的导出/导入目标标签按
  `LocalFile` 判断；DuckDB 的 schema 选择仍走 `loadSQLSchemas`。
- `ui/schema.go`：DuckDB 默认 schema 优先 `main`。
- `ui/dbicons.go`：DuckDB 官方单色剪影（Simple Icons `duckdb`，CC0），
  品牌黄在浅色底上对比度不足，取暗金（实现时用像素测试确认亮暗主题）。
- `ui/conn_form.go` 的 `paramsPlaceholder`：新增
  `threads=4 access_mode=READ_ONLY` 示例。
- `ui/code.go` 默认 `langKind` 仍是 `sqlite`；连接后由 `SetLanguage("duckdb", …)` 切换。

### 8.2 连接 URL 导入

`app/connurl.go` 增加：

- `duckdb:/path/to.db`、`duckdb:///path/to.db`（本地路径语义，不做网络解析）；
- `jdbc:duckdb:/path/to.db`、`jdbc:duckdb::memory:`。

只做路径解析，不打开文件。DataGrip/DBeaver 导入本期不做，避免扩大范围。

### 8.3 本地化

新增文案（`locales/en.json` 先写，`zh-Hans.json` 同步）：

- `ParamsDuckDB`
- `ChooseDuckDBDatabase` / DuckDB 路径占位符
- `AppErrDuckDBLibraryMissing`
- DuckDB 统计键标签（见 6.6）

DuckDB 名称、版本号、SQL、数据不翻译。

### 8.4 错误提示

缺共享库时错误链里带 `ErrDuckDBLibraryMissing`，提示包含：

- 需要 `libduckdb` / `duckdb.dll` / `libduckdb.dylib`；
- 可设 `DUCKDB_LIBRARY_PATH`；
- 发布版应自带库，出现此错误说明安装不完整。

连接失败仍走侧栏红点 + Tooltip，非当前连接走 `toastError`，不往顶栏写。

## 9. 安全与并发

- DuckDB 本地库拥有完整文件读写能力；与 SQLite 一样是“用户打开的本地数据库”，
  不假装沙箱。`Guide.md` 说明：执行 SQL 可读外部文件、可 `ATTACH`、可安装扩展。
- 默认关闭 `autoinstall_known_extensions`，避免执行 SQL 时静默联网下载；用户可通过
  连接参数打开。
- `access_mode=READ_ONLY` 由用户显式设置；只读库上的写操作由 DuckDB 自己报错。
- 同一文件被多个进程写打开时，DuckDB 自己加锁；驱动不重试、不切换到只读。
- 单会话单连接；不要在 `Open` 之外创建额外 `sql.DB` 或连接池。
- 日志记录共享库路径、DuckDB 版本、打开耗时、语句首关键字与行数；不记录连接参数里的
  敏感值，不记录完整 DSN 之外的凭据。

## 10. 测试

### 10.1 无共享库（`make ci` 必过）

- `library_test`：候选路径顺序、环境变量优先、找到后只设置一次、缺失不 panic。
- `params_test`：`engine.Params` → DSN query string；路径含 `?` 报错；默认安全设置；
  用户覆盖。
- `catalog_test`：索引 SQL 解析（简单列、双引号、表达式失败）、schema/对象过滤 SQL
  的拼装、版本降级分支。
- `app` 测试：`LocalFile` 校验（存在/缺失/目录/父目录）、Probe、`QuoteDumpValue`
  的 DuckDB 分支。
- `sql` 测试：DuckDB 词表、dollar quote 切分、`#` 不注释。
- `ui` 测试：DuckDB 图标非 nil/正方形/品牌色不重复、连接弹窗显示路径与参数、
  `connKindDefaults` 含 DuckDB。
- `main_test`：`TestAllConnKindsLinked` 加 `duckdb`。

### 10.2 有共享库（集成）

通过 `DUCKDB_LIBRARY_PATH` 或探测到库时运行，否则 `t.Skip`：

- `:memory:` 与临时文件打开；`ServerInfo` 版本/数据库名。
- 建 schema、表、视图、索引、序列；对象计数/分页；列（含主键、生成列）；索引列；
  DDL；统计；外键。
- 查询分页（`HasMore`）、结果预算、超长单元格截断；`Stream` 行数。
- `EXPLAIN` / `EXPLAIN ANALYZE` 结果交给 `ai/plan.Parse`。
- `UseSchema` 后 `ActiveSchema` 与未限定名 DDL。
- 整库导出 → 导入临时 DuckDB，结构与数据一致（抽样）。
- 缺库错误映射（临时清空 `DUCKDB_LIBRARY_PATH` 并指向不存在的路径）。

CI 增加一个 Linux job：下载固定版本共享库，设置 `DUCKDB_LIBRARY_PATH` 后跑
`go test ./driver/duckdb ./app ./sql ./ai/plan`；`make ci` 本身不依赖网络。

## 11. 实施切片

1. **依赖与打开链路**：`go.mod` 加 `github.com/fpt/go-pduckdb v0.4.0`；实现
   `library.go`、`openSession`、`Open/Close`、`ServerInfo`、错误码；`main.go` 链接
   driver；`main_test` 加 kind。
2. **执行与结果**：`RunStatement`、查询/执行分类、分页/预算/进度、`Stream`、
   `Explain`/`ExplainAnalyze`。
3. **目录**：schema、对象计数/分页、列、索引、DDL、统计、外键。
4. **方言与 UI**：engine 元数据字段、sql 词表/词法/切分、app 校验/探测/URL、
   连接弹窗、图标、locale、`connKindDefaults`、底栏与 sqlfile 泛化。
5. **导出/导入与 AI**：dump/export 分支、`ai/plan.parseDuckDB`、提示词。
6. **发布**：resources 布局、`.gitignore`、`make duckdb-lib`、release workflow 下载与
   校验、`docs/release.md`、体积记录。
7. **文档同步**：`Readme.md`、`Readme.en.md`、`Guide.md`、`Guide.en.md`、`Roadmap.md`、
   `CHANGELOG.md`、`mygo.json` 描述。

每一切片单独提交，提交前缀按仓库约定（`feat:` / `fix:` / `ui:` / `docs:` / `chore:`）。

## 12. 验收

- `make ci` 通过。
- 有共享库时：`go test ./driver/duckdb -run Integration` 全绿。
- 无窗口 headless：
  - 新建 DuckDB 连接（`:memory:` 与临时文件）能打开、对象树加载、执行查询；
  - 表视图数据/结构/DDL 页正常；
  - 缺库时侧栏红点 Tooltip 显示可操作提示；
  - 整库导出文件可被同版本 DuckDB 重放。
- 发布流水线在三个平台产出的安装包都包含对应共享库，安装后可连接。
- `go tool mygo vet .` 无输出。

## 13. 主要风险

| 风险 | 影响 | 处理 |
|---|---|---|
| 上游驱动成熟度（v0.4.0） | 类型/行为回归 | 驱动隔离在 `driver/duckdb`；集成测试覆盖核心路径；升级只改依赖。 |
| 参数化 `RowsAffected` bug | 结果编辑不可用 | 本期关闭 `CapEditableResult`；修好后补事务与测试再开。 |
| 查询无法执行中取消 | 超时后连接仍被占用 | 排队可取消；记录 WARN；推动上游 `duckdb_interrupt`。 |
| 共享库体积与 ABI | 安装包变大、平台差异 | 固定 2.0.0；CI 校验；三平台安装包验证。 |
| Windows ABI 变通 | 结果读取偶发问题 | 发布前在 Windows 跑集成测试；保留上游 issue 链接。 |
| 本地库安全边界 | 用户可读写本机文件 | 文档明确；默认关闭扩展自动安装。 |
| `:memory:` 连接被回收 | 数据丢失 | 单连接 + MaxIdleConns(1) + 不设空闲超时；导出/导入复用当前会话。 |
| 生成列/复杂类型导出 | 重放失败或显示不完整 | 2.0 读 `is_generated`；嵌套类型按驱动返回原样显示；identity 列的显式写入在集成测试里确认，必要时补 `OVERRIDING SYSTEM VALUE`。 |
| 序列当前值未恢复 | 重放后自增主键冲突 | 新增 `SequenceRestorer`，DuckDB 用 `ALTER SEQUENCE ... RESTART WITH`。 |
