# 设置页改为中央 Tab 设计

日期：2026-12-14  
状态：待决策（未实施）  
关联代码：`ui/settings.go`、`ui/settingsstate.go`、`ui/windowstate.go`、`ui/root_view.go`、`ui/tabs.go`

## 1. 结论

设置页可以改为主窗口中央区域的**单例临时 Tab**，不再创建独立原生窗口。

核心设置逻辑、分区内容和持久化都不需要重写；主要工作是把「设置窗口宿主」换成「Tab 宿主」，并处理设置页模态框、文件对话框父窗口、快捷键隔离和窄宽度布局。

这不是 MCP/AI 功能必需的改动，收益主要是单窗口体验和窗口管理简化。

## 2. 现状

当前设置是一个独立的 `mygo.Window`：

```mermaid
flowchart LR
  M[主窗口 root] -->|请求设置| W[独立设置窗口]
  W --> V[settingsViewBody]
  W --> D[设置页模态框]
  W --> F[原生文件对话框]
  M -->|窗口关闭| Q[mygo.App.Quit]
```

关键路径：

- `root.requestSettings()` 请求打开或聚焦设置窗口。
- `root.openSettings()` 调 `settings.OpenWin` 或 `newSettingsWindow` 创建 `mygo.Window`。
- `settingsView()` 包住 `settingsViewBody()`，并渲染设置页自己的模态框。
- `settingsWin` 接口、`settings.OpenWin` 和 `newSettingsWindow` 主要服务于测试注入与窗口生命周期。
- `settingsStateKey`、`restoreSettingsBounds()` 保存和恢复设置窗口的位置/大小。
- `settingsDialogParent()`、`refocusSettings()` 假设设置是独立窗口。
- 设置内容变更通过 `settingsVersion` 与 `updateSettingsWindow()` 刷新。

中央区域已经有一套成熟的临时标签体系：`tempTab` 接口、`TempTabs` / `TempOrder` / `ActiveTemp`，目前承载 `viewerTab`、`dbTab`、`monitorTab`。

## 3. 目标与非目标

### 目标

- 设置不再创建第二个应用窗口。
- 设置从标题栏入口打开，成为中央区域的单例 Tab。
- 复用现有设置分区内容、状态、持久化和导航。
- 关闭设置 Tab 后，下次打开回到上次分区和滚动位置。
- 主窗口关闭即退出，不再有设置子窗口生命周期。

### 非目标

- 不重写设置分区内容。
- 不改变任何设置项的存储格式。
- 不把设置 Tab 跨重启恢复。
- 不引入「设置窗口和设置 Tab 同时支持」的双模式。
- 不改变 MCP、AI、插件、同步、主题等业务逻辑。

## 4. 推荐形态：单例临时 Tab

新增一个 `settingsTab`，实现 `tempTab`：

- `tempID()` 固定为 `settings`
- `tempConnID()` 返回空串
- 全局最多一个实例
- 首次打开加入 `TempOrder`，重复打开只激活
- 关闭后从 `TempTabs` / `TempOrder` 移除

中央区域在 `consoleContent()` 的临时标签分支中增加设置分支，渲染现有 `settingsViewBody()`。

建议结构：

```mermaid
flowchart LR
  T[主窗口 tabs] --> S[settingsTab]
  S --> B[settingsViewBody]
  B --> N[设置分区导航]
  B --> C[设置内容]
  O[主窗口 overlay] --> M[设置页模态框]
  S --> P[主窗口文件对话框]
```

不复用独立窗口的 `settingsView()` 外壳：

- `applyTheme()` / `applyMenuPresentation()` 由主窗口帧负责。
- `settingsViewBody()` 直接作为 Tab 内容。
- 设置页模态框统一移到主窗口 overlay，避免嵌套在主内容里。
- 文件对话框父窗口改为主窗口。

## 5. 改动点

### 5.1 Tab 模型与标签条

需要新增：

- `tabSettings` 标签类型
- `settingsTab` 临时标签实现
- `openSettingsTab()` / `activateSettingsTab()` / `closeSettingsTab()`
- `syncTabStrip()` 增加设置标签行
- `tabStripRow()` 增加设置图标和标题
- `tabPanelTabs()` 增加设置面板行
- `activeTabReveal()` 增加设置标签键
- `consoleContent()` 增加设置内容分支
- 设置 Tab 关闭菜单

设置 Tab 可使用 `iconSettings` 和 `locales.SettingsTitle()`。

### 5.2 设置生命周期

需要替换或删除：

- `settingsState.Win`
- `settingsState.OpenWin`
- `settingsWin` 接口
- `newSettingsWindow`
- `restoreSettingsBounds`
- `settingsStateKey`
- `mygo.App.OnLocaleChanged` 里设置窗口标题更新

`requestSettings()` 改为激活设置 Tab；`maybeOpenSettings()` 保留为 headless 路径的统一入口。

`updateSettingsWindow()` 可以改为触发 `settingsChanged()`，让 Tab 内容重建；具体是保留函数名还是改名，需要按调用点统一。

### 5.3 设置页模态框

当前 `settingsView()` 渲染：

- `syncKeyModal`
- `bundlePassModal`
- `syncFindingsModal`
- `snippetEditorModal`
- `aiContextPreviewModal`

改为 Tab 后，这些模态框不能只存在于设置窗口内容里。需要：

- 在主窗口 `drawOverlays()` 中统一渲染；或
- 在设置 Tab 激活时由设置内容渲染，并确保层级覆盖主窗口。

建议前者，和主窗口现有模态框一致。

需要处理：设置 Tab 已关闭但模态框状态仍打开时，是自动激活设置 Tab，还是关闭/丢弃模态框。建议设置相关模态框打开时强制保持设置 Tab 激活。

### 5.4 文件对话框与焦点

- `settingsDialogParent()` 从优先返回设置窗口改为返回主窗口。
- `refocusSettings()` 改为激活设置 Tab，而不是调用原生窗口 `Focus()`。
- 导入/导出完成后不需要再抢独立窗口焦点。

### 5.5 快捷键与隐藏编辑器

设置 Tab 激活时，编辑器仍然处于控制台状态但被隐藏。必须在 `runKeyAction()` 中增加设置分支：

- 屏蔽执行、格式化、AI 改写、复制单元格、粘贴单元格等控制台动作
- 允许切换控制台、命令面板、取消选择等通用动作
- 明确 `Ctrl+Enter`、`Ctrl+K`、`Ctrl+Q` 等键在设置 Tab 中的行为

这是最容易漏掉、也最容易造成误操作的改动。

### 5.6 布局与宽度

现有设置窗口固定 760×600，中央 Tab 的宽度受以下因素影响：

- 左侧数据源侧栏
- 左右布局的标签面板
- 右侧 AI 面板
- 主窗口实际宽度

需要决定：

1. 设置 Tab 激活时是否自动收起 AI 面板；
2. 左右标签面板存在时是否仍渲染完整设置导航；
3. 窄窗口下是否折叠设置分区导航；
4. 设置内容的最小宽度和横向溢出策略。

建议第一版：

- 设置 Tab 激活时保持主窗口现有布局；
- AI 面板仍然可以由用户手动关闭；
- 若宽度低于阈值，设置导航保持 120px，内容区允许横向裁切/内部滚动；
- 后续再根据实际使用体验决定是否自动收起 AI 面板。

## 6. 成本评估

| 模块 | 改动量 | 风险 |
|---|---|---|
| Tab 模型与标签条 | 中等 | 中 |
| 设置生命周期删除/替换 | 中等 | 中 |
| 模态框迁移 | 中等 | 中高 |
| 快捷键隔离 | 小到中等 | 中高 |
| 布局适配 | 中等 | 中 |
| 测试与文档 | 中等偏大 | 中高 |

粗略估算：

- 代码与测试合计约 **500–800 行改动**，约 **100–200 行删除**
- 涉及约 **13 个测试文件、51 处设置页测试入口**
- 主要是 UI 层改动，不涉及 `app`、`engine`、MCP、驱动
- 无持久化数据迁移；`window-state.json` 里的 `settings` 键可保留为无用旧数据，也可以后清理

## 7. 优点

- 只有一个主窗口，不再有设置子窗口抢焦点、Alt-Tab 两扇窗的问题。
- 设置和控制台共用标签体系，切换、关闭、激活、最近使用逻辑统一。
- 平铺窗口管理器、小屏幕、单窗口工作流更友好。
- 少一套窗口创建、几何恢复、标题同步和关闭生命周期代码。
- headless 测试可以直接测主窗口和设置 Tab，不必模拟独立窗口。

## 8. 缺点与风险

### 8.1 失去并排查看

当前可以一边看 SQL/结果一边改主题、字体、AI 设置。改为 Tab 后必须来回切换，主题/字体预览需要在设置 Tab 和控制台之间切换。

### 8.2 宽度受限

设置页原来固定 760px；中央区域在侧栏 + 标签面板 + AI 面板同时存在时可能明显更窄，部分表单会拥挤。

### 8.3 模态框层级

设置页自己的同步密钥、Snippet 编辑、AI 预览等模态框需要从设置窗口迁移到主窗口 overlay。处理不当会出现：

- 模态框被设置内容裁切
- 关闭设置 Tab 后模态框仍在
- 编辑器快捷键穿透到隐藏的控制台

### 8.4 快捷键误触

设置 Tab 激活时编辑器仍存在，只是隐藏。如果不加分支，`Ctrl+Enter` 等动作可能作用到看不见的控制台。

### 8.5 测试改写

现有设置测试大量按 720×520 设置窗口断言布局；改主窗口后需要重新验证：

- 分区导航是否仍可点击
- 长内容滚动
- 设置页底部版本号
- AI、同步、插件等模态框
- 窄宽度下的按钮/字段布局

### 8.6 失去独立窗口能力

不能把设置放到第二块显示器，也不能在主窗口后面保留设置窗口。对于经常边改设置边观察主界面的人，这是实际体验下降。

## 9. 备选方案

### 方案 A：保持独立设置窗口（现状）

优点：无改动、并排查看、独立尺寸。  
缺点：两个窗口、焦点管理、窗口状态代码继续存在。  
建议：如果设置主要用于并排预览，保留现状。

### 方案 B：设置作为单例临时 Tab（推荐方案）

优点：单窗口、复用现有 Tab 体系。  
缺点：中等改造量、布局与模态框需要处理。  
建议：如果「单窗口」是明确产品目标，采用此方案。

### 方案 C：设置作为全屏覆盖层

不进入 Tab 条，点击设置后覆盖中央区域。  
优点：比 Tab 改动小，不增加标签类型。  
缺点：不是真正的标签，不能和其他 Tab 快速切换；用户明确要求类似控制台 Tab，因此不作为首选。

### 方案 D：双模式（窗口 + Tab 可选）

优点：兼顾并排和单窗口。  
缺点：两套宿主、两套测试、两套模态框路径，维护成本最高。  
建议：不做。

## 10. 建议

- 如果目标只是减少窗口数量，且可以接受设置与 SQL 不能并排查看，采用**方案 B**。
- 如果设置主要是在改主题/字体时与 SQL 并排观察，保持**方案 A**更划算。
- 第一版不要做双模式，也不要把设置 Tab 持久化到工作区。
- 实施时优先完成：Tab 宿主、快捷键隔离、模态框迁移，再删除窗口生命周期和旧测试。

## 11. 验收条件

若后续实施，至少需要验证：

- 标题栏设置按钮打开/激活单例设置 Tab。
- 重复点击不创建第二个设置 Tab。
- 设置 Tab 可关闭，关闭后重新打开保留上次分区。
- 控制台、表视图、监控、设置之间切换不丢控制台编辑状态。
- 设置 Tab 激活时控制台快捷键不误触发。
- 设置页所有模态框和文件对话框正常打开、关闭、抢焦点。
- 设置页在 1280×800、较窄主窗口、AI 面板打开、左右标签面板打开时可用。
- `make test`、`make ci`、`make race-check` 通过。
- 文档同步更新设置入口和单窗口工作流说明。

## 12. 待决策问题

1. 设置 Tab 激活时是否自动收起 AI 面板？
2. 设置 Tab 是否允许关闭，还是只能通过设置按钮隐藏？
3. 左右标签布局下，设置 Tab 是否出现在标签面板中，还是始终固定在中央？
4. 设置页模态框统一放在主窗口 overlay，是否会影响现有同步/插件流程？
5. 是否保留 `window-state.json` 的 `settings` 键作为旧版本兼容数据？
6. 第一版是否需要窄宽度折叠导航，还是先接受内容变窄？
