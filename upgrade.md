# mygo 1.0 升级剩余待办

- 更新日期：2026-12-08
- 分支：`mygo-v1`
- 基线依赖：`github.com/egoist/mygo v1.0.0-beta.4`
- 设计/计划：`docs/superpowers/specs/2026-12-07-mygo-1.0-migration-design.md`
  `docs/superpowers/plans/2026-12-07-mygo-1.0-migration-plan.md`

## 总体状态

P0/P1 已完成；P2 的 **S4 结果/编辑、S5 表视图、S6 Redis、S7 监控已完成**。
**S1/S2/S3 的 Toast、密码显示、侧栏拖拽与命令面板、S9 自举安装均已恢复；S1 仍余模态注册表，S8 AI 未收尾。P3 测试与清理未完成。**

- `CGO_ENABLED=0 go build ./...`：通过
- `go tool mygo vet .`：通过（无输出）
- `go test ./ui`：约 **10–12 个功能失败** + 2 个 `*Perf`；另有一批点击类用例在全量跑里顺序相关地偶发（单跑稳定失败），见「偶发」
- 全量运行无 panic（本次修复了 AI 历史滚动状态未初始化导致的 nil panic）

最近已恢复的重点区域：

- 设置窗口：分区切换、外观/字体/结果/控制台/调试/快捷键录制、片段、标签、导入导出弹窗
- 连接弹窗：类型/协议切换、TLS 展开、标签输入、测试连接/取消、点击背景不关闭
- 侧栏：文件夹增删改/折叠、批量选择/全选/Esc 退出、对象搜索、面板显示/隐藏
- 对象树：表/视图详情展开、DDL/统计菜单、DDL 面板
- Redis：键浏览/编辑、REPL/历史、监控面板
- 监控：图表联动悬浮、看门狗、原始状态表

## 剩余失败测试（按范围）

### S3 命令面板 / 历史 / 快捷键（已完成 2026-12-08）

`paletteOpen` / `paletteQuery` / `historyOpen` 改为 `*ui.Signal`，两个面板直接挂 `ui.Dialog`
（打开信号持久化，不再依赖每帧重建）；命令面板结果列表用 `ui.Dynamic` 跟随查询；
SQL 命中跳转在控制台激活后由 `deferUI` 应用；Alt+D 切换结果区补 `bumpLayout`；
AI 改写弹窗的 `open` 改为信号并常驻注册。

### S1 连接/Toast/窗口杂项（Toast/密码已完成 2026-12-08）

Toast 改为在 UI 上下文里立即 `AddToast`（窗口构建前仍排队），视口只占底部一条、
错误带复制/关闭按钮；密码框眼睛切换后 `bumpConnForm`/`bumpSettings` 重建。
根因：自定义 Toast 视口铺满全屏，作为 `flagHovers` 的填充层挡住了窗口所有点击。

剩余：

- `TestViewDrawsRegisteredModals`（模态注册表）

### S2 侧栏（已完成 2026-12-08）

拖拽改用 `DragFrom`（拖拽开始时判 Ctrl）+ `OnDrop`（按落点 y 计算插入/移入），
成功移动后 `bumpLayout` 重绘。此前全部侧栏点击类失败也源于 Toast 视口遮挡。

- `TestSidebarCreateConsoleWithoutConnection`
- `TestSidebarDragFolderRequiresCtrl`
- `TestSidebarDragSortConnections`
- `TestSidebarDragSortFolders`
- `TestTopBarSchemaPickerSwitchesSchema`

### 对象树 / DDL / 单元格边缘

Ctrl 单击相关两项已随 Toast 遮挡修复恢复。剩余：

- `TestDDLPanelFormatsAndSupportsPartialCopy`
- `TestExpandConnDoesNotBlockWhileConnecting`
- `TestListDeleteInsertUI`

要点：DDL 编辑器部分选中复制仍为空；连接中状态行未随连接完成清理。

### S8 AI

- `TestAIPanelAndSettings`
- `TestAIPanelWidthSurvivesHideShow`
- `TestAIRewriteReplacesSelection`

要点：AI 面板 `Dynamic`/信号化、宽度持久化、重写替换选区（API Key 密码框已恢复）。

### S9 同步 / 安装 / SQL 导入导出（自举安装已完成 2026-12-08）

自举安装改为信号驱动：`install.Open` 为 `*ui.Signal[bool]` 常驻 `ui.Dialog`，
`install.Ver` 驱动顶栏图标/成功提示与弹窗内容（Busy/Err/已安装版本）重建；
安装成功/失败都 `bumpInstall`。其余 S9 用例随 Toast 遮挡修复恢复。

### 性能（`make test` 默认跳过）

- `TestEditorScrollPerf`
- `TestEditorSteadyFramePerf`

### 偶发

- `TestPageNavigationAndCount`：`changePage` 的回调在 Console goroutine 里直接
  `bumpResult`（reactive 信号跨线程写），全量跑偶发 panic；与 UI 切片无关，需单独修。
- 点击类用例（`TestWindowButtonsTrafficLights`、`TestSidebarCreateConsoleWithoutConnection`、
  `TestTopBarSchemaPickerSwitchesSchema`、`TestSQLFileMenuForSQLite`、`TestSQLImportModalForSQLite`、
  `TestSyncImportKeyFromSettingsOpensModal`）在全量跑中随测试顺序时好时坏，单跑稳定失败；
  属测试隔离/全局状态问题，需在 P3 统一处理。

## 代码层剩余债务

- `TODO(mygo 1.0…)`：约 **961 处**（含逐字段迁移提示，不等于 961 个功能缺口）
- 兼容桩调用仍较多：
  - `legacyChanged` 43
  - `legacyModal` 36
  - `legacyHovered` 24
  - `legacyClicked` 8
  - `legacyDragging` 7
  - `legacyTable` 5
- 主要集中：连接弹窗细项、侧栏拖拽、AI 面板、同步/安装、Toasts。
- 仍需在 P3 删除 `ui/compat.go` 中的兼容桩与迁移期注释。

## 建议顺序

1. **对象树/DDL 边缘**：DDL 复制、连接状态（3 个）
2. **S8 AI**：最后 3 个（需要面板整体信号化）
3. **S1**：模态注册表（1 个）
4. **P3**：测试隔离/全量偶发、`make ci`/`make test`、性能、手动验收、删除兼容桩、更新文档

## 估算

剩余功能与测试约 **12–18 人日**（单人 2–3 周），主要不确定性在 AI 面板与侧栏拖拽；若只要求 `make test` 全绿且不含性能/手动验收，约 **8–12 人日**。

## 完成判定

- `make ci`、`make test` 全绿
- `make perf` 不低于 0.11 基线（表格/输入热点达到 1.0 量级）
- 无迁移垫片：`ui/compat.go` 删除，`legacy*` 调用清零
- `Readme.md` / `Guide.md` / 计划文档完成收尾
