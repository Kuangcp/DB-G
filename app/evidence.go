package app

import "time"

// Evidence 是工具结果的可追溯来源；回答/工具卡片据此回到具体数据源与查询。
type Evidence struct {
	Connection     string `json:"connection,omitempty"`
	ConnectionKind string `json:"kind,omitempty"`
	Schema         string `json:"schema,omitempty"`
	Table          string `json:"table,omitempty"`
	SQL            string `json:"sql,omitempty"`
	Tool           string `json:"tool,omitempty"`
	Offset         int    `json:"offset,omitempty"`
	RowCount       int    `json:"rowCount,omitempty"`
	At             int64  `json:"at,omitempty"`
}

func (t *ReadOnlyToolbox) evidence(tool, schema, table, sql string, offset, rows int) *Evidence {
	if t == nil {
		return nil
	}
	return &Evidence{
		Connection: t.ConnName, ConnectionKind: t.ConnKind,
		Schema: schema, Table: table, SQL: sql, Tool: tool,
		Offset: offset, RowCount: rows, At: time.Now().UnixMilli(),
	}
}
