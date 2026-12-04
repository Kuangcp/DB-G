package mysql

import "db-g/engine"

// MariaDB 与 TiDB 都走 MySQL 协议，复用本包的会话实现；
// 差别只在产品名、对象类型与 EXPLAIN 方言（见 mysqlExplainSQL）。
func init() {
	engine.Register("mariadb", mysqlDriverMeta("mariadb", 21, "MariaDB", 3306, mysqlObjectTypes), openSession)
	engine.Register("tidb", mysqlDriverMeta("tidb", 22, "TiDB", 4000, tidbObjectTypes), openSession)
}
