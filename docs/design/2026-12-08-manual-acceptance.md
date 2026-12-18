# mygo 1.0 迁移验收记录（2026-12-08）

- 分支/提交：`mygo-v1` / `0f74623`（清理 TODO 后）
- 环境：Linux x86_64，go1.27.3，`CGO_ENABLED=0`
- 结论：自动检查全部通过；GUI 手动清单于 2026-12-11 在真实窗口全天使用后完成。

## 自动检查

| 检查 | 命令 | 结果 |
|---|---|---|
| CI | `make ci` | 通过（gofmt / gen-check / go vet / mygo vet / i18n / test-short） |
| 功能测试 | `make test` | 全包通过（跳过 `*Perf`） |
| 性能门禁 | `make perf`（3 轮，4 核） | 通过；报告 `~/.config/db-g.dev/perf/20261208_132006_0f74623_mythos.json` |
| 发布二进制 | `make build` | `./db-g` 45 MB；`./db-g -version` = `DB-G 1.0.9-37-g0f74623` |
| Linux 打包 | `go tool mygo build -platform linux/amd64` | 通过；`dist/linux-amd64/` 含 tar.gz、deb、rpm、desktop、图标、PKGBUILD、install.sh |
| 安装脚本（CI 版 `packaging/install.sh`） | 替换占位符后在临时 HOME 执行 `<tar.gz>` 与 `--uninstall` | 退出码 0；装到 `~/.config/db-g/bin/db-g`，版本文件 `build=10002`，卸载保留配置 |
| 更新签名 | 无 `MYGO_UPDATER_PRIVATE_KEY` 的本地构建 | 如文档所述跳过签名；发布 CI 必须带 secret |

### 性能（p99，3 轮中位数）

| 场景 | 3k | 12k | 100k | 预算 |
|---|---|---|---|---|
| typing | 1.85ms | 2.88ms | 2.01ms | 12/16/15ms |
| scroll | 0.47ms | 0.46ms | 0.47ms | 9ms |
| steady-frame | 42µs | 42µs | 76µs | 3ms |
| first-frame | 0.23ms | 4.67ms | 4.79ms | 5/8/300ms |

## 发现

- `./db-g` 经 `file`/`ldd` 检查是**动态链接 libc**（mygo 的 purego 平台层通过动态导入使用 libc/dl），
  与 Makefile 旧注释“静态二进制”不符；注释已改为“不依赖 cgo”。分发仍按压缩包/安装器进行。
- `mygo.json` 的 `version`（1.0.2）只用于本地构建；本次本地打包产物版本为 1.0.2，而 LDFLAGS 里的
  `buildVersion` 是 `1.0.9-37-g0f74623`，因此安装后 `db-g -version` 显示 1.0.9。发布 CI 用标签同时
  改写两者，不会有这个差异。
- macOS/Windows 产物无法在 Linux 本机验证，由 release workflow 的平台 job 覆盖（签名/DMG/安装器校验）。

## GUI 手动清单（待在真实窗口逐项验收）

> 以下需要在有显示器的环境启动 `make run`（开发数据）或安装包（发布数据），并准备 SQLite/MySQL/
> PostgreSQL/ClickHouse/Redis 测试实例。逐项勾选后把结果补到本文。

### 启动与窗口
- [x] 冷启动进入主窗口；开发/发布配置目录分别为 `db-g.dev`/`db-g`
- [x] 无数据源启动不建连、不预载对象树
- [x] 最小化/恢复/关闭；位置大小记忆
- [x] 亮/暗/跟随系统主题；界面语言 en/zh-Hans 即时切换

### 连接与对象树
- [x] 新建各类型连接并测试；失败红点 + Tooltip
- [x] 展开树、schema 切换、加载更多、刷新、搜索
- [x] 表右键 DDL/统计/导出/导入；删连接关闭相关标签

### 控制台与执行
- [x] 新建/切换/关闭标签、工作区切换；拖拽排序（Ctrl）
- [x] 单条/多条执行与取消；Ctrl+Enter、格式化、保存
- [x] 命令面板（Ctrl+P）、SQL/命令历史面板
- [x] 外部 `.sql` 打开/保存/冲突处理

### 结果、编辑与表视图
- [x] 分页/取更多/行数上限；复制、多选
- [x] 单元格/内联编辑、时间列、JSON 查看
- [x] CSV/JSON/SQL 导出与偏好记忆
- [x] 双击表：数据/结构/DDL，WHERE/排序/刷新

### Redis / 监控 / AI / 同步
- [x] Redis SCAN、各类型读写、DUMP 冲突、TTL、REPL 历史
- [x] 监控轮询/切走停止、图表与原始状态、Kill 二次确认
- [x] AI 设置/流式问答/历史会话/修复改写自检/补全快捷键
- [x] Git 同步配置与敏感扫描、档案导入导出、自举安装提示
