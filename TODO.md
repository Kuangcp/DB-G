> 重要： 当前记录的是待办事项，如果完成实现或修复并且通过验收就删掉对应项（除此之外，模型不要主动改这个文件的内容）。

# 全局

# 编辑区域
- 右键运行 但是没法控制顺序得 调整mygo 给 mygo 增加一个前置回调 mygo 加 ContextMenuFirst
    ```go
    // 在编辑器自带项之前构建应用菜单
    State.ContextMenuFirst func(m *ui.Menu)
    ```
    mygo 内只需在 ed.menu 开头调用它并加分隔线：

    ```go
    if ed.o.contextMenuFirst != nil {
        ed.o.contextMenuFirst(m)
        m.Separator()
    }
    // ... 原有菜单项 ...
    ```

## 自动补全
- 补全作用域残留：上一条语句漏写分号、光标在下一条语句的 SELECT 列表 / WHERE 等位置时，  前一条语句的 FROM 表仍可能进入列补全候选。
    - 复现：`select * from b\nselect id, na| from med_school`（光标在 `na` 后），
      候选里可能混入 `b` 的列；当前语句自己的列也可能被前一条语句带偏。
    - 已做：FROM/JOIN/UPDATE/INTO 的关系名位置优先给表（方案 A）；
      光标之后的行首 `SELECT`/`INSERT` 等新语句已隔离（方案 B）。
    - 未做：光标之前缺分号的语句做软切分（方案 C，需处理 UNION / CTE / INSERT…SELECT 误切）。
    - 相关代码：`ui/sqlscope.go` 的 `stmtScopeAtOffset` / `statementBounds` / `softStatementEnd` / `relationPositionAt`；测试 `TestStmtScopeAtSoftBoundaryGuards`、`TestCompletionRelationPositionWithPreviousStatement`。
- AI 助手后续阶段（Chat-to-SQL、EXPLAIN 可视化 + AI 诊断、SQL 错误修复、高危 SQL 拦截、  内联 AI 补全已完成，设计与计划见 `docs/superpowers/specs/2026-11-09-ai-context-design.md`、  `docs/superpowers/plans/2026-11-09-ai-context.md`）：
    - 向量/embedding 检索（当前仅词法 + 外键扩展）
    - 发送给Ai的 提示词构成以及优化
        - 现在只是接了个对话，还需要看怎么把软件内当前的查询结果表的DDL，explain或者analysis的结果合理，有取舍的给到模型。


# 查询结果
- ClickHouse 作为一个大宽表分析型数据库，用户最核心的诉求通常不是 DDL 查看或简单的只读，而是大数据量的高效流式导出（TSV/Parquet）、复杂的聚合查询可视化（执行计划/火焰图分析）。
- 选中状态在A单元格上，然后Ctrl 再 双击 B单元格 ，结果A单元格进入编辑状态了， 期望是B单元格才对 符合直觉

# 设置窗口

# 新建连接

# 左侧树区域
- 鼠标焦点移动到 文件夹，数据源 鼠标光标会会变成可拖动的样子，然后有浮窗提示 按住 Ctrl拖动：  把这个改下吧，还是原来的无提示。控制台tab也是一样。 鼠标光标也不要改还是普通指针。
- 右键选中一个数据源 打开监控tab，然后tab内只会展示 连接中 卡在这个状态，实际上数据源是正常的。是不是状态处理有问题

# 驱动加载问题

之前遇到ck的版本兼容问题，最后是降级解决的，但是以后如果需要同时连 非常低版本的pg，以及非常高版本的pg 怎么区分不同驱动来连不同数据源呢

结论:

    1. PG 目前不需要多驱动。 我用 pgx v5.12.0（当前 go.mod 版本）在真实容器里连了 PostgreSQL 9.6.24 /      
        10.21 / 17.9 / 18.6，并跑了 db-g 现有的全部 SQL 路径，全部通过。所以“低版本 PG 要换驱动”这个假设目  
        前不成立；真正的风险是 pgx 官方只承诺支持 PG 14+，9.6 属于“实测可用但不在支持矩阵内”。              
    2. JDBC 式“进程内动态加载 jar”在 Go 里基本不可行：plugin 要 CGO（本项目 CGO_ENABLED=0）、要求插件与主  
        程序完全相同的 Go 版本/依赖版本/构建参数、Windows 不支持，而且无法隔离同名模块的两个版本。JVM 靠    
        classloader 做命名空间隔离，Go 没有对应物。     
    3. 可行路线分三层：优先“单驱动 + 服务端版本自适应”；出现库级不兼容时用“编译期多实现（variant）”；只有  
        要接任意第三方/CGO/JDBC 驱动时才上“外部进程驱动”——这才是 Go 版的 JDBC 等价物。 

可以模仿 dbx 的实现， 单独一个Java进程加载jdbc驱动，然后和主应用通信， 也就是JVM进程成了代理。立马就能对接上Java生态的广泛大数据生态。


# 美化

# 杂项
- 拖入csv 作为数据源，使用内置的duckdb 转接进行写SQL做数据分析


# 性能基准
- 已做：无头微基准 `make perf`（3 轮、4 核、10 万行 p99 门禁，报告落在配置目录 `perf/`），
  结果与预算见 `Guide.md` 第 16 节、`docs/design/2026-12-08-manual-acceptance.md`。
- 剩余：真实渲染窗口压测（持续滚动/输入的帧时间与掉帧率），用于补充无头基准覆盖不到的光栅化/GUI 成本。

在桌面端，用户感知的“卡不卡”完全由以下 4 个量化指标决定：
1. 输入到像素延迟（Input-to-Frame Latency）：
	• 指标：键盘敲击、鼠标滚轮滚动、单元格点击后，下一帧画面渲染完成的时间。
	• 及格线：60Hz 屏幕 < 16.6ms，高刷屏 < 8.3ms（建议核心排版与布局计算控制在 4ms 以内，留出 GPU 光栅化与系统合成时间）。
2. 帧时间长尾分布（Frame Time P95 / P99，而非平均 FPS）：
	• 平均 60fps 依然可能很卡（比如 59 帧每帧 2ms，第 60 帧突发 GC 停顿 150ms）。必须统计持续滚动/输入 10 秒内的 P99 帧耗时 和 掉帧率（Jank Rate，单帧 > 16.6ms 的占比）。
3. 单帧堆内存分配（Allocations per Frame）：
	• Go 语言桌面端卡顿的头号杀手是 GC（垃圾回收）停顿。如果滚动表格或打字时每一帧都在产生大量小对象（allocs/op > 0），几秒就会触发一次 GC 导致掉帧。理想状态是热路径（Hot Path）零堆分配。
4. 首屏与大数据切换耗时（TTI / Cold Start）：
	• 冷启动到主窗口可交互耗时（目标 < 300ms）；切换包含 5 万张表的数据库连接、或打开 10MB SQL 文件的 UI 响应延迟。
