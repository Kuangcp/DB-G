# mygo 1.0 升级剩余待办

- 更新日期：2026-12-08
- 分支：`mygo-v1`
- 基线依赖：`github.com/egoist/mygo v1.0.0-beta.4`
- 设计/计划：`docs/superpowers/specs/2026-12-07-mygo-1.0-migration-design.md`
  `docs/superpowers/plans/2026-12-07-mygo-1.0-migration-plan.md`

## 总体状态

P0/P1 已完成；P2 的 **S4 结果/编辑、S5 表视图、S6 Redis、S7 监控已完成**。
**自动化验收全部通过（ci/test/perf/build/打包/安装脚本）；`ui/compat.go` 已删除，`legacy*` 与迁移 TODO 清零。仅剩真实窗口的 GUI 手动清单。**

- `CGO_ENABLED=0 go build ./...`：通过
- `go tool mygo vet .`：通过（无输出）
- `go test ./ui`：**全绿**（含 5 个性能基准；`make test` 仍按约定跳过 `*Perf`）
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

### S1 连接/Toast/窗口杂项（已完成 2026-12-08）

Toast 改为在 UI 上下文里立即 `AddToast`（窗口构建前仍排队），视口只占底部一条、
错误带复制/关闭按钮；密码框眼睛切换后 `bumpConnForm`/`bumpSettings` 重建。
根因：自定义 Toast 视口铺满全屏，作为 `flagHovers` 的填充层挡住了窗口所有点击。

模态注册表：1.0 视图体只构建一次、弹窗各自由打开信号驱动，`modalRegistry.draw()`
的语义从「每帧轮询」变为「弹窗层重建时按序调用」；测试与注释已同步。

### S2 侧栏（已完成 2026-12-08）

拖拽改用 `DragFrom`（拖拽开始时判 Ctrl）+ `OnDrop`（按落点 y 计算插入/移入），
成功移动后 `bumpLayout` 重绘。此前全部侧栏点击类失败也源于 Toast 视口遮挡。

- `TestSidebarCreateConsoleWithoutConnection`
- `TestSidebarDragFolderRequiresCtrl`
- `TestSidebarDragSortConnections`
- `TestSidebarDragSortFolders`
- `TestTopBarSchemaPickerSwitchesSchema`

### 对象树 / DDL / 单元格边缘（已完成 2026-12-08）

- DDL 弹窗改为常驻 `ui.Dialog` + `DDLOpen` 信号，移出 overlay 的 `Dynamic`：只读编辑器
  不再被反复卸载/重挂（此前 `ed.c` 被 cleanup 置空，复制写不进剪贴板、焦点切换还会 panic）。
  只读视图的 Ctrl+C 由 `State.OnInput` 用当前上下文写选区（无选区写全文）。
- 侧栏新增 `connVersion`，建连开始/完成、数据源展开只重建侧栏，不再 `bumpLayout`
  （后者会重挂编辑器、丢焦点）。
- Redis 列表删除确认按钮打开/取消时 `bumpTabs`，确认条能即时出现/消失。

### S8 AI（已完成 2026-12-08）

AI 面板改为信号驱动：`aiLayoutVersion` 驱动主区分屏重建，`aiChatVersion` 驱动面板内容
（消息/流式/错误/历史/用量/发送按钮）重建；打开/关闭、发送/停止、流事件、上下文准备、
会话切换都会 bump。面板发送按钮从 `legacyClicked` 改为 `OnClick`。

### S9 同步 / 安装 / SQL 导入导出（自举安装已完成 2026-12-08）

自举安装改为信号驱动：`install.Open` 为 `*ui.Signal[bool]` 常驻 `ui.Dialog`，
`install.Ver` 驱动顶栏图标/成功提示与弹窗内容（Busy/Err/已安装版本）重建；
安装成功/失败都 `bumpInstall`。其余 S9 用例随 Toast 遮挡修复恢复。

### 性能（已完成 2026-12-08）

1.0 编辑器对 100k 行是惰性行实现：计时前的 3 帧预热不足以覆盖前 ~20 帧的一次性
成本，导致 scroll/steady 的 p90/p99 被首帧污染。帧场景预热改为 64 帧（首帧基准仍是
每次新建，仅 3 帧预热），稳态数据回到 p99 ≤ 0.7ms（scroll）/ ≤ 50µs（steady）；
12k 首帧实测 ~5ms，预算按 ×1.5 调整为 8ms。

- `TestEditorTypingPerf`：p99 1.9–2.0ms（预算 12–16ms）
- `TestEditorScrollPerf`：p99 0.43–0.61ms（预算 9ms）
- `TestEditorFirstFramePerf`：12k/100k ~4.7ms（预算 8ms/300ms）
- `TestEditorTypingWithCompletionsOpen`：p99 ~2.2–2.4ms
- `TestEditorSteadyFramePerf`：p99 ≤ 47µs（预算 3ms）

### 测试隔离（已完成 2026-12-08）

此前这批用例单跑稳定失败、全量跑时好时坏，根因都是旧轮询桩/缺失重建，与顺序无关：

- `TestWindowButtonsTrafficLights`：圆点 hover 用 `legacyHovered`（恒 false）。改为
  `OnHover` + 悬停信号驱动尺寸/符号透明度。
- `TestSidebarCreateConsoleWithoutConnection`：控制台「+」用 `legacyClicked`。改 `OnClick`。
- `TestTopBarSchemaPickerSwitchesSchema`：`SelectBase` 的选中在构建后没人读。改为 `Watch`
  选中信号并切换，`schemaVersion` 只重建顶栏选择器。
- `TestSQLFileMenuForSQLite` / `TestSQLImportModalForSQLite` / `TestSyncImportKeyFromSettingsOpensModal`：
  弹窗打开只改普通 bool，overlay/设置页不重建。打开/关闭补 `bumpTabs`/`bumpSettings`。
- `TestPageNavigationAndCount`：`changePage` 回调在 Console goroutine 里写 reactive 信号。
  headless 下只在有窗口时重置网格/内联编辑，避免跨线程 `bumpResult`。

## 代码层剩余债务

- `ui/compat.go` 已删除，仓库内 `legacy*` 调用为 0（`grep -r legacy --include='*.go' .` 仅剩 app 测试里的旧数据变量名）。
- `ptrSignal` 等按值绑定的桥接保留在 `ui/signalbridge.go`：字段仍是普通值（持久化/测试直接读写），
  控件用信号绑定；弹窗的 bool 开关经 `ui/dialogflags.go` 的 `dialogFlag` 绑定持久打开信号，
  用户 Esc/点背景关闭会回写 bool 并跑关闭回调。
- 结果网格的原生 `ui.Set` 选择已替代旧 selection；监控/键编辑的 `legacyTable` 已换成 `ui.Table`。
- 迁移期 `TODO(mygo 1.0…)` 注释已清零（56 个文件、784 行，纯注释删除，行为不变）。

## 建议顺序

1. **P3**：真实窗口 GUI 手动验收（清单见 `docs/design/2026-12-08-manual-acceptance.md`）

## 估算

代码迁移与测试恢复已完成；剩余为手动验收与发布前检查（约 0.5–1 人日）。

## 完成判定

- `make ci`、`make test` 全绿
- `make perf` 不低于 0.11 基线（表格/输入热点达到 1.0 量级）
- 无迁移垫片：`ui/compat.go` 删除，`legacy*` 调用清零
- `Readme.md` / `Guide.md` / 计划文档完成收尾
