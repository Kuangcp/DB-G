package postgres

import "db-g/engine"

// 托管 PostgreSQL 服务（TimescaleDB / Neon / Supabase）复用本包的 pgx 会话实现：
// 协议、SQL 方言、对象目录与执行计划解析都相同，只有产品名与默认端口不同。
func init() {
	engine.Register("timescaledb", pgDriverMeta("timescaledb", 31, "TimescaleDB"), openSession)
	engine.Register("neon", pgDriverMeta("neon", 32, "Neon"), openSession)
	engine.Register("supabase", pgDriverMeta("supabase", 33, "Supabase"), openSession)
}
