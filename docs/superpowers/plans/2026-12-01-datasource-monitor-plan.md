# 数据源监控仪表盘 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在控制台标签区增加独立的「监控」标签类型，对每个数据源展示连接数、会话、速率、趋势与原始状态，并支持二次确认后 Kill 当前查询。

**Architecture:** `engine` 增加可选的 `Monitorer` / `QueryKiller` 契约、`Raw`/`Counter` 快照字段与 `DriverMeta.Monitor` 标记；各驱动在自己的 `monitor.go` 里用**专用监控会话**查询服务端状态，绝不与控制台会话共享串行锁；UI 新增第三种临时标签（`MonitorTabs`），先收敛活动标签判断再接入，标签可见时按可配置间隔轮询，并用最近 300 个样本算速率、画趋势。

**Tech Stack:** Go 1.27、`database/sql`、mygo（`ui.Table` / `ui.Modal` / `ui/chart` / `ui.Tester` headless）、现有驱动依赖；不新增第三方库。

**Spec:** `docs/superpowers/specs/2026-12-01-datasource-monitor-design.md`

## Global Constraints

- 构建/测试统一 `CGO_ENABLED=0`，Go 用 `go1.27`；不要引入新依赖。
- 分层硬约束：`engine` 只依赖标准库；`driver/*` 不 import `app` / `ui`；`ui` 不写驱动 SQL，所有方言 SQL 留在 `driver/*/monitor.go`。
- **监控必须走专用连接**：`engine.Open(engineProfile(p))` 得到独立 `engine.Session`，不放进 `a.session.Sessions`，不占 `maxOpenSessions` 名额。禁止在控制台会话上调用 `MonitorSnapshot`。
- 查询快照没有副作用：只读 SQL、全部带 `LIMIT`、单次 `context.WithTimeout(..., 5*time.Second)`。
- 刷新间隔固定为 0（关闭）/ 1 / 2 / 5 / 10 秒，默认 5 秒；失败退避 3s → 6s → 12s → 30s，成功或手动刷新重置。
- 样本环最多 300 个，只存数值与时间戳，不存整份快照（避免重复持有 SQL 文本）。
- 趋势图只用 mygo `ui/chart`；少于 2 个样本不画线。
- v1 不做批量取消、终止会话/断开连接。
- Kill SQL 只拼接经过校验的 id（PG 用参数、MySQL 校验纯数字、CH 校验 `[A-Za-z0-9_-]{1,128}`）；绝不拼接被终止的 SQL 文本。
- 不记录查询正文、password、DSN；日志 tag 用 `monitor`，错误用服务器原文，不二次包装。
- 用户可见文案走 `locales`：先 `locales/en.json`，再 `locales/zh-Hans.json`，每次改完执行 `go tool mygo generate`。
- 测试不碰真实配置：`newConsoleRoot(t)` / `newSidebarRoot(t)` 已指向 `t.TempDir()`；监控连接用 `t.TempDir()` 里的 SQLite 或测试桩。
- 每个任务收尾至少绿：对应包的 `CGO_ENABLED=0 go1.27 test ./<pkg> -run '<本任务用例>' -v`；UI 任务额外跑 `CGO_ENABLED=0 go1.27 test -skip 'Perf$|FrameBudget$' ./ui`；最终任务跑 `make ci` 与 `make test`。

## Review Focus

1. **慢查询期间监控仍可用**：控制台正在跑长查询时，打开监控标签、刷新快照、Kill 都不能被 `RunStatement` 的 `s.mu` 挡住。用一个专用会话测试钉住。
2. **第三标签类型的遗漏点**：监控标签激活时，`Ctrl+Enter` / 格式化 / 保存 / AI 不得执行；切回控制台后全部恢复。历史上的 Ctrl+C 抢键问题必须用无头测试覆盖。
3. **权限与版本降级**：PG 非 `pg_monitor`、MySQL 非 `PROCESS`、CH 无 KILL 权限时，页面仍要出连接数/可用卡片，Kill 失败显示服务器原文，不整页报错。
4. **Kill 误杀**：PG 的 `pid + query_start` 不匹配时返回「查询已结束」；MySQL 非数字 id 必须拒绝；CH 非法 query_id 必须拒绝。
5. **连接生命周期**：关闭标签、删除连接、修改目标、同步刷新、主动断开都要关闭监控会话；关闭在途请求用 `seq` 作废旧回调。
6. **轮询可见性**：标签切走后不再发新请求；重新激活且数据超过当前间隔才立即刷新；同一标签最多一个 in-flight。
7. **速率正确性**：累计计数器必须按相邻样本差值展示；`dt <= 0` 或计数器回退（差值 < 0）返回 0，不能画出负速率或尖峰。
8. **自身排除**：MySQL 快照先取 `CONNECTION_ID()` 并剔除监控连接自身；PG/CH 同样排除自身，否则每次刷新都能看到监控查询。
9. **图表降级**：0/1 个样本显示「采集中…」，不 panic、不画假线；时间戳倒退不产生负值。

---

### Task 1: engine 监控契约与错误码

**Files:**
- Create: `engine/monitor.go`
- Modify: `engine/meta.go`（`DriverMeta.Monitor bool`）
- Modify: `engine/errors.go`（`ErrQueryGone`）
- Modify: `app/errors.go`（`ErrQueryGone` 映射）
- Modify: `locales/en.json`、`locales/zh-Hans.json`、`locales/catalog_gen.go`（生成）
- Test: `engine/monitor_test.go`、`engine/meta_test.go`（追加）

**Interfaces:**
- Consumes: 无。
- Produces:
  ```go
  type Monitorer interface {
      MonitorSnapshot(ctx context.Context) (*MonitorSnapshot, error)
  }
  type QueryKiller interface {
      KillQuery(ctx context.Context, id string) error
  }
  type ConnStat struct { Total, Active, Max int }
  type CPUStat struct { Percent, Load1 float64; HasLoad bool }
  type MemStat struct { Used, Total int64; Source string }
  type QueryStat struct {
      ID, PID, User, Database, Client, State, Command, Wait, SQL string
      StartedAt time.Time
      Elapsed time.Duration
      Running bool
      CPUPct float64
      MemBytes int64
      Own, Killable bool
  }
  type Metric struct { Key, Label string; Value float64; Text, Unit string; Counter bool }
  type KeyValue struct { Name, Value string }
  type MonitorSnapshot struct {
      CapturedAt time.Time
      Version string
      Uptime *time.Duration
      Connections *ConnStat
      CPU *CPUStat
      Memory *MemStat
      Queries []QueryStat
      Extra []Metric
      Raw []KeyValue
      Warnings []string
      QueriesTruncated bool
  }
  ```
- `engine.ErrQueryGone ErrorCode = "query_gone"`。

- [x] **Step 1: 写失败测试**

`engine/monitor_test.go`：

```go
package engine

import "testing"

func TestDriverMetaKeepsMonitorFlag(t *testing.T) {
	m := DriverMeta{Kind: "x", Monitor: true}.Normalized()
	if !m.Monitor {
		t.Fatal("Normalized dropped Monitor")
	}
}

func TestDriverMetaMonitorDefaultsOff(t *testing.T) {
	if DriverMeta{Kind: "x"}.Normalized().Monitor {
		t.Fatal("Monitor must default off")
	}
}
```

- [x] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./engine -run 'TestDriverMeta.*Monitor' -v`
Expected: 编译失败，`DriverMeta` 没有 `Monitor` 字段。

- [x] **Step 3: 实现**

- `engine/monitor.go` 按上面的类型落盘；注释写明「`ID` 只用于 `KillQuery`，不是展示字段」「`nil` 指针 = 数据源不提供该指标」。
- `engine/meta.go` 的 `DriverMeta` 增加 `Monitor bool`，`Normalized` 原样保留（零值即 false）。
- `engine/errors.go` 增加 `ErrQueryGone`，并在 `app/errors.go` 增加 `case engine.ErrQueryGone: return locales.AppErrQueryGone()`；`locales/en.json` 补 `appErrQueryGone: "The query has already finished"`，`zh-Hans.json` 补「查询已结束」，生成 catalog。

- [x] **Step 4: 运行测试，确认通过**

Run: `CGO_ENABLED=0 go1.27 test ./engine -run 'TestDriverMeta.*Monitor' -v`
Expected: PASS。

- [x] **Step 5: 提交**

Commit: `feat: 添加数据源监控契约与元数据标记`

---

### Task 2: PostgreSQL 监控实现

**Files:**
- Create: `driver/postgres/monitor.go`
- Modify: `driver/postgres/postgres.go`（`application_name` best-effort）
- Modify: `driver/postgres/postgres.go` 的 `init()`（`Monitor: true`）
- Test: `driver/postgres/monitor_test.go`（新建）、`driver/postgres/postgres_test.go`（追加集成用例）

**Interfaces:**
- Consumes: Task 1 的 `engine.Monitorer` / `engine.QueryKiller` / `engine.MonitorSnapshot`。
- Produces:
  ```go
  func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error)
  func (s *session) KillQuery(ctx context.Context, id string) error
  func encodePGQueryID(pid int, started time.Time) string
  func decodePGQueryID(id string) (pid int, started time.Time, err error)
  func pgQueryStat(pid int, user, db, client, state, wait string, started time.Time, elapsed time.Duration, sql string, running, own bool) engine.QueryStat
  ```

- [x] **Step 1: 写失败测试（纯映射 + id 往返）**

`driver/postgres/monitor_test.go`：

```go
package postgres

import (
	"testing"
	"time"

	"db-g/engine"
)

func TestPGMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("postgres")
	if !ok || !m.Monitor {
		t.Fatalf("postgres Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
	var _ engine.QueryKiller = (*session)(nil)
}

func TestPGQueryIDRoundTrip(t *testing.T) {
	start := time.Unix(1_700_000_000, 123456000).UTC()
	id := encodePGQueryID(8421, start)
	pid, got, err := decodePGQueryID(id)
	if err != nil || pid != 8421 || !got.Equal(start) {
		t.Fatalf("decode(%q) = %d, %v, %v", id, pid, got, err)
	}
}

func TestDecodePGQueryIDRejectsGarbage(t *testing.T) {
	for _, id := range []string{"", "abc@1", "12@x", "-1@1", "0@1"} {
		if _, _, err := decodePGQueryID(id); err == nil {
			t.Fatalf("decode(%q) must fail", id)
		}
	}
}

func TestPGQueryStatElapsedAndKillable(t *testing.T) {
	start := time.Now().Add(-3 * time.Second)
	q := pgQueryStat(42, "app", "orders", "10.0.0.2", "active", "Client:ClientRead", start, 3*time.Second, "select 1", true, true)
	if q.PID != "42" || !q.Own || !q.Killable || !q.Running || q.Wait != "Client:ClientRead" ||
		q.Elapsed != 3*time.Second || q.ID == "" {
		t.Fatalf("stat = %+v", q)
	}
}

func TestPGQueryStatIdleNotRunning(t *testing.T) {
	q := pgQueryStat(7, "app", "orders", "local", "idle", "", time.Now(), time.Minute, "select 1", false, false)
	if q.Running || q.Killable {
		t.Fatalf("idle row = %+v", q)
	}
}
```

- [x] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./driver/postgres -run 'TestPGMonitorMetadata|TestPGQueryID|TestDecodePGQueryID|TestPGQueryStat' -v`
Expected: 编译失败，`pgQueryStat` 签名/字段未定义。

- [x] **Step 3: 实现 `monitor.go`**

要点：

- `MonitorSnapshot`：
  - `s.db == nil` → `engine.NewUserError(engine.ErrSessionClosed, "")`。
  - 连接/uptime 查询：

    ```sql
    SELECT count(*),
           count(*) FILTER (WHERE state = 'active'),
           current_setting('max_connections')::int,
           extract(epoch FROM (now() - pg_postmaster_start_time()))::bigint
    FROM pg_stat_activity
    WHERE pid <> pg_backend_pid()
    ```

  - 查询列表（`pg_stat_activity`，排除自身 `pg_backend_pid()`，**不按 state 过滤**：

    ```sql
    SELECT pid, usename, datname,
           coalesce(host(client_addr), 'local') AS client,
           application_name,
           state,
           coalesce(nullif(wait_event_type, '') || ':' || wait_event, wait_event_type, '') AS wait,
           coalesce(query_start, xact_start, backend_start) AS started,
           extract(epoch FROM (now() - coalesce(query_start, xact_start, backend_start))) AS elapsed_s,
           query
    FROM pg_stat_activity
    WHERE pid <> pg_backend_pid()
    ORDER BY elapsed_s DESC NULLS LAST
    LIMIT 501
    ```

    扫描 `pid, usename, datname, client, application_name, state, wait, started, elapsed, query`；
    `Running = state == "active"`，`Killable = Running`（idle 行没有可取消的当前语句）；
    超过 500 置 `QueriesTruncated`。
  - PG < 9.6：首次遇到 `wait_event_type` 不存在（SQLSTATE 42703）时，重试旧 SQL
    `CASE WHEN waiting THEN 'Lock' ELSE '' END AS wait`，并在会话内记住回退。
  - Extra（`Counter=true` 的加 *，每项单独 best-effort，失败只追加 `Warnings`）：
    - 事务：`xact_commit`*、`xact_rollback`*；
    - 元组：`tup_inserted`*、`tup_updated`*、`tup_deleted`*、`tup_fetched`*、`tup_returned`*；
    - 块 I/O：`blks_hit`*、`blks_read`*；缓存命中率 = `blks_hit/(blks_hit+blks_read)`；
    - `deadlocks`*、`temp_files`*、`wal_bytes`*（`pg_wal_lsn_diff`，恢复中取 replay LSN）；
    - 库大小、连接上限。
  - Raw：`pg_settings` 的 `max_connections`/`server_version`/`shared_buffers`/`work_mem` 等关键项 +
    `pg_stat_database` 当前库行的键值；UI 折叠展示。
  - CPU / Memory 保持 nil。
- `KillQuery`：
  - `decodePGQueryID` 失败返回错误；
  - `SELECT pg_cancel_backend(pid) FROM pg_stat_activity WHERE pid=$1 AND query_start=to_timestamp($2::double precision/1000000)`；
  - 0 行 → `engine.NewUserError(engine.ErrQueryGone, "")`；扫描到 false 也按 `ErrQueryGone`。
- `openSession`：从字段拼 DSN 时，若 `params` 没有 `application_name`，加 `application_name=db-g`；
  用户自带 `p.DSN` 时不改写。同步更新现有 `TestOpenSessionBuildsDSN` 的期望 DSN
  （`?application_name=db-g&sslmode=disable`）。
- 快照里 `application_name == "db-g"` → `Own=true`。
- `init()` 元数据加 `Monitor: true`。

- [x] **Step 4: 运行单元测试**

Run: `CGO_ENABLED=0 go1.27 test ./driver/postgres -run 'TestPGMonitorMetadata|TestPGQueryID|TestDecodePGQueryID|TestPGQueryStat' -v`
Expected: PASS。

- [x] **Step 5: 加环境变量门控的集成测试**

在 `driver/postgres/postgres_test.go` 追加（复用现有 `DB_G_PG_*` 环境变量；没有则 `t.Skip`）：

```go
func monitorPGProfile(t *testing.T) engine.Profile {
	t.Helper()
	host := os.Getenv("DB_G_PG_HOST")
	if host == "" {
		t.Skip("DB_G_PG_HOST 未设置")
	}
	port := 5432
	if v := os.Getenv("DB_G_PG_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	return engine.Profile{Kind: "postgres", Host: host, Port: port,
		User: os.Getenv("DB_G_PG_USER"), Password: os.Getenv("DB_G_PG_PASSWORD"),
		Database: os.Getenv("DB_G_PG_DATABASE")}
}

func TestMonitorIntegration(t *testing.T) {
	p := monitorPGProfile(t)
	mon, err := engine.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := mon.Open(t.Context()); err != nil {
		t.Skipf("postgres 不可用: %v", err)
	}
	defer mon.Close()
	snap, err := mon.(engine.Monitorer).MonitorSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Connections == nil || snap.Connections.Max <= 0 {
		t.Fatalf("connections = %+v", snap.Connections)
	}

	// 第二个普通会话跑长查询；监控会话必须能看见并取消它。
	victim, err := engine.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := victim.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer victim.Close()
	done := make(chan error, 1)
	go func() {
		_, err := victim.RunStatement(t.Context(), "SELECT pg_sleep(30)")
		done <- err
	}()

	var target engine.QueryStat
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, err = mon.(engine.Monitorer).MonitorSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range snap.Queries {
			if strings.Contains(q.SQL, "pg_sleep") {
				target = q
			}
		}
		if target.ID != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if target.ID == "" {
		t.Fatal("pg_sleep query not visible in snapshot")
	}
	if err := mon.(engine.QueryKiller).KillQuery(t.Context(), target.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil && !strings.Contains(err.Error(), "cancel") {
			t.Fatalf("victim ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("victim did not stop after KillQuery")
	}
}
```

Run（有环境时）：
`DB_G_PG_HOST=… DB_G_PG_USER=… DB_G_PG_PASSWORD=… DB_G_PG_DATABASE=… CGO_ENABLED=0 go1.27 test ./driver/postgres -run TestMonitorIntegration -v`

- [x] **Step 6: 提交**

Commit: `feat: 实现 PostgreSQL 监控快照与查询终止`

---

### Task 3: MySQL 监控实现

**Files:**
- Create: `driver/mysql/monitor.go`
- Modify: `driver/mysql/mysql.go`（`connectionAttributes` best-effort、`Monitor: true`）
- Test: `driver/mysql/monitor_test.go`（新建）、`driver/mysql/mysql_test.go`（追加集成用例）

**Interfaces:**
- Produces:
  ```go
  func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error)
  func (s *session) KillQuery(ctx context.Context, id string) error
  func parseMySQLStatus(rows map[string]string) (engine.ConnStat, *time.Duration)
  func mysqlKillID(id string) (int64, error)
  func mysqlQueryStat(id int64, user, host, db, command, state, info string, seconds int64, own bool) engine.QueryStat
  func mysqlRowsExcludingOwn(rows []engine.QueryStat, ownID int64) []engine.QueryStat
  ```

- [x] **Step 1: 写失败测试**

```go
func TestMySQLMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("mysql")
	if !ok || !m.Monitor {
		t.Fatalf("mysql Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
	var _ engine.QueryKiller = (*session)(nil)
}

func TestParseMySQLStatus(t *testing.T) {
	conn, uptime := parseMySQLStatus(map[string]string{
		"Threads_connected": "12",
		"Threads_running":   "3",
		"Uptime":            "3600",
	})
	if conn.Total != 12 || conn.Active != 3 || conn.Max != 0 || uptime == nil || *uptime != time.Hour {
		t.Fatalf("conn=%+v uptime=%v", conn, uptime)
	}
}

func TestMySQLQueryStatOwnAndRunning(t *testing.T) {
	q := mysqlQueryStat(42, "app", "10.0.0.2:5000", "orders", "Query", "Sending data",
		"select 1", 3, false)
	if q.PID != "42" || !q.Running || q.Command != "Query" || q.Elapsed != 3*time.Second || q.Own {
		t.Fatalf("stat = %+v", q)
	}
	sleep := mysqlQueryStat(43, "app", "local", "orders", "Sleep", "", "", 60, false)
	if sleep.Running || sleep.Killable {
		t.Fatalf("sleep row = %+v", sleep)
	}
}

func TestMySQLKillID(t *testing.T) {
	if id, err := mysqlKillID("8421"); err != nil || id != 8421 {
		t.Fatalf("valid id: %d %v", id, err)
	}
	for _, bad := range []string{"", "1; DROP TABLE x", "abc", "-1", "1.5"} {
		if _, err := mysqlKillID(bad); err == nil {
			t.Fatalf("mysqlKillID(%q) must fail", bad)
		}
	}
}
```

- [x] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./driver/mysql -run 'TestMySQLMonitorMetadata|TestMySQLQueryStat|TestParseMySQLStatus|TestMySQLKillID' -v`
Expected: 编译失败。

- [x] **Step 3: 实现**

- 快照：
  - `SHOW GLOBAL STATUS` → `map[string]string`；`SELECT @@max_connections` 补 `Max`；
    `Threads_connected` / `Threads_running` / `Uptime`。
  - 查询列表：先 `SELECT CONNECTION_ID()` 取监控连接自身 id，再执行：

    ```sql
    SHOW FULL PROCESSLIST;
    ```

    `SHOW FULL PROCESSLIST` 不需要额外权限，`Info` 不会被截断。按 `TIME DESC` 排序，
    剔除 `CONNECTION_ID()` 自身后截断到 500；超过 500 置 `QueriesTruncated`。
    `Running = Command <> 'Sleep' && INFO IS NOT NULL`，`Killable = Running`；`Command` 原样保留。
  - Own（best-effort，单独一次查询，失败忽略）：

    ```sql
    SELECT PROCESSLIST_ID
    FROM performance_schema.session_connect_attrs
    WHERE ATTR_NAME = 'program_name' AND ATTR_VALUE = 'db-g'
    ```

  - 内存（best-effort）：先 `SELECT total_allocated FROM sys.memory_global_total`；
    失败再 `SELECT SUM(CURRENT_NUMBER_OF_BYTES_USED) FROM performance_schema.memory_summary_global_by_event_name`；
    都失败省略 `Memory` 并追加 warning。CPU 保持 nil。
  - Extra（`Counter=true` 的加 *）：`queries`*（取 `Queries`，没有则 `Questions`）、
    `bytes_received/bytes_sent`*、`com_select/insert/update/delete`*、`slow_queries`*、
    `innodb_read_requests/innodb_reads`*、`threads_connected/threads_running`；
    另加 `innodb_buffer_pool_bytes_data`。
  - Raw：完整 `SHOW GLOBAL STATUS` 键值 + 关键 `SHOW GLOBAL VARIABLES`（`version`、`max_connections`）。
- `KillQuery`：`mysqlKillID` 校验后 `ExecContext(ctx, "KILL QUERY "+strconv.FormatInt(id, 10))`；
  服务器返回的 `ER_NO_SUCH_THREAD` 等错误原样返回。
- `openSession`：`cfg.ConnectionAttributes` 为空时设为 `program_name:db-g`；
  非空且不含 `program_name:` 时追加 `,program_name:db-g`。
- `init()` 加 `Monitor: true`。

- [x] **Step 4: 单元测试**

Run: `CGO_ENABLED=0 go1.27 test ./driver/mysql -run 'TestMySQLMonitorMetadata|TestMySQLQueryStat|TestParseMySQLStatus|TestMySQLKillID' -v`
Expected: PASS。

- [x] **Step 5: 环境变量门控集成测试**

同 Task 2 的模式，用 `SELECT SLEEP(30)` 在第二个会话里跑长查询：
snapshot 能看到，Kill 后长查询返回，下一次快照不再包含它。

Run（有环境时）：`DB_G_MYSQL_HOST=… CGO_ENABLED=0 go1.27 test ./driver/mysql -run TestMonitorIntegration -v`

- [x] **Step 6: 提交**

Commit: `feat: 实现 MySQL 监控快照与查询终止`

---

### Task 4: ClickHouse 监控实现

**Files:**
- Create: `driver/clickhouse/monitor.go`
- Modify: `driver/clickhouse/clickhouse.go` 的 `init()`（`Monitor: true`）
- Test: `driver/clickhouse/monitor_test.go`（新建）、`driver/clickhouse/clickhouse_test.go`（追加集成用例）

**Interfaces:**
- Produces:
  ```go
  func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error)
  func (s *session) KillQuery(ctx context.Context, id string) error
  func chKillID(id string) (string, error)
  func chConnections(metrics map[string]float64) *engine.ConnStat
  func chCPU(async map[string]float64) *engine.CPUStat
  ```

- [x] **Step 1: 写失败测试**

```go
func TestCHMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("clickhouse")
	if !ok || !m.Monitor {
		t.Fatalf("clickhouse Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
	var _ engine.QueryKiller = (*session)(nil)
}

func TestCHKillID(t *testing.T) {
	if id, err := chKillID("dbg-abc_123"); err != nil || id != "dbg-abc_123" {
		t.Fatalf("valid: %q %v", id, err)
	}
	for _, bad := range []string{"", "a b", "x'y", "长", strings.Repeat("a", 129)} {
		if _, err := chKillID(bad); err == nil {
			t.Fatalf("chKillID(%q) must fail", bad)
		}
	}
}

func TestCHConnectionsAndCPU(t *testing.T) {
	c := chConnections(map[string]float64{
		"TCPConnection": 4, "HTTPConnection": 2, "MySQLConnection": 1,
		"PostgreSQLConnection": 0, "InterserverConnection": 1, "Query": 3,
	})
	if c == nil || c.Total != 8 || c.Active != 3 {
		t.Fatalf("connections = %+v", c)
	}
	cpu := chCPU(map[string]float64{"OSUserTimeNormalized": 12, "OSSystemTimeNormalized": 8})
	if cpu == nil || cpu.Percent != 20 {
		t.Fatalf("cpu = %+v", cpu)
	}
}
```

- [x] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./driver/clickhouse -run 'TestCHMonitorMetadata|TestCHKillID|TestCHConnectionsAndCPU' -v`
Expected: 编译失败。

- [x] **Step 3: 实现**

- 快照：
  - `system.metrics` 一次取 `Query/TCPConnection/HTTPConnection/MySQLConnection/PostgreSQLConnection/InterserverConnection/MemoryTracking`；
  - `system.asynchronous_metrics` 取 `OSMemoryTotal/OSMemoryAvailable/OSUserTimeNormalized/OSSystemTimeNormalized/LoadAverage1`；
  - CPU：`User + System Normalized` 作为百分比；没有则用 `LoadAverage1` 填 `Load1/HasLoad`，`Percent=0`；
  - Memory：`MemoryTracking` 为已用；`OSMemoryTotal > 0` 时填 total；
  - 查询列表：

    ```sql
    SELECT query_id, user, address, current_database, elapsed,
           memory_usage, query_start_time, query, client_name
    FROM system.processes
    WHERE is_initial_query
    ORDER BY elapsed DESC
    LIMIT 501
    SETTINGS query_id = 'dbg-monitor-<nano>'
    ```

    结果里过滤掉 `dbg-monitor-` 前缀自身；超过 500 截断。
  - Own 恒 false（clickhouse-go 的 `ClientInfo` 不可配置，见 spec §6.3）。
  - Extra：`memory_tracking`、`tcp_connections`、`query_running` 为仪表值；
    `ReadonlyReplica` / `Merge` / `BackgroundPoolTask` 等能拿到的累计项标 `Counter`（Key 统一小写）。
  - Raw：`system.metrics` 与 `system.asynchronous_metrics` 的原始键值。
- Kill：`chKillID` 校验后 `ExecContext(ctx, "KILL QUERY WHERE query_id = '"+id+"' SYNC")`；
  id 已通过白名单校验，无需再转义。
- `init()` 加 `Monitor: true`。

- [x] **Step 4: 单元测试**

Run: `CGO_ENABLED=0 go1.27 test ./driver/clickhouse -run 'TestCHMonitorMetadata|TestCHKillID|TestCHConnectionsAndCPU' -v`
Expected: PASS。

- [x] **Step 5: 环境变量门控集成测试**

`DB_G_CK_*` 存在时：跑一个耗时查询（例如大 `numbers()` 聚合），snapshot 能看到；
Kill 后查询在超时内结束。若目标版本不支持 `SETTINGS query_id`，集成用例允许 skip 并记录。

- [x] **Step 6: 提交**

Commit: `feat: 实现 ClickHouse 监控快照与查询终止`

---

### Task 5: rqlite / SQLite 降级监控

**Files:**
- Create: `driver/rqlite/monitor.go`、`driver/sqlite/monitor.go`
- Modify: 两个驱动 `init()` 的 `DriverMeta`（`Monitor: true`）
- Test: `driver/rqlite/monitor_test.go`、`driver/sqlite/monitor_test.go`

**Interfaces:**
- Produces:
  ```go
  func parseRqliteStatus(raw []byte) (*engine.MonitorSnapshot, error) // rqlite
  func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error) // 两者
  ```

- [x] **Step 1: 写失败测试**

rqlite（用合成 JSON，参考 `/status` 的 `build/node/runtime` 字段）：

```go
func TestRqliteMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("rqlite")
	if !ok || !m.Monitor {
		t.Fatalf("rqlite Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
}

func TestParseRqliteStatus(t *testing.T) {
	raw := []byte(`{
	  "build":{"version":"8.34.0","branch":"master","commit":"abc"},
	  "node":{"start_time":"2026-12-01T10:00:00Z","uptime":"2h"},
	  "runtime":{"num_goroutine":17,"version":"go1.27"}
	}`)
	snap, err := parseRqliteStatus(raw)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version != "8.34.0" || snap.Uptime == nil || *snap.Uptime != 2*time.Hour {
		t.Fatalf("version/uptime: %+v", snap)
	}
	if len(snap.Queries) != 0 || snap.Connections != nil {
		t.Fatalf("degraded snapshot must not pretend: %+v", snap)
	}
}
```

SQLite：

```go
func TestSQLiteMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("sqlite")
	if !ok || !m.Monitor {
		t.Fatalf("sqlite Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
}

func TestSQLiteMonitorSnapshot(t *testing.T) {
	db := filepath.Join(t.TempDir(), "a.db")
	s, err := engine.Open(engine.Profile{Kind: "sqlite", DSN: db})
	if err != nil { t.Fatal(err) }
	if err := s.Open(t.Context()); err != nil { t.Fatal(err) }
	defer s.Close()
	snap, err := s.(engine.Monitorer).MonitorSnapshot(t.Context())
	if err != nil { t.Fatal(err) }
	if snap.Connections != nil || len(snap.Queries) != 0 { t.Fatalf("unexpected server data: %+v", snap) }
	// 至少应有一个文件或页面相关 Extra
	if len(snap.Extra) == 0 { t.Fatalf("no extras: %+v", snap) }
}
```

- [x] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./driver/rqlite ./driver/sqlite -run 'TestRqliteMonitorMetadata|TestSQLiteMonitorMetadata|TestParseRqliteStatus|TestSQLiteMonitorSnapshot' -v`
Expected: 编译失败。

- [x] **Step 3: 实现**

- rqlite：`s.remote.client.Status(ctx)` 取原始 JSON，解析能识别的字段（`build.version`、`node.start_time`、`node.uptime`、`runtime.num_goroutine`、`runtime.version`）；
  `Version` / `Uptime` / `Extra` / `Raw`；不填 `Connections` / `Queries` / `Memory`；不实现 `QueryKiller`。
- SQLite：`os.Stat(s.path)` 填文件大小（`:memory:` 跳过）；`PRAGMA page_count` / `page_size` / `freelist_count` / `journal_mode` 填 Extra 与 `Raw`；
  不填连接、查询、CPU、内存；不实现 `QueryKiller`。
- 两者 `Monitor: true`。

- [x] **Step 4: 运行测试，确认通过**

Run: `CGO_ENABLED=0 go1.27 test ./driver/rqlite ./driver/sqlite -run 'TestRqliteMonitorMetadata|TestSQLiteMonitorMetadata|TestParseRqliteStatus|TestSQLiteMonitorSnapshot' -v`
Expected: PASS。

- [x] **Step 5: 提交**

Commit: `feat: 添加 rqlite 与 SQLite 降级监控面板`

---

### Task 6: UI 活动标签种类收敛（行为不变）

**Files:**
- Modify: `ui/consolestate.go`（`tabKind`、`activeTabKind`）
- Modify: `ui/titlebar.go`、`ui/shortcuts.go`、`ui/root.go`（把「是否控制台」的判断从 `!viewerActive()` 换成 `activeTabKind() == tabConsole`）
- Test: `ui/tabs_test.go`（追加最小用例）

**Interfaces:**
- Produces:
  ```go
  type tabKind int
  const (
      tabConsole tabKind = iota
      tabViewer
      tabMonitor
  )
  func (a *root) activeTabKind() tabKind // 本任务里 monitor 分支先返回 tabConsole
  ```

- [x] **Step 1: 写测试**

```go
func TestActiveTabKindConsoleByDefault(t *testing.T) {
	a := newConsoleRoot(t)
	if got := a.activeTabKind(); got != tabConsole {
		t.Fatalf("kind = %v", got)
	}
}
```

- [x] **Step 2: 实现**

- 在 `ui/consolestate.go` 加类型与函数；`tabMonitor` 常量先保留，等 Task 7 使用。
- 搜索并替换「控制台专属动作」判断：

  ```bash
  grep -rn "viewerActive()" ui --include='*.go' | grep -v _test
  ```

  只替换语义是「当前不是控制台」的地方（标题栏、快捷键作用域、执行入口）；
  `gridSession` / `gridRuntime` / `viewerPane` 等**表视图专用**逻辑保持 `viewerActive()`。
- 不改任何用户可见行为；现有 UI 测试必须原样通过。

- [x] **Step 3: 跑 UI 测试**

Run: `CGO_ENABLED=0 go1.27 test ./ui -run 'TestTab|TestShortcut|TestActiveTabKind' -v`
Expected: PASS；随后 `make ci`。

- [x] **Step 4: 提交**

Commit: `ui: 收敛活动标签种类判断`

---

### Task 7: 监控标签状态与生命周期

**Files:**
- Create: `ui/monitor.go`（本任务先放类型、激活、关闭、标签按钮与占位内容）
- Modify: `ui/consolestate.go`（`MonitorTabs` / `MonitorOrder` / `ActiveMonitor`）
- Modify: `ui/root.go`（初始化 map、内容区分支、`activateConsole`/`activateViewer` 先离开监控）
- Modify: `ui/tabs.go`（标签行、左右面板、`activeTabReveal`、`activeTabKey`、`switchToRecentConsole`）
- Modify: `ui/deferred.go`（`deferActivateMonitor`）
- Modify: `ui/sidebar.go`（连接右键菜单「监控」）
- Modify: `ui/run.go`（`cleanupRemovedConn`）、`ui/sidebar.go`（目标变更）、`ui/sync_settings.go`（同步刷新）、`ui/sessions.go`（`disconnectConn`）
- Modify: `ui/palette.go`（命令面板可搜到监控标签）
- Modify: `ui/shortcuts.go`（监控标签内不执行控制台动作）
- Locales: `monitorMenuOpen` / `monitorTabTitle` / `monitorTabTooltip` + 生成
- Test: `ui/monitor_test.go`

**Interfaces:**
- Consumes: `engine.Meta(kind).Monitor`（Task 1–5）、`activeTabKind`（Task 6）。
- Produces:
  ```go
  type monitorTab struct {
      connID  string
      name    string
      profile app.ConnProfile // 打开监控会话用；连接变更时整个标签关闭
      // Task 8 再补 session / snap / loading / err / seq / nextAt / sel
  }
  func (t *monitorTab) id() string // 本任务用 connID
  func (a *root) newMonitorTab(p app.ConnProfile) *monitorTab
  func (a *root) openMonitorTab(p app.ConnProfile)
  func (a *root) activateMonitor(connID string)
  func (a *root) leaveMonitor()
  func (a *root) closeMonitorTab(connID string)
  func (a *root) closeMonitorsOf(connID string)
  func (a *root) monitorActive() bool
  func (a *root) activeMonitorTab() *monitorTab
  func (a *root) monitorPane(c *ui.Context) // 本任务占位
  ```

- [x] **Step 1: 写失败测试**

`ui/monitor_test.go`（用 `newConsoleRoot` + `seedConsoleConn`；不需要真实连接）：

```go
func TestMonitorMenuOpensTab(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("监控"); err != nil {
		t.Fatal(err)
	}
	if a.tabs.ActiveMonitor != p.ID {
		t.Fatalf("monitor not opened: %+v", a.tabs.MonitorOrder)
	}
}

func TestOpenMonitorTabOncePerConnection(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.openMonitorTab(p)
	a.openMonitorTab(p)
	if len(a.tabs.MonitorOrder) != 1 || a.tabs.ActiveMonitor != p.ID {
		t.Fatalf("order=%v active=%q", a.tabs.MonitorOrder, a.tabs.ActiveMonitor)
	}
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	if !tt.HasText("监控") {
		t.Fatalf("monitor tab missing: %q", tt.Texts())
	}
}

func TestCloseActiveMonitorReturnsToConsole(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	if _, err := a.consoleMgr().Create(p.ID, "控制台"); err != nil { t.Fatal(err) }
	a.openMonitorTab(p)
	a.closeMonitorTab(p.ID)
	if a.tabs.ActiveMonitor != "" || a.activeTabKind() != tabConsole {
		t.Fatalf("active monitor=%q kind=%v", a.tabs.ActiveMonitor, a.activeTabKind())
	}
}

func TestCleanupRemovedConnClosesMonitor(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.openMonitorTab(p)
	a.closeMonitorsOf(p.ID)
	if len(a.tabs.MonitorOrder) != 0 || a.tabs.ActiveMonitor != "" {
		t.Fatalf("monitor not closed: %+v", a.tabs)
	}
}
```

- [x] **Step 2: 运行测试，确认失败**

Run: `CGO_ENABLED=0 go1.27 test ./ui -run 'TestMonitorMenuOpensTab|TestOpenMonitorTab|TestCloseActiveMonitor|TestCleanupRemovedConnClosesMonitor' -v`
Expected: 编译失败，`openMonitorTab` 未定义。

- [x] **Step 3: 实现**

- `consolestate.go` 加字段；`root.go` 初始化 `MonitorTabs: map[string]*monitorTab{}`。
- `newMonitorTab(p)` 保存 `connID / name / profile`；`openMonitorTab` 先检查
  `engine.Meta(p.Kind).Monitor`，为 false 直接返回；同一 `connID` 只创建一个标签，重复打开只激活。
- `activeTabKind` 改为：`monitorActive` > `viewerActive` > console。
- `activateMonitor`：
  - 若当前是表视图 → `leaveViewer()`；
  - 否则若是控制台 → `flushActive()`（失败则放弃切换，与 `activateViewer` 同款）+ `a.tabs.ConsoleGrid = a.grid`；
  - `ActiveMonitor = connID`；`touchConsoleMRU("mon:"+connID)`。
- `leaveMonitor`：只清 `ActiveMonitor`，不动 `ActiveConsole` / `grid`。
- `activateConsole` / `activateViewer` 入口先 `leaveMonitor()`。
- 标签行：控制台 → 表视图 → 监控；`monitorTabButton` 显示 `iconActivity`（若图标不存在，在 `tools/lucideicons/main.mjs` 加 `iconActivity: "activity"` 并生成）+ `monitorTabTitle`（“监控”，加粗激活）+ 连接名（次要文字）；
  右键菜单：刷新（本任务空操作，Task 8 接）、关闭。
- 左右标签面板加 `monitorTabPanelRow`；`tabMatchesFilter` 复用。
- `activeTabKey` 返回 `"mon:"+connID`；`switchToRecentConsole` 支持该前缀；
  `activeTabReveal` 支持 `"m:"+connID`。
- 侧栏右键菜单：`engine.Meta(p.Kind).Monitor` 为真时显示「监控」，点击 `a.openMonitorTab(p)`；
  放在「刷新元数据」之前，并加分隔线。
- 清理点：`cleanupRemovedConn`、目标变更、`refreshAfterSync`、`disconnectConn` 调 `closeMonitorsOf`（本任务只关标签）。
- 命令面板：`paletteConsoles()` 增加监控标签项（标签「监控 · <连接名>」），动作 `deferActivateMonitor`。
- 快捷键：`activeTabKind() != tabConsole` 时不执行控制台动作；监控内 `Ctrl+Enter` 必须不消费给编辑器/结果区。
- `monitorPane` 本任务先显示空态（临时复用 `locales.ViewerLoading()`），并放一个刷新按钮占位；Task 8 替换为真实仪表盘。

- [x] **Step 4: 运行测试**

Run: `CGO_ENABLED=0 go1.27 test ./ui -run 'TestMonitorMenuOpensTab|TestOpenMonitorTab|TestCloseActiveMonitor|TestCleanupRemovedConnClosesMonitor|TestActiveTabKind' -v`
Expected: PASS。

- [x] **Step 5: 提交**

Commit: `ui: 添加监控标签类型与入口`

---

### Task 8: 监控会话、概览渲染与可配置轮询

**Files:**
- Modify: `ui/monitor.go`
- Create: `ui/monitor_metrics.go`
- Locales: 身份头、分段、卡片、原始状态、刷新间隔、状态文案 + 生成
- Test: `ui/monitor_test.go`

**Interfaces:**
- Produces:
  ```go
  type monitorPage int
  const (
      monitorOverview monitorPage = iota
      monitorProcesses
  )
  type monitorSample struct {
      At         time.Time
      Values     map[string]float64 // Counter/Gauge 原始值
      ConnTotal  int
      ConnActive int
  }
  func monitorSampleFromSnapshot(s *engine.MonitorSnapshot) monitorSample
  func monitorRate(prev, curr monitorSample, key string) float64
  func monitorBackoff(failures int, interval time.Duration) time.Duration
  func monitorClampInterval(d time.Duration) time.Duration // 0/1/2/5/10s，其他回默认 5s
  func (a *root) ensureMonitorSession(t *monitorTab)
  func (a *root) startMonitorRefresh(t *monitorTab)
  func (a *root) refreshMonitor(t *monitorTab) // headless 同步、窗口异步
  func (a *root) monitorHeader(c *ui.Context, t *monitorTab)
  func (a *root) monitorCards(c *ui.Context, t *monitorTab)
  func (a *root) monitorRawStatus(c *ui.Context, t *monitorTab)
  func (a *root) monitorProcesses(c *ui.Context, t *monitorTab)
  ```
- `monitorTab` 补：
  ```go
  session engine.Session
  opening bool
  openErr string
  snap *engine.MonitorSnapshot
  samples []monitorSample
  loading bool
  err string
  seq uint64
  nextAt time.Time
  interval time.Duration
  failures int
  page monitorPage // overview / processes
  sel int
  runningOnly bool
  rawFilter string
  processFilter string
  list ui.ListState
  ```

- [x] **Step 1: 写失败测试**

```go
type fakeMonitorSession struct {
	snap *engine.MonitorSnapshot
	err  error
}

func (s *fakeMonitorSession) Open(context.Context) error { return nil }
func (s *fakeMonitorSession) Close() error { return nil }
func (s *fakeMonitorSession) Caps() engine.Capabilities { return 0 }
func (s *fakeMonitorSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return nil, errors.New("not used")
}
func (s *fakeMonitorSession) MonitorSnapshot(context.Context) (*engine.MonitorSnapshot, error) {
	return s.snap, s.err
}

func TestMonitorRateAndReset(t *testing.T) {
	prev := monitorSample{At: time.Unix(100, 0), Values: map[string]float64{"queries": 100}}
	curr := monitorSample{At: time.Unix(102, 0), Values: map[string]float64{"queries": 160}}
	if got := monitorRate(prev, curr, "queries"); got != 30 {
		t.Fatalf("rate = %v", got)
	}
	reset := monitorSample{At: time.Unix(103, 0), Values: map[string]float64{"queries": 5}}
	if got := monitorRate(curr, reset, "queries"); got != 0 {
		t.Fatalf("reset rate = %v", got)
	}
	if got := monitorRate(curr, curr, "queries"); got != 0 {
		t.Fatalf("zero dt rate = %v", got)
	}
}

func TestMonitorBackoff(t *testing.T) {
	want := []time.Duration{3 * time.Second, 6 * time.Second, 12 * time.Second, 30 * time.Second, 30 * time.Second}
	for i, w := range want {
		if got := monitorBackoff(i+1, 5*time.Second); got != w {
			t.Fatalf("backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
}

func TestMonitorPaneRendersSnapshot(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	fk := &fakeMonitorSession{snap: &engine.MonitorSnapshot{
		Version: "16.2",
		Connections: &engine.ConnStat{Total: 12, Active: 3, Max: 100},
		Queries: []engine.QueryStat{{PID: "8421", User: "app", Database: "orders", SQL: "select 1", Running: true, Elapsed: 2 * time.Second}},
		Extra: []engine.Metric{{Key: "qps", Value: 12, Unit: "count", Counter: true}},
		Raw: []engine.KeyValue{{Name: "max_connections", Value: "100"}},
	}}
	tb.session, tb.snap = fk, fk.snap
	tb.interval = 5 * time.Second
	tb.nextAt = time.Now().Add(time.Hour) // 渲染测试不触发真实轮询
	tb.samples = []monitorSample{monitorSampleFromSnapshot(fk.snap)}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	for _, want := range []string{"12", "3", "8421", "app", "select 1", "16.2"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
}

func TestMonitorIntervalOffStopsScheduling(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.session, tb.interval, tb.nextAt = &fakeMonitorSession{}, 0, time.Time{}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	if !tb.nextAt.IsZero() {
		t.Fatalf("nextAt = %v, want zero while auto refresh off", tb.nextAt)
	}
	if tb.loading {
		t.Fatal("auto refresh off must not start a request")
	}
}
```

- [x] **Step 2: 实现**

- `monitor_metrics.go`：
  - `monitorSampleFromSnapshot`：把 `Extra` 的 `Value` 按 `Key` 存入 `Values`，再加
    `connections_total`、`connections_active`、`queries_running`；不存 SQL。
  - `monitorRate`：`dt <= 0` 或差值 < 0 → 0；否则 `delta / dt.Seconds()`。
  - `monitorBackoff(failures, interval)`：从 3s 起翻倍，封顶 30s；没有失败时返回 `interval`。
  - `monitorClampInterval`：只接受 0/1/2/5/10s，其他回 5s。
  - `formatMonitorRate` / `formatMonitorDuration`（复用 `humanBytes` 处理字节）。
- `ensureMonitorSession`：
  - 后台 `engine.Open(engineProfile(t.profile))`；`context.WithTimeout(..., 5*time.Second)`；`sess.Open`；
  - 断言 `engine.Monitorer`，否则 `openErr = engine.ErrUnsupported.Error()`；
  - headless 同步；窗口用 `win.Update` 回投；
  - 成功后立即 `refreshMonitor(t)`；失败保留 `openErr`，按 `monitorBackoff` 退避重试，页面给「重试」。
- `refreshMonitor`：
  - 未打开则先 `ensureMonitorSession`；
  - `t.loading = true; t.seq++`；后台 `sess.(engine.Monitorer).MonitorSnapshot(ctx)`；
  - 成功替换 `t.snap`、清 `err`、`failures=0`、追加 `monitorSample`（最多 300）；
  - 失败保留旧 `snap`、`err`、`failures++`；
  - 回调检查 `seq` 与标签仍在。
- `monitorPane`：
  - `consoleContent` 的 `tabMonitor` 分支调用它；激活且 `t.session == nil && !t.opening` 时先 `ensureMonitorSession(t)`；
  - `t.interval == 0` 时停止自动轮询，但首次打开和手动刷新仍拉一帧；
  - 顶部：`monitorHeader`（`connKindIcon` + `t.name` + `Version` Badge）+ 间隔下拉（关/1/2/5/10s）+ 刷新 + 关闭；
  切换间隔立即重排 `nextAt`，切到「关闭」时把 `nextAt` 置零并停止排帧；
  - `ui.Segmented(c, (*int)(&t.page), locales.MonitorOverview(), locales.MonitorProcesses())`；
  - 概览：卡片（连接 / 运行中 / QPS/TPS / 缓存命中 / 内存 / 流量 / 慢查询 / 死锁 / uptime / Extra）。
    `Metric.Counter` 用相邻样本 `monitorRate` 显示每秒速率，仪表值直接显示；`nil` 或缺失显示 `—` +
    Tooltip「不支持」。下方是 `monitorRawStatus`（折叠 + 搜索 `t.rawFilter`）；趋势图由 Task 9 插入卡片与原始状态之间。
  - 进程：调 `monitorProcesses`（Task 10 补 Kill/搜索/预览，本任务先渲染基础表）；
  - 空态、错误横幅、`Warnings` 折叠、`QueriesTruncated` 提示；`t.snap == nil` 时只显示「连接中/重试」，
    卡片、原始状态和图表都不得 panic；
  - 轮询：
    ```go
    if t.interval > 0 && !t.loading && t.session != nil && now.After(t.nextAt) {
        a.startMonitorRefresh(t)
        t.nextAt = now.Add(t.interval)
    }
    if d := time.Until(t.nextAt); t.interval > 0 && d > 0 { c.After(d) }
    ```
    标签不可见时 `monitorPane` 不渲染，因此不排帧。

- [x] **Step 3: 运行测试**

Run: `CGO_ENABLED=0 go1.27 test ./ui -run 'TestMonitorRate|TestMonitorBackoff|TestMonitorPane|TestMonitorIntervalOff' -v`
Expected: PASS。

- [x] **Step 4: 提交**

Commit: `ui: 接入监控快照、速率与可配置轮询`

---

### Task 9: 趋势图（最近 300 个样本）

**Files:**
- Create: `ui/monitor_charts.go`
- Modify: `ui/monitor.go`（概览调用 `monitorCharts`）
- Locales: 图表标题与「采集中…」+ 生成
- Test: `ui/monitor_test.go`

**Interfaces:**
- Consumes: `t.samples`（Task 8）。
- Produces:
  ```go
  type monitorSeries struct { Name string; Values []float64 }
  func (a *root) monitorCharts(c *ui.Context, t *monitorTab)
  func (a *root) monitorLineChart(c *ui.Context, title string, samples []monitorSample, series []monitorSeries, format func(float64) string)
  func monitorSeriesValues(samples []monitorSample, key string) []float64
  func monitorSeriesRate(samples []monitorSample, key string) []float64
  ```

- [x] **Step 1: 写失败测试**

```go
func TestMonitorChartDegradesWithFewSamples(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.snap = &engine.MonitorSnapshot{Connections: &engine.ConnStat{Total: 1}}
	tb.session = &fakeMonitorSession{snap: tb.snap}
	tb.samples = []monitorSample{{At: time.Now(), ConnTotal: 1}}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	if !tt.HasText("采集中") {
		t.Fatalf("chart placeholder missing: %q", tt.Texts())
	}
}

func TestMonitorChartWithSamplesDoesNotPanic(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	now := time.Now()
	for i := 0; i < 3; i++ {
		tb.samples = append(tb.samples, monitorSample{At: now.Add(time.Duration(i) * 5 * time.Second), ConnTotal: i + 1, ConnActive: i})
	}
	tb.session = &fakeMonitorSession{snap: &engine.MonitorSnapshot{Connections: &engine.ConnStat{Total: 3}}}
	tb.interval, tb.nextAt = 0, time.Time{}
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
}
```

- [x] **Step 2: 实现**

- 用 `github.com/egoist/mygo/ui/chart`：`chart.Plot` + `chart.NewLinear`/`chart.NewTime` + `chart.Line`
  （在 `Draw` 里用 `chart.X/Y` 把样本映射到 plot 区域）。
- 概览渲染 2–4 张固定高度图：
  - 吞吐：`qps`/`tps`（Counter 速率）或 `Queries` 速率；
  - 连接/运行中：`ConnTotal`、`ConnActive`；
  - 内存/缓存命中：按可用指标选择；
  - MySQL 流量、PG 事务/元组按可用指标追加。
- 少于 2 个样本：显示 `monitorChartCollecting`，不调用绘图。
- 图表只在 `t.samples` 变化后重建；每帧最多 4 张，高度固定，避免页面跳动。

- [x] **Step 3: 运行测试**

Run: `CGO_ENABLED=0 go1.27 test ./ui -run 'TestMonitorChart' -v`
Expected: PASS。

- [x] **Step 4: 提交**

Commit: `ui: 添加监控趋势图`

---

### Task 10: Kill 查询与进程表交互

**Files:**
- Modify: `ui/monitor.go`、`ui/monitor_charts.go`（无关）
- Locales: Kill 确认、进程筛选、完整 SQL + 生成
- Test: `ui/monitor_test.go`

**Interfaces:**
- `monitorTab` 补：
  ```go
  killOpen bool
  killTarget engine.QueryStat
  killing bool
  sqlOpen bool
  sqlTitle string
  sqlText string
  ```
- Produces:
  ```go
  func (a *root) requestMonitorKill(t *monitorTab, q engine.QueryStat)
  func (a *root) confirmMonitorKill(t *monitorTab)
  func (a *root) monitorKillModal(c *ui.Context)
  func (a *root) monitorSQLModal(c *ui.Context)
  func (a *root) monitorVisibleQueries(t *monitorTab) []engine.QueryStat
  ```
- `monitorVisibleQueries`：先按 `t.runningOnly` 过滤 `Running`，再按 `t.processFilter` 对 PID/用户/库/状态/等待/SQL 做大小写不敏感包含匹配；返回当前展示顺序。
- 进程表：
  - 搜索框 `t.processFilter` 过滤 PID/用户/库/状态/等待/SQL；
  - `t.runningOnly` 默认 true，用 `QueryStat.Running` 过滤；
  - 列头用 `ui.Table` 排序（默认 `Elapsed` 降序）；
  - `Own` 行弱化 + 「本客户端」标记；
  - SQL 单行截断，点击/右键「查看完整 SQL」打开只读弹窗并支持复制。

- [x] **Step 1: 写失败测试**

```go
type fakeKiller struct {
	fakeMonitorSession
	killed []string
}

func (s *fakeKiller) KillQuery(_ context.Context, id string) error {
	s.killed = append(s.killed, id)
	return nil
}

func TestMonitorKillRequiresConfirm(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	fk := &fakeKiller{fakeMonitorSession: fakeMonitorSession{snap: &engine.MonitorSnapshot{
		Queries: []engine.QueryStat{{ID: "42@1700000000000000", PID: "42", Running: true, Killable: true}},
	}}}
	tb.session = fk
	tb.snap = fk.snap
	a.tabs.MonitorTabs[p.ID] = tb
	a.tabs.ActiveMonitor = p.ID
	a.requestMonitorKill(tb, fk.snap.Queries[0])
	if len(fk.killed) != 0 {
		t.Fatal("kill must wait for confirmation")
	}
	a.confirmMonitorKill(tb)
	if len(fk.killed) != 1 || fk.killed[0] != "42@1700000000000000" {
		t.Fatalf("killed = %v", fk.killed)
	}
}

func TestMonitorProcessFilter(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tb := a.newMonitorTab(p)
	tb.snap = &engine.MonitorSnapshot{Queries: []engine.QueryStat{
		{PID: "1", SQL: "select a", Running: true},
		{PID: "2", SQL: "select b", Running: false},
	}}
	tb.runningOnly = true
	if got := a.monitorVisibleQueries(tb); len(got) != 1 || got[0].PID != "1" {
		t.Fatalf("running filter = %+v", got)
	}
	tb.runningOnly, tb.processFilter = false, "select b"
	if got := a.monitorVisibleQueries(tb); len(got) != 1 || got[0].PID != "2" {
		t.Fatalf("search filter = %+v", got)
	}
}
```

- [x] **Step 2: 实现**

- 查询表选中行：工具条「终止选中查询」按钮，`t.sel` 指向行；`Killable=false` 或 `ID==""` 时禁用。
- 行右键菜单「终止查询」调用 `requestMonitorKill`。
- `requestMonitorKill`：`q.Killable && q.ID != ""` 才处理；设置 `killOpen=true` + `killTarget`，不直接调用。
- `monitorKillModal`：`ui.Modal(c, &t.killOpen, ...)`，展示 PID/用户/库/持续/SQL 摘要；
  确认按钮用 `ui.PrimaryButton`，取消不调用。
- `confirmMonitorKill`：
  - 已 `killing` 则返回；`killer, ok := t.session.(engine.QueryKiller)`；不支持提示；
  - 后台 `context.WithTimeout(5s)` 调 `KillQuery`；成功 `toast` + 立即 `refreshMonitor`；
  - `engine.ErrQueryGone` → `locales.MonitorAlreadyFinished()`；其它错误原样 `toastError(app.ErrorText(err))`。
- `monitorSQLModal`：只读文本 + 复制；不写日志。
- `monitorPane` 末尾调用 `monitorKillModal(c)` / `monitorSQLModal(c)`；刷新后按 `ID` 重新定位/清空选中行。
- 批量取消/终止会话：v1 不做。

- [x] **Step 3: 运行测试**

Run: `CGO_ENABLED=0 go1.27 test ./ui -run 'TestMonitorKill|TestMonitorProcessFilter' -v`
Expected: PASS。

- [x] **Step 4: 提交**

Commit: `ui: 添加监控查询终止与进程表交互`

---

### Task 11: 文档、国际化审计与全量验证

**Files:**
- Modify: `Readme.md` / `Readme.en.md`（功能概览）
- Modify: `Guide.md` / `Guide.en.md`（监控使用与限制）
- Modify: `Roadmap.md`（状态）
- Verify: `locales/en.json` / `locales/zh-Hans.json` / `locales/catalog_gen.go`

- [x] **Step 1: 文案审计**

```bash
grep -o '"monitor[A-Za-z]*"' locales/en.json | sort -u
grep -o '"monitor[A-Za-z]*"' locales/zh-Hans.json | sort -u
```

两边 key 必须一致；`Metric.Key` 已知项（`qps` / `tps` / `cache_hit` / `transactions` / `deadlocks` 等）在 UI 里有映射，未知项回退 `Metric.Label`。

- [x] **Step 2: 文档**

- `Readme.md` / `Readme.en.md`：功能概览加一条「数据源监控仪表盘」；
- `Guide.md` / `Guide.en.md`：入口、支持矩阵、速率/趋势/原始状态、刷新间隔与退避、
  PG/MySQL CPU/内存限制、进程筛选与 Kill 语义/权限；
- `Roadmap.md`：加一行「数据源监控仪表盘」状态「已实现」或「进行中」（按实际）。

- [x] **Step 3: 全量验证**

```bash
make ci
make test
```

如本机有真实数据源，再跑：

```bash
DB_G_PG_HOST=… CGO_ENABLED=0 go1.27 test ./driver/postgres -run TestMonitorIntegration -v
DB_G_MYSQL_HOST=… CGO_ENABLED=0 go1.27 test ./driver/mysql -run TestMonitorIntegration -v
DB_G_CK_HOST=… CGO_ENABLED=0 go1.27 test ./driver/clickhouse -run TestMonitorIntegration -v
```

- [ ] **Step 4: 手工验收（有窗口）**

1. 右键任一 PostgreSQL / MySQL / ClickHouse 连接 →「监控」；
2. 确认身份头、卡片、趋势图、原始状态表与进程表出现；切换「概览/进程」；
3. 把刷新间隔改成「关闭」→ 不再自动请求；改成 1s → 样本增长、趋势图更新；
4. 起一个长查询，另一标签打开监控 → 能看见 → 选中 → 终止 → 长查询结束；
5. 切「全部会话」能看到 idle；搜索/排序/完整 SQL 预览可用；
6. MySQL 的进程表不出现监控连接自身；PG/CH 同样排除自身；
7. SQLite / rqlite → 打开监控 → 显示可用指标与「不支持」说明，无 Kill；
8. 删除连接 / 修改目标 / 同步刷新 → 监控标签关闭、连接释放；
9. 失败退避：断开网络/停库后观察请求间隔增长，恢复后手动刷新重置。

- [x] **Step 5: 提交**

Commit: `docs: 补充数据源监控仪表盘说明`

---

## 任务依赖

```mermaid
flowchart LR
  T1[1 engine] --> T2[2 PG]
  T1 --> T3[3 MySQL]
  T1 --> T4[4 ClickHouse]
  T1 --> T5[5 rqlite/SQLite]
  T2 --> T7[7 monitor tab]
  T3 --> T7
  T4 --> T7
  T5 --> T7
  T6[6 active tab kind] --> T7
  T7 --> T8[8 snapshot/overview]
  T8 --> T9[9 charts]
  T8 --> T10[10 kill/processes]
  T9 --> T11[11 docs/verify]
  T10 --> T11
```

Task 2–6 可以在 Task 1 之后并行；Task 7 必须等 Task 6 完成；Task 9 与 Task 10 可并行。
