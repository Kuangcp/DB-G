# 数据源插件化架构设计（sidecar）

- 日期：2026-12-11
- 状态：方案稿；**阶段 1–3 已实现**：宿主骨架、目录/计划/流式包装器、DuckDB 插件、
  `.dbgp` 安装器、目录客户端与签名校验、插件中心设置页、本地文件安装/卸载/更新、
  启动自动检查更新与按版本回滚。官方目录固定指向 GitHub Release 的
  `plugin-catalog.json`，目录与 `.dbgp` 都做 Ed25519 签名校验，发布流水线随本体 tag 构建。
- 关联：`docs/superpowers/specs/2026-12-11-duckdb-support-design.md`
- 参考：DBX 的 built-in / native Agent / JDBC Agent 混合模型与 `.dbxp` 插件包

## 1. 背景

当前 db-g 把所有数据源编译进本体：SQLite、MySQL 族、PostgreSQL 族、ClickHouse、
rqlite、Redis。新增 DuckDB 如果直接内置，还会额外携带 `libduckdb`（Linux `.so`、
Windows `.dll`、macOS `.dylib`），每个平台的安装包和更新归档都会显著变大。

目标不是“为了插件而插件”，而是：

1. **本体保持小而稳**：常用、纯 Go、体积可控的数据源继续内置。
2. **重/可选数据源按需安装**：DuckDB 这类带原生库的、企业驱动、低频数据源走插件。
3. **未来数据源不再改动本体**：第三方可以只发插件，不参与主仓库发布节奏。
4. **失败隔离**：插件进程崩溃不拖垮 UI；原生库的 ABI/符号问题被限制在子进程。
5. **可审计**：插件包、目录、签名、校验和、安装路径都有明确边界。

DBX 的实践已经验证了混合模型：常用 Rust 驱动内置，DuckDB/Oracle 等放 native
Agent，JDBC 类放 Java Agent；插件包有 manifest、sidecar 协议、目录、签名、离线导入。
db-g 可以只取其中最小可用的一层，不复制完整的 UI 插件/工作台生态。

## 2. 结论

采用 **“内置驱动 + 独立进程 sidecar 插件”** 的混合架构：

- 内置：`engine`、UI、SQLite、MySQL/MariaDB/TiDB、PostgreSQL 族、Redis。
- 插件：DuckDB 作为第一个官方插件；未来的 ClickHouse、Oracle、SQL Server、
  Elasticsearch、第三方驱动按同一协议接入。
- 插件不是 Go `plugin` 包，也不是 WASM：是**独立可执行文件 + stdio JSON-RPC**。
- 一个插件 ID 在本应用运行期间启动**一个守护进程**，内部多会话复用；空闲超时退出。
- 插件包按平台分发，内部可自带原生库（DuckDB 的 `libduckdb` 就在插件包里）。
- 本体只增加很小的插件宿主代码；DuckDB 驱动与共享库完全不进本体。

### 2.1 为什么不是其它方案

| 方案 | 问题 | 结论 |
|---|---|---|
| Go `plugin` 包（`.so`/`.dylib`） | 需要 CGO 与 `-buildmode=plugin`；只支持 Linux/macOS；Go 版本、依赖、编译参数必须完全一致；Windows 不可用 | 排除 |
| C ABI 共享库 + purego | 需要插件作者产出 C ABI；Go 侧要 `-buildmode=c-shared`（CGO）；崩溃直接带走本体；ABI/符号管理复杂 | 不作为 v1 |
| WASM + wazero | 沙箱好，但原生数据库驱动（TCP、TLS、原生库）几乎不可用；DuckDB WASM 性能与成熟度不足 | 排除数据库驱动，未来可用于 UI 小工具 |
| 编译期 build tags | 不能按需下载；用户装到的是另一份二进制，更新链复杂 | 排除 |
| 独立进程 sidecar | 无 CGO 要求、跨平台、崩溃隔离、语言无关、可独立升级；代价是 IPC 与进程管理 | **采用** |

## 3. 总体结构

```text
┌──────────────────────────── db-g 本体 ────────────────────────────┐
│ ui ──> app ──> engine                                             │
│                 │ 内置驱动：sqlite/mysql/postgres/redis/...        │
│                 │                                                  │
│           plugin host（新）                                        │
│            ├─ manifest/catalog 读取                                │
│            ├─ 安装/校验/升级/卸载                                  │
│            ├─ 进程生命周期、JSONL RPC                              │
│            └─ remoteSession 适配 engine.Session 及可选接口         │
└───────────────────────────┬───────────────────────────────────────┘
                            │ stdio / JSONL
        ┌───────────────────┴────────────────────┐
        │ DuckDB 插件进程                         │
        │  driver/duckdb（原设计）                │
        │  libduckdb.so / .dylib / duckdb.dll    │
        └────────────────────────────────────────┘
```

关键边界：

- 插件进程只依赖 `engine` 契约与协议包，不 import `ui`/`app`/`mygo`。
- 本体不 import 任何插件实现；插件通过 manifest 声明元数据，通过 RPC 提供能力。
- 数据库凭据只经私有管道传输，不写环境变量、不写插件目录。
- 插件下载与安装属于 `app` 的持久化/网络职责；进程与协议属于新的 `plugin` 包
  （纯标准库 + `engine`）。

## 4. 进程与会话模型

### 4.1 每个插件一个守护进程

- 首次使用某插件时启动 `db-g-plugin-<id>`；进程内维护
  `sessionID -> *sql.DB / engine.Session`。
- 同一插件的多个连接共享进程：DuckDB 的共享库只加载一次，降低内存。
- 插件进程不直接接触 UI；所有调用带 `sessionId`。
- 空闲退出：最后一个会话关闭后默认 5 分钟退出；应用退出时立即 `shutdown`。
- 崩溃检测：读取 stdout 的 goroutine 遇到 EOF/解析错误，标记所有 pending 请求失败，
  清空进程表；下一次 `Open` 自动重启。UI 用 toast 提示“插件已退出”，不阻塞其他数据源。
- 不做跨应用实例的共享守护进程：两个 db-g 实例各自启动插件，DuckDB 的文件锁交给
  DuckDB 自己处理。

### 4.2 调用超时与取消

- 每次 RPC 带 deadline；宿主侧 `context` 到期时发送 `cancel` 通知并让调用方返回。
- 插件把 `cancel` 映射到自己的 context；能取消的驱动真正中断，不能取消的驱动
  （例如当前 go-pduckdb）仍可能跑完，但不会阻塞宿主 UI 线程。
- 排队由插件进程内按会话串行化；宿主不额外加全局锁。

### 4.3 Windows / macOS

- Windows：`exec.Command` 使用隐藏窗口；应用退出时通过 Job Object 或 `Kill` 兜底，
  避免插件成为孤儿进程。
- macOS：插件可执行文件与内部 dylib 必须签名；官方包由发布流程签名/公证。
  应用下载的包要处理 quarantine 标记，官方包应通过 Gatekeeper。
- Linux：安装权限 `0700`，目录 `0700`；无额外沙箱。

## 5. 协议 v1

### 5.1 传输

- `stdio`，一行一个 JSON 对象（JSONL），UTF-8；stdout 只走协议，日志全部走 stderr。
- JSON-RPC 2.0 风格：`id`、`method`、`params`、`result`、`error`。
- 单行上限 16 MiB；超过视为协议错误并终止进程。大批量结果用分页/流式 chunk，
  不把整库结果塞进一行。
- 后续如需二进制大流量，可在 v2 增加 length-prefixed framed 模式；v1 保持可调试。

### 5.2 握手

```json
{"jsonrpc":"2.0","id":1,"method":"hello","params":{
  "protocol":1,
  "coreVersion":"1.1.0",
  "os":"linux","arch":"amd64"
}}
```

插件返回：

```json
{"jsonrpc":"2.0","id":1,"result":{
  "pluginId":"io.db-g.duckdb",
  "pluginVersion":"1.0.0",
  "protocol":1,
  "kinds":["duckdb"]
}}
```

协议版本不匹配、manifest 与进程自报 ID/版本不一致时拒绝加载。握手超时 5 秒。

### 5.3 方法

会话：

| 方法 | 说明 |
|---|---|
| `session.open` | `{sessionId, profile}`；profile 是 `engine.Profile` 的 JSON 形态 |
| `session.close` | 关闭会话 |
| `session.ping` | 健康检查 |
| `session.run` | 执行一条语句，返回 `QueryResult` 页 |
| `session.stream` | 流式执行，通知 `stream.chunk`，最终返回行数 |
| `session.cancel` | 取消某个请求（notification） |
| `session.explain` | `EXPLAIN` / `EXPLAIN ANALYZE` |

元数据（按 manifest 能力位注册，未声明则不调用）：

| 方法 | 对应 engine 可选接口 |
|---|---|
| `schema.list` / `schema.use` / `schema.active` | `SchemaLister` / `SchemaSwitcher` |
| `objects.counts` / `objects.page` | `ObjectCounter` / `PagedObjectLister` / `SchemaObjectLister` |
| `columns.list` | `SchemaColumnLister` |
| `indexes.list` | `SchemaIndexLister` |
| `ddl.get` | `SchemaObjectDDLer` |
| `stats.get` | `SchemaObjectStatter` |
| `foreignkeys.list` | `ForeignKeyer` |
| `server.info` | `ServerInfoer` |

`session.run` 的 `params`：

```json
{"sessionId":"s1","sql":"select * from t","pageSize":500,"budgetBytes":8388608}
```

返回：

```json
{"result":{
  "columns":["a","b"],
  "columnTypes":["INTEGER","VARCHAR"],
  "rows":[[1,"x"],[2,"y"]],
  "isQuery":true,
  "hasMore":true,
  "affected":0,
  "execMs":3,
  "fetchMs":1,
  "truncated":false
}}
```

`Stream` 用 `stream.chunk` 通知承载 `rows` 批次，宿主按批写文件；插件在收到
`stream.ack` 前不继续推送，形成背压。

### 5.4 值编码

JSON 原生类型无法无损承载 `int64`、`time.Time`、`[]byte`、嵌套 LIST/STRUCT。协议用
带标签的值：

```json
{"t":"null"}
{"t":"str","v":"abc"}
{"t":"int","v":"9223372036854775807"}
{"t":"float","v":"NaN"}
{"t":"bool","v":true}
{"t":"bytes","v":"3q2+7w=="}
{"t":"time","v":"2026-12-11T12:00:00Z"}
{"t":"arr","v":[ ... ]}
{"t":"map","v":{"k": ... }}
```

- 整数一律十进制字符串，避免 JSON number 精度丢失。
- `NaN`/`Inf` 用字符串，驱动侧恢复。
- 嵌套类型递归编码；未知类型降级为 `str`，不静默丢数据。
- 宿主侧转换回 `[]any` 供现有结果表格使用。

### 5.5 错误

```json
{"error":{"code":"session_closed","message":"...","retryable":false}}
```

- `code` 优先复用 `engine.ErrorCode`（`session_closed`、`params_format`、
  `ddl_not_found` 等），宿主映射成本地化文案。
- 数据库原始错误原样放 `message`，不二次包装（符合现有错误约定）。
- 协议级错误用 `plugin_protocol`、`plugin_crashed`、`plugin_timeout` 等独立码。

## 6. 插件清单 manifest v1

每个平台的插件包是独立 `.dbgp`（ZIP），内含：

```text
duckdb-1.0.0-linux-amd64.dbgp
├── manifest.json
├── checksums.json
├── signature.json
├── bin/db-g-plugin-duckdb
├── lib/libduckdb.so
├── assets/duckdb.svg
└── LICENSE
```

`manifest.json`：

```json
{
  "manifestVersion": 1,
  "id": "io.db-g.duckdb",
  "name": "DuckDB",
  "version": "1.0.0",
  "protocol": 1,
  "engines": { "db-g": ">=1.1.0" },
  "source": "https://github.com/Kuangcp/DB-G",
  "license": "MIT",
  "icon": "assets/duckdb.svg",
  "entrypoint": "bin/db-g-plugin-duckdb",
  "kinds": [
    {
      "kind": "duckdb",
      "label": "DuckDB",
      "order": 12,
      "family": "duckdb",
      "dialect": "duckdb",
      "quote": "double",
      "localFile": true,
      "allowMissingFile": true,
      "dsnOptions": true,
      "noDatabase": true,
      "objectTypes": ["table", "view", "index", "sequence"],
      "caps": ["objects", "columns", "indexes", "fetch-more", "object-ddl",
               "object-stats", "foreign-keys", "explain", "explain-analyze",
               "server-info", "stream"],
      "monitor": false,
      "dump": true,
      "profile": "relational-explain"
    }
  ],
  "permissions": ["local-file"],
  "target": { "os": "linux", "arch": "amd64" }
}
```

设计要点：

- **一个包只含一个平台**，目录结构简单；跨平台由 catalog 选择 artifact。
- `entrypoint` 必须是包内相对路径，禁止 `..`、绝对路径、symlink。
- `caps` 决定宿主注册哪些可选接口；`profile` 是 v1 的固定能力组合，避免 Go 接口
  断言误判（见 7.2）。
- `quote` 是 `double` / `backtick` / `none`，由宿主映射成 `engine.QuoteIdentFunc`；
  manifest 不能传函数。
- `dialect` 目前引用内置方言（`sqlite`/`mysql`/`postgres`/`clickhouse`/`duckdb`）；
  未知则用通用 SQL 高亮/切分。未来再支持插件自带方言描述。
- `icon` 只用于插件中心/连接弹窗；官方品牌图标仍可放本体 `ui/dbicons.go`，
  第三方没有专属图标时用通用插件图标。
- `permissions` 是**声明**，不是沙箱强制；用于安装确认与审计展示。

## 7. 本体侧接入

### 7.1 元数据与注册

插件在启动时加载已安装 manifest，把每个 kind 注册进 `engine`：

```go
engine.RegisterExternal(kind, meta, factory)
```

需要新增的 engine API（只动注册表，不 import 插件包）：

- `RegisterExternal(kind, meta, factory)`：可重复调用，替换同 kind 的外部注册；
- `RemoveExternal(kind)`：卸载后从 `DriverMetas()` 移除；
- 内置 `Register` 与外部注册分开记账，`DriverMetas()` 合并排序；
- `Open` 遇到未知 kind 时返回 `ErrPluginNotInstalled`，由上层提示安装。

`factory` 由 plugin host 提供，返回 `remoteSession`。这样 `engine.Meta(kind)`、
`DriverMetas()`、导出/统计/UI 的现有代码不需要改。

### 7.2 能力适配

`engine.Session` 是必选接口；其余能力靠类型断言。远端会话不能一个类型实现所有
可选接口，否则即使 manifest 没声明，断言也会成功。方案：

- v1 固定 profile：
  - `sql`：基础会话 + `RunStatement`；
  - `relational`：+ schema/对象/列/索引/DDL/统计/外键；
  - `relational-explain`：+ 执行计划；
  - `relational-explain-stream`：+ `RowStreamer`。
- host 按 profile 构造不同的包装类型，例如：

```go
type session struct{ ... }                 // base
type catalogSession struct{ *session }     // + 目录方法
type explainSession struct{ *catalogSession }
type streamSession struct{ *explainSession }
```

- profile 与 caps 不一致时拒绝加载；未来能力变多再把包装器改成按位组合。

### 7.3 连接流程

1. 用户打开新建连接：`connKindMetas()` = 内置元数据 + 已安装插件元数据 +
   官方 catalog 中“可安装”的条目。
2. 选中未安装的插件 kind：右侧显示插件介绍、版本、大小、安装按钮，不显示连接表单。
3. 安装完成：UI 收到通知，重新读取 manifest，渲染连接表单。
4. 保存/测试连接：`app.engineProfile` → `engine.Open` → 外部 factory →
   plugin host 启动/复用进程 → `session.open`。
5. 失败：
   - 未安装 → `ErrPluginNotInstalled`（提示安装）；
   - 版本不兼容 → `ErrPluginIncompatible`；
   - 进程启动失败 → `ErrPluginStartFailed`（Tooltip 带 stderr 摘要）；
   - 会话打开失败 → 数据库原始错误。

### 7.4 连接探测

`app.ProbeConn` 目前只做本地文件存在性/TCP 可达。插件 manifest 提供：

- `probe: "file"`：按 `LocalFile` 规则探测；
- `probe: "tcp"`：按 host/port 探测；
- `probe: "none"`：不做后台探测，只在实际连接时测。

DuckDB 用 `file`，不需要启动插件；第三方特殊协议可以 `none`，避免宿主猜测协议。

### 7.5 结果与 UI

- 结果网格、导出、历史、AI 上下文都复用现有 `QueryResult`，不区分本地/远端。
- 大数据量依赖分页/预算与 `Stream` 背压；JSON 编码是 v1 的已知开销，先以 500 行/
  8 MiB 页大小验证。
- 插件 kind 的图标/品牌色：官方插件可在 `ui/dbicons.go` 保留映射；第三方用通用
  插件图标 + manifest 声明的颜色，避免运行时解析任意 SVG 注入 UI。

## 8. 安装、目录与更新

### 8.1 本地存储

沿用配置目录规则（发布 `db-g/`，开发 `db-g.dev/`）：

```text
<config>/plugins.json                 # 已安装版本、启用状态、自定义仓库
<config>/plugins/catalog.json         # 目录缓存（TTL，可离线）
<config>/plugins/<id>/<version>/...   # 不可变安装目录
<config>/plugins/<id>/active.json     # 当前激活版本（可回滚）
```

卸载只删对应版本目录，不碰连接档案；升级先保留旧版本，激活失败可回滚。

### 8.2 官方目录

- 目录是签名 JSON，列出插件 ID、版本、平台 artifact、SHA-256、大小、
  min core、protocol、下载 URL。
- 官方 catalog 放在独立仓库/Release（可参考 DBX 的 store 仓库），本体只内置
  **已知官方插件的静态元数据**（DuckDB 的名称、图标、简介、catalog URL），
  保证离线时也能解释“这个数据源需要安装插件”。
- 首次打开插件中心或首次点击未安装 kind 时才访问网络；不在启动时静默请求。
- 下载限制：HTTPS、有限重定向、超时、最大包体（例如 512 MiB）、SHA-256 校验、
  Ed25519 签名校验；签名密钥与 mygo 更新密钥分开，支持轮换/吊销。
- 离线安装：本地选择 `.dbgp` 文件；未签名包需要显式开发模式确认。

### 8.3 安装事务

1. 下载到临时文件；
2. 校验大小/哈希/签名；
3. 解压到 `plugins/<id>/<version>.tmp`，拒绝绝对路径、`..`、symlink、重复项、
   超限解压；
4. 校验 manifest、entrypoint、平台、协议、引擎版本；
5. 原子 rename 为正式版本目录；
6. 写 `active.json`；
7. 通知 UI 重新注册元数据。

失败清理临时文件，不留下半安装状态。

### 8.4 更新与回滚

- 插件版本目录不可变；更新 = 安装新版本并切换 `active.json`。
- 已有守护进程继续跑旧版本，直到会话关闭/手动“重启插件”；不热替换运行中的进程。
- 新版本握手失败自动回滚到上一版本并提示。
- 官方目录可以标注 `deprecated` / `revoked`；吊销版本不允许新安装。

## 9. 生命周期与日志

- 启动：`exec.Command(entrypoint, "--stdio")`，清理不需要的环境变量，工作目录为
  插件版本目录；5 秒握手超时。
- 进程表：插件 ID → `{cmd, stdin, stdout, stderr, pending map, sessions}`。
- 读循环：单 goroutine 解析 JSONL；分发响应/通知；未知消息记日志并丢弃。
- 写：互斥串行化；每条消息一次写入。
- 退出：应用退出先 `shutdown`，2 秒后 `Kill`；Windows 额外用 Job Object。
- stderr：逐行转 `app.LogInfo/LogWarn("plugin."+id, …)`，不写协议 stdout。
- 崩溃：pending 调用返回 `plugin_crashed`；当前连接会话标记失效；下次打开重启。
- 空闲：无会话且无 pending 请求超过 5 分钟，发送 `shutdown` 并回收内存。

## 10. 安全模型

- 插件是**用户级可信代码**，没有 OS 沙箱；安装前必须明确告知。
- 官方插件：仓库 Ed25519 签名 + catalog SHA-256；本体内置受信公钥。
- 第三方：自定义仓库由用户导入公钥；本地未签名包只在开发模式/二次确认下允许。
- 每次启动校验 entrypoint 与关键库文件的哈希（至少安装时校验一次），防止安装后被替换。
- 凭据通过私有 stdio 传递；不写入 manifest、不写日志、不放环境变量。
- 插件进程继承的应用环境变量最小化；不传 `DBG_*` 之外的配置。
- 插件可以访问本机文件和网络（数据库客户端本质如此），文档明确边界；不宣称沙箱。
- macOS 签名/公证、Windows 代码签名由发布流水线负责；下载包不得绕过 Gatekeeper。

## 11. DuckDB 作为第一个插件

如果本方案通过，DuckDB 设计稿的第 3 节（本体随包携带共享库）改为插件包内携带：

- 本体不再 import `driver/duckdb`，`main.go` 不加该驱动，`main_test` 的
  `TestAllConnKindsLinked` 只覆盖内置驱动；DuckDB 用插件集成测试。
- `driver/duckdb` 代码原样迁到 `plugins/duckdb`（或独立模块）：
  - 包内仍是 `engine.Session` 实现；
  - `library.go` 改为相对插件可执行文件查找 `lib/` 下的共享库；
  - 不再需要本体 `resources` 布局，也不需要本体发布流水线下载 DuckDB 库。
- 插件包：
  - `bin/db-g-plugin-duckdb`（CGO=0，purego）
  - `lib/libduckdb.so` / `duckdb.dll` / `libduckdb.dylib`（官方 2.0.0 LTS）
  - `manifest.json`、`LICENSE`、`assets/duckdb.svg`
- 本体保留：DuckDB 图标/品牌色、连接表单的 `localFile` 元数据（来自 manifest）、
  SQL 词表/词法（如果核心仍负责高亮）、locale 文案。
- 用户收益：第一次安装本体 45 MiB 左右（当前 Linux 二进制约 45 MiB，未含
  DuckDB）；只有想用 DuckDB 时才下载约“插件 + 共享库”大小的包。
- 代价：DuckDB 不再是开箱即用；连接弹窗需要安装引导；离线用户需要导入包。

### 11.1 如果插件框架暂缓

保留 DuckDB 设计稿的内置方案作为 fallback：先把 DuckDB 直接内置，等插件框架
稳定后再迁移。两条路的驱动/目录 SQL/方言代码可以完全复用，迁移成本主要在
IPC 适配与打包，不在数据库实现。

## 12. 哪些数据源内置、哪些插件化

建议标准：

- **内置**：日常高频、纯 Go、无原生库、体积可接受、离线开箱即用。
  - SQLite、MySQL/MariaDB/TiDB、PostgreSQL 族、Redis。
- **插件**：带原生库、体积大、许可/分发受限、企业/低频、第三方维护。
  - DuckDB（原生库，第一个）
  - ClickHouse（依赖大，可后续评估）
  - Oracle / SQL Server / DB2 / 达梦 / 人大金仓等
  - Elasticsearch / MongoDB 等非 SQL 数据源
- **暂不插件化**：`engine`、SQL 词法/补全、结果网格、导出/导入、AI、Git 同步。

迁移一个内置驱动到插件的前提：协议适配完成、插件包签名/更新可用、离线导入可用、
至少一个发布周期验证。不要为了“纯插件化”一次性搬空内置驱动，否则首次安装即失去
开箱能力。

## 13. 实施阶段

### 阶段 0：决策与协议冻结

- 确认混合模型、sidecar、JSONL、manifest v1、签名密钥方案。
- 写 `plugin/protocol` 协议包与 golden 样例；固定错误码与值编码。

### 阶段 1：宿主骨架（不接真实数据库）

- `plugin.Manager`：manifest 读取、进程启动、握手、JSONL 读写、超时、崩溃处理。
- `engine.RegisterExternal` / `RemoveExternal`；`remoteSession` 基础 profile。
- 测试用 fake plugin 可执行文件（Go test helper 编译），覆盖正常/超时/崩溃/非法消息。
- `app.ProbeConn`、连接表单、错误码与 locale 的最小接入。

### 阶段 2：DuckDB 插件

- 迁移 `driver/duckdb` 到插件；插件内共享库查找改为相对自身；打包 `.dbgp`。
- 实现 relational-explain-stream profile；集成测试覆盖设计稿第 10 节。
- 本体删除 DuckDB 驱动与共享库资源；UI 保留图标/方言。

### 阶段 3：插件中心与本地安装

- 设置窗口「插件」分区或独立插件中心：已安装/可安装/更新/卸载/离线导入。
- 连接弹窗未安装提示；安装进度、失败重试。
- `plugins.json`、`active.json`、版本回滚。

### 阶段 4：官方目录与签名

- 独立 catalog 仓库/Release、Ed25519 签名、SHA-256、版本兼容、吊销。
- 下载器安全限制；离线包导入；更新提示。
- 发布流水线产出三平台插件包与 catalog。

### 阶段 5：第三方 SDK 与第二个插件

- 发布 Go SDK（协议类型、`Serve` 框架、示例）。
- 选一个非核心数据源做第二个插件，验证第三方接入路径。
- 再评估 ClickHouse 等内置驱动是否迁移。

## 14. 测试

- **协议单测**：值编码/解码（int64、NaN、bytes、time、嵌套）、错误映射、帧上限。
- **宿主单测**：manifest 校验、路径穿越、签名/哈希、版本兼容、安装事务、回滚。
- **进程测试**：fake plugin 覆盖握手超时、崩溃、stderr 日志、cancel、背压、空闲退出。
- **DuckDB 插件集成**：无库 skip；有库跑设计稿第 10 节用例。
- **UI headless**：未安装提示、安装后表单出现、插件列表状态、错误 toast。
- **发布验收**：三平台安装包不含 DuckDB；插件包可安装；离线导入；卸载后连接保留
  但打开时提示安装。
- **回归**：内置驱动全部测试不受影响；`make ci` 不得依赖网络或共享库。

## 15. 风险与取舍

| 风险 | 影响 | 处理 |
|---|---|---|
| 进程/IPC 复杂度 | 新故障面、调试变难 | 协议 golden 测试、fake plugin、stderr 日志、`plugin doctor` 命令（后续） |
| JSON 编码开销 | 大结果集变慢 | 分页/预算、Stream 分批 + ack、v2 可换 MessagePack/framed |
| 能力包装器复杂 | 接口断言误判 | v1 固定 profile；profile 与 caps 双重校验 |
| 插件供应链 | 任意代码执行 | Ed25519 签名、SHA-256、官方目录、离线确认、启动哈希校验 |
| 进程内存重复 | 多插件/多实例占用高 | 每插件单进程、空闲退出、共享库只加载一次 |
| 首次使用门槛 | 用户找不到 DuckDB | 连接弹窗安装提示、官方静态元数据、离线导入 |
| 插件更新与运行中会话 | 版本不一致 | 不可变版本目录、重启插件后生效、失败回滚 |
| 代码签名/公证 | macOS/Windows 安装失败 | 发布流水线签名插件包与二进制；文档记录 |
| 生态碎片 | 第三方协议不兼容 | 严格 protocol/manifest 版本、SDK、兼容性检查 |
| 本体并没有显著变小 | 纯 Go 驱动仍占空间 | 先插件化 DuckDB 等重依赖；逐步迁移可选驱动，不承诺一次性瘦身 |

## 16. 待决策

1. DuckDB 是否等插件框架完成后再做，还是先按内置方案落地、后续迁移？
   - 建议：如果近期就要 DuckDB，先内置；插件框架并行推进。若可以等，直接做插件。
2. 内置驱动保留范围：建议 SQLite/MySQL/PostgreSQL/Redis 长期内置。
3. 第三方插件 v1 是否只允许本地导入，还是同时支持自定义仓库？
   - 建议 v1 只做官方目录 + 本地导入，自定义仓库后续。
4. 插件是否允许提供 UI（工作台/自定义表单）？
   - 建议 v1 只做后端驱动；UI 插件是另一个量级的安全与协议问题。
5. 插件签名密钥是否复用 mygo 更新密钥？
   - 建议独立密钥，降低轮换/吊销的耦合。
6. 插件进程模型：每插件一个守护进程（建议）还是每连接一个进程？
