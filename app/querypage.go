package app

import (
	"fmt"
	"strings"

	"db-g/engine"
	"db-g/sql"
)

// PageBody 返回可被派生表包裹的原始 SELECT/WITH 正文；其他语句不可分页。
func PageBody(query string) (string, bool) {
	return PageBodyFor("", query)
}

// PageBodyFor 按数据源方言拆分并返回可包裹的 SELECT/WITH 正文。
func PageBodyFor(kind, query string) (string, bool) {
	stmts := SplitStatementsFor(kind, query)
	if len(stmts) != 1 {
		return "", false
	}
	body := strings.TrimSpace(query[stmts[0].Start:stmts[0].End])
	head := strings.ToUpper(sql.FirstWord(body))
	if head != "SELECT" && head != "WITH" {
		return "", false
	}
	return body, true
}

// PageSQL 把一条 SELECT/WITH 语句包成派生表再取某一页（通用 SQL）。
func PageSQL(query string, offset, limit int) (string, bool) {
	return PageSQLFor("", query, offset, limit)
}

// PageSQLFor 按数据源方言生成分页 SQL。SQL Server 使用 OFFSET/FETCH NEXT，
// Oracle 12c+ 使用无 AS 的派生表别名 + OFFSET/FETCH NEXT，其余走 LIMIT/OFFSET。
func PageSQLFor(kind, query string, offset, limit int) (string, bool) {
	body, ok := PageBodyFor(kind, query)
	if !ok {
		return "", false
	}
	switch engine.Family(kind) {
	case "sqlserver":
		return fmt.Sprintf("SELECT * FROM (%s) AS dbg ORDER BY (SELECT NULL) OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", body, offset, limit), true
	case "oracle":
		return fmt.Sprintf("SELECT * FROM (%s) dbg OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", body, offset, limit), true
	}
	return fmt.Sprintf("SELECT * FROM (%s) AS dbg LIMIT %d OFFSET %d", body, limit, offset), true
}

// PageCountSQL 生成统计原始查询总行数的语句；方言计数表达式来自驱动元数据。
func PageCountSQL(kind, query string) (string, bool) {
	body, ok := PageBodyFor(kind, query)
	if !ok {
		return "", false
	}
	fn := "COUNT(*)"
	if m, ok := engine.Meta(kind); ok && m.CountExpr != "" {
		fn = m.CountExpr
	}
	if engine.Family(kind) == "oracle" {
		return fmt.Sprintf("SELECT %s FROM (%s) dbg_count", fn, body), true
	}
	return fmt.Sprintf("SELECT %s FROM (%s) AS dbg_count", fn, body), true
}
