# mygo 1.0 升级剩余待办

- 更新日期：2026-12-08
- 分支：`mygo-v1`
- 基线依赖：`github.com/egoist/mygo v1.0.0-beta.4`
- 设计/计划：`docs/superpowers/specs/2026-12-07-mygo-1.0-migration-design.md`
  `docs/superpowers/plans/2026-12-07-mygo-1.0-migration-plan.md`

## 总体状态

P0/P1 已完成；P2 的 **S4 结果/编辑、S5 表视图、S6 Redis、S7 监控已完成**。
**S1 设置窗口与连接弹窗大部分完成；S2/S3 剩余少量交互；S8 AI、S9 同步/安装/导入导出尚未收尾。P3 测试与清理未完成。**

- `CGO_ENABLED=0 go build ./...`：通过
- `go tool mygo vet .`：通过（无输出）
- `go test ./ui`：**36 个失败**（其中 2 个 `*Perf` 被 `make test` 跳过，实际功能失败约 34 个）
- 全量运行无 panic（本次修复了 AI 历史滚动状态未初始化导致的 nil panic）

最近已恢复的重点区域：

- 设置窗口：分区切换、外观/字体/结果/控制台/调试/快捷键录制、片段、标签、导入导出弹窗
- 连接弹窗：类型/协议切换、TLS 展开、标签输入、测试连接/取消、点击背景不关闭
- 侧栏：文件夹增删改/折叠、批量选择/全选/Esc 退出、对象搜索、面板显示/隐藏
- 对象树：表/视图详情展开、DDL/统计菜单、DDL 面板
- Redis：键浏览/编辑、REPL/历史、监控面板
- 监控：图表联动悬浮、看门狗、原始状态表

## 剩余失败测试（按范围）

### S3 命令面板 / 历史 / 快捷键

- `TestPaletteShortcutAndActionSearch`
- `TestPaletteSearchesSQLAndSwitchesConsole`
- `TestHistoryPanelInsertAtCursor`
- `TestAltDTogglesResults`
- `TestCtrlKOpensRewriteForSelection`

要点：命令面板条目与选中态仍是轮询/静态构建；历史面板插入光标、结果区显隐、Ctrl+K 需要事件与信号接线。

### S1 连接/Toast/窗口杂项

- `TestConnPasswordEyeTogglesPlaintext`
- `TestConnFailureShowsToastNotTopBar`
- `TestToastCloseButtonDismisses`
- `TestToastCopyButtonCopiesText`
- `TestInfoToastIsCompactAndShort`
- `TestWindowButtonsTrafficLights`
- `TestViewDrawsRegisteredModals`

要点：密码可见切换、Toast 队列/关闭/复制、标题栏窗口按钮、模态注册表随视图重建。

### S2 侧栏剩余

- `TestSidebarCreateConsoleWithoutConnection`
- `TestSidebarDragFolderRequiresCtrl`
- `TestSidebarDragSortConnections`
- `TestSidebarDragSortFolders`
- `TestTopBarSchemaPickerSwitchesSchema`

要点：无连接建控制台、拖拽排序/移入（`OnDragOver` / `OnDrop` 尚未迁移）、顶栏 schema 切换。

### 对象树 / DDL / 单元格边缘

- `TestCtrlClickObjectOpensDDL`
- `TestObjectTreeListsTriggersAndOpensDDL`
- `TestDDLPanelFormatsAndSupportsPartialCopy`
- `TestCtrlDoubleClickEditsShortCellInline`（偶发，单独运行通过）
- `TestExpandConnDoesNotBlockWhileConnecting`
- `TestListDeleteInsertUI`

要点：对象叶子 `OnPointer` 的 Ctrl 单击事件没有稳定送达（双击/菜单路径正常）；DDL 编辑器部分选中复制仍为空；连接中状态行未随连接完成清理。

### S8 AI

- `TestAIPanelAndSettings`
- `TestAIPanelWidthSurvivesHideShow`
- `TestAIRewriteReplacesSelection`
- `TestAISettingsAPIKeyEye`

要点：AI 面板 `Dynamic`/信号化、宽度持久化、重写替换选区、API Key 密码框。

### S9 同步 / 安装 / SQL 导入导出

- `TestSyncImportKeyFromSettingsOpensModal`
- `TestSelfInstallConfirmWritesIcon`
- `TestSelfInstallIconOnlyWhenNeeded`
- `TestSelfInstallRepairLabel`
- `TestSelfInstallUpgradeLabelAndFailure`
- `TestSQLFileMenuForSQLite`
- `TestSQLImportModalForSQLite`

要点：同步密钥弹窗、自举安装状态、SQL dump/import 弹窗的打开与按钮接线。

### 性能（`make test` 默认跳过）

- `TestEditorScrollPerf`
- `TestEditorSteadyFramePerf`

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

1. **S3**：命令面板 + 历史面板（5 个失败，改动集中）
2. **S1/S2 杂项**：Toast、密码、拖拽、schema 切换（10 个左右）
3. **对象树/DDL 边缘**：Ctrl 单击、DDL 复制、连接状态（4 个）
4. **S9**：SQL dump/import、同步、自举安装（7 个）
5. **S8 AI**：最后 4 个（需要面板整体信号化）
6. **P3**：全量 `make ci`/`make test`、性能、手动验收、删除兼容桩、更新文档

## 估算

剩余功能与测试约 **12–18 人日**（单人 2–3 周），主要不确定性在 AI 面板与侧栏拖拽；若只要求 `make test` 全绿且不含性能/手动验收，约 **8–12 人日**。

## 完成判定

- `make ci`、`make test` 全绿
- `make perf` 不低于 0.11 基线（表格/输入热点达到 1.0 量级）
- 无迁移垫片：`ui/compat.go` 删除，`legacy*` 调用清零
- `Readme.md` / `Guide.md` / 计划文档完成收尾
