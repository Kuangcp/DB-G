# ui 大文件拆分与响应式架构评估

- 日期：2026-12-08
- 基线：`mygo-v1` @ `ac95264`，mygo `v1.0.0-beta.6`（本地 `/home/kcp/Code/Go/mygo` 为 `beta.7+2`）
- 关联：`docs/superpowers/specs/2026-12-07-mygo-1.0-migration-design.md`、
  `docs/design/2026-12-07-mygo-1.0-signal-inventory.md`、
  `docs/design/2026-12-08-mygo-1.0-migration-summary.md`
- 性质：只做评估，没有改代码

## 1. 结论

1. **四个文件都该拆，但拆的依据是职责，不是行数。**
   `objecttree.go`、`result.go` 最该拆；`sidebar.go` 次之；`root.go` 的拆分必须和
   “root 权责下沉”一起做，否则只是把 1200 行换成四个互相调用的 300 行。
2. **应该做 signals 调整，但不是第三次迁移。**
   当前代码已经完成 1.0 的“视图只构建一次 + `Dynamic` 驱动”，但粒度仍停留在
   “一个版本信号重建一整块区域”，本质是**立即模式的补丁**。下一步是把粗粒度 bump
   换成 1.0 的细粒度原语：`Signal` 绑定、`Show`/`For`/`ForStore`、`Store`、
   `Selector`/`Set`、`Async`。
3. **性能不是驱动因素。** 迁移验收已达标（10 万行 p99 输入 ~2ms、滚动 ~0.5ms）。
   下一阶段的收益是**状态所有权清晰、减少 `Dynamic` 重建导致的焦点/滚动/IME 丢失、
   让 236 处 bump 不再需要人工记忆**。
4. 推荐顺序：**先纯文件拆分（零行为变化）→ 再树模型与渲染期副作用治理 → 标签 bump
   收敛 → 结果区去重 → 表单信号化（可选）**。总量约 20–30 人日，可按切片停在任何一步。

## 2. 现状测量

### 2.1 四个文件

| 文件 | 行数 | `*root` 方法 | 最大函数 | 主要职责（行号） |
|---|---:|---:|---|---|
| `ui/result.go` | 1841 | 42 | `gridControls` 197 | 结果面板/工具条、单元格查看器、网格、分页、行数、导出 |
| `ui/sidebar.go` | 1818 | 47 | `connModal` 229 | 侧栏树、拖拽、连接行、连接弹窗、类型元数据、文件夹弹窗 |
| `ui/objecttree.go` | 1562 | 40 | `objectLeaves` 177 | 对象类型元数据、树数据加载、表详情、对象行、预览/DDL/跳转定义 |
| `ui/root.go` | 1272 | 60 | `newRoot` 135 | 构造、版本信号、控制台运行态、编辑缓冲、生命周期、视图组合 |

合计 6,493 行，占 `ui/` 生产代码（32,838 行）的 **19.8%**；四个文件承担 189 个
`*root` 方法，占全部 877 个的 **21.5%**。

### 2.2 响应式使用情况（生产代码，不含测试）

| 指标 | 数值 | 说明 |
|---|---:|---|
| `ui.Signal`/`Set`/`Store` 字段 | 48 | 集中在 `root` 与少量组件 |
| `ui.Dynamic` | 39 | 其中 `root.go` 6、`titlebar.go` 5、`sidebar.go` 4、`result.go` 4 |
| `a.bumpXxx()` 调用 | 236 | `bumpTabs` 101、`bumpResult` 39、`bumpSettings` 24 |
| `ptrSignal` 桥接 | 111 | 普通字段 ↔ 控件信号 |
| `ui.Store` / `ForStore` / `For` | 0 | 1.0 的集合原语完全未用 |
| `ui.Selector` / `ui.Async` | 0 | 选择与异步仍手写 seq/cancel |
| `ui.Tree` / `VirtualColumns` | 0 | 树仍是自建行窗口化 |
| `ui.Watch`/`Effect` | 20 | 少量同步副作用 |

结论：**生命周期已经进入 1.0，数据流仍是 0.x 的“区域失效 + 重建”**。1.0 文档推荐的
“信号在绑定里读、集合用 `Store`/`ForStore`、条件用 `Show`、身份切换用 `DynamicOn`”
只落地了最后一项（`resultGridHost` 一处）。

## 3. 逐文件评估

### 3.1 `root.go`（1272）

职责簇：

| 行号 | 职责 | 行数 |
|---|---|---:|
| 21–104 | `root` 结构：14 个版本信号 + 领域/UI 混合字段 | 84 |
| 106–352 | `newRoot`/`newRootWithStore`/`restoreSession` | 247 |
| 353–640 | 控制台运行态：`runtime`/`newConsole`/`activateConsole`/`formatActive` | 288 |
| 641–860 | 编辑缓冲：`flushActive`/`syncActiveBuffer`/`insertSQLAtCaret` | 219 |
| 860–963 | `Attach`、panic 兜底、`safeUpdate` | 104 |
| 964–1272 | 视图组合：`drawShell`/`mainPane`/`consoleContent`/`editorResultsArea` | 309 |

问题不在长度，而在 **`root` 同时是应用模型、控制器和视图入口**：

- 14 个 `*Version` 信号是“区域失效令牌”，调用方必须知道“改哪个字段要 bump 哪个信号”；
  最典型的是 `bumpTabs` 被 101 处调用，从“改标签标题”到“工作区切换”全用它。
- 普通 UI 字段（`resultsHidden`、`resultsMaximized`、`sidebarHidden`、`selConn`/`selObj`、
  `cmdHistory*`、`consoleErr`）仍在视图体里被直接读；它们的变化靠调用方手动 bump。
- `Attach`、面板、运行态、编辑缓冲混在一起，测试只能整包 `newConsoleRoot`。

拆分建议（同包，仅文件级）：

| 新文件 | 内容 | 预估行数 |
|---|---|---:|
| `root.go` | 结构、构造、`Attach`、panic、`safeUpdate` | ~430 |
| `root_view.go` | `view`/`drawOverlays`/`drawShell`/`mainPane`/`consoleShell`/`tabPanelLayout`/`editorResultsArea` | ~310 |
| `root_console.go` | `consoleMgr`/`newConsole`/`runtime*`/`activateConsole`/`flushActive`/`syncActiveBuffer` | ~390 |
| `root_bump.go` | 全部 `bump*`（第二阶段应大幅缩小） | ~110 |

### 3.2 `sidebar.go`（1818）

职责簇：

| 行号 | 职责 | 行数 |
|---|---|---:|
| 19–266 | 侧栏外壳、连接树索引、搜索过滤 | 248 |
| 267–440 | 行原语、拖拽落点、命中测试 | 174 |
| 441–599 | 拖拽落地、文件夹行、展开 | 159 |
| 600–840 | 连接行、编辑/复制、控制台区 | 241 |
| 841–1274 | 连接弹窗、TLS、密码、类型行、类型元数据 | 434 |
| 1275–1624 | 删除弹窗、URL 解析、协议/端口、保存、路径浏览 | 350 |
| 1625–1818 | 文件夹弹窗 | 194 |

具体问题：

- `connModal` 单函数 229 行，表单行、标签色、TLS、测试连接、按钮全在一个闭包里。
- 类型元数据（`connKindMetas`/`mergeKindMeta`/`kindMeta`）、协议（`connProto*`）、
  URL 解析（`applyConnURL`）、端口默认值（`defaultPort`）是**纯逻辑**，却和视图混在一起；
  其中 `connFormProfile` 已经承担校验，可视为 `app` 级逻辑候选。
- 展开状态是 `map[string]*bool` 加 `treeGroupRow(label string, open *bool, ...)` 直接
  `*open = !*open`（`sidebar.go:309-315`），属于 0.x 指针模型；1.0 应对应 `*ui.Set[string]`。

拆分建议：

| 新文件 | 内容 |
|---|---|
| `sidebar.go` | 外壳、索引、搜索、连接/控制台行 |
| `sidebar_tree.go` | 行原语、拖拽、文件夹行、展开 |
| `conn_form.go` | 连接弹窗、TLS、密码、删除确认、保存 |
| `conn_meta.go` | 类型元数据、协议/端口、URL 解析、`paramsPlaceholder` |
| `folder_modal.go` | 文件夹新建/重命名/移动 |

### 3.3 `objecttree.go`（1562）

职责簇：

| 行号 | 职责 | 行数 |
|---|---|---:|
| 43–130 | 对象类型定义、键规则、展开指针 | 88 |
| 131–554 | 加载：重载、展开、计数、分页、schema | 424 |
| 555–755 | 行渲染辅助、图标、表详情规格 | 201 |
| 756–1056 | 表详情加载、分组、叶子 | 301 |
| 1057–1236 | `objectLeaves` 渲染 | 180 |
| 1237–1562 | 预览、插入 SQL、DDL、跳转定义 | 326 |

**这是最需要按“模型/加载 vs 渲染”拆的文件，而且不只是文件问题**：

- 视图构建路径直接触发 I/O 与状态写入：
  - `kindGroups` 在渲染时调用 `ensureObjectPage`（`objecttree.go:1042`）；
  - `objectGroups`/`schemaTree` 在渲染时调用 `ensureObjectCounts`（`:485`、`:545`）；
  - `tableGroups` 在渲染时调用 `ensureTableDetail`（`:832`）；
  - `objectLeaves` 在渲染时调用 `ensureIndexMeta`（`:1114`）。
  这些 `ensure*` 会读会话、起异步、写 `treeState` 并靠 `bumpTabs` 让整棵侧栏重建。
  在 retained 视图里这是反模式：视图不再是纯函数，加载时机依赖“恰好重建”。
- 数据/加载状态全在 `treeState` 的 15 个 map 里，展开状态是 `map[string]*bool`；
  没有稳定行模型，所以只能用自建 `treeWindow` 做视口窗口化（`sidebar.go:250-262`）。
- DDL/跳转定义（`fetchObjectDDL`、`knownObjects`、`editorWordAt*`）与对象树加载无关，
  只是都挂在 `*root` 上。

拆分建议：

| 新文件 | 内容 |
|---|---|
| `objecttree.go` | 类型定义、图标、分组规格、行渲染 |
| `objecttree_load.go` | `reloadTree`、展开、计数、分页、schema、表详情加载 |
| `objecttree_rows.go` | `kindGroups`、`objectLeaves`、`tableGroups`、`tableGroupLeaves` |
| `objecttree_actions.go` | 预览、插入 SQL、DDL、编辑器词/跳转定义 |

第二阶段应在此基础上把 `objecttree_load.go` 变成“事件驱动的加载器”，渲染只读模型。

### 3.4 `result.go`（1841）

职责簇：

| 行号 | 职责 | 行数 |
|---|---|---:|
| 28–139 | 显示行映射、选区、复制、CSV 块 | 112 |
| 140–385 | 结果面板、信息栏、钉住/停靠、语句页签 | 246 |
| 386–675 | 单元格查看器、尺寸/拖拽 | 290 |
| 676–1150 | 网格控制、`gridTable`、`buildResultTable`、激活 | 475 |
| 1151–1345 | 指针列、单元格文本、列宽/显示宽度 | 195 |
| 1346–1569 | 分页、行数统计、筛选弹窗 | 224 |
| 1570–1841 | 导出弹窗、选择导出、进度 | 272 |

具体问题：

- `gridTable`（129 行）与 `buildResultTable`（111 行）是两条几乎相同的表格构建路径，
  重复了列定义、行号列、新增行、内联编辑、待提交颜色、菜单、选择、`Effect`。
  目前靠“控制台用持久表 + 表视图用 `gridTable`”区分，后续容易改一处漏一处。
- 结果区已经是全项目最接近 1.0 最佳实践的地方：`syncGridTable`（`grid.go:137-192`）
  用 `items *Signal[[]gridRow]` + 稳定行键 + `Gen` 只重建变化行，`resultGridHost`
  用 `DynamicOn(tableSig)` 保住表格节点和横向滚动。**这是其他区域应抄的范式。**
- `resultInfoNow` 仍由 `resultVersion` 整块重建（`result.go:140-150`），但信息栏内容
  可以拆成几个小信号，减少整块重排。

拆分建议：

| 新文件 | 内容 |
|---|---|
| `result.go` | 面板、信息栏、工具条、语句页签 |
| `result_grid.go` | 网格控制、统一后的表格构建、激活/菜单 |
| `result_cell.go` | 选区、复制、单元格查看器、指针列 |
| `result_rows.go` | 单元格文本、列宽、显示宽度 |
| `result_page.go` | 分页、行数、筛选 |
| `result_export.go` | 导出弹窗与进度 |

## 4. 架构评估

### 4.1 当前数据流

```mermaid
flowchart LR
  A["事件 / 异步结果"] --> B["改普通字段"]
  B --> C["手动 bumpXxx()"]
  C --> D["ui.Dynamic 整块销毁重建"]
  D --> E["视图里 ensure* 触发加载"]
  E --> C
```

这是“retained 外壳 + 立即模式内核”。它能跑，且已经用 `DynamicOn(tableSig)` 在结果网格
上局部打破循环，但其余区域仍是闭环。

### 4.2 问题清单（按严重度）

| # | 问题 | 证据 | 影响 |
|---|---|---|---|
| P1 | 视图构建期触发加载/写状态 | `objecttree.go:485,545,832,1042,1114` | 加载时机隐式依赖重建；难以测试；`Dynamic` 重挂丢焦点/滚动 |
| P2 | 粗粒度失效 | 236 处 bump，`bumpTabs` 101 处 | 调用方必须记住失效范围；一处漏 bump 就是陈旧 UI |
| P3 | 普通字段 + 指针 bool | `map[string]*bool`、`treeGroupRow(..., *bool)`、111 处 `ptrSignal` | 状态所有权模糊；测试与视图读同一份可变字段 |
| P4 | `root` 上帝对象 | 877 个方法、4 文件占 189 个 | 导航与复用困难；任何功能都能改任何状态 |
| P5 | 渲染路径重复 | `gridTable` vs `buildResultTable` | 行为漂移风险 |
| P6 | 1.0 集合原语未用 | `Store`/`For`/`ForStore`/`Selector`/`Async` 均为 0 | 每个功能重复手写“失效 + 重建 + 窗口化” |

### 4.3 已经做对的部分

- 视图体只执行一次（`main.go:180` `mygoUI.View(r.View)`），没有 `OnFrame` 轮询。
- 结果网格的持久表 + `items` 信号 + 稳定行键（`grid.go`）是正确的 1.0 写法。
- `signalbridge.go` 明确标注为持久化/测试适配层，不是隐藏的全局状态。
- 迁移文档已经把目标状态写清楚，本报告不需要另立架构。

## 5. 目标模型（mygo 1.0 最佳实践）

### 5.1 三层状态

| 层 | 例子 | 形态 |
|---|---|---|
| 领域数据 | `*app.Console`、`engine.QueryResult`、`ConnStore` | 普通结构体，不进信号 |
| 持久化偏好 | `ThemePrefs`、`AIPrefs`、`ExportPrefs` | 保存时普通值；表单内信号 |
| UI 状态 | 展开、选中、弹窗、过滤、加载、错误、列宽、滚动 | `*Signal` / `*Set` / `*Store` |

原则：**按所有权放信号**。跨标签共享放 `root`；每个控制台/表视图一份跟着对象；
只活在一个组件里的就地 `NewSignal`。不要为了“统一”把所有字段塞进 root 信号。

### 5.2 原语映射

| 当前 | 目标 |
|---|---|
| `bumpTabs()` 101 处 | 标签集合 `*Store[tabsModel]` + `ForStore`；每个标签的标题/运行态用独立信号；活动标签 `*Signal[string]` + `Selector` |
| `bumpConnState()` 10 处 | 树数据 `*Store[treeModel]`；展开 `*Set[string]`；可见行 `NewMemoFunc` |
| `bumpResult()` 39 处 | 结果信息拆成 `err`/`elapsed`/`affected`/`page` 小信号；网格继续走 `items` |
| `bumpSettings()` 24 处 | 设置窗口内表单信号；只在“切换分区”时 `DynamicOn(section)` |
| `map[string]*bool` | `*ui.Set[string]`（`Expanded` 语义） |
| `ptrSignal` 111 处 | 表单字段直接持有信号；保存时 `.Get()` 写回 prefs。持久化 prefs 的桥接可保留为明确适配层 |
| 手写 seq/cancel 异步 | 键变化明确的场景（schema、表详情、DDL）用 `ui.Async`；其余保留现有 `runAsync` |
| 渲染期 `ensure*` | 展开/点击事件里触发；完成写 Store；渲染只读 |

### 5.3 树的目标形态

不直接换 `ui.Tree`：侧栏是异构节点（文件夹、连接、schema 组、对象组、对象、表详情组、
信息行），还带自定义拖拽排序/移入。建议分两步：

1. **先抽模型**：`treeNode{ID, Kind, Parent, Depth, Label, Icon, ...}` + 稳定 ID；
   `treeModel` 放 `Data/Counts/Details/Err/Loading`；可见行由 `NewMemoFunc` 计算。
   视图仍用现有行构建与窗口化，但数据源从 15 个 map 换成 Store/Memo。
2. **再评估 `ui.Tree`**：只有模型稳定、拖拽契约想清楚后再换；否则保持自定义行，
   用 `ui.List` 的虚拟化或现有 `treeWindow` 都可以。

### 5.4 标签的目标形态

`bumpTabs` 现在的语义混合了：增删标签、改标题、改运行状态、切活动标签、重排、
外部文件状态。应拆成：

- `tabsModel` Store：顺序、类型、ID、固定/临时；
- 每个标签的 `title`/`running`/`error` 信号；
- `activeID *Signal[string]`；
- 拖拽重排只写 Store 的 Update，由 `ForStore` 移动行身份；
- 标题栏与标签行只读这些信号，不再整块重建。

## 6. 建议路线图

| 阶段 | 内容 | 预估 | 风险 |
|---|---|---:|---|
| 0 | 四个文件按上表纯拆分（只移动函数，不改逻辑） | 1–2 人日 | 极低；测试不动 |
| 1 | 树：抽 `treeModel` + `treeNode`；展开改 `Set`；`ensure*` 移出渲染路径 | 6–8 人日 | 中；需逐个交互回归 |
| 2 | 标签：Store + 每标签信号 + `ForStore`；`bumpTabs` 从 101 降到个位数 | 4–6 人日 | 中；拖拽/固定标签/外部文件 |
| 3 | 结果：统一 `gridTable`/`buildResultTable`；信息栏拆信号 | 2–3 人日 | 低；已有测试网 |
| 4 | 表单信号化，逐步减少 `ptrSignal`（优先新代码与正在改的弹窗） | 5–8 人日 | 中；测试与持久化 |
| 5 | 可选：监控/Redis 列表用 `Store` + `ReconcileByIndex` | 3–5 人日 | 低 |

阶段 0 建议先做，因为后面每个阶段都会大改这四个文件；先拆能把 diff 控制在单一职责内。
阶段 1、2 可以并行（不同文件），但共享 `root` 字段时需一个集成负责人。

### 验收指标

| 指标 | 现在 | 目标 |
|---|---:|---:|
| 生产代码 `a.bumpXxx()` | 236 | < 80 |
| `ui.Dynamic` | 39 | ≤ 20 |
| `ptrSignal` | 111 | ≤ 40（仅持久化表单适配） |
| `Store`/`ForStore` 使用 | 0 | 树、标签至少两处 |
| 渲染期 `ensure*` 调用 | 5 处 | 0 |
| `make ci` / `make test` / `make perf` | 全绿 | 保持全绿 |
| 开发模式 `Tester.Untracked`/`StaticEffects` | 未纳入门禁 | 纳入 CI 或至少单测 |

## 7. 不建议做的事

1. **不要为了行数把 `ui` 拆成子包。** `ui` 是唯一 import mygo 的包（AGENTS 硬约束）；
   子包会扩散 mygo 依赖，收益只有目录好看。
2. **不要现在整体换 `ui.Tree`。** 异构节点 + 自定义拖拽 + 文件夹/连接混排，风险大于收益；
   先抽模型，保留现有行渲染。
3. **不要机械清空 `ptrSignal`。** 持久化 prefs 与测试依赖普通字段，桥接层是合理适配；
   只在新代码和正在改的弹窗里改成原生信号。
4. **不要在一次提交里同时拆文件和改行为。** 先纯移动，再逐切片改。
5. **不要删除现有 `DynamicOn(tableSig)` 与 `grid.items` 范式**，它是正确方向，应推广而不是重写。

## 8. 风险与验证

- **焦点/滚动/IME 丢失**：`Dynamic` 重挂会销毁子树；迁移记录里已经踩过编辑器焦点和
  DDL 弹窗两次。细粒度化正是为了减少这类重建，但每个切片仍需 headless 交互测试。
- **后台线程写信号**：保留 `safeUpdate`/`c.Post` 约定；headless 下避免跨线程写 reactive。
- **测试面大**：22k 行测试、约 1,500 个 Tester 调用点。阶段 1/2 需要先补状态辅助函数
  （`testSignal`/`mustGet`），不要逐文件手改。
- **验证方式**：每阶段结束跑 `make ci`、`make test`；涉及热点（树滚动、标签切换、网格）
  跑对应 perf 场景；最后跑一次 `make perf`，确认没有回退。
- **mygo 版本**：本地源码已是 `beta.7+2`，`go.mod` 仍是 `beta.6`。正式版发布后按迁移
  计划 Task 0.3 锁 tag；本报告的 API（`Store`/`ForStore`/`Async`/`Selector`）在 beta.6 已具备。
