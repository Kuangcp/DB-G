# 插件工具（tools）与 string 工具插件 — 设计草案

- 日期：2026-12-23
- 状态：已实现（2026-12-23；插件自带原生 UI，不搬 H5）
- 关联：
  - `docs/superpowers/specs/2026-12-11-plugin-architecture-design.md`
  - `docs/superpowers/specs/2026-12-15-plugin-architecture-v2-design.md`
  - 能力参考：`/home/zk/Documents/site/fetch/string/index.html`
  - 生态参考：`/home/zk/Code/Rust/dbx` 的 `workbench` 贡献点（只借鉴“非数据源插件”的定位）

## 1. 背景与结论

现有插件体系只服务**数据源**：manifest 声明 `kinds`，宿主为每个 kind 创建 `engine.Session`，UI 围绕连接、对象树、控制台与结果网格展开。插件的能力位、协议、生命周期都绑在“一个连接一个会话”上。

目标是把插件生态扩到**非数据源功能**，第一个落地功能是 `string`：把参考 HTML 的能力（输入文本 → 去重/排序/引号/JOIN → 输出）做成一个**与控制台标签平级的临时标签**。它不连数据库、不建会话、不落盘。

结论：

1. **manifest v3 增加 `tools[]`**，允许“没有 kinds、只有 tools”的插件；宿主接受 v2 与 v3。
2. **协议仍是 v2**，新增可选方法 `tool.run`。新增方法向后兼容，不打断现有插件；老宿主不认识 v3 manifest，会直接跳过工具插件，不会半加载。
3. **插件自带原生 UI**：插件在 manifest 里用**声明式 UI 树**描述界面与动作绑定，宿主用 mygo 原生控件渲染。宿主只提供标签容器与基础控件，不硬编码 string 的布局、选项或交互。
   - 这是“可安装 sidecar 插件 + mygo 原生 UI”的最小可行路径：sidecar 进程无法跨进程调用宿主的 mygo；若让插件直接写 mygo 代码，只能做成编译进宿主的进程内插件，不能从插件中心安装。
   - 不采用 H5/WebView：既要嵌入 WebView，又违背“原生 UI”。
4. **工具标签是临时标签**（`tabTool`），与表视图/监控/DB 标签同一套激活、关闭、分组机制；一个 `(pluginID, toolID)` 只有一个标签。
5. **string 插件放在 `plugins/string/`**，独立 Go module，复用 `plugin/sdk`；只实现 `tool.run`，UI/交互全部由 manifest 的 UI 树声明。

### 方案对比

| 方案 | 插件定义 UI | 可从插件中心安装 | 代价 |
|---|---|---|---|
| 进程内 Go UI 插件 | 直接写 mygo | 否（编译进宿主） | 每加一个插件都要重编宿主 |
| **声明式原生 UI 树（本方案）** | 声明控件树 + 动作绑定 | 是 | 宿主维护一组基础控件与校验 |
| WebView/H5 | 插件自带 HTML | 是 | 需要嵌入式 WebView，非 mygo 原生 |

## 2. 范围

| 做 | 不做 |
|---|---|
| manifest v3 `tools[]` 与 UI 树校验 | 插件自带 HTML/JS、嵌入式 WebView |
| `tool.run` 无状态 RPC + 值回写 | 工具会话、跨标签共享状态、后台任务 |
| 基础原生控件：布局/文本/编辑器/开关/分段选择/按钮 | 任意样式（颜色/字体/动画）、自定义绘制 |
| 工具临时标签 + 插件自带 UI | 输入输出落盘、历史、缓存 |
| 插件中心与顶部“工具”菜单打开 | 工具市场分类、工具权限体系 |
| string 插件（去重/排序/引号/JOIN） | MCP/AI 调用工具（后续阶段） |

## 3. 架构

```mermaid
flowchart LR
  subgraph Host["db-g 宿主"]
    UI["ui.toolTab<br/>标签容器 + 原生 UI 树渲染"]
    TREE["toolui<br/>UI 树 DTO + 校验（纯叶层）"]
    SVC["app.PluginService<br/>Tools() / RunTool()"]
    MGR["plugin.Manager<br/>tools 索引 + 进程复用"]
    PROTO["plugin/protocol<br/>tool.run"]
    UI --> TREE
    UI --> SVC --> MGR --> PROTO
  end
  subgraph Plugin["string sidecar"]
    SDK["plugin/sdk<br/>Serve + ToolRunner"]
    IMPL["字符串变换实现"]
    IMPL --> SDK
  end
  PROTO <-->|"JSONL JSON-RPC v2"| SDK
```

关键点：

- 工具**没有连接**，因此没有 `engine.Profile`、没有 `engine.Session`、没有 `Caps`。进程按插件复用，每次 `tool.run` 借一次进程引用（空闲超时逻辑与现有 `acquire/release` 一致）。
- UI 树来自已安装 manifest；宿主安装时校验，运行时只渲染合法树。宿主只允许调用 UI 里声明过的 `action`，不把任意方法名透传给插件。
- 新增纯叶包 `toolui/` 放 UI 树 DTO 与校验，依赖标准库 + `engine`（复用 `IconSpec`）。`plugin`、`app`、`ui` 都依赖它，避免 `ui -> plugin` 的越层。
- 实现时同步更新 `AGENTS.md` 的分层表：`toolui/` 为纯叶层。

## 4. Manifest v3

### 4.1 版本与结构

`plugin.ManifestVersion` 从 2 升到 3；`Validate` 接受 2 与 3（`MinManifestVersion = 2`）。

```go
type Manifest struct {
    ManifestVersion int
    // ...现有字段
    Kinds []KindSpec `json:"kinds,omitempty"`
    Tools []toolui.Tool `json:"tools,omitempty"`
}
```

校验规则：

- `manifestVersion` 必须是 2 或 3。
- v2 仍要求至少一个 kind，行为不变。
- v3 要求 `len(kinds)+len(tools) > 0`；可以只有 tools。
- `tools[].id` 在插件内唯一；格式与 kind 相同（小写字母/数字/`.`/`_`/`-`）。
- 每个 tool 必须有非空 `label`（或 `labels`）、非空 `ui`；`ui` 按第 4.3 节校验。
- icon 沿用 `engine.IconSpec`（`viewBox` + `path` + 可选 `stroke`），缺省时 UI 用内置 Lucide 图标。

### 4.2 ToolSpec

```go
package toolui

type Tool struct {
    ID      string            `json:"id"`
    Label   string            `json:"label"`
    Labels  map[string]string `json:"labels,omitempty"` // en/zh-Hans，沿用 ConnField 的约定
    Icon    *engine.IconSpec  `json:"icon,omitempty"`
    TimeoutMS int             `json:"timeoutMs,omitempty"` // 0 = 5000，上限 30000
    AutoRun string            `json:"autoRun,omitempty"`   // 动作 id；空 = 关闭自动运行
    UI      Widget            `json:"ui"`
}
```

没有单独的 `options`/`actions` 列表：**选项就是 UI 里的值控件，动作就是 UI 里的按钮**。这样插件定义的就是完整的界面与交互，宿主不维护第二套声明。

### 4.3 UI 树（v1 基础控件）

```go
type Widget struct {
    Type    string            `json:"type"`
    ID      string            `json:"id,omitempty"`     // 值控件的 id，必须全树唯一
    Text    string            `json:"text,omitempty"`   // text 的静态文本
    Label   string            `json:"label,omitempty"`  // toggle/segmented/button 的文案
    Labels  map[string]string `json:"labels,omitempty"` // text/按钮/开关的本地化覆盖
    Children []Widget         `json:"children,omitempty"`

    // 布局
    Grow    float32 `json:"grow,omitempty"`
    Width   float32 `json:"width,omitempty"`
    Height  float32 `json:"height,omitempty"`
    Gap     float32 `json:"gap,omitempty"`
    Padding float32 `json:"padding,omitempty"`
    Align   string  `json:"align,omitempty"` // start/center/end

    // 值控件
    Default     any    `json:"default,omitempty"` // editor: string；toggle: bool；segmented: string
    Placeholder string `json:"placeholder,omitempty"`
    ReadOnly    bool   `json:"readOnly,omitempty"`
    NoLineNumbers bool `json:"noLineNumbers,omitempty"`
    SoftWrap    bool   `json:"softWrap,omitempty"`
    Choices     []Choice `json:"choices,omitempty"` // segmented

    // 按钮
    Action  string `json:"action,omitempty"`  // 调 tool.run 的动作 id
    Host    string `json:"host,omitempty"`    // copy / reset
    Source  string `json:"source,omitempty"`  // copy 的来源控件 id
    Primary bool   `json:"primary,omitempty"`
    Muted   bool   `json:"muted,omitempty"`   // text 弱化
}

type Choice struct {
    Value  string            `json:"value"`
    Label  string            `json:"label"`
    Labels map[string]string `json:"labels,omitempty"`
}
```

控件类型与必填/约束：

| type | 作用 | 约束 |
|---|---|---|
| `column` / `row` | 纵向/横向布局 | `children` 非空；可有 gap/padding/grow/width/height/align |
| `text` | 静态文字 | `text` 或 `labels` 至少一个；可 muted |
| `spacer` | 弹性空白 | 无字段 |
| `divider` | 分隔线 | 无字段 |
| `editor` | 多行编辑器 | `id` 必填；`default` 为 string；可选 readOnly/softWrap/noLineNumbers/placeholder |
| `toggle` | 开关 | `id` 必填；`label`；`default` 为 bool |
| `segmented` | 分段单选 | `id` 必填；`choices` 非空；`default` 必须命中某个 value |
| `button` | 动作/宿主动作 | `label`；`action` 与 `host` 恰好一个；host ∈ {copy, reset}；copy 必须有 `source` 且指向 editor |

校验：

- 根类型必须是 `column` 或 `row`。
- 最大深度 8、最多 200 个控件；超过直接拒绝插件。
- 值控件 id 全树唯一；非值控件的 id 必须为空（避免误收集）。
- `action` 非空；`autoRun` 若设置，必须匹配某个按钮的 `action`（防拼写错误）。
- 尺寸/grow 不得为负；`align` ∈ {start, center, end}。
- 不传颜色、字体、动画；主题、字号、间距由宿主统一，避免每个插件一套视觉。

### 4.4 string 的 manifest 示例

```json
{
  "manifestVersion": 3,
  "id": "io.db-g.string",
  "name": "String",
  "version": "0.1.0",
  "protocol": 2,
  "engines": { "db-g": ">=1.0.0" },
  "entrypoint": "bin/db-g-plugin-string",
  "tools": [
    {
      "id": "string",
      "label": "String",
      "labels": { "zh-Hans": "字符串" },
      "autoRun": "convert",
      "ui": {
        "type": "column",
        "gap": 6,
        "children": [
          {
            "type": "row",
            "gap": 6,
            "children": [
              { "type": "text", "text": "Type or paste text, then convert.", "labels": { "zh-Hans": "输入或粘贴文本后转换" }, "muted": true },
              { "type": "spacer" },
              { "type": "button", "host": "copy", "source": "output", "label": "Copy", "labels": { "zh-Hans": "复制" } },
              { "type": "button", "host": "reset", "label": "Reset", "labels": { "zh-Hans": "重置" } }
            ]
          },
          {
            "type": "row",
            "gap": 8,
            "grow": 1,
            "children": [
              { "type": "editor", "id": "input", "grow": 1, "softWrap": true, "placeholder": "One value per line" },
              {
                "type": "column",
                "width": 160,
                "gap": 6,
                "children": [
                  { "type": "toggle", "id": "dedupe", "label": "Dedupe", "labels": { "zh-Hans": "去重" } },
                  { "type": "toggle", "id": "sort", "label": "Sort", "labels": { "zh-Hans": "排序" } },
                  {
                    "type": "segmented", "id": "quote", "label": "Quotes", "labels": { "zh-Hans": "引号" }, "default": "none",
                    "choices": [
                      { "value": "none", "label": "None", "labels": { "zh-Hans": "无" } },
                      { "value": "single", "label": "Single", "labels": { "zh-Hans": "单引号" } },
                      { "value": "double", "label": "Double", "labels": { "zh-Hans": "双引号" } }
                    ]
                  },
                  { "type": "toggle", "id": "join", "label": "JOIN", "labels": { "zh-Hans": "JOIN" } },
                  { "type": "spacer" },
                  { "type": "button", "action": "convert", "label": "Convert", "labels": { "zh-Hans": "转换" }, "primary": true }
                ]
              },
              { "type": "editor", "id": "output", "grow": 1, "readOnly": true, "softWrap": true, "placeholder": "Result" }
            ]
          }
        ]
      }
    }
  ]
}
```

> `placeholder` 暂不本地化；输入/输出的说明由相邻 `text` 控件表达。最终 manifest 以校验器为准。

## 5. 协议：`tool.run`

协议版本保持 2，新增常量与 DTO：

```go
const MethodToolRun = "tool.run"

type ToolRunParams struct {
    ToolID    string         `json:"toolId"`
    ActionID  string         `json:"actionId"`
    Values    map[string]any `json:"values,omitempty"`
    TimeoutMS int64          `json:"timeoutMs,omitempty"`
}

type ToolRunResult struct {
    Values map[string]any `json:"values,omitempty"`
}
```

- `Values` 是当前 UI 树里所有值控件的快照：editor → `string`，toggle → `bool`，segmented → `string`。宿主每次调用都发全量，插件不依赖上一次调用。
- 返回值里的 `Values` 按控件 id 回写。宿主校验类型：editor 只接受 string，toggle 只接受 bool，segmented 只接受命中 choices 的 string；不匹配/未知 id 记 debug 并忽略。
- 请求是**无状态**的：同一次调用自带全部输入与选项；插件不得依赖上一次调用。
- 错误用 JSON-RPC `RPCError`：`invalid`（参数/动作不存在）、`plugin_error`（变换失败）、`plugin_crashed`。错误消息原样展示（不二次包装），由插件作者负责可读性。
- 取消：宿主 `process.call` 已按 JSON-RPC id 发 `cancel`；SDK 把 ctx 传给 `ToolRunner`，长循环应检查 `ctx.Err()`。
- 限额（宿主侧）：
  - 编辑器内容总和最大 8 MiB，超出直接拒绝，不启动进程；
  - 回写值总和最大 8 MiB，超出返回 `plugin_error`，不做静默截断（避免截断 UTF-8）；
  - 超时取 `Tool.TimeoutMS`（默认 5s，上限 30s）；超时映射为 `engine` 的超时类错误。

## 6. 宿主 API

### 6.1 `plugin.Manager`

```go
type ToolRef struct {
    PluginID   string
    PluginName string
    Version    string
    Tool       toolui.Tool
}

func (m *Manager) Tools() []ToolRef
func (m *Manager) RunTool(ctx context.Context, pluginID, toolID string, p protocol.ToolRunParams) (*protocol.ToolRunResult, error)
```

实现要点：

- `SetManifests` 增加 `byPlugin map[string]Manifest` 与 `byTool map[string]toolEntry`（键 `pluginID + "/" + toolID`），与现有 `byKind` 同一把锁。
- `RunTool` 先查 `byTool`，校验 `ActionID` 是 UI 里出现过的动作，再 `acquire` 进程、`process.call("tool.run")`、`release`。不需要 session id。
- 进程崩溃/超时/未知工具都映射为 `engine.UserError`，UI 用 toast + 页内状态展示；不写顶栏错误。
- `StopPlugin` 与 `reload` 已有逻辑不变；升级/卸载后由 UI 关闭对应工具标签。

### 6.2 `app.PluginService`

```go
type PluginTool struct {
    PluginID, PluginName, Version string
    Tool toolui.Tool
}

func (s *PluginService) Tools() []PluginTool
func (s *PluginService) RunTool(ctx context.Context, pluginID, toolID, actionID string, values map[string]any) (map[string]any, error)
```

`PluginInfo` 增加 `Tools []string`，插件中心显示工具 id。

> `app` 已允许依赖 `plugin`；UI 只通过 `PluginService` 取 `toolui.Tool` 并调用，不 import `plugin`。

## 7. SDK

`plugin/sdk` 的 `Handler` 仍要求 `Open`。新增可选接口：

```go
// ToolRunner 让只贡献工具、不提供数据库会话的插件复用同一个 Serve。
type ToolRunner interface {
    RunTool(ctx context.Context, p protocol.ToolRunParams) (*protocol.ToolRunResult, error)
}
```

`dispatch` 增加 `case protocol.MethodToolRun`：类型断言 `s.h.(ToolRunner)`，没有就返回 `unsupported`。工具插件可以：

```go
type ToolPlugin struct {
    Info
    Run func(ctx context.Context, p protocol.ToolRunParams) (*protocol.ToolRunResult, error)
}

func (t *ToolPlugin) Plugin() Info { return t.Info }
func (t *ToolPlugin) Open(context.Context, protocol.Profile) (Session, error) {
    return nil, errors.New("plugin provides no sessions")
}
func (t *ToolPlugin) RunTool(ctx context.Context, p protocol.ToolRunParams) (*protocol.ToolRunResult, error) {
    return t.Run(ctx, p)
}
```

SDK 提供取值助手，避免每个插件写类型断言：

```go
func StringValue(values map[string]any, id string) string
func BoolValue(values map[string]any, id string) bool
```

`HelloResult` 可加可选 `Tools []string`（仅诊断用；宿主不从握手结果驱动 UI，以 manifest 为准）。

## 8. UI：工具标签与原生渲染

### 8.1 标签模型

`ui/tabs_model.go`：

- `tabKind` 增加 `tabTool`（放在 `tabMonitor` 之后、`tabGroupHeader` 之前）。
- `tempTab` 已经只要求 `tempID()/tempConnID()`；工具标签 `tempConnID()` 返回 `""`。
- 标签键：`"t:" + toolTabKey(pluginID, toolID)`；`toolTabKey = pluginID + "/" + toolID`。
- 标签行新增字段 `Icon *engine.IconSpec`（指针可比较，保持 `tabStripItem` 的值可比较性），用于插件图标；为空时用内置 Lucide 图标。
- `collectTabItems` 处理 `*toolTab`：标题取本地化后的 tool label，Tooltip 显示插件名 + 版本。
- 分组：工具标签没有 `ConnID`。`tabItemGroup` 对空 connID 统一进 `tool` 组，标题用 `locales.ToolsGroup()`（“工具”/“Tools”）；不分组时正常平铺。
- `activeTabReveal` / `closeTab` / 标签行点击/右键菜单补 `tabTool` 分支。

### 8.2 打开与关闭

- 唯一键 `(pluginID, toolID)`；重复打开只激活已有标签。
- 打开入口：
  - 顶部“工具”菜单：列出所有已安装工具，点击打开；
  - 设置 → 插件中心：已安装插件下列出工具，带“打开”按钮。
- 关闭标签即丢弃输入/输出（内存态随标签消失）。
- 卸载/切换版本/升级插件时 `closeToolsOf(pluginID)`，与 `closeViewersOf` 同思路。
- 不写 `connections.json`、不写 `consoles/`、不写 `results.json`；重启即无此标签。
- 打开标签不启动插件进程；第一次动作才启动（懒加载）。

### 8.3 原生 UI 树渲染（`ui/toolview.go`）

宿主把 `toolui.Widget` 映射到 mygo 控件：

| Widget | mygo |
|---|---|
| `column` / `row` | `ui.Column()` / `ui.Row()` + `style.Gap/Padding/Grow/Width/Height/Align` |
| `text` | `ui.Text()` + `TextMuted`（muted） |
| `spacer` | `ui.Spacer()` |
| `divider` | `ui.Divider()` |
| `editor` | `myeditor.View(state)`；`ReadOnly` / `SoftWrap` / `NoLineNumbers` / placeholder |
| `toggle` | `ui.Switch(signal, label)` |
| `segmented` | `ui.Segmented(signal, labels...)` |
| `button` | `ui.Button(label)`；primary 用 accent；host 动作直接处理 |

标签页整体：

```text
┌ 工具标签内容 ────────────────────────────────────────────┐
│ [插件 UI 树：说明 / 复制 / 重置]                          │
│ [输入编辑器] [选项列：开关/分段/转换] [输出编辑器]         │
│ [状态行：运行中/错误]                                     │
└──────────────────────────────────────────────────────────┘
```

- 值状态：`toolTab.values map[string]any`，打开时按 `default` 初始化；editor 的正文以 buffer 为准，调用时读取 `Buffer.String()`。
- 编辑器状态：`toolTab.editors map[string]*myeditor.State`，标签存续期间复用，切标签不重建。
- 开关/分段：每个控件一个 `*ui.Signal[bool]` / `*ui.Signal[int]`，回调更新 `values` 并触发自动运行。
- 按钮：
  - `action`：收集当前 `values`，后台调用 `RunTool`；结果回写 → `tabs.TempVersion` bump。
  - `host: copy`：把 `source` 编辑器正文写入剪贴板 + toast。
  - `host: reset`：所有值控件回到 `default`，编辑器清空到 `default`（string 即清空）；bump。
- 运行态：动作按钮禁用 + 状态行 spinner；错误单行 + Tooltip 全文。
- 线程：`RunTool` 走 `runBackground`（headless 测试同步）；结果回投 UI 线程；`seq` 丢弃过期结果。
- 自动运行：`Tool.AutoRun` 非空时，值控件变化后 250ms 防抖，调用该动作；程序化回写不触发。连续输入时合并请求，旧结果按 `seq` 丢弃。
- 快捷键：工具页激活时 `Ctrl+Enter` 执行 primary action，`Ctrl+Shift+C` 复制 `output`（新增 keymap 动作，作用域覆盖工具页编辑器）；不抢控制台的执行快捷键。
- 可访问性：编辑器/开关/分段/按钮都设置 `Label`，取本地化后的文案。

### 8.4 与现有 UI 的冲突点

- `consoleContent` 的 `tempMode` 要包含 `activeToolTab() != nil`，否则控制台编辑器会盖在工具页上。
- 标题栏/状态栏里依赖 `activeConnID()` 的控件在工具页要隐藏（`tempActive()` 已覆盖大部分）。
- `grid`/结果区快捷键在工具页不生效；`Ctrl+Enter` 走工具动作，不能被执行 SQL 的快捷键抢走。
- 工具标签不参与“新建控制台”按钮的连接上下文判断。

## 9. string 插件

### 9.1 目录

```text
plugins/string/
├── go.mod          # module db-g/plugins/string；replace db-g => ../..
├── main.go         # sdk.ToolPlugin + 字符串变换
├── main_test.go    # 变换语义
├── manifest.json   # 见 4.4
└── README.md
```

与 `plugins/duckdb` 一致：独立 module，宿主 `go.mod` 不携带任何依赖；插件只依赖标准库 + `db-g/plugin/sdk` + `db-g/plugin/protocol`。

### 9.2 变换语义（能力对齐参考 HTML）

输入按 `\n` 拆行，先 `TrimSuffix(line, "\r")` 兼容 Windows 文本：

1. 丢弃空行（参考实现 `filter(v => v.length > 0)`）。
2. `dedupe`：按首次出现去重（保留顺序）。
3. `sort`：对当前行数组做字典序排序（Go `sort.Strings`）。
4. `quote`：`single` → 每行包 `'`；`double` → 每行包 `"`。
5. `join`：用 `,` 连接；否则用 `\n`。
6. 输出末尾不补换行（与参考一致）。

动作 `convert` 做完上述全部。后续可加 `trim`、`upper`、`lower`、`escape` 等动作，不需要改协议；在 UI 里加按钮即可。

### 9.3 交互优化（相对参考 HTML）

- **输入即转换**：`autoRun: "convert"` + 250ms 防抖，不用每次点“转换”；按钮保留，便于显式重跑。
- **引号用分段控件**：无/单引号/双引号一次点击，不用展开下拉。
- **去重/排序/JOIN 用开关**：紧凑竖排，状态一眼可见。
- **复制/重置**：复制输出一键；重置恢复所有默认值。
- **保留编辑器体验**：行号、软换行、选中复制；不搬 CodeMirror 的 localStorage、主题、iframe 尺寸刷新等 H5 细节。
- 不做输入缓存：关闭标签即丢，符合“不需要存储”。

### 9.4 构建与安装

照 `plugins/duckdb` 的 Makefile 模式增加：

```make
STRING_PLUGIN_DIR := plugins/string
STRING_PLUGIN_OUT ?= dist/plugins/string/$(STRING_PLUGIN_VERSION)
string-plugin:
	CGO_ENABLED=0 $(GO) -C $(STRING_PLUGIN_DIR) build -trimpath -o ../$(STRING_PLUGIN_OUT)/bin/db-g-plugin-string .
string-plugin-package: string-plugin
	CGO_ENABLED=0 $(GO) run ./tools/pluginpack ...
string-plugin-install: string-plugin
	# 复制 manifest + 二进制到 <config>/plugins/io.db-g.string/<version>/，写 active.json
```

`PLUGIN_DIRS` 加入 `plugins/string`；CI 的插件构建/静态检查覆盖它（具体命令在实现时按现有 duckdb 目标对齐）。Windows 产物用 `.exe`。

## 10. 兼容性、安全与限制

- **v2 插件不受影响**：manifest v2 仍合法；协议版本不变；`plugin/sdk` 新增接口是可选的。
- **老宿主遇到 v3 工具插件**：`manifestVersion` 不认识 → Validate 失败 → 只记 warning 并跳过；不会出现“装上了但打不开”的半状态。插件目录应把 `engines.db-g` 设到包含本功能的版本。
- **工具不是权限边界**：插件本来就能拿到连接凭据；工具只拿到用户显式输入的文本。不需要新增 permission。仍在插件中心展示来源/版本/路径。
- **资源上限**：编辑器内容回写 8 MiB、超时 30s、输出不静默截断；异常输出不会进入日志正文（只记大小/耗时）。
- **UI 树校验在安装时**：非法控件/超深/超多/重复 id 直接拒绝插件；运行时渲染仍按防御式处理未知类型（跳过一个子树并记 warning）。
- **无持久化**：输入/输出只在标签生命周期内存在；关闭/重启丢失是设计目标。
- **未来扩展**：`tool.run` 的 Values 模型可以加控件类型而不破坏现有插件；运行时 UI 更新（隐藏/显示、改文案）可后续加 `ui` patch；插件自带 H5 需要另立 WebView 宿主设计，不在本方案内。

## 11. 测试

- `toolui`：合法树；未知控件；超深/超多；重复 id；segmented 缺 choices；button 同时给 action/host；copy 缺 source；autoRun 不匹配按钮。
- `plugin/manifest_test.go`：v3 tools-only 合法；v2 仍合法；v3 既无 kind 也无 tool 报错；工具 id 重复报错。
- `plugin/protocol/protocol_test.go`：`tool.run` 参数/结果 JSON 往返；values 的 bool/string 编码。
- `plugin/host_test.go`：用现有 fake sidecar 增加 `tool.run`，断言 `Manager.Tools()`、`RunTool` 成功/未知工具/超时/回写超限；进程复用与 idle 释放。
- `plugin/sdk/sdk_test.go`：`ToolRunner` 分发；未实现时 `unsupported`；cancel 能中断。
- `app/pluginservice_test.go`：`Tools()` 透出 manifest 工具；`RunTool` 透传。
- `ui` headless：
  - 从顶部“工具”菜单/插件中心打开 string 工具 → 出现 `tabTool`，标题正确；
  - UI 树渲染出输入/输出编辑器、开关、分段、按钮；
  - 输入 + 勾选去重/排序/引号/JOIN → 转换 → 输出断言；
  - 自动运行：连续输入只发一次（fake RunTool 计数），旧结果不会覆盖新结果；
  - 复制写剪贴板；重置清空；
  - 重复打开只激活；关闭后标签消失；
  - 卸载插件关闭标签；
  - 分组模式下列在“工具”组，不出现“未知”。
- `plugins/string/main_test.go`：去重/排序/引号/JOIN/空行/CRLF 语义；空输入返回空。
- 本地验证：`make test`；涉及 UI 的用 `ui.NewTester`；发布前 `make ci`。不跑 GUI 实例。

## 12. 已确认与实现顺序

已确认（2026-12-23）：

- 插件自带原生 UI（声明式 UI 树），不搬 H5；宿主只提供容器与基础控件。
- 通用 `tools[] + tool.run`，不做 string 专用协议。
- 入口：插件中心 + 顶部“工具”菜单。
- 不落盘，关闭标签即丢。
- 下一步：按本草案实现。

实现顺序：

1. `toolui/`：DTO + 校验 + 测试。
2. `plugin/protocol`：`tool.run` DTO；`plugin/sdk`：`ToolRunner` + 取值助手。
3. `plugin/manifest`：v3、tools 校验、tools 索引；`Manager.Tools/RunTool`。
4. `app.PluginService`：`Tools/RunTool`、`PluginInfo.Tools`。
5. `ui`：`toolTab`、UI 树渲染、顶部“工具”菜单、插件中心打开、快捷键、headless 测试。
6. `plugins/string`：manifest + `tool.run` 实现 + 单测 + Makefile/打包。
7. 文档：`Readme.md` 功能概览、`Guide.md` 插件章节、`AGENTS.md` 分层表（`toolui/`）与插件约定、`TODO.md` 划项。
8. 验证：`make test`；涉及 UI 的 headless 用例；最后 `make ci`（发布前再加 `make race-check`）。
