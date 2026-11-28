# 外部数据源导入设计（DB-G / DataGrip / DBeaver）

日期：2026-11-29
状态：DataGrip v1 已实现（选择项目 .idea 目录）；DBeaver 未实现
关联：`app/profilexfer.go`（现有 DB-G `.dbg` 导入/导出）、`ui/profilexfer.go`（设置页入口）

## 1. 背景与目标

现在设置 → 工作区 → 数据源只有两种入口：导出 DB-G、导入 DB-G。
用户希望把 DataGrip / DBeaver 里已有的连接也导进 DB-G，避免手抄 host/port/database。

目标：

- 保持「导入 DB-G」现有行为（口令、去重、id 冲突重映射）不变；
- 同一个「导入 ▾」入口下分别导入 DataGrip / DBeaver 的配置文件或导出包；
- 字段能映射就映射（驱动、host、port、database、user、参数），不能映射的**明确报告**；
- 密码按各工具的实际可获取性处理，绝不猜测、绝不把密文当明文；
- 全部解析在有界内存内完成，不落临时文件、不写日志中的敏感值。

不目标（v1 明确不做）：

- 导出为 DataGrip / DBeaver 格式；
- SSH / SSL / Proxy / AWS SSM 等网络隧道配置的迁移（db-g 没有这些能力，只报告被丢弃）；
- 非四种驱动（Oracle、SQL Server、MongoDB、Snowflake…）的连接；
- DBeaver 项目主密码（Master password）派生密钥的解密。

## 2. 调研结论（格式与限制）

### 2.1 DataGrip / IntelliJ 系

- 连接定义在 `dataSources.xml`（共享）与 `dataSources.local.xml`（本机：user、SSH、SSL 等），
  项目内位于 `.idea/`，全局位于各平台的 IDE `options/` 目录。
  关键字段：`<data-source source name uuid>`、`<driver-ref>`、`<jdbc-url>`、`<user-name>`、
  `<password>`（若存在）、`<ssh-proxy>`、`<secret-storage>`。
  来源：JetBrains 支持帖 <https://intellij-support.jetbrains.com/hc/en-us/community/posts/30812491105298>；
  官方设置导入说明 <https://www.jetbrains.com/help/datagrip/sharing-your-ide-settings.html>。
- 图形化分享方式 `File | Manage IDE Settings | Export Settings` 产出 `settings.zip`，
  里面是 `options/*.xml`；也可以直接给单个 `dataSources.xml`。
- 从 Data Sources 面板 `Ctrl+C` 复制出的文本以 `#DataSourceSettings#` 开头，
  每段是 `<data-source>…</data-source>`；官方社区明确说明**不含密码**。
- 密码的可靠性：默认存在系统钥匙串 / IDE 密码库，导出的 XML 里经常没有；有 `<password>`
  时按明文读取，遇到 `$…$` 之类占位/加密标记直接丢弃并报告。

### 2.2 DBeaver

- `data-sources.json` 位于 `<workspace>/General/.dbeaver/data-sources.json`。
  顶层 `connections` 是 `id → connection`；连接字段有 `provider`、`driver`、`name`、`folder`、
  `save-password`、`configuration{host,port,database,url,configurationType,properties,handlers…}`。
  官方参考：<https://dbeaver.com/docs/dbeaver/Data-Sources-Json-Reference/>。
- `File | Export` 导出的项目 ZIP 里同样带 `General/.dbeaver/data-sources.json`，
  未启用主密码时还会带 `credentials-config.json`。
- DBeaver 默认把用户名/密码放在 `credentials-config.json`，用 DBeaver 源码里公开的密钥
  加密；官方文档自己承认「该密钥公开、并非安全存储」，且启用 Master password 后凭据
  不会随项目导出。来源：<https://dbeaver.com/docs/dbeaver/Project-security/>。
- 因此 v1 不默认解密 `credentials-config.json`；把它作为可选的后续能力（见 §12）。

## 3. 范围

### 3.1 v1 要做

1. 导入入口改为下拉「导入 ▾」，分三个明确动作（用户已确认）：
   - 导入 DB-G…（`.dbg`，沿用口令弹窗）；
   - 从 DataGrip 导入…（选择项目根目录或 `.idea` 目录，读取 `dataSources.xml`；
     SQL 控制台从 IDE 配置目录 `consoles/db/<uuid>/*.sql` 关联导入）；
   - 从 DBeaver 导入…（后续实现，`.json` / `.zip`）。
   每个动作使用各自的文件过滤器/目录选择，解析前再校验内容，格式不符直接报错。
2. DataGrip：
   - 单文件 `dataSources.xml` / `dataSources.local.xml`；
   - `settings.zip`（扫描 `options/*.xml`，合并同名 uuid 的 local 信息）；
   - 复制出来的 `#DataSourceSettings#` 文本暂不做（v2，见开放问题）。
3. DBeaver：
   - `data-sources.json`；
   - 项目/工作区导出的 `.zip`（找任意 `**/.dbeaver/data-sources.json`）。
4. 映射 mysql / postgres / clickhouse / sqlite 四种驱动；
   无法映射的连接跳过并计数，报告名字与原因。
5. 与现有 DB-G 导入共用：去重、id 冲突重映射、落到根级文件夹、导入后刷新对象树。
6. 导入结果统一报告：新增、重复跳过、不支持、缺密码/丢弃配置的条数与明细。

### 3.2 v1 不做

- 解密 DBeaver `credentials-config.json`；
- SSH/SSL/代理设置迁移；
- DBeaver 导入（解析器与入口未实现）；
- 文件夹结构迁移（统一落根级，与 DB-G 导出一致）；
- 导入后自动连接/测试连接；
- 导入时交互式逐条确认（先全部导入再报告）。

## 4. 入口与格式校验

用户从下拉菜单选择工具，不靠扩展名猜来源；每个入口仍校验内容并给出针对性错误：

| 入口 | 接受 | 校验 |
|---|---|---|
| 导入 DB-G… | `.dbg` | 前 8 字节 `DBGPROF\0`，否则「不是有效的 DB-G 文件」 |
| 从 DataGrip 导入… | 项目根目录 / `.idea` | 目录内必须有 `dataSources.xml` |
| 从 DBeaver 导入… | `.json` / `.zip` | JSON 顶层含 `connections` 对象；ZIP 内找到 `…/.dbeaver/data-sources.json` |

格式不符按对应入口报错，不退回到其他解析器。

ZIP 内容规则：

- DataGrip：扫描所有 `options/*.xml`（新版本可能是多文件布局），按 uuid 合并 local 信息；
- DBeaver：匹配任意 `**/.dbeaver/data-sources.json`（含 `General/.dbeaver/…`）；
- 一个 ZIP 里出现多个候选时取第一个并报告：
  `zip 内有多个 data-sources.json，仅导入 <path>`；
- 不递归 ZIP。

安全上限（硬编码常量，防 zip 炸弹/超大文件）：

```go
maxImportFile   = 32 << 20 // 32 MiB
maxEntryUnzip   = 8 << 20  // 单个 entry
maxZipEntries   = 4096
```

只解一层，不递归 ZIP；读取 `filepath.Base` 匹配，不信任 entry 路径。

### 4.1 DataGrip 控制台的导入（v1 已实现）

DataGrip 的查询控制台不在项目 `.idea` 里，而在 IDE 配置目录：

`~/.config/JetBrains/DataGrip<version>/consoles/db/<data-source-uuid>/*.sql`
（macOS 为 `~/Library/Application Support/JetBrains/…`，Windows 为 `%APPDATA%\JetBrains\…`）。

- 按 `dataSources.xml` 里的 uuid 匹配；同一个 uuid 在多个版本目录都存在时取最新的
  `DataGrip*`（DataGrip 升级会迁移旧控制台）；
- 每个 `.sql` 导入成一个 DB-G 控制台，文件名去掉扩展名作为控制台名
  （`console.sql` → `console`，`console_37.sql` → `console_37`），关联到对应的数据源；
- 正文写进 DB-G 配置目录下的 `consoles/`（沿用 `ConsoleFiles` 格式），并创建控制台记录；
- 重复导入时，同名控制台已存在就跳过（计入「重复 SQL」），不覆盖用户改过的内容；
- 单个文件 2 MiB、每个数据源最多 200 个，超出跳过并报告。

## 5. 字段映射

### 5.1 驱动识别

优先级：显式 driver 字段 → JDBC URL scheme → 放弃。

| 来源值（DataGrip `driver-ref` / DBeaver `provider`·`driver`） | DB-G kind |
|---|---|
| `postgresql`、`postgres`、`postgres-jdbc` | `postgres` |
| `mysql`、`mysql.5`、`mysql.8`、`mysql8`、`mariadb`、`mariadb_jdbc` | `mysql` |
| `clickhouse`、`clickhouse-jdbc` | `clickhouse` |
| `sqlite`、`sqlite_jdbc`、`sqlite.xerial` | `sqlite` |
| 其他 | 跳过：`unsupported driver` |

URL scheme 兜底：`jdbc:postgresql://`、`jdbc:mysql://`、`jdbc:mariadb://`、`jdbc:clickhouse://`
（`http`/`https` 变体按 ClickHouse 协议映射）、`jdbc:sqlite:`。

### 5.2 连接字段

| DB-G | DataGrip | DBeaver |
|---|---|---|
| Name | `name` 属性 | `name` |
| Host/Port | 解析 `jdbc-url` | `configuration.host`/`port`；`url` 优先 |
| Database | URL path（去参数） | `configuration.database` 或 URL path |
| User | `<user-name>`（local.xml 覆盖） | `configuration.user`（若存在；默认在 credentials 文件里，v1 常为空） |
| Password | `<password>` 仅明文可用时 | v1 不导入 |
| Params | URL query 中 db-g 识别的键 | `configuration.properties` 中白名单键 |
| Protocol | `jdbc:clickhouse:http(s)` | 同左 |
| Folder | `group` → 忽略 | `folder` → 忽略 |

规则：

- URL 先剥 `jdbc:` 再交给 `net/url`；SQLite 单独处理（`jdbc:sqlite:/abs/path`、
  Windows 盘符、`file:` 前缀），避免 `url.Parse` 吃掉盘符。
- 端口缺省用 `engine.DriverMeta.DefaultPort`；非法端口→跳过并报告。
- Query/Properties 只迁移白名单（如 `sslmode`、`connect_timeout`），避免把 JDBC 专属参数
  塞给非 JDBC 驱动；被丢弃的键写进 warning（不打印 value）。
- ClickHouse：无 scheme 端口信息时 `native/9000`；`http`→8123、`https`→8443。
- SQLite 路径必须存在（复用 `validateProfile`），否则跳过并报告；不自动创建空库。

### 5.3 名称冲突

- 与现有数据源按 `profileKey(kind|host|port|user|database|path|name)` 完全相同的跳过；
- 名称重复但目标不同允许并存（与现有 DB-G 导入一致）；
- 导入的 id 统一重新生成，不沿用外部 id。

## 6. 密码策略（明确）

| 来源 | v1 行为 |
|---|---|
| DB-G `.dbg` | 现有口令解密，含密码 |
| DataGrip XML 有明文 `<password>` | 导入后用本机 `secret.key` 加密落盘 |
| DataGrip 无密码 / 加密占位 | 导入连接，空密码，计入「缺密码」 |
| DBeaver `data-sources.json` | 空密码，计入「缺密码」 |
| DBeaver `credentials-config.json` | v1 忽略，计入「未导入凭据」 |

日志里只出现条数，不出现密码、JDBC URL 的 userinfo、`credentials-config.json` 内容。

## 7. 结果报告

统一结果结构（DB-G 导入也改用它）：

```go
type ImportReport struct {
    Format     string // "dbg" / "datagrip" / "dbeaver"
    Added      int
    Duplicates int
    Unsupported int
    NoPassword int
    Warnings   []string // "名称：原因"，原因不含敏感值
}
```

UI：

- 无警告：设置页内联提示，复用 `ProfileImported` / `ProfileImportedSkipped` 文案；
- 有警告：设置页内联单行摘要 + 「查看明细」打开只读弹窗（列表可滚动，最多展示 N 条）；
- 失败（格式不符/解密失败/文件过大）：沿用 `ProfileImportFailed(err)` inline + toast。

## 8. 代码落点

新增纯叶层包 `portable/`（只依赖标准库，禁止 import app/ui/engine）：

```
portable/portable.go   Format、Connection DTO、Detect(data, name) (Format, error)
portable/datagrip.go   ParseDataGrip(files map[string][]byte) ([]Connection, Warnings, error)
portable/dbeaver.go    ParseDBeaver(files map[string][]byte) (...)
portable/archive.go    有界 ZIP 读取（大小/entry 上限）
portable/jdbc.go       JDBC URL → host/port/db/params（含 clickhouse/sqlite 特例）
```

DTO 只放字符串，驱动映射与 `ConnProfile` 转换留在 `app/`：

```
app/externalimport.go  Detect→parse→map kind→validate→dedupe→[]ConnProfile + ImportReport
app/profilexfer.go     DB-G 现有导入复用同一个 ImportReport
```

`ui/profilexfer.go`：文件对话框过滤器、口令仅对 DB-G 弹、结果提示/明细弹窗。
DB-G 口令弹窗继续渲染在设置窗口（`settingsDialogParent` / `refocusSettings` 已有）。

## 9. 测试计划

`portable`（表驱动，纯函数）：

- DataGrip：最小 XML、`dataSources.local.xml` 合并、4 种驱动、缺密码、
  非法/缺 URL、未知 driver、`#DataSourceSettings#`（v2 时启用）；
- DBeaver：4 种 provider、`configurationType=URL`、`properties` 白名单、
  未知 provider、损坏 JSON；
- ZIP：DataGrip settings.zip、DBeaver 项目 zip、多候选提示、超大 entry 拒绝、
  超过 entry 数拒绝；
- JDBC URL：postgres/mysql/mariadb/clickhouse(http/https)/sqlite(绝对路径/Windows/file:)、
  query 参数、非法端口。

`app`：kind 映射、缺省端口、去重计数、SQLite 路径不存在跳过、报告聚合。

`ui`：headless 用临时文件走「导入 ▾」三个入口，断言提示文案与计数、
格式不符报错；DB-G 口令流程不回退。
固定样本全部手工构造，不含真实凭据。

## 10. 上线顺序

1. `portable` 解析器 + 单测（先不做 UI）；
2. `app/externalimport.go` 编排 + 报告结构，DB-G 导入改用同一报告；
3. 设置页「导入 ▾」三项入口 + 结果提示/明细；
4. ZIP 支持与大小上限；
5. 文档（Readme、本设计状态改为已实现）。

## 11. 风险

- DataGrip 新版本的多文件数据源布局（`multifile-model`）会变化 → 用「扫描所有 XML 中带
  `<data-source>` 的片段」而不是写死单一路径；
- DBeaver 字段随版本增加 → 只读白名单字段，未知字段忽略；
- 外部导入的连接密码普遍缺失，用户第一次连接会失败 → 报告里明确「缺密码」条数，
  避免误以为导入损坏；
- 桌面环境不同，用户可能只拿到 `.idea` 目录而非文件 → v1 只接受单文件/ZIP，目录导入后续再加。

## 12. 后续可选（不在 v1）

- DBeaver `credentials-config.json` 解密：需在 UI 明确提示「DBeaver 官方承认其密钥公开、
  并非安全存储」，默认关闭、仅显式勾选；同时处理 DES 旧格式与新格式差异。
- DataGrip 剪贴板文本导入（复制多个数据源后直接粘贴）。
- 文件夹结构映射（DataGrip `group` / DBeaver `folder` → DB-G 文件夹）。
- SSH/SSL：需要先给 engine/profile 增加隧道能力，属于独立设计。

## 13. 已确认决策

1. 入口：下拉「导入 ▾」，分别提供 DB-G / DataGrip / DBeaver 三个动作，不做跨格式自动猜测。
2. DBeaver 密码：v1 只报告「未导入凭据」，不解密 `credentials-config.json`；
   解密能力留在 §12 的后续可选项。
3. 输入范围：DataGrip 直接选择项目根目录或 `.idea` 目录；DBeaver 仍按文件/ZIP 规划。
