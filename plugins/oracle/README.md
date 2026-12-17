# Oracle 插件

官方关系型 SQL sidecar 插件，使用纯 Go 驱动 `github.com/sijms/go-ora/v2`，不依赖 Oracle Instant Client
或 CGO，驱动依赖只存在于插件自己的 `go.mod`，宿主二进制不携带。

## 功能（MVP）

- 连接：标准 `Host` / `Port`（默认 1521）/ `User` / `Password` / `Database` 表单；
  `Database` 字段根据额外字段 `Connect Mode` 作为 **Service Name**（默认）或 **SID**。
- 额外字段：`connect_mode`（`service` / `sid`）。
- TLS：启用后设置 `ssl=true`；「跳过证书校验」设置 `ssl verify=false`；通用 `TLSCA` 接受 PEM CA 文件，
  通过 go-ora 的 TLSConfig 注入 RootCAs。TCPS 常见端口为 2484，请在启用 TLS 时把端口改为实际 TCPS 端口。
- `Params` 支持 `key=value` 的 go-ora 选项，可填写带空格的选项名（如 `ssl verify=false&lob fetch=post`），
  并以大小写不敏感方式覆盖默认参数。
- SQL 控制台：执行 SQL、结果表格、分页（`fetch-more` 使用 `OFFSET ... FETCH NEXT`，建议 Oracle 12c+）、
  结果预算/单格截断、取消与超时；`SELECT`/`WITH` 走查询路径，PL/SQL `BEGIN`/`DECLARE` 与 DML/DDL 走执行路径。
- 方言：双引号标识符、`q'[...]'` 替代引用、PL/SQL 块（`DECLARE`/`BEGIN`/`CREATE PROCEDURE/FUNCTION/PACKAGE/TRIGGER/TYPE`）
  与 `/` 分隔符；已接入宿主 SQL 切分、高亮词表与占位符 `:N`。
- Schema：当前数据库用户 schema 列表；选择 schema 执行 `ALTER SESSION SET CURRENT_SCHEMA`，
  对象树/元数据查询与后续 SQL 的未限定对象都遵循当前 schema（单物理连接，保证会话状态一致）。
- 对象树：表、视图、物化视图、索引、触发器、函数、存储过程、序列。
- 元数据：
  - 列：类型、可空、主键（`ALL_TAB_COLUMNS`，类型格式化如 `varchar2(50)` / `number(10,2)` / `raw(16)`）
  - 索引：类型、唯一/主键、列顺序与 DESC（`ALL_INDEXES` + `ALL_IND_COLUMNS`）
  - 外键（`ALL_CONSTRAINTS`/`ALL_CONS_COLUMNS`）
  - 序列当前值与恢复 SQL（`ALL_SEQUENCES`，`RESTART START WITH` 需要 12c+）
  - 统计：估算行数/列数/页块信息与表/索引段字节数（`ALL_TABLES`/`ALL_SEGMENTS`/`ALL_TAB_COLUMNS`），
    权限不足时忽略段大小
  - DDL：优先 `DBMS_METADATA.GET_DDL`；权限不足或失败时按对象类型回退到 `ALL_TAB_COLUMNS`/`ALL_VIEWS`/
    `ALL_MVIEWS`/`ALL_SOURCE`/`ALL_TRIGGERS`/`ALL_INDEXES`/`ALL_SEQUENCES` 重建基础 DDL
- 补全：声明 `sql-completion`，复用宿主对象/列目录与 Oracle 词表。
- 流式读取：`stream` 用于整库/数据流式导出路径，不做分页预算截断。
- 结果编辑：声明 `editable-result`；单表 + 主键查询可编辑，写回 SQL 按对象 schema 限定
  （`UPDATE "SCOTT"."EMP" ...`），使用 `:N` 占位符；数字按 `NUMBER(p)` / `NUMBER(p,s)` 转换，
  `VARCHAR2`/字符类型按文本、`RAW` 按二进制处理。
- 执行计划：声明 `explain` / `explain-analyze`：
  - EXPLAIN：`EXPLAIN PLAN SET STATEMENT_ID = 'DBG...' FOR <query>`，再用
    `DBMS_XPLAN.DISPLAY(NULL, id, 'TYPICAL')` 取文本计划；需要 `PLAN_TABLE` 与 `DBMS_XPLAN` 可用。
  - EXPLAIN ANALYZE：只在当前会话给外层 SELECT 注入 `GATHER_PLAN_STATISTICS` hint，执行查询后
    用 `DBMS_XPLAN.DISPLAY_CURSOR(NULL, NULL, 'ALLSTATS LAST')` 取实际计划；若当前环境不支持
    ALLSTATS 再退回 TYPICAL。需要 `V$SQL`/`DBMS_XPLAN` 相关权限，且只允许 SELECT/WITH。
  - 宿主 `ai/plan` 解析 DBMS_XPLAN 表格为计划树，显示操作、对象、估计/实际行数、代价与耗时；
    解析失败时仍显示原始文本。

## 暂不包含

- 显式事务 UI（结果编辑的事务提交已支持，但没有独立事务面板）
- 整库 `dump`（`Dump=false`）
- Oracle Wallet / TCPS 双向认证 / OS 认证 / Kerberos（当前支持 SQL 用户名密码 + 可选 PEM CA）
- Package / Package Body 对象节点（过程/函数先只列独立 PROCEDURE/FUNCTION）
- `DBMS_METADATA` 失败时对函数/过程的完整重建（回退 `ALL_SOURCE` 文本）
- Oracle 11g 的结果 `fetch-more` 分页（使用 12c+ `OFFSET ... FETCH`）
- Oracle 结果编辑的 identity/虚拟列识别（当前列元数据未区分这类生成列）

## 构建与安装

```bash
make oracle-plugin
make oracle-plugin-package
make oracle-plugin-install

CGO_ENABLED=0 go -C plugins/oracle test ./... -count=1
```

安装后需要重启 db-g 主程序让插件中心重新注册 `oracle` kind。

## 真实服务集成测试

```bash
DBG_ORACLE_HOST=127.0.0.1 \
DBG_ORACLE_PORT=1521 \
DBG_ORACLE_USER=system \
DBG_ORACLE_PASSWORD='YourPassword' \
DBG_ORACLE_SERVICE=ORCLPDB1 \
DBG_ORACLE_CONNECT_MODE=service \
  make integration-oracle
```

可选环境变量：`DBG_ORACLE_CONNECT_MODE=sid`、`DBG_ORACLE_DB`（替代 `DBG_ORACLE_SERVICE`）、
`DBG_ORACLE_TLS=1`、`DBG_ORACLE_TLS_INSECURE=1`、`DBG_ORACLE_TLS_CA=/path/ca.pem`。
未设置 `DBG_ORACLE_HOST` 时集成测试跳过；`DBG_REQUIRE_INTEGRATION=1` 时缺失环境直接失败。
集成测试会创建并清理 `DBG_IT_*` 表、视图和序列，需要当前用户具备建表/建视图/建序列权限。
