# 数据源插件开发规范与流程

更新：2026-12-16

本文是 sidecar 数据源插件的开发规范。协议和宿主的实现细节以
`plugin/`、`plugin/protocol/` 和 `plugins/duckdb/` 为准；本文给出复用清单、约定和踩坑。

## 1. 适用边界

插件是**独立可执行文件 + stdio JSONL**，不是 Go `plugin`、WASM 或进程内共享库。

适合做插件：

- 需要原生库或特殊运行时（例如 DuckDB 的 `libduckdb`）。
- 企业驱动、低频数据源，避免让本体增大。
- 需要独立升级、独立崩溃隔离的数据源。

适合内置驱动：

- 纯 Go、体积小、常用、协议稳定（SQLite/MySQL/PostgreSQL/Redis 等）。

插件进程是**用户级可信代码**，没有 OS 沙箱；安装前必须明确提示。

## 2. 目录与职责

新增插件按下面的布局：

```text
plugins/<name>/
├── go.mod            # 独立 module：module db-g/plugins/<name> + replace db-g => ../..
├── main.go           # --stdio 入口、JSONL 循环、方法分发
├── session.go        # 单个会话：Open/Close/RunStatement/可选接口
├── manifest.json     # 清单，源目录不写 target
├── host_test.go      # 真实宿主 + 真插件进程的集成测试（可选依赖时 skip）
├── integration_test.go
└── README.md
```

插件必须是独立 Go module：宿主只提供 `engine` / `plugin/protocol` 等接口，插件的
数据库驱动依赖（例如 DuckDB 的 `go-pduckdb`）只出现在插件自己的 `go.mod`，
不会进入宿主 `/go.mod` 或宿主二进制。官方插件源码放在本仓库时用
`replace db-g => ../..` 引用宿主接口。

宿主侧只依赖：

- `db-g/engine`：`Session`、`QueryResult`、`Profile`、能力位和错误码。
- `db-g/plugin/protocol`：wire 类型和 `EncodeValue`/`DecodeValue`。
- 数据库驱动与标准库。

插件**禁止** import `db-g/ui`、`db-g/app`、`mygo`，也不要依赖插件目录外的路径。

## 3. 协议

### 3.1 启动和握手

宿主：

```text
exec.Command(entrypoint, "--stdio")
```

- 工作目录是插件版本目录。
- stdout 只允许 JSONL 协议；日志、调试输出全部写 stderr。
- 单行上限 16 MiB。
- 宿主 5 秒握手超时，失败杀掉进程。

`hello` 请求包含 `protocol`、`coreVersion`、`os`、`arch`。插件返回：

```json
{
  "pluginId": "io.example.mydb",
  "pluginVersion": "1.0.0",
  "protocol": 2,
  "kinds": ["mydb"]
}
```

`pluginId`/`pluginVersion` 必须与 manifest 完全一致，否则宿主拒绝启动。

### 3.2 方法

基础方法：

| 方法 | 说明 |
|---|---|
| `ping` | 健康检查 |
| `shutdown` | 关闭进程；应用退出/空闲回收时发送 |
| `session.open` | `{sessionId, profile}`，profile 是 `engine.Profile` 的 wire 形态 |
| `session.close` | 关闭会话 |
| `session.run` | 执行 SQL/查询文档，返回一页 `QueryResult` |
| `resources.roots` / `resources.children` / `resources.detail` | 资源树浏览 |
| `records.page` / `records.detail` | 记录分页与详情 |
| `health.get` | 连接健康/版本 |
| `session.stream` | 流式执行，用 `stream.chunk` 返回批次 |
| `session.explain` | `EXPLAIN` / `EXPLAIN ANALYZE` |
| `server.info` | 版本与当前数据库/文件 |
| `cancel` | notification，取消某个请求（尽力而为） |

可选元数据方法必须与 manifest 的 caps 对应：

| 方法 | 能力位 |
|---|---|
| `schema.list` / `schema.use` / `schema.active` | `objects` 或对应 schema 能力 |
| `objects.counts` / `objects.page` | `objects` |
| `columns.list` | `columns` |
| `indexes.list` | `indexes` |
| `ddl.get` | `object-ddl` |
| `stats.get` | `object-stats` |
| `foreignkeys.list` | `foreign-keys` |
| `sequence.values` | 导出/序列恢复 |
| `tx.begin` / `tx.exec` / `tx.commit` / `tx.rollback` | `editable-result` |

`session.run` 的参数由宿主带上分页和预算：

```json
{"sessionId":"s1","sql":"select * from t","pageSize":500,"budgetBytes":8388608,"timeoutMs":30000}
```

插件必须：

- 最多返回 `pageSize` 行；还有后续行时置 `hasMore`。
- 累计文本/字节和 `engine.ResultRowCost(cols)` 的固定开销；超过预算置 `truncated` 并停止。
- `isQuery` 区分查询和写语句；写语句返回 `affected`。
- 设置 `execMs`/`fetchMs`，便于宿主日志和底栏展示。

### 3.3 值和错误

JSON 原生类型不能无损传输 `int64`、时间、二进制和嵌套类型，统一使用带标签的值：

```json
{"t":"int","v":"9223372036854775807"}
{"t":"time","v":"2026-12-13T10:00:00Z"}
{"t":"bytes","v":"3q2+7w=="}
{"t":"arr","v":[...]}
{"t":"map","v":{...}}
```

读写都走 `protocol.EncodeValue` / `protocol.DecodeValue`，不要自己拼 JSON 值。

错误使用：

```json
{"code":"session_closed","message":"..."}
```

- 优先用 `engine.NewUserError(engine.ErrXxx, ...)`，宿主会映射成本地化文案。
- 数据库原始错误放 `message`，不二次包装。
- 协议级错误用 `plugin_protocol` / `plugin_crashed` / `plugin_timeout` 等。

### 3.4 取消和并发

- 每个会话内部串行化 SQL；宿主可以并发提交多个会话。
- `timeoutMs` 转成 context；收到 `cancel` notification 时尽量取消对应请求。
- 某些原生驱动不能真正中断（go-pduckdb 就是），取消只能是“宿主不再等待”，插件仍应避免阻塞 UI。
- 流式批次要小：默认 500 行 / 256 KiB，按通知发送，不把整库结果塞进一条消息。

## 4. Manifest

`manifest.json` 是插件的注册信息，源目录里的 `target` 可以省略；`target` 由
`tools/pluginpack -target os/arch` 打进最终包。

最小结构参考 `plugins/duckdb/manifest.json`：

```json
{
  "manifestVersion": 2,
  "id": "io.example.mydb",
  "name": "MyDB",
  "version": "1.0.0",
  "protocol": 2,
  "engines": { "db-g": ">=1.0.0" },
  "source": "https://example.com",
  "license": "MIT",
  "entrypoint": "bin/db-g-plugin-mydb",
  "permissions": ["network"],
  "kinds": [
    {
      "kind": "mydb",
      "label": "MyDB",
      "order": 40,
      "quote": "double",
      "localFile": false,
      "defaultPort": 9000,
      "noDatabase": false,
      "objectTypes": ["table", "view", "index"],
      "caps": [
        "objects", "columns", "indexes", "fetch-more",
        "object-ddl", "object-stats", "foreign-keys",
        "explain", "explain-analyze", "server-info", "stream"
      ]
    }
  ]
}
```

关键字段：

| 字段 | 说明 |
|---|---|
| `id` | 插件唯一 ID，必须与目录名和进程 `hello` 一致 |
| `version` | 插件版本；同版本不能重复安装，代码变更必须升版本 |
| `protocol` | 当前必须是 `2` |
| `engines.db-g` | 目前只支持空或 `>=x.y.z`；开发构建会跳过版本门槛 |
| `entrypoint` | 包内相对路径，不能是绝对路径/`..`/symlink |
| `target` | 由 `pluginpack` 写入，安装/加载时校验 OS/Arch |
| `kinds[]` | 一个插件可声明多个 kind，但当前通常一个 |
| `kind` | 会话 `engine.Profile.Kind`，也是引擎注册键 |
| `quote` | `double` 或 `backtick`；映射成 `engine.QuoteIdentFunc` |
| `localFile` | 本地文件型数据源，连接弹窗走路径选择/探测 |
| `allowMissingFile` | 允许打开不存在的路径（首次创建数据库文件） |
| `dsnOptions` | 连接弹窗显示额外参数输入 |
| `noDatabase` | 不显示数据库名字段（SQLite/DuckDB 这类单文件） |
| `objectTypes` | 表/视图/索引/序列/触发器等对象树类型 |
| `caps` | 能力位，决定宿主调用哪些 RPC |
| `monitor` / `dump` | 是否显示监控/整库导出；远程协议当前未暴露 `Monitorer`，monitor 暂不建议声明 |
| `resourceExport` | 资源类插件显示数据源右键「导出配置…」入口；要求 `resources`，插件实现 `resources.export` 分页 RPC |

`caps` 决定宿主暴露哪些可选接口；没有 `profile` 枚举：

| caps | 暴露的接口 |
|---|---|
| `objects` / `columns` / `indexes` / `object-ddl` / `object-stats` / `foreign-keys` | relational 目录接口 |
| `explain` / `explain-analyze` | `PlanExplainer` |
| `stream` | `RowStreamer` |
| `editable-result` | `Transactional`（必须同时声明 `stream`） |
| `resources` / `records` / `health` | 资源树 / 记录页 / 健康检查；声明 `resourceExport` 时追加资源导出 |
| `server-info` | `ServerInfoer` |
| `fetch-more` / `sql-completion` | 结果分页 / SQL 补全提示 |

能力位约束：

- `records` 必须同时声明 `resources`。
- `editable-result` 必须同时声明 `stream`。
- 关系型能力（objects/columns/explain 等）与资源能力（resources/records/health）暂不能混用。
- `server-info`/`stream` 是接口特性，不是 engine 能力位。
- `keys`/`key-edit` 尚未进入插件协议，声明会被拒绝。

注意：`family`/`dialect` 目前主要是声明信息；SQL 高亮、补全词表仍由本体
`sql.DialectTermMap` 按 kind 提供。需要专属 SQL 词表时，改本体 `sql/words.go`；
插件不能在运行时注入词表。

## 5. 宿主接入

插件安装后由 `plugin.Manager.Load/RegisterAll` 自动注册：

```go
engine.RegisterExternal(kind, meta, factory)
```

- 不需要改 `main.go` 的 blank import 列表；那是内置驱动的事。
- 不需要手动把插件 kind 加进 `main_test.go` 的内置 kind 列表。
- `KindSpec.Meta()` 把 quote、对象类型、本地文件、dump 等转成 `engine.DriverMeta`。
- 宿主按 caps 构造包装器，避免“类型断言意外成功”。

`app.engineProfile` → `engine.Open` → `plugin.Manager.newSession`：
- 首次使用启动插件进程；同一插件多会话共享进程。
- 推荐直接用 `db-g/plugin/sdk` 的 `Serve(handler)`，它负责 JSONL、取消、panic 与可选接口分发。
- SDK 已覆盖关系型会话接口：`Runner`、`ServerInfoer`、`SchemaLister`、`SchemaSwitcher`、
  `ObjectCounter`、`ObjectPager`、`ColumnProvider`、`IndexProvider`、`DDLProvider`、
  `StatsProvider`、`ForeignKeyProvider`、`SequenceProvider`、`Explainer`、`Streamer`、
  `TxSession`/`Tx`，以及资源/记录/健康/资源导出接口。流式 chunk 封包和事务路由由 SDK 负责。
  SDK 给 `BeginTx` 传入脱离单次请求取消的 context，事务不会在 Begin RPC 返回后被 `database/sql` 自动回滚。
  DuckDB 插件也已全部走 SDK：`main.go` 只保留 handler，协议分发与取消/错误码由 SDK 处理；
  `session.go`/`catalog.go` 只实现 DuckDB 会话和 SDK 可选接口。
- 未安装返回 `ErrPluginNotInstalled`；启动失败/崩溃按插件错误处理。
- `localFile` 的连接探测走 `app.probeLocalFile`，不会启动插件。

UI 侧通常不需要改代码；以下情况才需要本体改动：

- 官方品牌图标/颜色：改 `ui/dbicons.go`，第三方没有图标时使用默认。
- 专属 SQL 方言词表/补全：改 `sql/words.go`。
- 特殊连接字段：在 manifest `fields` 声明（text/secret/select/bool/number/file/textarea），宿主自动渲染；
  `fields` 非空时替换标准 Host/Port/User/Password/Database 表单。
- 标准连接字段之外的插件专用字段（如 SQL Server 命名实例、Oracle service/SID）：声明在
  `extraFields`，标准字段继续保留，额外字段存入 `Options`/`Secrets` 并参与必填与 `visibleWhen` 校验。
- `resources`/`records` 类插件：`console: none` 点击数据源直接打开资源标签；声明控制台语法时侧栏展开显示「控制台」分组与「资源浏览」入口。
- 专属 SQL 方言词表/补全：改 `sql/words.go`。

## 6. 构建和打包

### 6.1 构建插件可执行文件

示例（在插件自己的 module 目录里构建）：

```bash
# Linux amd64
cd plugins/mydb
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -o /tmp/mydb/bin/db-g-plugin-mydb .

# Windows amd64（entrypoint 必须是 .exe）
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 \
  go build -trimpath -o /tmp/mydb/bin/db-g-plugin-mydb.exe .

# macOS 按架构构建（推荐），不要用占位库
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 \
  go build -trimpath -o /tmp/mydb/bin/db-g-plugin-mydb .
```

也可以在仓库根目录用 `go -C plugins/mydb build …`，效果相同。

### 6.2 包目录

```text
<stage>/
├── manifest.json
├── bin/db-g-plugin-mydb
├── lib/<可选原生库>
└── assets/<可选图片>
```

- 原生库必须使用运行时的精确文件名：
  `libduckdb.so`、`libduckdb.dylib`、`duckdb.dll`。
- Windows 包要把 `.dll` 放进 `lib/`，entrypoint 用 `.exe`。
- macOS 的 amd64/arm64 分别出包；使用真实 universal dylib 时两个包可以复用同一份 dylib。
- 不要把磁盘上的真实库替换成占位文件；打包前用 `file` 和哈希确认。

### 6.3 生成 `.dbgp`

```bash
go run ./tools/pluginpack \
  -in /tmp/mydb \
  -out dist/plugins/mydb-1.0.0-linux-amd64.dbgp \
  -target linux/amd64
```

`pluginpack` 会：

- 校验/重写 manifest 的 `target`；
- 生成 `checksums.json`；
- 保留可执行位；
- 排除已有的 `checksums.json`/`signature.json`。

同 ID + 同版本不能重复安装；改插件必须升 `manifest.version`。

## 7. 签名、官方目录和发布

### 7.1 目录和签名格式

官方目录默认是：

```text
https://github.com/Kuangcp/DB-G/releases/latest/download/plugin-catalog.json
https://github.com/Kuangcp/DB-G/releases/latest/download/plugin-catalog.json.sig
```

catalog 签名是 Ed25519 对目录原始 JSON 字节的签名；每个 artifact 的
`signature` 字段是 Ed25519 对 `.dbgp` SHA-256 的签名。

宿主：

- 官方公钥内置在 `plugin/official.go`。
- 启动/打开插件中心时读取目录；在受信公钥存在时强制要求 catalog `.sig` 和每个
  artifact 的 `signature`。
- 官方公钥和本体的更新公钥当前相同，复用 `MYGO_UPDATER_PRIVATE_KEY`；如需独立
  轮换，改 `plugin/official.go` 和发布 secret，并同步测试。
- `DBG_PLUGIN_TRUSTED_KEYS` 可以追加自定义公钥；自定义目录同样需要 `.sig`。
- 本地 `.dbgp` 离线安装允许 unsigned（开发用），官方下载不允许。

### 7.2 生成目录

```bash
go run ./tools/plugincatalog \
  -plugins plugins \
  -artifacts dist/plugins \
  -targets linux/amd64,windows/amd64,darwin/amd64,darwin/arm64 \
  -tag v1.0.3 \
  -out dist/plugins/official/plugin-catalog.json \
  -key "$MYGO_UPDATER_PRIVATE_KEY"
```

工具扫描 `plugins/*/manifest.json`，按 `<目录名>-<插件版本>-<os>-<arch>.dbgp` 匹配包目录里的
`.dbgp`，并为每个插件生成一个目录条目；`manifest.json` 的 `description` 与 `name` 进入目录。
缺少任一插件或任一目标平台的包会直接报错。工具会写 `plugin-catalog.json` 和
`plugin-catalog.json.sig`，URL 默认指向 `https://github.com/Kuangcp/DB-G/releases/download/<tag>/...`。

### 7.3 Release 流程

`.github/workflows/release.yml` 当前会：

1. `plugins` job：为 `plugins/*` 下的全部官方插件构建
   `linux/amd64`、`windows/amd64`、`darwin/amd64`、`darwin/arm64` 四个 `.dbgp`；
   DuckDB 额外从官方 Release 下载共享库并放入插件包。
2. `plugin-catalog` job：汇总所有插件的包、计算 SHA-256、签 artifact、签目录。
3. `publish` job：把全部 `.dbgp`、`plugin-catalog.json`、`.sig` 与本体安装包一起
   上传到同一个 Release。
4. 官方 URL 用 latest；插件中心的更新检测读取该 Release。

维护者发布前确认：

- `plugins/<name>/manifest.json` 的版本已递增。
- 原生库是真实文件且平台匹配。
- catalog 里每个插件的四个平台 artifact 都能下载并验签。
- 官方 catalog 与本体 Release 在同一个 tag，且 Release 被设为 latest。

## 8. 测试清单

基础：

```bash
go test ./plugin/...
(cd plugins/mydb && go test ./...)
make ci
make test
```

有真实原生库时：

```bash
DUCKDB_LIBRARY_PATH=/path/to/libduckdb.so \
  CGO_ENABLED=0 go -C plugins/duckdb test -run TestHostToDuckDBPlugin -v .
```

新增插件至少覆盖：

- manifest 校验、未知 caps、版本不兼容。
- `hello` ID/版本/协议不匹配。
- `session.open`、`run`、`close`，查询/写语句、分页/预算。
- 目录/列/DDL/统计/外键/执行计划（声明的能力）。
- 流式行批次与错误路径。
- 原生库缺失时的错误是否可读。
- 包安装、`Store.Load`、active 版本、升级/回退。
- 真实 `.dbgp` 解包检查 `manifest.target`、`entrypoint`、`lib/` 与架构（`file`）。

## 9. DuckDB 插件踩坑记录

1. **CGO 必须关闭**：本项目强制 `CGO_ENABLED=0`；官方 `duckdb-go` 需要 CGO，
   所以 DuckDB 使用 purego 驱动，运行时加载 `libduckdb`。不要把 cgo 带回本体。
2. **stdout 只能是协议**：任何 `fmt.Println`/库日志写到 stdout 都会破坏 JSONL。
   日志全部走 stderr。
3. **握手版本必须同步**：`main.go` 的 `PluginVersion`、`manifest.json` 的
   `version`、包内二进制来自同一份源码；升级插件时三处一起改。
4. **空文件不是 DuckDB 数据库**：DuckDB 不会初始化已存在的 0 字节文件
   （`touch test.db` 后会报 `not a valid DuckDB database file`）。插件在打开前把
   **普通 0 字节文件**视为占位文件删除并初始化；非空文件/目录/符号链接保持原样报错。
5. **RowsAffected 不可靠**：go-pduckdb 对参数化 `UPDATE/DELETE/INSERT` 的
   `RowsAffected` 有问题。结果编辑使用事务 RPC，并对 DML 追加 `RETURNING *`，
   按返回行数核对；不要用不可靠的 affected 值绕过。
6. **分页和预算**：DuckDB 可能一次返回大量行；必须遵守 `pageSize`/`budgetBytes`，
   置 `hasMore`/`truncated`，否则 UI 内存会被大结果拖垮。
7. **取消是尽力而为**：go-pduckdb 不能可靠中断正在执行的查询；插件必须让宿主
   可以放弃等待，不能因为插件取消失败卡住 UI/主进程。
8. **原生库平台和架构**：Linux 用 `libduckdb.so`，Windows 用 `duckdb.dll`，
   macOS 用 `libduckdb.dylib`；macOS amd64/arm64 分别出包，真实 universal dylib
   可以复用。打包前用 `file` 确认 `Mach-O`/`PE32+`，不要把占位文件当真实库。
9. **Windows entrypoint**：Go 输出是 `.exe`，`pluginpack -target windows/amd64`
   会把 manifest entrypoint 改成 `.exe`；目录里的二进制也必须真的是 `.exe`。
10. **Windows 库依赖**：DuckDB DLL 可能依赖 VC++ 运行库；缺失时错误原样展示，
    插件无法替代系统依赖。
11. **macOS universal 与 per-arch**：当前发布按 amd64/arm64 两个 `.dbgp`；
    host 按 `runtime.GOARCH` 选择。不要把一个架构的二进制伪装成
    `darwin/universal`。
12. **新 kind 的 UI 不会自动有图标**：官方品牌图标/颜色要改 `ui/dbicons.go`，
    第三方 kind 走默认图标；SQL 高亮/补全词表要改本体 `sql/words.go`。
13. **开发构建的版本门槛**：`go run .` 的版本是 `dev`/`dev-<rev>`，插件
    `engines.db-g` 在开发构建会被跳过；发布构建才严格校验。
14. **签名不是包内 `signature.json`**：官方 `.dbgp` 的签名在 catalog 的
    `signature` 字段；目录本身用旁路 `.sig`。本地安装 unsigned 只是开发便利。
15. **目录和包必须同 Release**：catalog 里的 URL 指向 tag；只上传 catalog 不上传
    对应 `.dbgp`，或者反过来，插件中心都会安装失败。
16. **插件版本目录不可变**：升级/回退通过写 `active.json`；同版本重装会被拒绝，
    测试升级前先升 manifest 版本。

## 10. 新插件最短路径

1. 参考 `plugins/duckdb` 的 `main.go`（SDK handler）与 `session.go`/`catalog.go`（会话实现），保留 `--stdio`。
2. 在 `manifest.json` 声明 kind、caps、fields、对象类型和本地文件能力。
3. 在 `session.open` 打开驱动，在 `run` 实现分页/预算/结果错误。
4. 按需实现 metadata/explain/stream/tx RPC；只声明真正实现的能力。
5. `pluginpack` 打包，`Store.Load` + 真实宿主测试。
6. 用 `plugincatalog` 本地生成并验签目录，最后接发布流程。
7. 更新 `Guide.md`/`Readme.md`（用户可见能力），再跑 `make ci`、`make test`。
