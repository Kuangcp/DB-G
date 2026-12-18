# SQL Server 插件

官方关系型 SQL sidecar 插件，使用纯 Go 的 `github.com/microsoft/go-mssqldb` 驱动（`CGO_ENABLED=0`），
依赖与宿主隔离；宿主二进制不携带驱动。

## 功能（MVP）

- 连接：标准 `Host` / `Port`（默认 1433）/ `User` / `Password` / `Database` 表单，
  额外的 `Instance`（命名实例）字段；`Params` 可填 `key=value` 形式的 go-mssqldb 参数。
- TLS：通用 TLS 区块启用 `encrypt=true`；自定义 CA 传入 `certificate=<PEM/DER 文件路径>`；
  「跳过证书校验」传 `trustservercertificate=true`。未启用 TLS 时使用 `encrypt=disable`。
- SQL 控制台：执行 T-SQL、结果表格、分页（`fetch-more` 用 `OFFSET ... FETCH NEXT`）、
  结果预算/单格截断、取消与超时；`SELECT`/`WITH`/`VALUES`/`EXEC`/`DECLARE` 走查询路径，其余走执行路径。
- 对象导航：按当前 schema 列出表、视图、函数、存储过程、触发器、序列。
- 元数据：列（类型、主键、可空、identity/computed）、索引（聚集/非聚集、唯一/主键、包含/降序列、过滤条件）、
  外键、表/视图/过程/函数/触发器/序列表 DDL（表 DDL 由系统目录重建基础列、默认值、identity、主键）、
  统计（估算行数/列数/页数，权限不足时退回 `sys.partitions` 行数）。
- 补全：声明 `sql-completion`，复用宿主 schema/对象/列目录与 T-SQL 词表。
- 流式读取：`stream` 用于整库/数据流式导出路径，不做分页预算截断。
- 结果编辑：声明 `editable-result`；单表 + 主键查询可编辑，写回 SQL 按对象 schema 限定
  （`UPDATE [sales].[orders] ...`），使用 `@pN` 占位符；identity/computed 列不可修改已有行；
  单格值按 T-SQL 类型转换（bit、decimal、nvarchar、uniqueidentifier 等）。
- 执行计划：声明 `explain` / `explain-analyze`：
  - EXPLAIN：`SET SHOWPLAN_XML ON` 获取估计执行计划 XML（不执行查询）。
  - EXPLAIN ANALYZE：`SET STATISTICS XML ON` 真实执行查询并取实际执行计划 XML；
    需要 `SHOWPLAN` 权限，且只建议对 SELECT/WITH 使用。
  - 宿主 `ai/plan` 把 ShowPlanXML 解析为计划树，显示 RelOp、表/索引、估计代价/行数、
    实际行数/耗时；解析失败时仍显示原始 XML。

## 暂不包含

- 显式事务 UI（结果编辑的事务提交已支持，但没有独立事务面板）
- 整库 `dump`（`Dump=false`）
- Windows 集成认证 / Kerberos / Entra ID（先支持 SQL 用户名密码）
- 触发器/约束/索引的完整表 DDL 重建（表 DDL 是基础版本）
- 表/列执行计划的谓词细节（ShowPlanXML 节点与对象/代价/实际行数已解析）
- 结果编辑的表别名/表达式列（仅单表主键列全部在结果中时可写）

## 连接方式

| 字段 | 说明 |
|---|---|
| Host | 必填，服务器地址 |
| Port | 默认 1433；填写 Instance 且端口保持 1433 时省略端口，由 SQL Browser 解析命名实例 |
| User / Password | SQL 认证凭据 |
| Database | 目标数据库；空则使用登录默认库 |
| Instance（额外字段） | 命名实例，例如 `SQLEXPRESS`；显式非 1433 端口时按该端口直连 |
| Params | 额外 go-mssqldb 连接参数，例如 `applicationintent=ReadOnly&encrypt=strict`；会覆盖同名默认参数 |

Schema 选择器列出当前数据库的用户 schema，用于对象树/元数据浏览；切换 schema 不会改变会话的默认
schema（SQL Server 没有等价的 `search_path`/`CURRENT_SCHEMA` 会话切换），裸表名查询请自行使用
`schema.table` 限定，或在连接中固定默认 schema。

## 构建与安装

```bash
make sqlserver-plugin
make sqlserver-plugin-package
make sqlserver-plugin-install

CGO_ENABLED=0 go -C plugins/sqlserver test ./... -count=1
```

安装后需要重启 db-g 主程序让插件中心重新注册 `sqlserver` kind。

## 真实服务集成测试

```bash
DBG_SQLSERVER_HOST=127.0.0.1 \
DBG_SQLSERVER_PORT=1433 \
DBG_SQLSERVER_USER=sa \
DBG_SQLSERVER_PASSWORD='YourStrong!Passw0rd' \
DBG_SQLSERVER_DB=master \
  make integration-sqlserver
```

可选环境变量：`DBG_SQLSERVER_INSTANCE`、`DBG_SQLSERVER_TLS=1`、`DBG_SQLSERVER_TLS_INSECURE=1`、
`DBG_SQLSERVER_TLS_CA=/path/ca.pem`。未设置 `DBG_SQLSERVER_HOST` 时集成测试跳过；
设置 `DBG_REQUIRE_INTEGRATION=1` 时缺失环境直接失败。集成测试创建并清理 `dbg_it_*` 表/序列。
