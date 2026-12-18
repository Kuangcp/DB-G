package engine

import "strings"

// QuoteIdent 按数据源方言引用标识符：MySQL 族（含 MariaDB/TiDB）与 ClickHouse
// 用反引号，SQL Server 用方括号，其余（PostgreSQL 族、SQLite 族、Oracle）双引号。
func QuoteIdent(kind, name string) string {
	switch Family(kind) {
	case "mysql", "clickhouse":
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	case "sqlserver":
		return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// QuoteIdentFunc 返回绑定某方言的标识符引用函数，供 DriverMeta 注册。
func QuoteIdentFunc(kind string) func(string) string {
	return func(name string) string { return QuoteIdent(kind, name) }
}

var defaultQuoteEscaper = strings.NewReplacer(
	`\`, `\\`,
	"\n", `\n`,
	"\r", `\r`,
	"\t", `\t`,
	"\x00", `\0`,
)

// QuoteString 生成 SQL 字符串字面量。MySQL/ClickHouse 支持反斜杠转义，先把反斜杠与
// 控制字符转义；PostgreSQL/SQLite 保留反斜杠，只双写单引号。
func QuoteString(kind, s string) string {
	if f := Family(kind); f == "mysql" || f == "clickhouse" {
		s = defaultQuoteEscaper.Replace(s)
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
