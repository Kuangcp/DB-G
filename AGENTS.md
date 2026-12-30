# db-g 开发约定（AGENTS.md）

本文件对后续所有 agent/开发者生效。与 `Readme.md`、`docs/superpowers/specs/*` 冲突时以本文件为准：
**功能概览看 `Readme.md`，功能细节看 `Guide.md`，接下来做什么看 `Roadmap.md`（v2 设计稿
`docs/superpowers/specs/2026-11-05-db-g-roadmap-v2-design.md` 作为历史决策记录），
怎么写看这里。**

db-g 是 Go + [mygo](https://github.com/egoist/mygo) 的数据库客户端。
用户可见文案走 `locales` catalog（见「国际化」一节），源语言 `en`、中文翻译 `zh-Hans`；不再硬编码中文。

## Agent harness规约
- 如果需要使用到 subagent 需要有reviewer 以及多个需要切换模型来调用的场景下，请继续使用当前使用的模型，不要自己做选择去换模型，否则可能用到很贵的模型 消耗很多钱。

## 工具链（不要改动）

- Go 1.27：`go` 在 PATH 上（`go version` = go1.27.5），Makefile 用的就是它。
- **CGO 必须关**：本机 cgo 链接有 `.sframe` 问题，`CGO_ENABLED=0` 是唯一可靠组合。
- mygo 工具已由 `go.mod` 的 `tool github.com/egoist/mygo/cmd/mygo` 提供，用 `go tool mygo …` 调用。

```bash
make run      # 交互窗口（CGO_ENABLED=0 go run .）
make build    # CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build → ./db-g
make install  # go install
make test     # CGO_ENABLED=0 go test -skip 'Perf$|FrameBudget$' ./...（功能测试）
make vet      # go vet + go tool mygo vet .（UI 生命周期检查，无输出即通过）
make ci       # gofmt + gen-check + mod-check + vet/mygo vet + staticcheck + l10n + 覆盖率门槛 + 英文界面 + 交叉编译
make race-check # CGO_ENABLED=1 的 race 检查（全部包；发布前跑，日常验证不跑）
make integration # DBG_REQUIRE_INTEGRATION=1 的真实数据源测试（需本地 PG/MySQL/CK/rqlite）
make fuzz      # SQL 切分/作用域 fuzz 冒烟（FUZZ_TIME 可调）

CGO_ENABLED=0 go test ./ui -run 'TestEditor.*Perf' -v   # 只跑编辑器性能基准（完整性能套餐用 make perf）
```

**发布构建用 mygo。** 本地开发仍是 `make run` / `go build`；正式发布由 `.github/workflows/release.yml`
在标签 `v*` 时调用 `go tool mygo build`，产出 Linux/Windows 安装包、macOS 通用 `.app`/`.dmg` 与
签名更新清单，上传到 GitHub Release。macOS 目标（`darwin/universal`）必须跑在 `macos-latest`：
`.app` 签名与 DMG 需要 `codesign` / `hdiutil`，Linux 上只能出未签名归档。
`mygo.json` 管构建元数据与更新公钥，`docs/release.md` 管密钥与发布步骤。
不要在 workflow 里另造一套打包/签名流程。

## 分层（import 方向是硬约束）

```
main.go ──> ui ──> app ──> engine
        │         ├──> sync
        │         └──> sql
        ├──> plugin ──> engine
        │            └──> toolui ──> engine
        ├──> toolui ──> engine
        └──> _ driver/<kind> ──> engine
```

| 包 | 职责 | 允许依赖 |
|---|---|---|
| `engine/` | **协议无关契约**：`Session` / `Capabilities` / `Profile` / `QueryResult` / `Params` | 只用标准库 |
|`toolui/`|**纯叶层**：插件工具的声明式原生 UI 树 DTO 与校验（布局/页内页签/可拖动分栏/编辑器/开关/分段/按钮/差异视图、动作/值枚举）|只用标准库 + `engine`|
| `plugin/` | **sidecar 插件宿主**：manifest/安装目录扫描、进程生命周期、JSONL RPC、远端 `engine.Session` 适配、工具 `tool.run`；不含具体数据源/工具实现 | 只用标准库 + `engine` + `plugin/protocol` + `toolui` |
| `plugin/protocol/` | 插件 wire 协议（JSON-RPC、值编码、请求/响应 DTO），宿主与插件共用 | 只用标准库 |
| `sql/` | **纯叶层**：SQL 词法/作用域/关系解析/标识符规则/示例 SQL | 只用标准库，**禁止 import mygo/ui/app/engine** |
| `mcp/` | **只读 MCP server**：loopback HTTP、Bearer、工具注册、只读会话池、60s 元数据缓存、审计；`mcp-bridge` 做 stdio ↔ HTTP 的完整 JSON-RPC 转发（含通知/主动请求），不连库；server 只在 GUI 进程内运行 | `app` + `engine` + MCP Go SDK，**禁止 import ui/mygo** |
| `metrics/` | **纯叶层**：耗时采样器与分位数 | 只用标准库 |
| `driver/<kind>/` | 各数据源实现（`sqlite` `mysql` `postgres` `clickhouse` `rqlite` `redis`），`init()` 里 `engine.Register`；同协议的产品别名（MariaDB/TiDB、TimescaleDB/Neon/Supabase）在基类型包里用 `aliases.go` 注册 | `engine` + 驱动库，**禁止 import app/ui** |
| `ai/` | **纯叶层**：Provider 接口、go-openai SDK 封装、上下文 DTO、提示词、检索、计划解析 | 标准库 + go-openai，**禁止 import ui/app/engine** |
| `app/` | 纯逻辑与落盘：连接库、控制台文件、历史、日志、加解密、导出、SQL 切分/格式化/编辑计划、git 同步编排、插件安装服务 | `engine`、`ai`、`sync`、`sql`、`locales`、`plugin`，**禁止 import ui / mygo** |
| `sync/` | **纯叶层**：系统 git 封装、AES-GCM/KCV、仓库路径与 DTO、工作树读写 | 只用标准库 |
| `ui/` | mygo 视图层（唯一 import mygo 的地方）：`root` 编排一切交互 | `ai`、`app`、`engine`、`sql`、`metrics`、`mcp`、`mygo` |
| `tools/` | 生成器（`genicon` 应用图标、`lucideicons` 图标代码），不是运行时代码 | 标准库 / mygo |

`engine` 是纯叶层：新增能力先加常量或可选接口，绝不为某个驱动开洞。

### 新增一个数据源（照单走，别漏）

1. `driver/<kind>/`：实现 `engine.Session`（`Open`/`Close`/`RunStatement`/`Cancel`/`Caps`），
   可选接口按能力实现（`SchemaObjectLister`/`SchemaColumnLister`/`SchemaIndexLister`/`SchemaObjectDDLer`/`SchemaObjectStatter`/`SchemaLister`/`Transactional`/`RowStreamer`）；
   `init()` 里 `engine.Register("<kind>", openSession)`。
2. **`main.go` 加 `_ "db-g/driver/<kind>"`** —— 漏了不会编译报错，只会在打开连接时报
   `engine: unknown data source kind`（历史事故：postgres / clickhouse 都漏过）。
3. `main_test.go` 的 `TestAllConnKindsLinked` 列表补上这个 kind（它会替你把第 2 步守住）。
4. UI 侧只需要视觉/文案：`connKindIcon`/`connKindColor`（`ui/dbicons.go`）、
   `paramsPlaceholder`。类型列表/标签/默认端口/协议/计数表达式/标识符引用由
   `engine.DriverMeta` 提供，不要另加 switch。
5. `Readme.md` 功能概览与 `Guide.md` 数据源章节补上。

**同协议产品别名**（MariaDB、TiDB、TimescaleDB、Neon、Supabase）不新建 driver 包：
在基类型包（`driver/mysql` / `driver/postgres`）加一个 `aliases.go`，用同一 `openSession`
和 `*DriverMeta` 构造器注册新 kind；把 kind 加进 `engine.Family` 与 `sql.NormalizeKind`，
再补 `ui/dbicons.go` 的图标/品牌色、`ui/sidebar.go` 的 `connKindDefaults` 与
`paramsPlaceholder`。只有方言真的不同才写分支（例：`mysqlExplainSQL` 的 MariaDB/TiDB）。

## 会话契约与能力位

UI 靠 `Capabilities` 位降级功能，不靠类型断言猜：

| 位 | 打开什么 |
|---|---|
| `CapEditableResult` | 结果可编辑（还要会话实现 `Transactional`，两者都满足才放开） |
| `CapFetchMore` | 「取更多」（依赖可重放的 SELECT，派生表分页） |
| `CapObjectDDL` | 右键「查看 DDL」 |
| `CapObjects` / `CapColumns` | 对象树 / 列目录与补全 |
| `CapSQLCompletion` | 参与 SQL 补全 |
| `CapExplain` | 「执行计划」/ `PlanExplainer`；解析由 `ai/plan` 负责 |
| `CapExplainAnalyze` | 「ANALYZE 重跑」；PostgreSQL 族（含 TimescaleDB/Neon/Supabase）、MySQL、MariaDB（`ANALYZE FORMAT=JSON`）与 TiDB 支持，SQLite / ClickHouse / rqlite 不显示该按钮 |
| `CapObjectStats` | 表右键「查看统计」；各驱动都实现，`SchemaObjectStatter` 返回估算行数/列数/占用与数据源特有项，并带上实际执行的 SQL 与未执行的精确 COUNT(*) 语句 |
| `CapForeignKeys` | 外键查询（`ForeignKeyer`）：只服务 AI 检索的一跳扩展，不进入补全/对象树热路径；SQLite / MySQL / PostgreSQL / rqlite 实现，ClickHouse 无外键 |
| `CapIndexes` | 表视图结构页的索引列表（`SchemaIndexLister`）：MySQL / PostgreSQL / SQLite / rqlite 实现；ClickHouse 返回空 |
| `CapKeys` | Redis 侧栏键空间（`KeyScanner`）：SCAN 分页、类型/TTL、单键类型化读取 |
| `CapKeyEdit` | Redis 键值类型化写入（`KeyMutator`）：保存前 DUMP 指纹冲突检查 |

连接参数：`app.ConnProfile` → `ui.engineProfile()` → `engine.Profile`，**三处打开连接
（`connect` / 测试连接）都走这个函数**，不要各自拼 `engine.Profile`。
`Protocol`（ClickHouse native/http/https）、`Params`（`key=value`，见 `engine.Params`）与
`TLS`/`TLSCA`/`TLSInsecure`（除本地 SQLite 外所有数据源通用的传输层加密/自定义 CA）在这里带过去。

## 插件宿主（sidecar）（★ 必读）

- 插件是**独立进程**，不是 Go `plugin` / CGO 共享库：`plugin/` 负责 manifest 扫描、
  进程生命周期、stdio JSONL RPC；插件实现放在 `plugins/<id>/` 或独立仓库，
  本体不 import。
- `plugins/<id>/` 是**独立 Go module**（`module db-g/plugins/<id>` + `replace db-g => ../..`），
  插件的驱动依赖只出现在插件 `go.mod`：宿主 `go.mod` 与宿主二进制不得携带
  DuckDB/`go-pduckdb` 这类插件专用依赖。构建/测试/静态检查/跨平台编译都要进插件目录
  （`go -C plugins/<id> …` 或 `make duckdb-plugin`）。
- 安装布局：`<config>/plugins/<pluginID>/<version>/manifest.json`，`active.json`
  指定激活版本；`active.json` 缺失时取最高版本。清单、entrypoint、协议版本与
  `engines.db-g` 在 `plugin.Store` 校验，损坏插件只跳过并记 warning。
- 安装后的 kind 通过 `engine.RegisterExternal` 注册；卸载用 `engine.RemoveExternal`。
  插件不能覆盖内置 kind。`engine.Open` 对未知 kind 返回 `ErrPluginNotInstalled`。
- 插件 manifest 支持 **v2 与 v3**：v2 只声明 `kinds`；v3 增加 `tools[]`，允许“只有工具、没有数据源”的插件。
  协议仍是 **v2**：新增可选方法 `tool.run` 不打断现有插件。连接类能力完全由 `caps` 决定。
  关系型 caps 走 `relationalSession` / `explainSession` / `streamSession` / `txSession`；
  `resources` / `records` / `health` 走通用资源包装器。关系型与资源能力暂不能混用。
  `keys` / `key-edit` 仍未进入插件协议。DuckDB 插件已迁到 v2 relational caps。
- 插件能力位、目录方法、计划、流式与资源协议集中在 `plugin/protocol`；新增可选接口时先
  扩协议和宿主包装器，再改 manifest。DuckDB 插件在 `plugins/duckdb/`，用
  `make duckdb-plugin` 构建；共享库由插件包 `lib/` 或 `DUCKDB_LIBRARY_PATH` 提供。
- 一个插件 ID 在本应用运行期间复用一个守护进程；多会话复用，空闲 5 分钟退出，
  崩溃后下次 `Open` 自动重启。数据库凭据只走协议，不写环境变量/日志。
- 插件日志走 stderr，由宿主转 `app.Log*`，tag 用 `plugin`；stdout 只允许协议。
- 安装器在 `plugin.InstallFile`：ZIP 路径穿越/符号链接/解压炸弹拦截、`checksums.json`
  逐文件校验、`active.json` 原子切换；`app.PluginService` 负责目录 URL、SHA-256/Ed25519
  校验、下载临时文件、停止旧进程并重新 `Manager.Load/RegisterAll`。插件中心在设置窗口
  「插件」分区；本地 `.dbgp` 允许无校验和安装（显式按钮），目录下载必须带校验和。
- **插件工具（tools）**：v3 manifest 的 `tools[].ui` 是声明式原生 UI 树（`toolui` 包），
  宿主用 mygo 渲染，插件只实现无状态 `tool.run`（`ToolRunner` / `sdk.ToolPlugin`）。
  工具没有连接/会话/落盘；`(pluginID, toolID)` 一个临时标签（`tabTool`），
  入口在顶部“工具”托盘与插件中心。`plugins/string/` 是第一个官方工具插件
  （`make string-plugin` / `string-plugin-package` / `string-plugin-install`），
  manifest 与 UI 树是插件自己的，宿主只提供容器与基础控件。
- Windows：插件进程用 `CREATE_NO_WINDOW` 隐藏控制台；manifest 的 target/entrypoint
  必须匹配 `windows/amd64`，包内可执行文件用 `.exe`。DuckDB 插件用
  `plugins/duckdb/build-windows.ps1` 生成 `.dbgp`，共享库放插件包 `lib/duckdb.dll`。
- 新增/迁移插件时，先看 `docs/superpowers/specs/2026-12-11-plugin-architecture-design.md`；
  DuckDB 的目标形态是第一个官方插件，驱动设计见同名 DuckDB 设计稿。

## 会话管理（★ 必读）

- `sessions map[connID]engine.Session`：一个数据源一个会话，**同时最多 6 个**（`maxOpenSessions`），
  超过按 LRU 关掉最久没用的；正在跑语句的跳过（全忙就临时超限并记 warn）。
- 取会话**一律用 `sessionFor(connID)`**（顺带刷新 LRU），不要缓存会话指针；
  控制台相关操作（执行/结果/可编辑/导出）用 `activeSession()`，它天然属于激活控制台。
- **启动不连任何数据源、不预载对象树**。连接时机只有两处：点数据源名（`expandConnAndTree`）、
  执行时 `ensureConsoleConnAsync()` 兜底。不要在任何初始化路径里偷偷建连接。
- **建连一律走 `connectAsync()`**：`engine.Open` + `Session.Open` + schema 探测都在后台，
  完成后回投 UI 线程装会话；事件回调里不要直接调同步的 `connect()/openConn()`，
  它们只给测试与 headless 路径用。同一数据源重复点击只发一次建连，其余回调排队等结果。
- 圆点颜色由 `connDotColor()` 决定：黄 = 建连中（`connOpening`）、红 = 上次打开失败
  （`sessionErr`，Tooltip 给原因）、绿 = 有会话、灰 = 没连。没连上时**不要往树里写
  「未连接」这类错误行**，圆点/Tooltip 已经说明状态。

## 表/视图临时浏览标签（viewer tab，★ 必读）

双击对象树的表/视图打开的表视图标签，是**内存里的临时标签**，不是控制台：

- `ui/viewer.go`：`viewerTab`（页签 数据/结构/DDL）；`connID|schema|name|kind` 唯一，
  重复双击只激活；不写 `connections.json`/`consoles/`，退出即丢。
- 数据页走服务端 SQL：`SELECT * FROM <对象> [WHERE] [ORDER BY] LIMIT/OFFSET`；
  WHERE 是用户输入片段，拼好后必须 `app.SplitStatements` 恰好 1 条才发给数据库。
- **与控制台结果区共用网格**：`ui/grid.go` 的 `gridSnap` + `gridRuntime/gridSession/gridKind/
  gridConnID/gridSQL` 访问器；`gridTable(c, r, mode)` 是两边共同的表格渲染与单元格菜单。
  切换标签用 `stashGrid/loadGrid` 搬状态；编辑集按 `gridRuntimeID`（控制台运行态 id /
  `vw:<viewerID>`）分桶，互不污染。表视图保留编辑能力，隐藏钉住、重跑与全量导出。
- 表视图里执行/保存/格式化/AI 等控制台动作不生效；`Ctrl+Enter` 刷新数据页、`Ctrl+Q` 切 DDL。
- 多语句执行途中切标签时，后续语句的会话按运行态所属控制台取（`runtimeConnID`），
  不能再用「当前激活数据源」——`activeConnID()` 在表视图激活时会返回表视图的数据源。
- 删连接/同步刷新会关闭对应表视图标签（`closeViewersOf`）。

## 线程与并发（★ 必读）

- **构建 UI 只在主线程**：`root.view()` 每帧重建界面；所有状态字段读写都在这一条线程上。
- 长活（执行 SQL、连库、读 DDL、导出、测试连接）必须离开 UI 线程，结果用 `win.Update(func(){…})` 回投。
  统一写法：

  ```go
  run := func() (string, bool) { /* 后台做的事 */ }
  if a.win == nil {          // headless（测试）：同步执行，测试才能断言
      done(run())
      return
  }
  win := a.win
  go func() { msg, ok := run(); win.Update(func() { done(msg, ok) }) }()
  ```

- 任何可能卡住的操作都要 `context.WithTimeout`：打开连接 5s（`openTimeout`）、测试连接 5s、DDL 5s。
- `rootView` 用 `guardView` 兜 panic：构建期 panic 记日志 + 顶栏显示错误，应用继续跑。
- 不要在回调里跨线程读 `root` 字段（用闭包捕获值），否则数据竞争。
- 后台/非当前控制台的错误（建连失败、复制数据源失败等）用 `toastError()` 弹底部浮窗
  （`ui/toast.go`，4s 自动消失、悬停暂停、可点关闭），**不要**再往顶栏写一行错误：
  顶栏属于当前控制台，打开别的数据源失败时会把错误显示到不相干的地方。
  按数据源记的失败原因继续放 `sessionErr`（侧栏红点 + Tooltip）。

## 持久化分层（新增要落盘的状态先看这里）

位置一律在 `os.UserConfigDir()/<db-g|db-g.dev>/`（`app.AppConfigDir()`/`DefaultStorePath()` 给出）：
发布构建（`make build`/`make release`，带 `releaseBuild=1`）用 `db-g/`，开发构建（`make run`/`make install`）
用 `db-g.dev/`，避免开发时动到用户真实数据。

| 内容 | 位置 | 说明 |
|---|---|---|
| 连接档案 / 工作区 / 控制台元数据 / 活动项 | `connections.json` | `ConnStore`；密码 **AES-256-GCM** 加密（密钥 `secret.key`，0600），启动时把存量明文自动加密回写；`aiContextStrict` 为连接级 AI 出网策略（只发 schema + 当前 SQL）；`tls`/`tlsCA`/`tlsInsecure` 是除本地 SQLite 外所有数据源通用的传输层加密与自定义 CA 配置；`collapsedFolders` 记录侧栏文件夹的展开/收起状态 |
| 插件安装目录 | `plugins/<pluginID>/<version>/` + `active.json` | `plugin.Installer` 安装/卸载，`plugin.Store` 启动时扫描；版本目录不可变，`active.json` 选激活版本 |
| 插件中心设置 | `plugins.json` | `app.PluginPrefs`；目录 URL；随连接库同目录 |
| 控制台正文 | `consoles/<connectionID>-<consoleID>.sql` | 一个控制台一个文件；切标签/执行前/退出前落盘，平时防抖；启动时把旧 `<id>.sql` 迁移成新名字 |
| 外部控制台正文 | 用户磁盘上的 `.sql`（`ConsoleRecord.External`） | 只在原文件写回，不复制；删除记录不删文件；写前校验外部修改，保留 BOM/换行/权限 |
| 数据源元数据缓存 | `meta/<connID>.json` | `app.MetaCache`；schema/计数/已加载对象页/已展开表详情（字段/索引/外键/触发器），24h TTL，指纹不含密码/名称；删除连接/改目标地址/右键刷新时清理 |
| SQL 历史 | `history/<connectionID>.jsonl` | 每个数据源一个文件；到 6000 条惰性裁剪到 5000 条，面板只展示最近 100 条；`source` 区分 GUI / `mcp` / `ai`（AI 工具查询） |
| Redis REPL 命令历史 | `history/repl.json` | 按 connectionID → database 分桶，每桶最多 200 条；连续重复不重复记录；0600 |
| 日志 | `logs/YYYY-MM/YYYY-MM-DD_N.log` | 纯文本（时间/级别/标签/消息/kv），一次启动一个文件，0600 |
| 日志偏好 | `logging.json` | `app.LogPrefs`；调试日志开关（默认关），设置窗口「调试」即时切换；热路径的 DEBUG 日志必须先用 `app.DebugEnabled()` 守卫 |
| 全局字体（编辑区/结果区/工具插件/控制台标签/功能界面） | `fonts.json` | `app.FontPrefs`，改完即时生效；控制台标签字号也在这里；启动时把旧 `editor.json` 自动迁移过来 |
|外观设置（模式/强调色/密度/圆角/字号/渲染方式/GTK 无障碍）|`theme.json`|`app.ThemePrefs`；系统模式无覆盖时不调 SetTheme，保留桌面偏好；渲染方式自动/硬件/软件，自动在 Linux 旧 NVIDIA 驱动上退回软件渲染；关闭 GPU 时 `main` 在首帧前设 `MYGO_GPU=0`，重启生效；`disableA11y` 在 Linux 首帧前设 `GTK_A11Y=none`（显式环境变量优先），重启生效|
| 界面语言 | `locale.json` | `app.LocalizationPrefs`；`""` 跟随系统、`en`、`zh-Hans`；启动时 `mygo.App.SetLocale`，切换即时生效 |
| 快捷键改绑 | `keymap.json` | `app.SaveKeymap`，只存与默认不同的动作 |
| AI 服务配置 | `ai.json` | `app.AIPrefs`；API Key 用同一个 `secret.key` 加密；默认 Ollama，出网开关默认关；`contextWindow` 控制提示词预算（0 = 8192）；`allowSampleRows`/`allowDDL` 控制结果样本与相关表 DDL（默认关）；`enableTools` 控制 AI 只读工具调查（默认关）；`allowInstructions`/`allowSkills`/`projectRoot` 控制 AGENTS.md 与 Skills 上下文层；`completionModel`/`fixModel` 与各任务 `*MaxTokens`/`chatTemperature` 控制任务级模型参数；`agentApproval` 控制执行查询/计划/统计前询问，`agentMaxRounds`/`agentMaxToolCalls`/`agentMaxTotalToolCalls`/`agentMaxToolResultTokens` 控制原生 agent 预算 |
| AI 会话 | `ai/conversations/<workspaceID>.json` | 按工作区保存多段会话与活动会话；只存文本与工具调用摘要，不存上下文快照/样本行 |
| AI Skills | `skills/**/SKILL.md`、`ai/skills/<workspace>/**/SKILL.md`、`<projectRoot>/.agents/skills/**/SKILL.md` | Agent Skills 目录；全局/工作区/显式项目根，正文按需由 `load_skill` 读取；最多 200 个、单个 1 MiB |
| AI 说明 | `AGENTS.md`、`ai/instructions/<workspace>.md` | 全局/工作区常驻说明；项目根目录另由设置显式绑定，只读 AGENTS.override.md / AGENTS.md / CLAUDE.md |
| MCP 服务 | `mcp.json` | `app.MCPPrefs`；只读 MCP server 总开关、端口（默认 17831）、允许的数据源 ID、Bearer 令牌（同 `secret.key` 加密）。**只在 GUI 窗口运行期间监听；没有 headless/后台模式**；`db-g mcp-bridge` 读同一份配置做 stdio 转发 |
| 结果加载预算/分页 | `results.json` | `app.ResultPrefs`；结果集大小上限（MB，默认 8）与每页行数（默认 500，50–5000），设置页「结果」可改；驱动按页大小读取并置 `HasMore`，UI 用派生表 `LIMIT/OFFSET` 翻页 |
| 控制台自动保存 | `console.json` | `app.ConsolePrefs`；正文停止输入后的保存延迟（秒，默认 5，范围 1-60），命令历史面板的开关与宽度也在这里；设置页「控制台」可改 |
| 结果导出设置 | `export.json` | `app.ExportPrefs`；上次导出格式、CSV 分隔符/引用符/列名、行数上限（0 = 不限）；导出时保存，下次弹窗沿用 |
| Git 同步配置 | `sync.json` | `app.SyncPrefs`；仓库地址、分支、SSH 私钥、KCV、已确认的敏感扫描指纹、上次同步时间 |
| Git 同步密钥 | `sync.key` | 32 字节 AES-256，0600；只在本机，绝不进仓库；丢失后仓库连接无法解密 |
| 纯瞬态 | 内存 | 结果集、分页状态、UI 开关、补全缓存（TTL 5 分钟）、插件工具标签正文/值 |

判断口诀：**删掉实体要不要一起消失、要不要按它查询？** 要 → `connections.json` 的结构化字段；
不要 → 独立文件或内存。加字段只要 JSON 可序列化即可（无迁移框架，旧文件缺字段按零值处理）。

## 快捷键（★ 必读）

**一个动作表管全部键位**，不要再往各处散写 `c.Shortcut(...)`：

- `ui/keymap.go`：`keyActions`（动作、默认键位、作用域、编辑器命令）+ `"Ctrl+Enter"` 这类
  字符串的解析/格式化。加动作 = 在表里加一行（`ID` 是持久化键名，别随便改）。
- 作用域决定"什么时候才注册"：`scopeAlways`（编辑器聚焦也生效）、`scopeEditor`、
  `scopeNoEditor`（结果区）。**必须先判作用域再调 `c.Shortcut`** ——
  `c.Shortcut` 一旦返回 true 就把键消费掉，判断放在后面等于让别的控件收不到键
  （历史 bug：结果区的 Ctrl+C 吃掉了编辑器的复制）。
- 编辑区的动作复用 mygo 的 `editor.Command`（`DuplicateLinesDown` / `DeleteLine` …），
  由 `applyEditorBindings()` 灌进 `State.Bindings`；做不了的动作交给窗口，绑成
  `NoCommand` 让编辑器别吞键。`scopeNoEditor` 的动作不碰编辑器绑定。
- 改键：`setChords/resetChords` 会**存盘 + 重建编辑器绑定**；同作用域撞键时自动把
  原来的动作解绑（`breakConflicts`）。设置窗口「快捷键」一节点「录制」后按新组合即可。
- 持久化：`<config>/<db-g|db-g.dev>/keymap.json`，只存与默认值不同的动作（`app/keymap.go`）。
  测试要改键就把 `a.keymapPath` 指到 `t.TempDir()`，**不要写用户的真实配置**。

## 设置窗口（★ 必读）

左右布局：左侧分区导航 + 右侧内容 + 左下角版本号（`app.Version()`，`db-g -version` 也能看）。

- 分区在 `ui/settings.go` 的 `settingsSections()`：外观（第一项是界面语言）/ 字体 / 工作区 / 插件 / AI / MCP / 快捷键 /
  连接档案 / 同步 / 调试（日志入口 + 开发工具）。新增一个分区 = 加一行 `{标签, 构建函数}`，右侧内容自动可滚；
  标签取 `locales.Settings*()`。
- 导航行用 `ui/navrow.go` 的 `sideNavRow()`：无按钮外观、行底 1px 分隔线、选中 accent 浅底 +
  加粗。连接弹窗左侧的数据源列表用的是同一个（`connKindRow`），新增侧边列表照这个来。
- 字体设置（编辑区/结果区/控制台标签/功能界面）改完立即 `applyFontPrefs()`：编辑区写
  `code.state.Font`；结果区由 `withResultFont()` 套在表格/长文本上；控制台标签由
  `tabFontSize()` 读取字号；功能界面写 `Theme.Font`（字号仍是外观里的「界面字号」）。
  全部落盘到 `fonts.json`；设置页不再放预览框，改完直接看主窗口。

## 国际化（★ 必读）

- 目录：`locales/en.json`（**源语言，必须完整**）+ `locales/zh-Hans.json`（中文翻译）。
  `mygo.json` 的 `i18n = {dir: "locales", source: "en"}`；`go tool mygo generate` 生成
  `locales/catalog_gen.go`（提交进仓库，`go build`/`go test` 不依赖 CLI）。
- 新文案：先在 `en.json` 加 key 与英文，再补 `zh-Hans.json` 中文；UI 里调用生成的
  `locales.Xxx()`，禁止硬编码中文。带参数的用 ICU 模板（`{n, plural, ...}`、`{n, number}`），
  在源目录用 `@key.placeholders` 标类型。
- 包级标签表（`keyActions`、`themeSchemeOptions`、`connKinds` 等）**不能存死文案**：
  存 `func() string` 或 key，渲染时取；否则切语言要重启。
- 语言偏好：`locale.json`（`app.LocalizationPrefs`，`""` = 跟随系统）。设置窗口「外观」分区第一项
  调 `App.SetLocale` 即时生效；不要在 headless 路径读 `App.Locale/ChosenLocale`（会等主线程卡死）。
- 测试：`ui` 包的 `TestMain` 固定 `MYGO_LOCALE=zh-Hans`，现有中文断言不动；英文用例单独
  `MYGO_LOCALE=en go test ./ui -run TestI18nEnglish`。目录一致性测试在 `locales/catalog_test.go`。
- 插件工具的原生 UI 树文案由插件 manifest 的 `label` + `labels`（`en`/`zh-Hans`）提供，不走 catalog；
  宿主自己的工具页 chrome（工具托盘、打开、运行中、复制/重置提示）仍走 `locales`。
- **不翻译**：日志、驱动/数据库服务端错误（原样展示，不二次包装）、SQL/标识符/数据、持久化枚举 ID。
  更新弹窗由 mygo 自己按 `App.Locale()` 取文案，不要另写一套。
- `app/` 的用户可见错误/警告可以用 `db-g/locales`（生成叶子包）；哨兵错误用 `app.localeError`
  包一层，保住 `errors.Is` 的同一性。`ai/` 的提示词不走 catalog：system 与段落标题用英文基础模板，
  由 `ContextSnapshot.Language` 追加语言指令要求模型跟随界面语言回答。

## UI 约定（★ 必读）

参照 mygo 仓库的 `docs/ui/*.md`，本项目的固定做法：

### 颜色与主题

1. **颜色一律取 `c.Theme()`**：`Text` / `TextMuted` / `Surface` / `SurfaceHover` / `Border` / `Accent` /
   `Danger` / `Success` / `Background`。**禁止硬编码颜色**（浅色深色都得能看）。
2. 唯一的例外是**数据源品牌色**：`connKindColor()` 的 PG 蓝、MySQL 青、SQLite 蓝、CK 暗金，
   只用于类型图标。
3. 想弱化就 `TextColor(c.Theme().TextMuted)`，不要自己调 alpha 近似。

### 图标

4. 图标一律 **Lucide 描线**（24×24、`fill="none" stroke="currentColor" stroke-width="2"`、圆头）。
   `ui/icons_gen.go` 由 `node tools/lucideicons/main.mjs` 生成，**不要手写 SVG 路径**，
   更不要用 `fill="currentColor"`（描线图会被填成一坨实心色块）。数据源品牌图标是例外，见下。
5. 加图标：在 `tools/lucideicons/main.mjs` 的 `icons` 表加一行 `iconXxx: "lucide-name"`，重跑生成器。
   图标在 16px 下要能认出来，选之前先确认小尺寸不糊。

### 数据源品牌图标

- 唯一入口是 `ui/dbicons.go` 的 `connKindIcon()` / `connKindColor()`；侧栏、新建连接、控制台标签、
  外部文件列表（`sidebar.go` / `tabs.go` / `external.go`）都从这里取，改一处即全部同步，
  **不要**在调用点另贴图片。
- 只用**官方标识的单色剪影**（实心/描线路径 + `currentColor`），由 `ui.Icon` 统一涂成品牌色。
  `ui.Icon` 会把整个 SVG 压成一种颜色；要保留官方彩色只能换 `ui.Image`，会丢 `TextColor`
  与亮暗主题适配，而且页签 13.5px 下彩色细节全糊——不要走这条路。
- **不用 PNG**：位图得备 1x/2x 与亮暗两套，页签尺寸会糊，且无法着色。
- 来源优先 Simple Icons（CC0）/ Devicon（MIT）里的官方重绘，注释写清图标名、来源、许可证；
  **不要自己手绘“大概像”的图形**（旧 PG/MySQL 图标就是这么变成认不出的色块）。
  官方字标不进图标：MySQL 取单独海豚，不要“海豚 + MySQL 字标”。
- 验收尺寸以**控制台标签默认 13.5px**为准（可低至 10），其次侧栏 15px、新建连接 16px；
  新数据源先在 13.5px 下确认轮廓认得出。
- **viewBox 必须是正方形**：`ui.Icon` 按字号定高、按 viewBox 比例定宽，非正方形（如 SQLite
  羽毛的 11×24）会比别的类型窄一截，图标后的文字在侧栏/新建连接里跟着错位。路径本身不方时
  用 viewBox 补白（`brandSVG("5.4 0 24 24", …)`），不要改调用点的字号。`TestConnKindIcons`
  查正方形，`TestConnKindIconRowsAlign` 查行内文字对齐。
- 线条偏细的剪影用 `brandSVG(viewBox, path, stroke)` 的描边做视觉配重：24 viewBox 用 0.5–1，
  128 viewBox 用 5–8；实心块（SQLite / ClickHouse）留空。
- 每种数据源必须有非 nil 图标 + 互不重复的品牌色，亮暗主题都要能看清；
  `TestConnKindIcons` 检查这两点，`rectHasColor` 像素测试确认图标真的画出来。
- 商标只用于标注连接类型（nominative use），不改官方字标。

### 插件工具原生 UI

- 渲染器在 `ui/toolview.go`，控件类型与校验在 `toolui`；插件不能传颜色、字体或任意绘制，
  主题/字号/间距由宿主统一。
- 工具标签是 `tabTool` 临时标签：无连接、无落盘，关闭/卸载即丢；`(pluginID, toolID)` 只有一个。
- 新控件先扩 `toolui` DTO + 校验 + `ui/toolview.go` 渲染 + headless 测试，不要为单个插件写宿主分支。

### 按钮

6. **只显示图标的按钮**用 `ui/iconbutton.go` 的两个助手：
   - `iconButton(c, icon, "中文名", color)`：`Button` 有底；`Label`（读屏）+ `Tooltip`（含义）必填。
   - `iconButtonPlain(...)`：无底，悬停才浮浅底；用于列表行、标签关闭这类不必常驻面孔的地方。
7. 成排的操作放进 `ui.Toolbar(c, func(){…}).Label("…")`：工具条里的按钮**悬停前没有面孔**，
   这是这个项目"去掉大方块"的解法；Spacer 把后面的推到右边。
8. 弹窗里的「取消 / 保存 / 删除」保持**文字按钮**（用户已聚焦在那个上下文，文字更快）。
   破坏性操作用 `c.Theme().Danger` 上色。

### 弹窗

9. 内容会随选择变化的弹窗（如新建连接：切数据源类型后表单行数不同）必须**定尺寸**：
   `ui.Modal(c, &open, func(){…}).Width(w).Height(h)` + 内容里用 `Spacer` 留白，
   否则窗口会跟着内容一弹一弹。当前连接弹窗是 `640×420`（`connFormWidth/Height`）。
10. 弹窗内的提示（成功/失败/已复制）用**单行** `SingleLine()` + `Tooltip` 看全文，
    避免长错误把按钮挤出面板。

### 布局

11. 侧栏/列表里的可选项用**行**（`ButtonBase` + `Justify(ui.Start)` + 底边 1px 分隔线 +
    选中 `Accent.Alpha(0.12)` + 加粗），不要用一堆按钮堆出"大方块"。
12. 空态与只读原因要**显示给人看**（"请先连接数据源"、"只读：JOIN 结果不支持写操作"），
    不要静默禁用。

## 验证方式（★ 必读）

**能做程序化 UI 验证，就别开真窗口。** mygo 自带 headless tester：

```go
tt := ui.NewTester(rootView(a), 1200, 700)   // a 是 *root（测试里用 newConsoleRoot/newSidebarRoot）
tt.Frame()
tt.HasText("执行 (Ctrl+Enter)")               // 文案是否存在
tt.Click("保存")                              // 按 Label/文案点击（会校验命中目标）
tt.Find("保存")                               // 拿 Rect 量布局
tt.Texts() / tt.Clipboard() / tt.Image()      // 文案表 / 剪贴板 / 像素
```

- 交互、布局、剪贴板、状态机一律先写 headless 测试；`ui/*_test.go` 里有大量可抄的例子。
- 测试**绝不碰真实配置**：`newConsoleRoot(t)` / `newSidebarRoot(t)` 把连接库指到 `t.TempDir()`，
  需要体检特定档案时再 `newRootWithStore(path)` 注入。
- `tt.Image()` 可以取像素做断言（本项目用它审过图标形状与高亮色，但**别拿它当"截图给人看"**）。
- 拖拽手感、深色下的主观观感、像素级美观这类判断不了的事：**写清步骤让用户验收**，
  不要自己开 GUI 实例、不要动用户真实的数据目录。
- 日常改完（功能验证）只跑：

  ```bash
  make test        # 全量功能测试（跳过性能基准；基准由 make perf / make perf-ui 单独跑）
  ```

  性能和 race 都不在每次改动的门槛里：性能基准按需跑；`make race-check` 只在**发布前**跑，
  太耗时，不要在日常改动里重复。

- 发布前必须过：

  ```bash
  make ci          # 格式 + 生成物 + 模块 + vet/mygo vet + staticcheck + l10n + 覆盖率 + 英文界面 + 交叉编译
  make race-check  # race（CGO_ENABLED=1；全部包）
  ```

  - CI 的 PR 门槛跑 `make ci`；独立的 `race` job 用 `CGO_ENABLED=1` 跑全部包，本地不必在
    每次改动后重复。发布构建前本地仍应跑一遍 `make ci` 与 `make race-check`。
  - `.github/workflows/nightly.yml` 跑 PR 门槛放不下的重检查：真实数据源集成（服务缺失会失败，
    不会静默 skip）、DuckDB 插件、性能预算与 alloc/op、fuzz、govulncheck。

- 修 bug 先写**失败的测试**再改（不写测试的修复不算修完）。

## 日志与脱敏

- 用 `app.LogInfo/LogWarn/LogError(tag, msg, "k", v, …)`，tag 已有：`startup` `conn` `exec`
  `console` `catalog` `export` `import` `write` `ddl` `install` `external` `ai` `sync` `panic`
  `ui` `log` `mcp`；新增行为先想"出事怎么查"。
  `ai` 只记 provider/model/耗时/token，**不记 prompt 正文、API Key、DSN**；调试日志另记
  上下文分段数量/字节、预算上限与裁剪统计。
- 调试日志：单次启动 DEBUG 行累计到 64 MiB 后停写并补一条 WARN；每 5 秒聚合一次数据源树重建
  （`tree build stats`，按滚动跨块/状态变化分列），单次 >8ms 另记 `slow tree build`；
  mygo 的视图函数每窗口只调用一次，整帧分段耗时用 `MYGO_FRAME_STATS=1` 看 stderr。
- **密码与 DSN 必须脱敏**：`app.RedactDSN()`；日志里永远不出现 `Password`。
- 日志写入失败不能影响调用方（日志不能把应用搞崩）。

## 仓库脱敏（★ 必读）

- 仓库里的代码、测试、文档、设计稿、提交信息都不写本机绝对路径与个人标识：`/home/<user>/…`、
  `/Users/<user>/…`、`C:\Users\…`、真实主机名/用户名/邮箱。一律换成 `/path/to/<repo>`、`test-host`、
  `user@example.com` 这类占位；历史文档按同一标准回改，不留「本机在哪」的线索。
- 需要指路的命令用仓库相对路径、PATH 上的工具名（如 `go1.27.1`）或 `/path/to/...`；不要贴
  个人安装目录、下载目录、抓取页快照的绝对路径。
- 合成测试路径用显式假值（如 `/home/u`、`C:\tmp`），不拿真实目录当夹具；真实数据的脱敏
  仍按「日志与脱敏」执行（DSN/密码/API Key、AI 上下文、导出、同步扫描）。
- 提交前对本次改动自查：`rg '/home/|/Users/|[A-Z]:\\\\Users'`（排除 `go.sum` 等依赖文件），
  确认无真实路径与主机名。

## 提交与文档

- commit message 用中文，前缀 `feat:` / `fix:` / `ui:` / `docs:` / `chore:`；一次提交只做一件事。
- 做完一个阶段同步：`Readme.md` 功能概览、`Guide.md` 功能细节、`TODO.md` 里划掉已完成项。
- 设计/计划写在 `docs/superpowers/specs/YYYY-MM-DD-<topic>-design.md` 与
  `docs/superpowers/plans/…`（流程见 superpowers 技能，别跳过 brainstorm → design → plan）。
