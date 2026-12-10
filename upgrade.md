# mygo 1.0 升级完成报告

- 更新日期：2026-12-08
- 分支：`mygo-v1`
- 基线依赖：`github.com/egoist/mygo v1.0.0-beta.6`
- 设计/计划：`docs/superpowers/specs/2026-12-07-mygo-1.0-migration-design.md`、
  `docs/superpowers/plans/2026-12-07-mygo-1.0-migration-plan.md`
- 验收记录：`docs/design/2026-12-08-manual-acceptance.md`
- 迁移总结：`docs/design/2026-12-08-mygo-1.0-migration-summary.md`

## 总体状态

**迁移已完成，自动验收全绿。** S1–S9 全部切片通过；`ui/compat.go`、`legacy*` 调用与
`TODO(mygo 1.0…)` 注释均为 0。唯一剩下的是需要真实显示器的 GUI 手动清单。

- `CGO_ENABLED=0 go build ./...`：通过
- `make ci`：通过（gofmt / gen-check / go vet / `go tool mygo vet` / i18n / test-short）
- `make test`：全包功能测试通过（跳过 `*Perf`）
- `make perf`：3 轮、4 核门禁全部通过，报告写入配置目录 `perf/`
- `make build` / Linux 打包 / CI 安装脚本临时 HOME 冒烟：通过

## 已完成切片

| 切片 | 结果 |
|---|---|
| S1 | 设置窗口、标题栏、Toast、连接弹窗、密码显示、窗口按钮、模态注册表 |
| S2 | 侧栏、连接/对象树、拖拽排序/移入、schema 切换 |
| S3 | 标签/工作区、命令面板、历史面板、快捷键与作用域 |
| S4 | 结果网格、编辑器、单元格编辑、分页/导出 |
| S5 | 表视图数据/结构/DDL、对象双击 |
| S6 | Redis 键浏览/编辑、REPL、命令历史 |
| S7 | 监控图表、看门狗、原始状态 |
| S8 | AI 面板/设置、修复/改写/自检、执行计划 |
| S9 | 外部文件、同步、导入导出、自举安装 |
| P3 | 测试恢复与隔离、性能门禁、compat/legacy/TODO 清理、文档与验收 |

## 架构变化

- 视图体只构建一次；标签/结果/设置/外壳/AI 面板各自用版本信号 + `ui.Dynamic` 局部重建。
- 弹窗统一 `ui.Dialog`：`ui/dialogflags.go` 把结构体 bool 开关绑到持久打开信号，
  Esc/点背景关闭会回写 bool 并执行清理。
- 表单控件改 `.OnChange`；hover/press/click 改 `s.Hover`/`s.Pressed`/`OnClick`；
  拖拽改 `DragFrom`/`OnDrop`。
- 网格与表视图用 `ui.Table`，选择用 `ui.Set`；`tableState` 承载菜单/单元格范围/滚动入口。
- `ptrSignal` 保留在 `ui/signalbridge.go`，作为普通字段与控件信号之间的按值桥接。
- 后台结果统一回 UI 线程；headless 下避免在 Console goroutine 写 reactive 信号。

## 性能（10 万行 p99，3 轮中位数）

| 场景 | p99 | 预算 |
|---|---|---|
| 输入 | ~2.0ms | 15ms |
| 滚动 | ~0.47ms | 9ms |
| 稳定空帧 | ~76µs | 3ms |
| 首帧 | ~4.8ms | 300ms |

12k 首帧实测 ~4.7ms，预算按 ×1.5 调整为 8ms。详细报告见验收记录。

## 1.0 运行时门禁（2026-12-10）

- `ui/tester_compat_test.go` 的 `gate1` 在每个 Tester 构造时用 `t.Cleanup` 检查
  `Untracked()` / `OwnedWrites()` / `StoreWrites()` / `StaticEffects()` 全空，
  337 个测试构造点统一覆盖。
- 门禁暴露的视图体写信号已修复：Redis 键空间/监控首次加载改 `deferUI` 排帧后、
  Toast 首帧队列改 `c.Post`、表视图选区复位移到结果回投与激活事件、测试内主题快照
  改 `ui.Untrack`；`loadKeyCount` 补 `bumpTemp`。
- `CGO_ENABLED=0 go1.27 test ./ui -short` 全绿，门禁 0 违规（737 个测试函数）。

## 1.0 架构贴合度（2026-12-11）

结论：`ui` 包的生命周期与数据流均已完成 1.0 升级；粗粒度 bump 已收敛到指标内，
树、标签、结果、设置都改为 Store/信号/Selector 驱动，schema/表详情/DDL 走 `ui.Async`。

已经贴合 1.0：

- 视图只构建一次；`Dynamic`/`DynamicOn` 由版本信号或键函数驱动，无每帧轮询或整窗重建。
- 编辑器 `State.OnInput`/`OnChange`/`Bindings`；`Table` + items 信号 + 稳定行键；
  `Set` 选择；`Dialog` + `dialogflags`；`Shortcut` 作用域；`DragFrom`/`OnDrop`；
  `ScrollState`。
- 集合原语：标签条 `Store` + `ForStore`；监控/Redis 列表 `rowStore`；结果信息 `Store`；
  设置导航 `Selector`。
- 树：`treeModel` 的 `Data`/`Counts` 放入 `ui.Store[treeState]`，展开/折叠/连接展开用
  `*ui.Set[string]`，可见行键由 `ui.NewMemoFunc` 计算；视图只读快照。
- 异步：schema 列表、表详情、对象 DDL 走 `ui.Async`（`ui/async.go` 的 `asyncBridge`），
  键变化自动取消旧请求，不再手写轮询序号。
- 渲染期 `ensure*` 为 0；1.0 运行时门禁 0 违规；`legacy`/`TODO(mygo 1.0)` 为 0。

指标（生产代码实测，2026-12-11）：

| 指标 | 1.0 目标 | 当前 |
|---|---:|---:|
| `a.bumpXxx()` | < 80 | 79 |
| `ui.Dynamic` | ≤ 20 | 19（另有 22 个 `DynamicOn`，均为键驱动） |
| `ui.Selector` / `ui.Async` | 采用 | 各 1 处（设置导航 / schema·表详情·DDL） |
| 树状态 | `Store` / `Set` | `Store[treeState]` + 3 个 `Set` + 可见行 `NewMemoFunc` |
| `ptrSignal` | ≤ 40 | 13（已达标，保留为持久化表单桥） |

已完成的具体项：

1. **树/连接**：`treeModel` 的 `Data`/`Counts` 换 `Store`，`Expand`/`Open` 换 `Set`，
   可见行用 `NewMemoFunc`；`bumpConnState` 等旧入口已删除，加载回调统一写 Store。
2. **标签/结果/设置**：标签条 `Store` + `ForStore`、结果信息 `Store`、设置导航
   `Selector` 各自驱动局部绑定；`bumpTabs`/`bumpResult`/`bumpSettings` 等旧 bump
   helper 删除，调用点改为对应信号更新。结构性重绘保留 `tabsVersion`/`tempVersion`/
   `resultVersion` 作为 `DynamicOn` 键，不再整窗重建。
3. **异步**：schema、表详情、DDL 的 `runBackground` 路径在真实窗口下改走 `ui.Async`，
   键变化取消旧请求；headless 测试保持同步路径。
4. **锁正式 tag**：仍未做，等 mygo 1.0 正式版发布后按本计划 Task 0.3 执行，并重跑
   同口径性能与门禁。

## 剩余任务（按优先级）

1. **发布版本对齐**
   - `mygo.json` 当前 `version` 为 1.0.2，`CHANGELOG.md` 最新为 1.0.9；发布前确认目标标签
     与 CHANGELOG 小节一致（CI 会用标签改写版本，但本地打包仍读 `mygo.json`）。
   - 建议把 mygo 1.0 迁移写入对应版本的 CHANGELOG（用户可见的稳定性/性能变化）。
2. **平台产物验证**
   - 本机只验证了 Linux amd64；macOS 通用包（签名/DMG/公证）与 Windows 安装包需在 release
     workflow 的 `macos-latest` / `ubuntu-latest` job 上确认。
3. **真实窗口性能压测**
   - 无头基准已覆盖编辑器/结果网格/对象树；`TODO.md` 仍保留“真实渲染窗口压测”
     （持续滚动/输入的帧时间、掉帧率、光栅化成本），作为后续增强。
4. **上游 mygo**
   - Linux Vulkan sync-file 呈现：NVIDIA 驱动上由 db-g 的 `main.go` 默认关闭
     （`MYGO_VULKAN_SYNC_FILE=0`），正确修法应在 mygo 上游（NVIDIA 上默认关掉或修 fence 导入）。
5. **可选技术债**
   - `ptrSignal`/`dialogFlag` 仍是“普通字段 ↔ 信号”的桥；若后续把状态完全字段级信号化，
     可逐步删除，不影响当前行为与测试。

## 完成判定对照

- `make ci`、`make test`：全绿 ✅
- `make perf` 不低于 0.11 基线、热点达到 1.0 量级：✅（见上表）
- 无迁移垫片：`ui/compat.go` 删除、`legacy*` 清零 ✅
- `Readme.md` / `Guide.md`（含英文版）与迁移计划完成收尾 ✅
- 1.0 运行时门禁（untracked/owned/store/static）：✅ 零违规
- 真实窗口手动清单：✅ 2026-12-11 全天真实使用后确认
- 迁移基线文档：✅ `docs/design/2026-12-07-mygo-1.0-baseline.md`（补记）
