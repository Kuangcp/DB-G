# 插件架构 v2 与通用资源浏览 — 详细设计

- 日期：2026-12-15
- 状态：待评审
- 关联：`docs/superpowers/specs/2026-12-11-plugin-architecture-design.md`（v1 插件架构）
- 目标阶段：第一阶段（插件架构改造 + 搜索/配置中心/SQL 类时序库）

## 1. 背景与结论

现有插件体系（protocol v1 / manifest v1）只服务关系型 SQL：

- `engine.Session` 只有 `Open/Close/RunStatement/Caps`；可选接口几乎都是 relational。
- `plugin/protocol` 只定义 `session.run`、schema/对象/列/索引/DDL/统计/外键/EXPLAIN/流式/事务。
- `plugin/manifest.go` 的 `profile` 白名单只有 `sql*` / `relational*`；`CapKeys`/`CapKeyEdit` 被显式拒绝。
- `app.ConnProfile` 是固定字段（host/port/user/password/database/TLS/params），manifest 不能声明连接字段。
- `ui/conn_form.go` 按 kind 硬编码分支；`ui/dbicons.go` 按 kind 硬编码图标。
- UI 以 SQL 控制台、对象树、结果网格为中心。

因此 v1 插件无法表达 Elasticsearch、etcd 这类“资源树 + 记录页”的数据源，更无法承载消息队列。  
**第一阶段先把插件架构从“关系型 profile”改成“能力位 + 通用资源模型”，再接第一批非关系型数据源。** 不先改架构，直接写 ES/etcd 插件会复制 Redis 的专用 UI（`dbtab + keyview + keyedit` 约 2.8k 行）并把宿主拖回按 kind 写分支的老路。

### 第一阶段范围

| 做 | 不做 |
|---|---|
| protocol v2（能力位驱动，不保留 v1） | 消息队列 / 实时订阅 |
| 能力位驱动的会话包装（资源、记录、健康） | 图数据库与图可视化 |
| manifest v2 连接字段、图标、控制台语法 | 搜索/KV 的写操作（发布、创建、删除） |
| 通用资源浏览器 + 记录页 + 详情页 | 插件自定义 UI |
| 插件 SDK（stdio 服务端框架） | MCP 的新资源工具（第二阶段） |
| Elasticsearch / OpenSearch、etcd、SQL 类时序库 | 插件目录机制变更 |

### 第一阶段交付后的硬指标

1. DuckDB 插件迁到 manifest v2 + protocol 2，行为保持不变。
2. 新增一个 v2 资源类插件只需要写插件代码与 manifest，**不改宿主 UI 的 kind 分支**。
3. 连接表单由 manifest 字段声明生成，秘密字段与密码一样加密落盘。
4. ES 插件能浏览索引与文档（分页），etcd 插件能浏览前缀树与 KV（分页）。
5. 插件崩溃、超时、返回超大记录时不拖垮宿主。

## 2. 总体架构

```mermaid
flowchart LR
  subgraph Host["db-g 宿主"]
    UI[ui: 资源浏览器 / 控制台 / 连接表单]
    APP[app: ConnProfile / 加密 / 校验]
    ENG[engine: 能力接口与类型]
    HOST[plugin: manifest / 进程 / RPC 适配]
    UI --> ENG
    APP --> ENG
    HOST --> ENG
  end
  subgraph Plugin["sidecar 插件进程"]
    SDK[plugin/sdk: Serve / Handler]
    IMPL[ES / etcd / TDengine 实现]
    IMPL --> SDK
  end
  HOST <-->|JSONL JSON-RPC v2| SDK
```

设计原则：

- **能力位而不是产品类型**决定 UI 显示什么；不新增 `switch kind`。
- 会话对象按 manifest 能力组合包装，没声明的能力不能被类型断言成功。
- 协议只做传输与 DTO，不在协议里表达产品语义（index/topic/prefix 都是插件定义的资源 kind）。
- 不保留 v1 profile 分支；插件只按 caps 构造包装链。

## 3. engine 契约扩展

### 3.1 控制台语法

`engine.ConsoleSyntax` 增加两种值：

```go
const (
    SyntaxSQL ConsoleSyntax = iota
    SyntaxCommands            // 一行一条命令（Redis）
    SyntaxDocument            // 整个缓冲区是一条查询文档（JSON DSL / PromQL）
    SyntaxNone                // 没有控制台（纯资源浏览，如 etcd）
)
```

- `SyntaxDocument`：`Ctrl+Enter` 把整个缓冲区作为一条文本交给 `RunStatement`，不做语句切分，不套 SQL 格式化/高危规则。
- `SyntaxNone`：不创建控制台、不显示编辑器；连接点击直接打开资源标签。

`DriverMeta` 增加：

```go
type DriverMeta struct {
    // ...现有字段
    Console      ConsoleSyntax
    QueryLabel   string      // 控制台占位/标签，如 "JSON query"、"PromQL"
    QuerySyntax  string      // "sql"/"json"/"text"；第一版只用于占位与高亮降级
    Fields       []ConnField // 连接表单字段；非空时宿主不再要求 Host/Port
    Caps         Capabilities // 插件声明的静态能力；连接后以 Session.Caps 为准
    Icon         *IconSpec   // 插件声明的单色剪影
    BrandColor   string      // #RRGGBB；空 = 宿主使用中性色
}

type IconSpec struct {
    ViewBox string  // "0 0 24 24"
    Path    string  // 仅 SVG path 数据
    Stroke  float32 // 0 = 实心；>0 描边
}
```

`DriverMeta.Caps` 让侧栏在未建立会话时就能决定“对象树还是资源标签/是否隐藏新建控制台”；会话打开后仍以 `Session.Caps()` 为准，两者不一致时按会话结果降级并记 warning。

`engine.Profile` 增加：

```go
Options map[string]string // 非秘密 + 秘密字段的合并值；宿主解密后下发
```

### 3.2 连接字段

```go
type ConnFieldType string

const (
    FieldText     ConnFieldType = "text"
    FieldSecret   ConnFieldType = "secret"
    FieldNumber   ConnFieldType = "number"
    FieldBool     ConnFieldType = "bool"
    FieldSelect   ConnFieldType = "select"
    FieldFile     ConnFieldType = "file"
    FieldTextarea ConnFieldType = "textarea"
)

type ConnField struct {
    Key         string
    Label       string
    Labels      map[string]string // 可选本地化；key 为 locale tag（en/zh-Hans）
    Type        ConnFieldType
    Required    bool
    Default     string
    Placeholder string
    Help        string
    Options     []ConnFieldOption
    Width       string // "full"（默认）/ "half"
    VisibleWhen *ConnFieldCondition
}

type ConnFieldOption struct { Value, Label string }

type ConnFieldCondition struct { Key, Equals string }
```

约束：

- `Key` 只允许 `[a-z][a-z0-9_]*`，同一 kind 内唯一。
- `VisibleWhen` 只支持“某个 select/bool 字段等于某值”，不做表达式引擎。
- `Type=secret` 的值进 `ConnProfile.Secrets`，其余进 `ConnProfile.Options`。
- 字段标签由插件提供；宿主不翻译第三方产品名词，官方插件可在 `Labels` 提供中文。

### 3.3 新的能力位

```go
const (
    CapResources  // 资源树（索引、前缀、Topic、标签…）
    CapRecords    // 资源下的记录分页与详情
    CapHealth     // 连接健康/版本/状态
)

// 后续阶段预留，不在第一阶段声明：
// CapRecordWrite, CapLiveRecords, CapGraphView
```

依赖校验：`CapRecords` 必须同时声明 `CapResources`；`CapRecords` 隐含 `CapHealth` 可选。

manifest 的 `caps` 字符串使用稳定名称：`resources`、`records`、`health`；`server-info`/`stream` 是接口特性，不占能力位。新增位必须同时登记到 `engine.capabilityInfos`（现有测试会守住）。

### 3.4 资源与记录模型

```go
type ResourceID string

type Resource struct {
    ID          ResourceID
    Parent      ResourceID // "" = 根
    Kind        string     // 插件定义："index"/"prefix"/"key"/"measurement"…
    Name        string     // 原始名（可用于搜索）
    Label       string     // 展示名；空则用 Name
    HasChildren bool
    Badge       string     // 可选短标记："alias"、"hidden"、"system"
}

type Property struct {
    Key   string
    Label string
    Value string
}

type ResourceDetail struct {
    Properties []Property
}

type ResourcePage struct {
    Resources []Resource
    Cursor    string
    Done      bool
}

type RecordPage struct {
    Columns []string
    Rows    [][]any  // 走现有 protocol.Value 编码
    IDs     []string // 与 Rows 对齐；支持 records.detail 时必填
    Cursor  string
    Done    bool
    Total   int64 // -1 = 未知
}

type RecordDetail struct {
    Columns  []string
    Row      []any
    Body     []byte // 原始 JSON/文本；上限 1 MiB
    Truncated bool
}

type HealthStatus string

const (
    HealthOK       HealthStatus = "ok"
    HealthDegraded HealthStatus = "degraded"
    HealthError    HealthStatus = "error"
    HealthUnknown  HealthStatus = "unknown"
)

type Health struct {
    Status  HealthStatus
    Version string
    Message string
    Extras  []Property
}
```

### 3.5 可选接口

```go
type ResourceBrowser interface {
    ResourceRoots(ctx context.Context) ([]Resource, error)
    ResourceChildren(ctx context.Context, id ResourceID, cursor, filter string, limit int) (*ResourcePage, error)
    ResourceDetail(ctx context.Context, id ResourceID) (*ResourceDetail, error)
}

type RecordReader interface {
    RecordPage(ctx context.Context, id ResourceID, cursor string, limit int) (*RecordPage, error)
    RecordDetail(ctx context.Context, id ResourceID, recordID string) (*RecordDetail, error)
}

type HealthReporter interface {
    Health(ctx context.Context) (Health, error)
}
```

`ResourceID` 是不透明字符串（≤ 512 字节），宿主不解析、不拼接、不落盘。`Cursor` 同理（≤ 4 KiB），只在一个会话内有效；插件进程重启后返回 `stale_cursor`，UI 从第一页重来。

## 4. protocol v2

### 4.1 版本与协商

- `ProtocolVersion = 2`，宿主只接受 `protocol 2`。
- manifest 的 `protocol` 与插件 `hello` 自报版本必须一致。
- 协议版本不匹配直接拒绝；不保留 v1 兼容分支。

### 4.2 新增方法

`protocol.Profile` 增加 `options`：

```json
{"kind":"elasticsearch","options":{"endpoints":"http://localhost:9200","indexPattern":"*"}}
```

秘密字段由宿主解密后合并进同一个 `options`，插件不区分来源；协议层不单独传 `secrets`。

| 方法 | 参数 | 返回 |
|---|---|---|
| `resources.roots` | `{sessionId, timeoutMs}` | `{resources:[Resource]}` |
| `resources.children` | `{sessionId, id, cursor, filter, limit, timeoutMs}` | `ResourcePage` |
| `resources.detail` | `{sessionId, id, timeoutMs}` | `ResourceDetail` |
| `records.page` | `{sessionId, resourceId, cursor, limit, timeoutMs}` | `RecordPage` |
| `records.detail` | `{sessionId, resourceId, recordId, timeoutMs}` | `RecordDetail` |
| `health.get` | `{sessionId, timeoutMs}` | `Health` |

- `session.run` 继续复用：文档式控制台把整段文本放进 `sql` 字段（向后兼容，不改字段名）。
- 所有方法沿用现有取消机制（`session.cancel` notification + 请求 id）。
- 不新增实时推送通道；消息队列阶段再设计通知/订阅模型。

### 4.3 分页与预算

| 常量 | 值 | 说明 |
|---|---|---|
| `MaxResourcePage` | 500 | 单次资源页上限 |
| `MaxRecordPage` | 200 | 单次记录页上限 |
| `MaxRecordBody` | 1 MiB | 单条详情正文上限 |
| 协议单行上限 | 16 MiB | 现有值，继续沿用 |

插件必须遵守上限；超过时截断并置 `Truncated`，不能把整库塞进一行。宿主对返回页再做一次裁剪并记录 warning（防止恶意/错误插件）。

### 4.4 错误码

在现有 `engine.ErrorCode` 语义上新增：

- `resource_not_found`：资源已被删除 / ID 失效。
- `record_not_found`：记录不在当前页或已被删除。
- `stale_cursor`：分页游标失效，UI 回到第一页。
- `unsupported`：能力存在但该资源不支持此操作。
- `record_too_large`：正文超过上限且插件选择拒绝而不是截断。

错误信息原样展示，不二次包装（沿用项目约定）。

## 5. manifest v2

### 5.1 版本

- `manifestVersion` 支持 `1`、`2`；v2 新增能力、字段、图标、控制台语法。
- `protocol` 2 必须配 `manifestVersion` 2。
- kind **禁止**再写 `profile`；能力由 `caps` 决定，避免 profile 组合爆炸。
- v2 仍保留 `family`/`dialect`/`quote`/对象类型等关系型字段，供 SQL 类插件使用。

### 5.2 示例：Elasticsearch

```json
{
  "manifestVersion": 2,
  "id": "io.db-g.elasticsearch",
  "name": "Elasticsearch",
  "version": "0.1.0",
  "protocol": 2,
  "engines": { "db-g": ">=1.1.0" },
  "entrypoint": "bin/db-g-plugin-elasticsearch",
  "kinds": [
    {
      "kind": "elasticsearch",
      "label": "Elasticsearch",
      "order": 60,
      "console": "document",
      "queryLabel": "JSON query",
      "querySyntax": "json",
      "caps": ["server-info", "resources", "records", "health"],
      "icon": {
        "viewBox": "0 0 24 24",
        "path": "M5 5h14v14H5z",
        "color": "#FEC514"
      },
      "fields": [
        { "key": "endpoints", "label": "Endpoints", "type": "text", "required": true,
          "placeholder": "http://localhost:9200", "help": "Comma-separated endpoints" },
        { "key": "auth", "label": "Authentication", "type": "select", "default": "none",
          "options": [
            { "value": "none", "label": "None" },
            { "value": "basic", "label": "Basic" },
            { "value": "apiKey", "label": "API Key" }
          ] },
        { "key": "username", "label": "Username", "type": "text",
          "visibleWhen": { "key": "auth", "equals": "basic" } },
        { "key": "password", "label": "Password", "type": "secret",
          "visibleWhen": { "key": "auth", "equals": "basic" } },
        { "key": "apiKey", "label": "API Key", "type": "secret",
          "visibleWhen": { "key": "auth", "equals": "apiKey" } },
        { "key": "indexPattern", "label": "Default index", "type": "text", "default": "*" }
      ]
    },
    { "kind": "opensearch", "...": "同结构，label/端口/颜色不同" }
  ]
}
```

### 5.3 示例：etcd

```json
{
  "kind": "etcd",
  "label": "etcd",
  "order": 70,
  "console": "none",
  "caps": ["server-info", "resources", "records", "health"],
  "fields": [
    { "key": "endpoints", "label": "Endpoints", "type": "text", "required": true,
      "placeholder": "127.0.0.1:2379", "help": "Comma-separated endpoints" },
    { "key": "auth", "label": "Authentication", "type": "select", "default": "none",
      "options": [
        { "value": "none", "label": "None" },
        { "value": "userPass", "label": "Username / password" }
      ] },
    { "key": "username", "label": "Username", "type": "text",
      "visibleWhen": { "key": "auth", "equals": "userPass" } },
    { "key": "password", "label": "Password", "type": "secret",
      "visibleWhen": { "key": "auth", "equals": "userPass" } },
    { "key": "prefix", "label": "Root prefix", "type": "text", "default": "/" }
  ]
}
```

### 5.4 图标

- v2 只接受**内联单色路径**：`viewBox`、`path`、`stroke`、`color`。
- `path` 只允许 SVG path 命令字符与数字；拒绝 `<`、`>`、`url(`、`<script>`、外部引用。
- 宿主拼成 `brandSVG(viewBox, path, stroke)`，沿用现有 `ui.Icon` 的描线/着色规则。
- 未声明时使用通用插件图标；不读取包内任意 SVG 文件（避免解析/脚本风险）。

### 5.5 清单校验新增项

- v2：`profile` 必须为空；`caps` 必须合法且满足依赖。
- `console` 允许 `"none"`、`"document"`。
- 字段：key 唯一、类型合法、select 必须有 options、`visibleWhen` 引用存在字段。
- `icon`：viewBox 两个正数、path 字符合法、color 为 `#RRGGBB`。

## 6. 宿主侧改动

### 6.1 engine 注册与元数据

`KindSpec.Meta()` 扩展：

- `Fields → DriverMeta.Fields`
- `Icon/BrandColor → DriverMeta.Icon/BrandColor`
- `console: document/none → ConsoleSyntax`
- `queryLabel/querySyntax → DriverMeta`

`ui/dbicons.go`：

- `connKindIcon`/`connKindColor` 先查 `engine.Meta(kind)` 的 v2 图标/颜色，再回退内置品牌表；不再要求新 kind 改宿主源码。

`app/validateProfile`：

- 若 `engine.Meta(p.Kind).Fields` 非空：
  - 校验必填字段（`Options`/`Secrets` 合并后）；
  - 不再强制 `Host/Port`；
  - 仍校验名称、超时、标签。
- 若字段为空，沿用现有 relational 校验。

### 6.2 会话包装

v2 不再按 profile 串联，而是按能力位构造包装链：

```go
base := &Session{...}
var s engine.Session = base
if caps.Has(engine.CapHealth) {
    s = &healthSession{Session: s}
}
if caps.Has(engine.CapResources) {
    s = &resourceSession{Session: s}
}
if caps.Has(engine.CapRecords) {
    s = &recordSession{Session: s}
}
```

每个包装器内嵌 `engine.Session`（不是具体 `*Session`），只新增自己那一个可选接口的方法；因此：

- manifest 没声明 `CapResources` 时，`engine.ResourceBrowser` 断言失败；
- 声明了 `CapRecords` 必然同时有 `CapResources`（校验保证）；
- 包装链顺序固定为 health → resources → records，后续能力追加到链尾。

关系型 capability 使用既有 relational/explain/stream/tx 包装器；资源能力使用资源包装器，两者暂不混用。

### 6.3 RPC 适配

`plugin/remote.go` 新增：

- `resourceSession`：`resources.roots/children/detail`。
- `recordSession`：`records.page/detail`。
- `healthSession`：`health.get`。
- 返回页做本地上限裁剪；`Cursor` 原样透传。
- 所有请求带 `timeoutMs`：打开 5s、资源 10s、记录页 30s；查询沿用 ConnProfile 超时。

### 6.4 插件 SDK

新增 `plugin/sdk`（只依赖标准库 + `plugin/protocol`，不 import engine/app/ui）：

```go
type Handler interface{}

type SessionOpener interface { Open(profile Profile) (Session, error) }
type Runner interface { Run(ctx, sql string) (*protocol.QueryResult, error) }
type ResourceProvider interface {
    Roots(ctx) ([]protocol.Resource, error)
    Children(ctx, id, cursor, filter string, limit int) (*protocol.ResourcePage, error)
    Detail(ctx, id string) (*protocol.ResourceDetail, error)
}
type RecordProvider interface { Page(...); Detail(...) }
type HealthProvider interface { Health(ctx) (*protocol.Health, error) }

func Serve(h Handler) error
```

SDK 负责：

- 读 stdin 逐行 JSON、并发分发、按 id 写回响应；
- `session.cancel`、`shutdown`、`ping` 处理；
- panic 捕获 → `plugin_crashed`；
- 单行上限与错误映射；
- 可选的 `--version`/`--manifest` 自检参数。

DuckDB 插件后续可迁移到 SDK，但第一阶段不强制。

## 7. 连接档案与安全

### 7.1 ConnProfile 扩展

```go
type ConnProfile struct {
    // ...现有字段
    Options map[string]string `json:"options,omitempty"`
    Secrets map[string]string `json:"secrets,omitempty"`
}
```

- `Options` 存非秘密字段；`Secrets` 只存 `type=secret` 的值。
- `ConnStore.save()`：逐个用现有 `Vault.Encrypt` 加密 `Secrets` 的值；加载时解密，失败则清空该值并记录 warning（与 Password 一致）。
- 内存中始终是明文；`EngineProfile` 把两者合并进 `engine.Profile.Options`，插件不需要知道哪些是秘密。
- 日志与 AI 上下文不得输出 `Secrets`；`RedactDSN` 覆盖 `Options` 中的敏感 key（按 manifest `type=secret` 判断）。
- 连接分享/导出默认只带 `Options`，不带 `Secrets`；复制连接默认不带秘密值，避免隐式扩散。
- `MetaFingerprint` 纳入 `Options`（目标地址/前缀变化要清缓存），不纳入 `Secrets`（密码变化不清对象树）。

### 7.2 表单渲染

`ui/conn_form.go`：

- 新增 `connForm.Options map[string]*ui.Signal[string]`；打开表单时按 `meta.Fields` 初始化默认值，再用档案值覆盖。
- 视字段渲染：
  - text/number/textarea：`TextInput`；
  - secret：复用 `passwordSignalField`（眼睛按钮）；
  - bool：`Checkbox`；
  - select：`ComboBox`/分段；
  - file：输入框 + 浏览按钮。
- `VisibleWhen` 用信号联动，切换 select 时立即刷新。
- `full` 占整行，`half` 两列；`help` 用小号灰字。
- 必填校验在 `connFormProfile` 里做，错误信息用字段标签。
- `meta.Fields` 非空时隐藏 Host/Port/User/Password/Database 传统区块；TLS 通用区保留（ES/etcd 都能用），插件若需要客户端证书再声明 file 字段。
- `connFormProfile` 写入 `Options`/`Secrets`；编辑时把明文秘密回填到 secret 输入框（内存中）。
- `kindMeta` 从 `engine.Meta` 取字段，不再在 UI 里维护。

### 7.3 测试连接

`connect` / `test` / 重连仍统一走 `app.EngineProfile`；只增加 `Options` 合并，不做第二条拼装路径。

## 8. UI：通用资源浏览器

### 8.1 打开方式

- `CapResources` 的连接：点击侧栏数据源不再展开对象树，而是打开/激活内存资源标签（`resourceTab`）。
- `Console = SyntaxNone`：不创建默认控制台；侧栏右键「新建控制台」隐藏。
- 关系型连接保持现有对象树与控制台行为。

### 8.2 资源标签

新增 `ui/resourcepane.go` 与 `resourceTab`：

- `connID|rootID` 唯一，复用现有临时标签机制（新增第五种 `tempTab` 实现，与表视图/DB/监控并排；不落盘，退出即丢）。
- 布局：左侧资源树（默认 240px，可拖），右侧记录页 + 详情。
- 树：
  - 打开时加载 roots；展开节点时按需 `children`，显示「加载更多」；
  - 搜索框 200ms 防抖，把 `filter` 传给插件；插件不支持过滤时返回全量由宿主本地筛；
  - 空态、错误态、加载态显式展示；
  - 折叠/展开状态只存在内存。
- 记录页：
  - 选中叶子资源后加载第一页；
  - 列由 `RecordPage.Columns` 决定；行直接复用现有结果网格的快照/只读模式（`gridSnap` + `gridTable`，不建编辑集、不显示保存/钉住/导出全量）；
  - 底部显示「已加载 N 条 / 总数未知」与「加载更多」；
  - 双击行打开详情。
- 详情：
  - `ResourceDetail.Properties` 用键值列表；
  - `RecordDetail.Body` 用现有 JSON 树/只读文本组件；标记截断。
- 健康：
  - 标签头部圆点：ok/degraded/error/unknown；
  - 标签激活时每 30s 调一次 `health.get`，失败不弹全局错误，悬浮显示原因。
- 所有请求离开 UI 线程，沿用 `win.Update` 回投模式。

### 8.3 控制台

- `SyntaxDocument`：
  - `Ctrl+Enter` 发送整段文本；不做语句切分、不套 SQL 格式化/高危检查；
  - 结果仍进现有结果网格；
  - 空文本不执行。
- `SyntaxNone`：不渲染编辑器/结果区；资源标签占据主区域。新建连接/打开连接时 `openDefaultConsole` 必须跳过（当前默认会建一个控制台），侧栏「新建控制台」入口隐藏。
- `QueryLabel` 用于编辑器占位符（例如「JSON query」）；`querySyntax=json` 时若编辑器没有 JSON 高亮，先降级为纯文本，不阻塞功能。

### 8.4 能力位与界面映射

| 能力位 | UI 行为 |
|---|---|
| `CapResources` | 打开资源标签；侧栏不展开对象树 |
| `CapRecords` | 资源叶子可加载记录页/详情 |
| `CapHealth` | 标签头部健康圆点 |
| `CapSQLCompletion`/`CapObjects`… | 关系型现有行为不变 |
| `CapRecordWrite`（后续） | 记录编辑/发布按钮 |

## 9. 第一批插件

### 9.1 Elasticsearch / OpenSearch

一个插件注册两个 kind（同 SDK、不同默认端口/颜色）。

- 资源根：索引与别名；`HasChildren=false`。
- 记录页：
  - 用 `_search` + `search_after` 游标（避免 `from+size` 10k 限制）；
  - 列：`_index`、`_id`、`_score`、`_source`（JSON 预览）；
  - 详情：完整 `_source`（≤1 MiB，超出截断）。
- 查询控制台：`console=document`，`session.run` 执行 JSON DSL，返回 `_id/_source` 结果页。
- 健康：`GET /_cluster/health` + 版本。
- 只读：第一阶段不暴露写入/删除。

### 9.2 etcd

- 资源根：`prefix` 配置划定的前缀；子节点按下一级路径段聚合（类似 Redis 键树）。
- 记录：每个 KV 作为一条记录；列 `key`、`value`；详情显示 value（二进制/base64 标记截断）与 `version`/`lease` 属性。
- 分页：etcd range + 自增 revision/limit；游标是最后 key。
- 无控制台（`console=none`）。
- 只读：第一阶段不提供 put/delete。

### 9.3 SQL 类时序库

- **协议兼容优先做别名，不写插件**：
  - QuestDB（PostgreSQL wire）→ `driver/postgres/aliases.go` 注册 kind；
  - GreptimeDB（MySQL/PostgreSQL wire）→ 对应别名；
  - TimescaleDB 已是 PostgreSQL 别名。
- **验证 SQL 插件路径**：TDengine 用 REST SQL 写一个最小 v2 插件：
  - `console=sql`；`caps=["server-info"]`；
  - `session.run` 返回结果网格；
  - 暂无对象树/DDL（不声明那些能力位）；
  - 用于证明“非 Postgres/MySQL 的 SQL 数据源也能走 v2 SDK”，且不引入 CGO。

## 10. 测试策略

### 10.1 协议与 SDK

- protocol golden JSON：资源页、记录页、详情、健康、错误码。
- 值编码复用现有测试，覆盖 `int64`/`bytes`/`time`/嵌套。
- 单行上限、超长 body、非法 cursor、未知 method。
- SDK 并发/取消/panic/关闭测试。

### 10.2 宿主适配

- `plugin/plugintest`：用 SDK 起一个内存假插件（资源树 + 记录），测试：
  - v2 caps 组合只暴露对应接口；
  - 分页、裁剪、stale cursor 错误映射；
  - 插件崩溃后重开。
- 编译临时 helper 作为插件进程，避免真实网络。

### 10.3 manifest / 连接档案

- v2 校验矩阵：字段重复、visibleWhen 悬空、icon 非法、资源/关系型能力混用。
- ConnProfile 加解密 round-trip；旧文件无 Options/Secrets 正常加载。
- 必填字段校验、默认值、秘密字段不落明文。
- 复制/导出不带 Secrets。

### 10.4 UI（headless tester）

- 连接表单按字段声明渲染；切换 select 显隐字段；secret 可切换可见。
- 资源树懒加载、分页、搜索、空态/错误态。
- 记录页只读、加载更多、详情截断提示。
- 健康圆点与 Tooltip。
- `SyntaxDocument` 整段执行；`SyntaxNone` 不显示编辑器。
- 第三方 kind 无需改 `ui/dbicons.go`/`conn_form.go` 即可显示（用假元数据测试）。

### 10.5 集成

- 真实 ES、etcd 进 `make integration`（`DBG_REQUIRE_INTEGRATION=1`；服务缺失失败，不静默跳过）。
- nightly：真实服务 + 插件打包/签名/安装全链路。
- `make ci` 继续覆盖格式、生成物、vet、staticcheck、i18n、覆盖率、英文界面、交叉编译。

## 11. 实施顺序与验收

| 里程碑 | 内容 | 验收 |
|---|---|---|
| M1 | engine 类型/能力位/控制台语法 | 单元测试通过；现有驱动编译不变 |
| M2 | protocol v2 DTO/协商/错误码 | golden + fuzz；protocol 2 握手成功 |
| M3 | manifest v2 + 字段 + 图标 + 校验 | 清单矩阵测试 |
| M4 | ConnProfile Options/Secrets + 加密 + 校验 | round-trip/旧档兼容 |
| M5 | 宿主包装器 + plugin/sdk + 假插件 | 端到端假插件测试 |
| M6 | 连接表单 + 资源标签 + 记录页 + 健康 | headless UI 测试 |
| M7 | ES/OpenSearch 插件 | 真实 ES 浏览/查询/分页 |
| M8 | etcd 插件 | 真实 etcd 前缀树/KV 浏览 |
| M9 | TDengine 插件 + QuestDB/GreptimeDB 别名 | SQL 结果网格；无 CGO |
| M10 | 文档（Guide/Readme/插件开发指南）与示例 | `make ci`/`make test`/integration 全绿 |

每个里程碑单独提交；M7 之后再评估第二阶段（配置中心其余产品、消息队列、图数据库）。

## 12. 风险与缓解

| 风险 | 影响 | 缓解 |
|---|---|---|
| 协议版本升级 | 旧插件无法加载 | manifest/protocol 双校验；DuckDB 已同步迁到 v2 |
| 能力位与接口断言不一致 | UI 调到不存在的方法 | 校验 caps 依赖；宿主按 caps 构造包装器；契约测试 |
| 连接字段泄露秘密 | 凭据落盘/日志泄露 | Secrets 独立 map + Vault；日志脱敏；分享排除 |
| 记录/资源过大 | UI 卡死、协议超限 | 页上限 + body 上限 + 宿主二次裁剪 + 游标 |
| 游标失效 | 翻页中断 | `stale_cursor` 明确错误；UI 回第一页 |
| 插件崩溃 | 标签白屏 | 宿主重连/报错，错误进标签内；不影响主进程 |
| 第三方插件任意图标 | XSS/解析风险 | 只接受内联 path 数据；不读包内 SVG |
| 每个产品仍需定制 | 复杂度反弹 | phase1 只允许“资源 + 记录 + 文档查询”三类通用面；产品差异放插件 |
| 只读范围不够 | 用户需要写入 | 第二阶段协议预留 `CapRecordWrite`；先不承诺 |

## 13. 待确认

1. **第一阶段是否只读**：建议 ES/etcd 只读（浏览 + 查询），写入放第二阶段。
2. **etcd 认证范围**：第一版只做匿名 + 用户名密码；mTLS 客户端证书是否要一起进？
3. **TDengine 是否作为 SQL 插件样板**：若不需要，可用 QuestDB/GreptimeDB 别名替代，M9 缩短。
4. **插件 SDK 位置**：建议先在宿主 module 内提供 `db-g/plugin/sdk`（插件已有 `replace db-g => ../..`），不单独拆 module；等第三方生态需要再拆。
5. **资源搜索语义**：第一阶段由插件实现前缀/子串过滤（`filter` 原样下发），宿主不做统一查询语言；是否接受？
6. **品牌色**：插件只给 `#RRGGBB`，宿主负责亮暗主题下的可读性回退（过亮/过暗时改用主题色）；是否接受？
