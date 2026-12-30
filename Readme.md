<p align="center">
  <img src="assets/icon-256.png" width="128" alt="DB-G 图标">
</p>

<p align="center">
  <a href="Readme.md">简体中文</a> · <a href="README.en.md">English</a> ·
  <a href="Guide.md">功能指南</a> · <a href="Guide.en.md">Feature guide</a>
</p>

# DB-G
[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/db-g)

本地优先、原生渲染的数据库客户端（Go + mygo）。
**功能细节见 [`Guide.md`](Guide.md)，已完成与后续规划见 [`Roadmap.md`](Roadmap.md)。**

## 为什么选 DB-G

**一个可执行文件，五类协议、十一种数据源，键盘上一路到底。**

DB-G 是本地优先的桌面数据库客户端：不装运行时、不连云端、不收集数据。下载后双击就是一个完整的 SQL 工作台，连接、查询、改数据、导出全部在本机完成。

- **开箱即用**：Windows / Linux / macOS 各一个独立可执行文件，无 Java、无 Electron、无 WebView 运行时；界面原生绘制，冷启动即用。
- **命令行打开 SQL**：`db-g -o /path/to/aa.sql`（可重复 `-o`），等价于把 `.sql` 文件拖入窗口；文件不存在时只在终端报错，不唤起已有窗口；已有实例运行时会通过本机 IPC 转交给它并聚焦已有窗口，不再开新窗口；没有实例时会脱离当前终端在后台启动窗口，关掉终端也不会退出；`db-g -version` 查看版本。`db-g --config-path /tmp/db-g-fresh` 可把连接、控制台、历史、日志等全部数据放到指定目录，方便调试全新数据的导入导出。
- **一个窗口十一种库**：SQLite、rqlite（HTTP 上的 SQLite）、MySQL、MariaDB、TiDB（MySQL 协议）、PostgreSQL、TimescaleDB、Neon、Supabase（PostgreSQL 协议）、ClickHouse 与 Redis（命令控制台）共用连接管理、标签、结果表格与导出流程，不必在几个客户端之间切换。
- **插件 v2 能力**：插件可在 manifest 声明连接字段（秘密字段加密）、单色图标与控制台语法；`resources`/`records` 类插件提供资源树、记录页与健康状态，无需内置驱动即可接入搜索、KV/配置中心等数据源。
- **插件工具（tools）与 String**：manifest v3 增加 `tools[]`，插件用声明式原生 UI 树（`toolui`）定义界面与动作绑定，宿主用 mygo 渲染；工具标签与控制台平级、无连接/无落盘。官方 `string` 插件提供去重、排序、单/双引号与 JOIN、字符级 diff、`\n` ↔ 多行与 JSON 字符串 ↔ 正文的双向转义，以及复用结果预览的可折叠 JSON 树（非法 JSON 标出行列）（`make string-plugin-install`）。
- **Elasticsearch / OpenSearch 与 etcd 官方插件**：均为只读资源类 sidecar 插件；ES/OpenSearch 支持索引/别名浏览、`search_after` 分页、文档详情与支持多控制台/空行多请求的只读 REST 请求控制台，etcd 支持前缀树、KV 分页/详情、只读命令控制台（`GET` / `RANGE` / `STATUS` / `PING`）与按前缀导出可读 JSON 配置，构建与安装见各自 `plugins/<name>/README.md`。
- **DuckDB 可选插件**：DuckDB 不占本体体积，按需安装 sidecar 插件后即可使用本地 `.duckdb` 文件与 `:memory:`；对象树、DDL、统计、结果编辑、执行计划与流式导出与其他数据源一致；插件中心支持更新、版本回滚与启动自动检查，官方目录与插件包带 Ed25519 签名校验。
- **SQL Server 官方插件（MVP）**：sidecar 插件使用纯 Go 的 go-mssqldb 驱动（宿主依赖隔离）；支持标准连接字段 + `Instance` 额外字段、TLS/CA、T-SQL 控制台、分页预算与流式读取，对象树覆盖表/视图/函数/存储过程/触发器/序列，列/索引/外键/统计/表与模块 DDL、结果编辑与 EXPLAIN/ANALYZE（SHOWPLAN_XML）；暂不启用整库 dump，详见 `plugins/sqlserver/README.md`（`make sqlserver-plugin-install`）。
- **Oracle 官方插件（MVP）**：sidecar 插件使用纯 Go 的 `go-ora/v2` 驱动（宿主依赖隔离）；支持 Service Name/SID（`connect_mode` 额外字段）、TLS/CA、SQL/PL/SQL 控制台、分页预算与流式读取，对象树覆盖表/视图/物化视图/索引/触发器/函数/存储过程/序列，列/索引/外键/统计/DDL、结果编辑与 EXPLAIN/ANALYZE（DBMS_XPLAN）；暂不启用整库 dump 与 Wallet 认证，详见 `plugins/oracle/README.md`（`make oracle-plugin-install`）。
- **连接随手开关**：点击顶栏连接开关或侧栏数据源行即可连接/断开；断开后圆点变灰、已加载的对象树保留，再点一次即可重连并展开。
- **旧连接批量清理**：侧栏「批量选择」按行、文件夹或搜索结果一次勾选，确认框列出控制台与上次使用时间，确认后连同控制台一次删除。
- **为键盘设计**：`Ctrl+Enter` 执行、`Ctrl+Tab` 切最近控制台、`Ctrl+Q` 或 `Ctrl`+点击表名看 DDL、`Ctrl+F` 查找、`Ctrl+P` 命令面板（搜操作、控制台和控制台内 SQL），快捷键全部可改绑。
- **大库不卡**：对象先取 200 条、滚动渐进到 1000 条（手动最多 5000），配合 24 小时磁盘缓存；失败保留已加载内容并可就地重试。
- **结果能干活**：结果钉住对比、单元格编辑单事务提交、JSON 树查看、CSV / JSON / JSONL / SQL INSERT 导出。
- **整库搬走**：数据源右键把整库导出为 DDL + INSERT（仅结构 / 仅数据 / 结构+数据，按 schema 多选，可选口令加密），也能把导出的 SQL 文件流式导回；SQLite、rqlite、MySQL 族、PostgreSQL 族可用。
- **数据留在本机**：连接密码 AES-256-GCM 本机加密，日志自动脱敏，无遥测、无账号。

## 截图

<p align="center">
  <a href="docs/snapshots/Snipaste_2026-12-05_10-25-58.png">
    <img src="docs/snapshots/Snipaste_2026-12-05_10-25-58.png"
         alt="DB-G 主界面：左侧数据源与对象树，中间 SQL 编辑器，下方结果表格与数据库状态栏" width="100%">
  </a>
</p>

<table>
  <tr>
    <td width="33%" valign="top">
      <a href="docs/snapshots/Snipaste_2026-12-05_10-26-13.png">
        <img src="docs/snapshots/Snipaste_2026-12-05_10-26-13.png"
             alt="DB-G 数据源监控：Redis 连接/会话、QPS、内存趋势与键空间统计" width="100%">
      </a>
    </td>
    <td width="33%" valign="top">
      <a href="docs/snapshots/Snipaste_2026-12-05_10-27-18.png">
        <img src="docs/snapshots/Snipaste_2026-12-05_10-27-18.png"
             alt="DB-G 新建连接：按数据源类型切换表单，含 TLS、连接参数与导入导出" width="100%">
      </a>
    </td>
    <td width="33%" valign="top">
      <a href="docs/snapshots/Snipaste_2026-12-05_10-27-35.png">
        <img src="docs/snapshots/Snipaste_2026-12-05_10-27-35.png"
             alt="DB-G 设置窗口：Git 同步分区，仓库、分支、SSH 私钥与同步密钥" width="100%">
      </a>
    </td>
  </tr>
</table>

## 下载与运行

Release 页面提供安装包（GitHub / Gitee 均可）：

| 平台 | 文件 | 运行要求 |
|---|---|---|
| Windows x64 | `db-g-setup-<版本>-amd64.exe` | Windows 10 / 11；每用户安装，支持签名自动更新 |
| Linux x64 | `db-g-<版本>-linux-amd64.tar.gz`（含 `install.sh`）、`db-g_<版本>_amd64.deb` 或 Arch 包 `db-g-<版本>-1-x86_64.pkg.tar.zst` | GTK 4.14 或更新（Arch `gtk4`、Debian/Ubuntu `libgtk-4-1`、Fedora `gtk4`）；归档解压后运行 `sh install.sh` 安装到用户目录，Arch 包双击或 `pacman -U` 安装 |
| macOS（通用） | `db-g-<版本>.dmg` | macOS 12 或更新，Apple silicon 与 Intel 同一个包；拖入「应用程序」即可，支持签名自动更新 |

配置、日志与控制台文件默认落在 `~/.config/db-g/`（Windows 为 `%AppData%\db-g\`，macOS 为
`~/Library/Application Support/db-g/`）；
开发构建（`make run` / `make install`，没有 `releaseBuild` 标记）使用独立的 `~/.config/db-g.dev/`。

## 功能清单

| 分类 | 核心能力 |
|---|---|
| 数据源与连接 | SQLite、rqlite、MySQL、MariaDB、TiDB、PostgreSQL、TimescaleDB、Neon、Supabase、ClickHouse、Redis（单机 / Cluster / Sentinel）；连接档案与文件夹、TLS、查询超时；大库对象按页加载与 24 小时元数据缓存 |
| 插件工具 | manifest v3 `tools[]`：插件声明原生 UI 树与动作，宿主用 mygo 渲染；工具标签与控制台平级、无连接/无存储；官方 string 插件 |
| 控制台与工作区 | 命名控制台自动落盘、标签/工作区切换、重启恢复；外部 `.sql` 文件双向绑定与冲突保护 |
| 编辑器 | SQL 高亮、行号、查找替换、折叠、多光标、百万行视口；选区/光标语句执行；SQL 格式化（方言词法、子查询/CTE 缩进、光标与选区保持） |
| 查询与结果 | 多语句执行、虚拟化网格、单元格选择/复制/导出与预览（文本/二进制/JSON/XML/Markdown）、排序筛选、分页取更多、结果钉住/刷新、SQL 历史 |
| 诊断 | 启动健康检查、连接可达性探测（不建会话）、错误归类与可复制诊断行、最近错误面板 |
| 对象树与表视图 | 懒加载对象树（类型彩色图标、悬浮查看注释、表/视图展开字段/索引/外键/触发器）、DDL 与表统计、临时表视图（数据/结构/DDL）、索引/触发器/例程/序列/物化视图/事件/字典查看；Redis 双击 DB 打开键浏览器标签：左树（`SCAN` 分页 + `MATCH` 过滤 + 前缀虚拟文件夹）+ 右栏详情 + DB 内页内标签（一个键一个标签，另有 REPL 标签） |
| 数据源监控 | 数据源右键打开临时监控标签：连接/会话、QPS/TPS/流量、缓存命中、CPU/内存、趋势图、原始状态；进程搜索/排序、完整 SQL 与 Kill；Redis 额外提供服务信息、按 DB 键空间统计、慢日志与可搜索 INFO 表 |
| 数据编辑 | 单表 + 主键结果直接增删改，参数化预览、单事务提交、失败回滚；Redis 新建键（六种类型）、DB 内 REPL 页内标签、string 与集合类键值格式切换（文本/二进制/JSON/XML/Markdown，含转义的 JSON）、string/hash/list/set/zset 类型化编辑（list 支持按索引删除/插入，编辑模式也支持批量提交）、二进制字段/值转义只读、stream 条目前后翻页与追加/删除、消费组与 pending 摘要、TTL/重命名/删除与指纹冲突检查 |
| 补全与执行计划 | 方言关键字/表列补全、自定义 SQL 片段补全、AI 内联补全；统一执行计划树、ANALYZE（PostgreSQL 族 / MySQL 族）；Redis 命令名/子命令/键名补全（REPL 与控制台）、前缀历史、命令历史面板 |
| AI 助手 | Chat-to-SQL、只读工具调查（可选 Agent loop，多数据源、MCP 同源工具面、分页、工具卡片与预算）、Skills / AGENTS.md 上下文层、上下文预算与脱敏、SQL 改写/错误修复、本地自检、会话管理 |
| MCP | 只读 MCP server：本机 HTTP + Bearer + stdio bridge，仅 GUI 运行期间可用；结构/DDL/查询/计划工具、resources、prompts 与 completions，写操作与 DDL 拒绝 |
| 安全 | 高危 SQL 拦截、密码本机加密、日志脱敏、Git 同步密钥校验与凭据扫描 |
| 导入导出与同步 | `.dbg` / DataGrip / DBeaver 导入、Git 同步连接与控制台、CSV / JSON / JSONL / SQL 导出、整库 SQL 导出/导入（DDL+INSERT，可选 AES 口令加密） |
| 外观与国际化 | 主题/强调色/字体/密度、中英文即时切换、窗口状态记忆 |
| 设置、快捷键与诊断 | 统一设置窗口（含 SQL 片段配置）、全部快捷键可改绑、日志与性能报告对比 |
| 安装与更新 | 单文件发布、macOS 通用包（`.dmg`）、Linux 自举安装、签名自动更新 |

完整功能细节、操作入口与能力边界见 [`Guide.md`](Guide.md)；未完成项与后续规划见 [`Roadmap.md`](Roadmap.md)。

## 构建与测试

界面基于 **mygo 1.0** 的信号模型：视图只构建一次，状态变化由信号/`Dynamic` 驱动，
弹窗由打开信号常驻渲染；本机统一 `CGO_ENABLED=0`（本机 cgo 链接有 `.sframe` 问题）。

```bash
make run        # 交互窗口（开发数据目录 db-g.dev）
make build      # 发布二进制 ./db-g（-version 查看版本）
make ci         # gofmt + gen-check + go vet + mygo vet + i18n + 短测试
make test       # 全量功能测试（跳过 *Perf）
make perf       # 无头性能门禁（3 轮、4 核，报告写入配置目录 perf/）
make release    # 生成 dist/ 下安装包与签名更新清单（需要 MYGO_UPDATER_PRIVATE_KEY）
```

完整的测试分层、跳过策略、真实数据源与 Redis 手动集成命令见 [docs/Test.md](docs/Test.md)。

当前无头基准的 p99 预算见 `Guide.md` 第 16 节；迁移过程与验收记录见
`docs/superpowers/plans/2026-12-07-mygo-1.0-migration-plan.md` 与
`docs/design/2026-12-08-manual-acceptance.md`。

顶栏「设置」打开独立设置窗口（单例）。「调试」分区含渲染方式（自动/硬件/软件、Linux Vulkan 呈现方式、
Linux 关闭 GTK 无障碍桥 `GTK_A11Y=none`，重启生效）、健康检查/连接探测、日志目录与性能报告对比。
