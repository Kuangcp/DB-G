# Redis 数据源支持设计（页面交互 + 数据层）

日期：2026-12-01
状态：设计稿，未实现。本文反转 `Roadmap.md` 里「Redis 明确不做」的旧结论；实现落地时同步改
`Roadmap.md`、`Readme.md`、`Guide.md`。

## 1. 目标与边界

### 1.1 目标

把 Redis 作为**第一类数据源**接入 db-g，而不是把 Redis 命令塞进 SQL 通道：

- 连接管理：与现有 MySQL/PG/SQLite/CK/rqlite 共用连接弹窗、文件夹、加密、TLS、URL 导入。
- 命令控制台：一行一条 Redis 命令，结果复用结果网格（表格/复制/导出），历史照常记录。
- 键浏览器：按 DB 分组的键空间，SCAN 分页 + MATCH 模式过滤，显示类型/TTL。
- 键查看器：按类型展示 string/hash/list/set/zset/stream，支持分页与**第一阶段即落地修改**。
- 拓扑：单机与 **Redis Cluster** 必做；Sentinel 复用同一 UniversalClient，列为实验能力，不进验收。
- 键空间：按前缀分隔符生成**虚拟文件夹**，分页加载的键增量挂到树上。
- 所有 SQL 专属能力（格式化、SQL 补全、执行计划、可编辑结果、取更多、DDL、对象计数缓存）
  在 Redis 连接上**按能力位关闭**，不做“看起来能用但发错语句”的假兼容。

### 1.2 明确不做（本期）

- Sentinel 的完整验收（代码可走通，但只按单机/Cluster 出结论）。
- Pub/Sub、MONITOR、Lua 调试器、键空间通知等交互式流。
- 二进制键/值的无损编辑；第一版只做转义展示，写入要求 UTF-8。
- 把 Redis 键伪装成表/视图（`DBObject` + `SELECT * FROM`）；语义会全面失真。

### 1.3 关键约束

- `engine` 仍只用标准库；Redis 协议实现全部在 `driver/redis`。
- `ui` 不 import `driver/*`，所有 Redis 语义经 `engine` 可选接口暴露。
- 控制台正文/历史/导出等落盘格式尽量不变，避免迁移。

## 2. 数据层设计

### 2.1 依赖

`go.mod` 新增 `github.com/redis/go-redis/v9`（只被 `driver/redis` import）。
测试用 `github.com/alicebob/miniredis/v2`（仅 `_test.go`），不引入生产依赖。

### 2.2 新包

```
driver/redis/
  redis.go        // Register / Profile→Options / Open / Close / ServerInfo
  command.go      // 命令行解析、RunStatement、MULTI/EXEC 缓冲、结果映射
  keys.go         // SCAN / TYPE / TTL / MEMORY USAGE / 类型化读取
  commands.go     // 静态命令目录与子命令（补全/帮助用）
  policy.go       // 高危命令规则
  *_test.go
```

`main.go` 增加 `_ "db-g/driver/redis"`，`main_test.go` 的 `TestAllConnKindsLinked` 加 `redis`。

### 2.3 engine 扩展

#### 能力位（追加在末尾，保持旧值稳定）

```go
const (
    // ... 现有位不动
    CapKeys    Capabilities = 1 << iota // 键空间浏览（SCAN/类型/TTL）
    CapKeyEdit                          // 类型化键值写入（第一阶段）
)
```

`capabilityInfos` 同步登记 `"keys"` / `"key-edit"`，`caps_test` 守住。

#### DriverMeta

```go
type ConsoleSyntax int

const (
    SyntaxSQL ConsoleSyntax = iota
    SyntaxCommands
)

type DriverMeta struct {
    // ... 现有字段
    Console      ConsoleSyntax // 默认 SyntaxSQL
    DatabaseIndex bool         // “数据库”字段是数字编号（Redis 0–15），UI 用不同 locale 标签
}
```

不按 `Kind` 散落 switch：控制台方言、DB 字段语义都由元数据驱动。`mergeKindMeta` 负责兜底。

#### 控制台执行原语

```go
// CommandRunner 是命令式数据源的可选能力：argv 已拆分，驱动负责协议编码。
type CommandRunner interface {
    RunCommand(ctx context.Context, argv []string) (*QueryResult, error)
}
```

`Session.RunStatement` 仍是唯一必选执行入口。对 Redis 它表示**一条命令**（由驱动解析
redis-cli 风格引号/转义后调用 `RunCommand`）。不在 engine 里开 Redis 专属方法。

#### 键空间接口

```go
type KeyInfo struct {
    Key      string
    Type     string        // string/hash/list/set/zset/stream/none
    TTL      time.Duration // <=0：-1 永久、-2 已不存在
    Size     int64         // MEMORY USAGE；-1 未知/无权限
    Encoding string        // OBJECT ENCODING；空 = 未知
}

type KeyScan struct {
    Keys   []KeyInfo
    Cursor    string // 不透明续扫令牌：单机=数字，Cluster=节点下标+节点游标
    Done      bool
    Restarted bool // Cluster 拓扑变化导致令牌失效，已从首页重扫
}

type KeyValue struct {
    Type    string
    Columns []string
    Rows    [][]any
    Total   int64  // HLEN/LLEN/SCARD/ZCARD/XLEN/STRLEN；-1 未知
    Cursor  string // HSCAN/SSCAN 下一页（不透明令牌）
    After   string // XRANGE 下一页的起始 ID
    Done    bool
    TTL     time.Duration
    Size    int64
    Encoding    string
    Fingerprint string // 类型化写入的乐观并发基线（DUMP 哈希）
}

type KeyScanner interface {
    ScanKeys(ctx context.Context, database string, cursor string, match string, count int) (KeyScan, error)
    KeyCount(ctx context.Context, database string) (int64, error) // 单机 DBSIZE；Cluster 各主节点求和
    ReadKey(ctx context.Context, database, key string, cursor string, after string, offset, limit int) (*KeyValue, error)
}
```

`database` 统一用 `"db0"`…`"db15"`（与 UI 的 schema 字符串一致），空串表示当前 DB。
读接口同时带 `cursor`（hash/set）、`offset`（list/zset）、`after`（stream），由驱动按类型取用，
避免 UI 学 Redis 分页细节。

第一阶段就实现键值修改（`CapKeyEdit`）：

```go
type KeyEditOp int
const (
    KeyReplaceValue KeyEditOp = iota // string：SET ... KEEPTTL
    KeySetEntries                    // hash/zset：字段或 member
    KeyDeleteEntries
    KeyExpire                        // ttl<=0 表示 PERSIST
    KeyListSet                       // list：按索引改值
    KeyListPush                      // list：左/右 push
)

type KeyMutator interface {
    EditKey(ctx context.Context, database, key string, edit KeyEdit) error
    DeleteKey(ctx context.Context, database, key, expect string, force bool) error
    RenameKey(ctx context.Context, database, key, newKey, expect string, force bool) error
}
```

写入语义：

- string 用 `SET key value KEEPTTL` 保留 TTL；hash field 增删用 `HSET/HDEL`（不改 TTL）；
  set/zset 用 `SADD/SREM/ZADD/ZREM`；list 只开放“改已有索引（LSET）/push”，
  不做按索引删除（`LREM` 语义不同）；stream 只读。
- 一次保存的多条变更（例如删 3 个 hash field 再改 2 个）走 `TxPipelined` 一次提交；
  Cluster 只允许同一 slot（单 key 天然同 slot）。
- 并发冲突：`KeyValue` 增加 `Fingerprint string`（驱动对 `DUMP` 结果做哈希；不支持 DUMP
  的服务端退回按类型内容哈希）。`EditKey` 在 `WATCH` 事务里比对指纹；不一致返回
  `engine.ErrKeyChanged`，UI 提示“键已被其他客户端修改，刷新或强制覆盖”。强制保存跳过指纹。
- 删除/重命名/改 TTL 二次确认；重命名后旧 keyTab 关闭，新键名打开新标签。

UI 只调用 `KeyMutator`，不拼 `HSET/HDEL` 文本；命令控制台保留给高级用户。

#### 命令补全与高危策略

```go
type CommandSpec struct {
    Name       string
    Summary    string // 官方英文摘要，不翻译
    Args       string // 语法提示，如 "key [key ...]"
    Subcommands []CommandSpec
}

type CommandLister interface { Commands(ctx context.Context) []CommandSpec }

type CommandRisk struct {
    Rule   string // "flush"/"keys"/"config-write"/"shutdown"/"debug"/"eval"
    Argv   []string
    Block  bool   // true：连接开启硬阻断时拒绝执行
}
type CommandChecker interface {
    CheckCommand(ctx context.Context, argv []string) *CommandRisk
}
```

规则放在 `driver/redis`（Redis 语义），文案由 UI 按 `Rule` 取 `locales`。
`FLUSHALL/FLUSHDB/SHUTDOWN/DEBUG/ACL SETUSER/CONFIG SET/SCRIPT FLUSH` 默认弹窗；
`KEYS` 只警告并提示改用 `SCAN`；开启连接级硬阻断（复用 `GuardBlock`）时上述高危命令直接拒绝。

### 2.4 会话生命周期（单机 + Cluster）

拓扑复用 `Profile.Protocol`：`standalone`（默认）/ `cluster` / `sentinel`（实验）。
`Host` 在 `cluster` 下接受逗号/分号分隔的种子列表（`h1:6379,h2:6379`），未写端口的节点用 `Port` 补齐；
不新增持久化字段。`Database` 只在 standalone 生效，Cluster 固定 `db0`。

```go
type session struct {
    client    redis.UniversalClient  // *redis.Client 或 *redis.ClusterClient
    protocol  string
    active    int                   // 仅 standalone：当前 DB
    clients   map[int]*redis.Client // 仅 standalone：按 DB 懒创建
    mu        sync.Mutex            // RunStatement 串行化；go-redis 本身并发安全
    tx        [][]string            // MULTI 后的排队命令；nil = 非事务
    scan      scanToken             // Cluster 跨主节点 SCAN 的进度
}
```

- 打开：`Ping`，5s 超时；`INFO server` 取版本（失败不阻断）。
- standalone DB 切换：`SELECT n` 不在共享池上直接发；`UseSchema("db7")` 只记录 `active`，
  后续操作取 `clients[7]`（懒创建，`MaxIdleConns=2`），避免 `SELECT` 污染池。
- `RunCommand` 识别 `MULTI/EXEC/DISCARD`：`MULTI` 后进入缓冲，后续命令返回 `QUEUED` 表，
  `EXEC` 走 `TxPipelined`，`DISCARD` 清空；不依赖连接池恰好复用同一条连接。
- Cluster 的 `MULTI` 同样缓冲；`EXEC` 跨 slot 时把服务端 `CROSSSLOT` 原样报给用户，
  不做自动拆分（拆分后不再是一个事务）。
- `Close`：关闭 UniversalClient / 所有 DB 客户端；`context` 取消由 go-redis 处理。
- `Caps`：`CapKeys | CapKeyEdit`；不设 `CapSQLCompletion`、`CapObjects`、`CapColumns`、
  `CapExplain`、`CapFetchMore`、`CapEditableResult`。
- `ServerInfo`：standalone 为 `"dbN"`，Cluster 为 `"cluster"`；版本取任一节点 `redis_version`。

#### 2.4.1 Cluster 的键空间语义

- **DB**：`Schemas()` 只返回 `["db0"]`，侧栏不出现 db1…db15；连接弹窗在 cluster 下隐藏 DB 编号
  （由连接的协议决定，`DriverMeta` 只声明“有 DB 概念”）。
- **键数量**：`DBSIZE` 只对一个节点生效；`KeyCount` 用 `ForEachMaster` 求和，失败节点计入
  “部分节点不可达”，数字标“约”。
- **SCAN**：`SCAN` 不能跨节点。`ScanKeys` 用 `ForEachMaster` 维护 `{masterIndex, cursor}` 令牌：
  每页只扫一个主节点，该节点扫完再切下一个；令牌是字符串，由驱动编码，UI 不解析。
  返回 `Done` 表示所有主节点都扫完。拓扑变化（reshard/主从切换）会使旧令牌失效：
  驱动发现节点集合与令牌不一致时重置为首页并置 `Restarted=true`，UI 提示“集群拓扑变化，已从头加载”。
- **按键操作**（`TYPE/TTL/MEMORY USAGE/GET/HSCAN/…`）由 ClusterClient 按 key 路由，无需手动找节点。
- **`KEYS`**：Cluster 下只能命中一个节点，高危规则直接建议 `SCAN`，不提供聚合实现。
- 集群模式不写 `meta/<connID>.json`，与单机一致。

### 2.5 Profile / URL / 校验

`engine.Profile` 不新增字段，复用 `Protocol` 表示拓扑、`Host` 表示种子列表：

| Protocol | Host | Database | 端口 |
|---|---|---|---|
| `standalone`（默认） | 单个主机 | `0..15`，空=0 | 6379 |
| `cluster` | `h1:6379,h2:6379`，逗号/分号分隔 | 必须空或 0 | 无端口节点用 `Port` 补齐 |
| `sentinel`（实验） | sentinel 列表 | `0..15` | 26379；`Params` 必填 `master=...` |

- `DriverMeta.Protocols=["standalone","cluster","sentinel"]`，`ProtocolPorts` 给 6379/26379；
  连接弹窗的协议选择器需要从只服务 ClickHouse 泛化为“有 `Protocols` 就渲染”
  （ClickHouse 的协议/端口联动逻辑保留为特例）。
- `app.validateProfile` 的 network kind 列表加 `redis`；standalone 的 `Database` 若填写必须为
  `0..15` 的整数，cluster 下只允许空/0；cluster 的每个种子节点必须能解析出 host[:port]
  （错误用 locale）。
- `app.ParseConnURL` 支持：
  - `redis://[[user]:password@]host[:6379][/db][?params]`
  - `rediss://...` → `TLS = true`
  - `jdbc:redis://...`
  - `Params` 原样带入。
- `app.RedactDSN` 增加 `redis/rediss` scheme。
- 连接参数示例：`db=0&clientName=db-g&maxRetries=2&poolSize=10`（实际 DB 以表单/URL 为准，
  `Params` 里的 `db` 作为兜底）；cluster 的 `Params` 可覆盖 `routeByLatency=true`、
  `maxRedirects=3`，种子列表仍以 `Host` 为准。

### 2.6 命令执行与结果映射

命令文本解析（驱动内）：

- 单行一条命令；支持单/双引号与反斜杠转义（`\n \r \t \\ \" \' \xNN`）。
- 不支持一行多命令；`;` 只是普通参数字符。
- 空行、`#` 开头行视为注释（仅本地控制台约定，不发往服务端）。

`QueryResult` 映射：

| RESP 回复 | 结果 |
|---|---|
| 简单字符串 / 批量字符串 / 整数 / nil | 1 列 `value`，1 行 |
| 字符串数组（KEYS/LRANGE/SMEMBERS/…） | 1 列 `value`，N 行 |
| 等长二维数组 | 1..N 列（`c1`…`cN`） |
| map 回复（HGETALL/CONFIG GET/XINFO…） | 2 列 `field`/`value` |
| 不规则嵌套 | 单元格内 JSON 编码，列名 `value` |
| 命令错误 | 原样返回 error（不二次包装） |

- `IsQuery = true`（有回复即可展示），`Affected = 0`；`ExecDuration` 由 `Do` 计时。
- 大回复不做静默截断：`KEYS` 等由高危规则提示；命令控制台第一版不流式。结果预算
  `engine.WithResultBudget` 只对驱动能控制的读取生效，文档里写清这一限制。

## 3. 页面交互设计

### 3.1 连接弹窗

复用现有网络数据源表单：协议（Standalone/Cluster/Sentinel）、主机（cluster 下为种子列表）、端口
（默认 6379）、用户名（ACL，可空）、密码、数据库编号、TLS、连接参数。
`DriverMeta.DatabaseIndex=true` 时“数据库”字段标签与占位改成“数据库编号 / 0”，用户填空 = 0；
协议为 cluster 时该字段隐藏，主机输入框占位改成 `h1:6379, h2:6379, …`。
测试连接走同一个 `engineProfile()`。

协议选择器目前只在 `connForm.Kind == "clickhouse"` 时渲染，需要改成按 `len(meta.Protocols) > 0`
渲染；ClickHouse 的“换协议联动默认端口”保留为该类型的专用逻辑。

新增品牌图标：Simple Icons `redis`（CC0）单色剪影，品牌色 `#DC382D`；
`TestConnKindIcons` 与 13.5px 可辨识性检查照旧。

### 3.2 侧栏：键空间

`objectGroups` 在 `CapKeys` 时改走 `keyspaceTree`，不渲染表/视图分组，也不读 `meta/<connID>.json`
（键空间易变，缓存只会误导）。

```
▾ Redis 本机
  ▾ db0  (1,284)
      [模式: user:*        ] [刷新]
      ▾ user/
          ▸ 1/
          profile      string
      session:9f…   string  TTL 30m
      [加载更多…]  已加载 500 / 约 1,284
  ▸ db1  (0)
```

- DB 列表来自 `SchemaLister.Schemas()`（默认 `db0`…`db15`；若 `CONFIG GET databases` 可用则截断）。
  DB 行右侧 `DBSIZE`，展开时才查，失败不挡树。
- 第一页 `SCAN 0 COUNT 200`；`加载更多` 用保存的 cursor 继续。SCAN 不保证不重复/不漏，
  UI 按 key 去重、显示“已加载 N”，**不承诺稳定 offset**；刷新即从 cursor 0 重来。
- 搜索框：输入后回车/点按钮才发 `SCAN MATCH *term*`（转义 glob 字符），不按键触发。
  支持完整 glob 模式（`user:*`），空 = `*`。禁止静默退回 `KEYS`。
- 键行：类型图标 + key（二进制/控制字符转义显示）+ TTL 徽标；hover Tooltip 给编码/内存占用。
  双击打开键查看器；右键：复制 key、删除、重命名、设置 TTL（第一阶段就提供）。
- 每个连接/DB/模式维护独立的 `keyspaceState`（cursor、已加载、总数、loading/err），
  不进 `MetaCache`，切换连接即丢弃。

#### 3.2.1 虚拟文件夹

- 分隔符默认 `:`，按所有层级切：`user:1:profile` → 文件夹 `user` → 子文件夹 `1` → 键 `profile`。
  没有分隔符的键留在 DB 根下。分隔符可在设置里配置（候选 `:` / `/` / `.`），第一版仅 `:`。
- 树上只放**已加载**的键；`加载更多` 拉到的新键增量插入该 `keyspaceState` 的前缀树，
  不重建、不重新 SCAN。文件夹计数是“已加载 N”，不是全库精确值；DB 行仍显示 `DBSIZE`。
- 折叠/展开状态按 `connID|db|prefix` 存内存；不落盘。搜索/MATCH 命中时自动展开到命中键，
  搜索结束后恢复之前的折叠状态。
- 排序：文件夹在前、键在后，按原始字节序（与 Redis 的二进制键语义一致），不做本地化排序。
- 键名与文件夹同名（既存在 `user` 键又有 `user:1`）时两条都显示，靠图标/类型区分。
- 渲染性能：前缀树增量维护，每帧只遍历“展开的分支”，不遍历全部已加载键；
  已加载键总数超过 5,000 时提示用户用模式收窄，不继续无限翻页。

### 3.3 键查看器标签

新增临时标签类型 `keyTab`（不落盘，退出即丢），与控制台/表视图并列：

- id：`key|connID|db|base64url(key)`，避免 key 里的 `|` 破坏标识。
- 头部：key（可复制）、类型徽标、TTL、内存占用、编码；操作：刷新、重命名、删除（二次确认）、
  设置/清除 TTL。删除/重命名/改 TTL 第一阶段就进工具栏。
- 内容按类型：
  - **string**：等宽文本；`STRLEN > 1MiB` 时只取前 1MiB 并明确标“已截断”，
    提供“加载完整值”（确认后 `GET`）。非法 UTF-8 显示 `\xNN` 转义且禁止直接保存。
    “编辑”进入编辑器，保存用 `SET ... KEEPTTL`，保存前比对指纹。
  - **hash**：`field/value` 网格，`HSCAN` 分页；显示 `HLEN` 总数。支持改值、新增字段、删除字段
    （保存时批量 `HSET/HDEL`）。
  - **list**：`index/value` 网格，`LRANGE` offset 分页；显示 `LLEN`。支持按索引改值（`LSET`）、
    左/右 push；按索引删除不做。
  - **set**：`member` 网格，`SSCAN` 分页；显示 `SCARD`。支持新增/删除 member。
  - **zset**：`score/member` 网格，`ZRANGE` offset 分页；显示 `ZCARD`。支持改分数、增删 member。
  - **stream**：`id/field/value` 网格，`XRANGE` 按 last-id 续页；显示 `XLEN`；第一阶段只读。
- 分页控件统一“上一页/下一页/已加载 N / 总数”，每页默认 200（上限 1000）。
- 编辑状态是 keyTab 自己的 `kvEdit`（基线快照 + 变更集），**不复用** `gridState` 的 SQL 编辑集、
  排序、取更多、`SELECT * FROM` 查询态；保存走 `KeyMutator`，取消恢复基线。
- 渲染复用现有表格外观/复制逻辑，但不共享 SQL 编辑状态；建议抽一个只读 `dataGrid` 渲染助手，
  两边共用外观，写操作各自实现。
- 标签状态：`consoleTabsState` 增加 `KeyTabs map[string]*keyTab`、`KeyOrder []string`、
  `ActiveKey string`；`viewerActive()` 扩成 `tempTabActive()`，标签条按 ViewerOrder/KeyOrder
  统一绘制。键标签激活时 `activeConnID()` 返回它所属连接。

### 3.4 控制台：命令方言

- 控制台方言由所属连接的 `DriverMeta.Console` 决定（控制台记录已绑定 `ConnectionID`），
  不新增持久化字段。
- 执行入口：
  - `execRanges` 在 `SyntaxCommands` 时走 `app.SplitCommands`：按物理行切（支持行尾 `\` 续行），
    跳过空行/`#` 注释；选区执行只跑选中的行；光标所在行同 SQL 的“当前语句”。
  - 每条命令生成一个结果 tab，行为与多语句一致（逐条、失败即停、gutter 状态）。
  - 不做 `app.SplitStatements`，否则参数里的 `;`、引号会被误切。
- 格式化、`Ctrl+Shift+F`、SQL 补全、内联补全/改写/修复、执行计划、取更多、可编辑结果、
  “复制本行 → INSERT”全部按方言/能力位隐藏或禁用，不显示灰色残废按钮的地方直接不渲染。
- 补全：
  - 行首补全命令名（`CommandLister`，含 `CONFIG/XINFO/CLIENT` 子命令）；
  - `HELP ` 后补命令名；
  - 键名补全只用**已加载**的键，不为了补全触发 SCAN。
- 高亮：新增最小 `commands` tokenizer（行首词=关键字、引号=字符串、数字=数字），
  不手写完整命令词表；命令目录只用于补全提示。
- 历史：照旧按连接写 `history/<connID>.jsonl`，`SQL` 字段存命令文本；面板不区分方言。
- 周期：连接查询超时照旧套在 `RunStatement` 上。

### 3.5 结果区与导出

- 命令结果复用现有网格：复制、筛选、选区导出、JSON 树查看照旧。
- 隐藏 `取更多`、派生表分页、SQL INSERT 导出；CSV/JSON 导出保留。
- 导出文件名/表名用 `redis-<db>-<command>`，不拼 SQL 标识符。
- 目前 `app.ExportRows` 的 kind 分支只影响时间字面量与 INSERT，Redis 走 CSV/JSON 不受影响；
  UI 需按 `SyntaxCommands` 去掉 INSERT 选项。

### 3.6 AI 与设置

- AI 聊天保留；`ai/context` 已经用 `CapObjects` 降级，Redis 下不发送表/列上下文。
- 内联补全、选中改写、失败 SQL 修复、执行计划入口按方言关闭；不向模型伪造 schema。
- 连接级 `GuardBlock` 复用为“高危命令硬阻断”。
- 设置页、快捷键表无需新增动作；`执行` 的文案可保持“执行”，Tooltip 按方言显示“执行命令”。

## 4. 落盘与国际化

| 内容 | 处理 |
|---|---|
| 连接档案 | `ConnProfile.Kind="redis"`，`Database` 存 DB 编号字符串；密码照旧 AES-GCM |
| 控制台正文 | 不变；命令文本与 SQL 共用 `consoles/<connID>-<consoleID>.sql` |
| 历史 | 不变，按连接记录命令 |
| 元数据缓存 | **不写** `meta/<connID>.json`；键空间状态只在内存 |
| 结果/导出/主题/字体等 | 不变 |
| URL 导入 | 新增 `redis://` / `rediss://` |

新增 locale key（en + zh-Hans，`locales/catalog_test` 守门）：

- 连接：`ConnFormRedisDatabase`（数据库编号）、`ParamsRedis`
- 侧栏：`TreeDB`、`KeyspacePattern`、`KeyspaceRefresh`、`KeyspaceLoadMore`、
  `KeyspaceLoaded(total)`、`KeyspaceEmpty`、`KeyTypeString`…`KeyTypeStream`
- 键查看器：`KeyTTL`、`KeyPersistent`、`KeySize`、`KeyEncoding`、`KeyTruncated`、
  `KeyLoadFull`、`KeyDeleteConfirm`、`KeyRename`、`KeyExpire`、`KeyRefresh`
- 高危：`ExecRiskFlush`、`ExecRiskKeys`、`ExecRiskConfig`、`ExecRiskShutdown`、
  `ExecRiskDebug`、`ExecRiskEval`
- 错误：数据库编号范围、SCAN/读取失败

不翻译：Redis 命令名、官方命令摘要、服务端错误原文、key 与数据。

## 5. 实现顺序与验收

三项（Cluster、写入、虚拟文件夹）都在第一个发布范围内；内部按可独立验证的纵向切片推进，
不是三个发布版本。

### 切片 0：公共缝（已完成，2026-12-01）

1. 控制台方言：`engine.DriverMeta.Console`（`SyntaxSQL`/`SyntaxCommands`）、`ui.consoleSyntax()`、
   `execRanges` 双分支、SQL 动作按方言隐藏、编辑器语言切换。
2. 临时标签统一：`consoleTabsState.TempTabs map[string]tempTab` + `TempOrder` + `ActiveTemp`；
   `viewerTab` 实现 `tempID/tempConnID`，键查看器接入时只需实现同一接口并加一个类型分支。
3. 连接弹窗协议选择器从 ClickHouse 专用泛化为 `len(meta.Protocols) > 0`，端口跟随协议默认值。
4. 命令切分：`app.SplitCommands`/`CommandAt`（按行、`#` 注释、`\` 续行、选中行执行）。

`KeyScanner` 的不透明游标放到切片 2 与接口一起落地：现在没有消费者，不先加空契约。

### 切片 1：连接 + Cluster + 命令控制台（已完成，2026-12-01）

1. `driver/redis`：standalone/cluster/sentinel、TLS、种子列表、DB 切换、`Ping`/`INFO`。
2. `DriverMeta(Console=SyntaxCommands, DatabaseIndex=true, Protocols=…)`、能力位、注册、图标。
3. `app.SplitCommands` + 单测（续行、引号、注释、CRLF、选区）。
4. `RunStatement` 解析与结果映射、MULTI/EXEC 缓冲、高危命令检查。
5. UI 方言分支：执行、gutter、命令补全与最小高亮。
6. Cluster：单种子也强制 `ClusterClient`、MOVED/ASK 路由、跨 slot 错误透传；`DBSIZE` 求和与
   跨主节点 SCAN 令牌随键浏览器在切片 2 接入。
7. 验收：miniredis 覆盖执行/多行/错误/历史/脱敏/事务/DB 切换；真实 Cluster 用
   `DBG_REDIS_CLUSTER_ADDR` 条件测试。

### 切片 2：键空间 + 虚拟文件夹 + 键查看器读取（已完成，2026-12-02）

1. `KeyScanner`：SCAN/TYPE/TTL 分页、Cluster 跨主节点不透明游标与拓扑重置、`DBSIZE` 求和。
2. 侧栏 `keyspaceTree`：DB 计数、SCAN 分页、MATCH 过滤、去重、加载更多、前缀树增量插入。
   最终交互：侧栏只列 DB，双击 DB 在控制台标签区打开 `dbTab`，键空间在标签内渲染。
3. `keyTab` + 标签条接入 + 类型化只读网格/文本；string 大值可再加载完整内容。
4. 验收：分页 cursor/拓扑重置、虚拟文件夹展开折叠/同名键/5000 键渲染、空态、截断标记、
   超大值、非法 UTF-8；大键空间下手动验证不一次性拉全量。

### 切片 3：键值修改（已完成，2026-12-02）

1. `CapKeyEdit` + `KeyMutator`：string 替换、hash/set/zset 增删改、list 改索引/push、
   TTL、重命名、删除。
2. keyTab 的 `kvEdit` 基线与变更集；保存走 `TxPipelined`；指纹冲突提示与强制覆盖。
3. 验收：TTL 保留（`KEEPTTL`）、批量保存原子性、冲突检测、类型不匹配错误原样展示。

### 必过检查

```bash
make ci
make test
```

新增/更新：`main_test.go` 数据源列表、`locales` 两语言、`Readme.md` 功能表、`Guide.md`
「Redis」章节、`Roadmap.md` 状态与本文链接。Cluster 集成测试由环境变量
`DBG_REDIS_CLUSTER_ADDR` 开启，默认跳过；本地用你现有的测试集群跑一遍并记录版本。

## 6. 风险

| 风险 | 处理 |
|---|---|
| SCAN 非稳定分页（重复/漏键） | UI 去重、显示“已加载”而非精确页、刷新重置光标；不承诺完整快照 |
| Cluster 拓扑变化使 SCAN 令牌失效 | 令牌带节点集合指纹；失效即从首页重扫并 `Restarted` 提示；接受重复，去重兜底 |
| Cluster 跨 slot 事务/多键命令失败 | 不自动拆分；服务端 `CROSSSLOT` 原样展示；文档写明单 key 才能保证事务 |
| `DBSIZE` 含已过期未淘汰键，Cluster 还需逐节点求和 | 文案用“约”；节点失败标“部分不可达”；不参与写逻辑 |
| 键/值为任意字节 | 展示转义、写入限 UTF-8；二进制无损编辑明确不做 |
| 整数/浮点格式回写丢精度 | zset 分数按 Redis 返回的字符串原样保留，不经过 float64 再格式化 |
| 写入覆盖他人修改 | `DUMP` 指纹 + 保存前比对；冲突要求刷新或显式强制覆盖 |
| 每 DB 一个连接池 | `MaxIdleConns` 调小；关闭会话全部释放；Cluster 只有一个 UniversalClient 池 |
| 虚拟文件夹 + 分页导致每帧遍历过多键 | 前缀树增量维护、只遍历展开分支；已加载 >5,000 提示收窄模式 |
| `MULTI` 跨池失效 | 驱动缓冲到 `EXEC` 后用 `TxPipelined`，不直接发裸命令 |
| 大回复（`KEYS`/大 `LRANGE`）内存峰值 | 高危命令警告 + 文档；后续再评估流式/结果上限 |
| 旧路线图写“明确不做” | 本文即为决策反转记录；实现同批更新 Roadmap |

已确认的决策：Cluster 必做；写入与键查看器同批；虚拟文件夹必做；种子列表复用 `Host`，
不新增持久化字段；前缀分隔符第一版固定 `:`。

## 7. 改动规模（估算）

口径：生产代码行数，不含测试与文档；实际会因抽取共享网格/标签而上下浮动。

| 区域 | 新增/修改 | 估算 LOC | 风险 |
|---|---|---:|---|
| `driver/redis`（连接、命令、结果映射、类型化读写、写接口、Cluster SCAN/拓扑、命令目录/策略） | 新包 7–9 个文件 | 2,000–2,600 | 中；Cluster 令牌与 MULTI 是硬点 |
| `engine`（能力位、DriverMeta、Command/Key 接口、错误） | 改 3，新 2 | 200–300 | 低 |
| `app`（`SplitCommands`、URL/校验/脱敏、导出细节） | 改 4，新 1 | 300–450 | 低 |
| UI 控制台方言（run/code/completion/result/tabs/root） | 改 6–8 | 400–600 | 中；面广，易漏 SQL 动作 |
| UI 键空间 + 虚拟文件夹（侧栏、treestate、前缀树、Metacache 跳过） | 新 2，改 4 | 900–1,200 | 中高；与分页/搜索交互多 |
| UI 键标签 + 类型化编辑（标签状态、只读网格、kvEdit、TTL/重命名/删除） | 新 3，改 3–4 | 1,300–1,800 | 高；五种类型 × 读/写状态 |
| 连接弹窗/协议/图标/注册 | 改 5–6 | 250–350 | 低 |
| `locales` 两语言 | 改 2 | 150 | 低 |
| **合计** | **新 14–17，改 25–30** | **5,500–7,500** | — |

测试估算 3,500–5,000 行（driver 单测 + UI 无头测试 + Cluster 条件集成）。
提交按切片拆 10–14 个；不建议合成一个大提交。

非线性的部分：

1. **键值编辑不是“加个输入框”**：五种类型的基线/变更集/保存语义不同，grid 的 SQL 编辑模型
   不能复用，必须另写一套 `kvEdit`。
2. **Cluster 让 SCAN 从“一个 cursor”变成“跨主节点状态机”**：令牌、拓扑变化、求和计数都要测。
3. **虚拟文件夹让键空间从平铺列表变成增量树**：还要处理搜索/MATCH、重复键、展开状态和渲染预算。
4. **控制台方言会触碰所有 SQL 入口**：漏一处就会出现“Redis 连接上还能点格式化/执行计划”。

建议先做切片 0 的公共缝（方言 + 临时标签统一）再写 Redis；否则后面会在
`viewerTab`/`gridState` 上返工。若只允许一个先行项，优先统一临时标签。
