package engine

// Family 返回数据源的**协议/方言族**：同族数据源共用标识符引用、字符串转义与
// 词法规则，只是产品名、默认端口不同。
//
//   - sqlite：SQLite、rqlite（HTTP 上的 SQLite）
//   - mysql：MySQL、MariaDB、TiDB（三者都走 MySQL 协议）
//   - postgres：PostgreSQL、TimescaleDB、Neon、Supabase（PG 协议/方言）
//   - sqlserver：T-SQL（方括号标识符、GO 批分隔）
//   - oracle：Oracle SQL / PL/SQL（双引号标识符、q 引用、斜杠 PL/SQL 结束）
//   - clickhouse、redis 各自独立
//
// 未知 kind 原样返回，调用方按「未知」走默认分支。引用规则用 Family(kind)，
// 不要在业务代码里逐个列举产品名。
func Family(kind string) string {
	switch kind {
	case "sqlite", "rqlite":
		return "sqlite"
	case "mysql", "mariadb", "tidb":
		return "mysql"
	case "postgres", "timescaledb", "neon", "supabase":
		return "postgres"
	case "sqlserver", "mssql":
		return "sqlserver"
	case "oracle":
		return "oracle"
	}
	return kind
}
