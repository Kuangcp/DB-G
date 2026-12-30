# 测试说明

本文描述 db-g 当前的测试分层、常用入口、外部依赖与跳过策略。提交前至少跑 `make ci`；
涉及真实数据源或性能的检查按需单独运行，不进入常规 CI。

## 1. 测试分层

| 层级 | 内容 | 入口 | 外部依赖 |
|---|---|---|---|
| 单元/功能测试 | engine、sql、app、sync、driver、plugin、mcp、ui 等全部包 | `make test` | 无；Redis 用 miniredis，SQLite 用临时文件 |
| CI 门槛 | 格式、生成物、模块、vet、staticcheck、i18n、短测试覆盖率、英文界面、交叉编译 | `make ci` | 无 |
| 并发检查 | `-race` 跑全部包（含 DuckDB 插件） | `make race-check` | 无 |
| 性能基准 | 无头编辑器/结果区性能与帧预算 | `make perf` | Linux、`taskset`、4 核 |
| 真实窗口压测 | 1280×800 窗口连续滚动结果网格/对象树、连续输入编辑器，并测冷启动与大文件/大树首帧 | `make perf-ui` | 图形环境 |
| 真实数据源集成 | PostgreSQL / MySQL / ClickHouse / rqlite / MCP | `make integration` | 本地或 CI 的对应服务 |
| DuckDB 插件集成 | 独立 module 的插件进程 | `make integration-duckdb` | DuckDB 共享库 |
| 手动 Redis 集成 | 真实 Redis 的 db2 全类型键读写与统计 | 见第 4 节 | 真实 Redis（默认 `127.0.0.1:6667`） |
| fuzz 冒烟 | SQL 切分、语句作用域 | `make fuzz` | 无 |

## 2. 常用命令

```bash
make test        # 全量功能测试，跳过 *Perf / FrameBudget
make ci          # 提交门槛：gofmt + gen-check + mod-check + vet + staticcheck + l10n
                 # + 短测试覆盖率下限 + 英文界面 + Windows/macOS 交叉编译
make race-check  # CGO_ENABLED=1 的 race 检查
make vet         # go vet + go tool mygo vet + DuckDB 插件 vet
make perf        # 无头性能预算；需要安静机器
make fuzz        # 默认每个 fuzz 目标跑 15s，可用 FUZZ_TIME 调整
```

说明：

- 所有测试入口都带 `-count=1`，不依赖 Go 测试缓存。
- `make ci` 的覆盖率下限是 `59.5%`，只能上调；新代码不能把总覆盖率拉低。
- 性能基准（`*Perf`、`FrameBudget`）不在 `make test` / `make ci` 里，避免共享 runner 抖动造成误报。
- CI 与本地共用 `make ci`；`race` 在 CI 是独立 job。

## 3. 回归与隔离约定

- 修 bug 先写失败的测试，再改实现。
- 交互、布局、剪贴板、状态机优先用 mygo headless tester：

  ```go
  tt := ui.NewTester(rootView(a), 1200, 700)
  tt.Frame()
  ```

- UI 测试不碰真实配置：`newConsoleRoot(t)` / `newSidebarRoot(t)` 把连接库和历史目录指到
  `t.TempDir()`；需要特定档案时用 `newRootWithStore(path)` 注入。
- 测试不依赖开发机上的 Redis/PostgreSQL/MySQL 等服务；真实数据源用例由环境变量显式开启。
- 新增数据源时，`main_test.go` 的 `TestAllConnKindsLinked` 会检查 `main.go` 是否补了
  `_ "db-g/driver/<kind>"`。
- 外部依赖缺失时，集成用例在普通 `go test` 中跳过；`DBG_REQUIRE_INTEGRATION=1` 时改为失败，
  防止夜间集成任务因为服务没起来而假绿。

## 4. 真实 Redis 手动集成测试

文件：`driver/redis/integration_test.go`，测试名：`TestRedisStandaloneIntegration`。

这个用例连接真实 Redis，默认在 `db2` 创建并验证六类键：

- `string`（`SET` + 过期时间）
- `hash`（`HSET`）
- `list`（`RPUSH`）
- `set`（`SADD`）
- `zset`（`ZADD`）
- `stream`（`XADD`）

同时验证 `SCAN MATCH`、`DBSIZE`、`ReadKey` 的类型/数量/过期状态，以及
`INFO keyspace` 的键数与过期键数。测试只清理 `dbg:it:<时间戳>:` 前缀，不执行 `FLUSHDB`。

### 4.1 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `DBG_REDIS_INTEGRATION` | 未设置 | 必须为 `1` 才运行 |
| `DBG_REDIS_HOST` | `127.0.0.1` | Redis 主机 |
| `DBG_REDIS_PORT` | `6667` | Redis 端口 |
| `DBG_REDIS_PROTOCOL` | `standalone` | `standalone` / `cluster` / `sentinel` |
| `DBG_REDIS_DB` | `2` | 逻辑库，接受 `2` 或 `db2` |
| `DBG_REDIS_USER` | 空 | ACL 用户名 |
| `DBG_REDIS_PASSWORD` | 空 | 密码 |

### 4.2 运行命令

默认配置（`127.0.0.1:6667` 的 `db2`）：

```bash
DBG_REDIS_INTEGRATION=1 CGO_ENABLED=0 \
go test ./driver/redis -run '^TestRedisStandaloneIntegration$' -count=1 -v
```

显式写出全部连接参数：

```bash
DBG_REDIS_INTEGRATION=1 \
DBG_REDIS_HOST=127.0.0.1 \
DBG_REDIS_PORT=6667 \
DBG_REDIS_PROTOCOL=standalone \
DBG_REDIS_DB=2 \
CGO_ENABLED=0 \
go test ./driver/redis -run '^TestRedisStandaloneIntegration$' -count=1 -v
```

有密码时追加：

```bash
DBG_REDIS_PASSWORD='your-password'
```

不设置 `DBG_REDIS_INTEGRATION=1` 时该用例显示 `SKIP`，因此不会进入
`make test`、`make ci` 或 `make integration` 的默认流程；需要手动运行。

## 5. 真实数据源集成（非 Redis 手动用例）

```bash
make integration
```

默认包：

```text
./driver/... ./mcp
```

并设置 `DBG_REQUIRE_INTEGRATION=1`：缺少对应服务时失败，不会静默跳过。可用
`INTEGRATION_PKGS` 只跑部分驱动：

```bash
INTEGRATION_PKGS='./driver/postgres ./driver/mysql ./mcp' make integration
```

各驱动使用自己的环境变量，例如：

| 数据源 | 环境变量 |
|---|---|
| PostgreSQL | `DB_G_PG_HOST`、`DB_G_PG_PORT`、`DB_G_PG_USER`、`DB_G_PG_PASSWORD`、`DB_G_PG_DATABASE` |
| MySQL | `DB_G_MYSQL_HOST`、`DB_G_MYSQL_PORT`、`DB_G_MYSQL_USER`、`DB_G_MYSQL_PASSWORD`、`DB_G_MYSQL_DATABASE` |
| ClickHouse | `DB_G_CK_HOST`、`DB_G_CK_PORT`、`DB_G_CK_PROTOCOL`、`DB_G_CK_USER`、`DB_G_CK_PASSWORD`、`DB_G_CK_DATABASE` |
| rqlite | `RQLITE_URL` |
| Redis Cluster | `DBG_REDIS_CLUSTER_ADDR`（默认 `INTEGRATION_PKGS` 含 `./driver/redis`，无集群时需缩小包范围） |

## 6. 夜间任务

`.github/workflows/nightly.yml` 运行 PR 门槛放不下的检查：

- 真实数据源集成（PostgreSQL / MySQL / ClickHouse / rqlite / MCP）
- DuckDB 插件集成
- 性能预算与 alloc/op
- fuzz
- `govulncheck`

性能预算失败时报告仍会落盘，进程以非零码退出。
