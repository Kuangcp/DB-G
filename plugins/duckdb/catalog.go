package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"db-g/engine"
	"db-g/plugin/protocol"
)

func (s *duckSession) Schemas(ctx context.Context) ([]string, error) {
	out, err := s.schemas(ctx)
	return out, rpcError(err)
}

func (s *duckSession) ObjectCounts(ctx context.Context, schema string) (map[string]int, error) {
	out, err := s.objectCounts(ctx, schema)
	return out, rpcError(err)
}

func (s *duckSession) ObjectsPage(ctx context.Context, schema, kind string, offset, limit int) ([]protocol.Object, error) {
	k, ok := engine.ObjectKindFromString(kind)
	if !ok {
		return nil, fmt.Errorf("duckdb: unknown object kind %q", kind)
	}
	out, err := s.objectsPage(ctx, schema, k, offset, limit)
	return out, rpcError(err)
}

func (s *duckSession) Columns(ctx context.Context, schema, table string) ([]protocol.Column, error) {
	out, err := s.columns(ctx, schema, table)
	return out, rpcError(err)
}

func (s *duckSession) Indexes(ctx context.Context, schema, table string) ([]protocol.Index, error) {
	out, err := s.indexes(ctx, schema, table)
	return out, rpcError(err)
}

func (s *duckSession) ObjectDDL(ctx context.Context, schema string, object protocol.Object) (string, error) {
	out, err := s.ddl(ctx, schema, object)
	return out, rpcError(err)
}

func (s *duckSession) ObjectStats(ctx context.Context, schema, kind, name string) (*protocol.ObjectStatsResult, error) {
	k, ok := engine.ObjectKindFromString(kind)
	if !ok {
		k = engine.ObjectTable
	}
	out, err := s.stats(ctx, schema, k, name)
	return out, rpcError(err)
}

func (s *duckSession) ForeignKeys(ctx context.Context, schema, table string) ([]protocol.ForeignKey, error) {
	out, err := s.foreignKeys(ctx, schema, table)
	return out, rpcError(err)
}

func (s *duckSession) SequenceValues(ctx context.Context, schema string) ([]protocol.SequenceValue, error) {
	out, err := s.sequenceValues(ctx, schema)
	return out, rpcError(err)
}

const (
	schemaDBFilter       = `(database_name = current_database() OR (database_name = 'system' AND schema_name IN ('information_schema', 'pg_catalog')))`
	columnSchemaDBFilter = `(c.database_name = current_database() OR (c.database_name = 'system' AND c.schema_name IN ('information_schema', 'pg_catalog')))`
)

func (s *duckSession) schemas(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT schema_name FROM duckdb_schemas()
		 WHERE `+schemaDBFilter+`
		 ORDER BY schema_name IN ('information_schema', 'pg_catalog'), schema_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func (s *duckSession) objectCounts(ctx context.Context, schema string) (map[string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	schema, err := s.resolveSchemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	queries := map[engine.ObjectKind]string{
		engine.ObjectTable:    `SELECT COUNT(*) FROM duckdb_tables() WHERE ` + schemaDBFilter + ` AND schema_name = ? AND (NOT internal OR schema_name IN ('information_schema', 'pg_catalog'))`,
		engine.ObjectView:     `SELECT COUNT(*) FROM duckdb_views() WHERE ` + schemaDBFilter + ` AND schema_name = ? AND (NOT internal OR schema_name IN ('information_schema', 'pg_catalog'))`,
		engine.ObjectIndex:    `SELECT COUNT(*) FROM duckdb_indexes() WHERE ` + schemaDBFilter + ` AND schema_name = ?`,
		engine.ObjectSequence: `SELECT COUNT(*) FROM duckdb_sequences() WHERE ` + schemaDBFilter + ` AND schema_name = ?`,
	}
	for kind, query := range queries {
		var n int
		if err := s.db.QueryRowContext(ctx, query, schema).Scan(&n); err != nil {
			return nil, err
		}
		out[kind.String()] = n
	}
	return out, nil
}

func (s *duckSession) objectsPage(ctx context.Context, schema string, kind engine.ObjectKind, offset, limit int) ([]protocol.Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	schema, err := s.resolveSchemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	query, args, err := objectPageQuery(kind, schema, offset, limit)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Object
	for rows.Next() {
		obj := protocol.Object{Kind: kind.String(), Schema: schema}
		var name string
		var comment sql.NullString
		switch kind {
		case engine.ObjectIndex:
			var owner string
			if err := rows.Scan(&name, &owner, &comment); err != nil {
				return nil, err
			}
			obj.Owner = owner
		default:
			if err := rows.Scan(&name, &comment); err != nil {
				return nil, err
			}
		}
		obj.Name = name
		obj.Comment = comment.String
		out = append(out, obj)
	}
	return out, rows.Err()
}

func objectPageQuery(kind engine.ObjectKind, schema string, offset, limit int) (string, []any, error) {
	var query string
	switch kind {
	case engine.ObjectTable:
		query = `SELECT table_name, comment FROM duckdb_tables()
		 WHERE ` + schemaDBFilter + ` AND schema_name = ?
		   AND (NOT internal OR schema_name IN ('information_schema', 'pg_catalog'))
		 ORDER BY table_name`
	case engine.ObjectView:
		query = `SELECT view_name, comment FROM duckdb_views()
		 WHERE ` + schemaDBFilter + ` AND schema_name = ?
		   AND (NOT internal OR schema_name IN ('information_schema', 'pg_catalog'))
		 ORDER BY view_name`
	case engine.ObjectIndex:
		query = `SELECT index_name, table_name, comment FROM duckdb_indexes()
		 WHERE ` + schemaDBFilter + ` AND schema_name = ?
		 ORDER BY index_name`
	case engine.ObjectSequence:
		query = `SELECT sequence_name, comment FROM duckdb_sequences()
		 WHERE ` + schemaDBFilter + ` AND schema_name = ?
		 ORDER BY sequence_name`
	default:
		return "", nil, fmt.Errorf("duckdb: unsupported object kind %s", kind)
	}
	args := []any{schema}
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	} else if offset > 0 {
		query += " LIMIT 1000000000"
	}
	if offset > 0 {
		query += " OFFSET ?"
		args = append(args, offset)
	}
	return query, args, nil
}

func (s *duckSession) columns(ctx context.Context, schema, table string) ([]protocol.Column, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	schema, err := s.resolveSchemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	generated := "FALSE"
	if s.major >= 2 {
		generated = "c.is_generated"
	}
	query := `SELECT c.column_name, c.data_type, c.is_nullable, c.comment, ` + generated + `,
	       COALESCE((
	         SELECT TRUE FROM duckdb_constraints() k
	         WHERE k.database_name = c.database_name
	           AND k.schema_name = c.schema_name
	           AND k.table_name = c.table_name
	           AND k.constraint_type = 'PRIMARY KEY'
	           AND list_contains(k.constraint_column_names, c.column_name)
	         LIMIT 1
	       ), FALSE)
	FROM duckdb_columns() c
	WHERE ` + columnSchemaDBFilter + ` AND c.schema_name = ? AND c.table_name = ?
	ORDER BY c.column_index`
	rows, err := s.db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Column
	for rows.Next() {
		var c protocol.Column
		var comment sql.NullString
		if err := rows.Scan(&c.Name, &c.Type, &c.Nullable, &comment, &c.Generated, &c.PrimaryKey); err != nil {
			return nil, err
		}
		c.Comment = comment.String
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *duckSession) indexes(ctx context.Context, schema, table string) ([]protocol.Index, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	schema, err := s.resolveSchemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT index_name, is_unique, comment, sql FROM duckdb_indexes()
		 WHERE `+schemaDBFilter+` AND schema_name = ? AND table_name = ?
		 ORDER BY index_name`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Index
	for rows.Next() {
		var idx protocol.Index
		var comment, ddl sql.NullString
		if err := rows.Scan(&idx.Name, &idx.Unique, &comment, &ddl); err != nil {
			return nil, err
		}
		idx.Columns = parseIndexColumns(ddl.String)
		out = append(out, idx)
	}
	return out, rows.Err()
}

func (s *duckSession) ddl(ctx context.Context, schema string, obj protocol.Object) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return "", errSessionClosed()
	}
	schema, err := s.resolveSchemaLocked(ctx, schema)
	if err != nil {
		return "", err
	}
	kind, ok := engine.ObjectKindFromString(obj.Kind)
	if !ok {
		return "", engine.NewUserError(engine.ErrDDLUnsupported, obj.Kind)
	}
	var ddl sql.NullString
	switch kind {
	case engine.ObjectTable:
		err = s.db.QueryRowContext(ctx,
			`SELECT sql FROM duckdb_tables() WHERE `+schemaDBFilter+` AND schema_name = ? AND table_name = ?`,
			schema, obj.Name).Scan(&ddl)
	case engine.ObjectView:
		err = s.db.QueryRowContext(ctx,
			`SELECT sql FROM duckdb_views() WHERE `+schemaDBFilter+` AND schema_name = ? AND view_name = ?`,
			schema, obj.Name).Scan(&ddl)
	case engine.ObjectIndex:
		if obj.Owner == "" {
			err = s.db.QueryRowContext(ctx,
				`SELECT sql FROM duckdb_indexes() WHERE `+schemaDBFilter+` AND schema_name = ? AND index_name = ?`,
				schema, obj.Name).Scan(&ddl)
		} else {
			err = s.db.QueryRowContext(ctx,
				`SELECT sql FROM duckdb_indexes() WHERE `+schemaDBFilter+` AND schema_name = ? AND index_name = ? AND table_name = ?`,
				schema, obj.Name, obj.Owner).Scan(&ddl)
		}
	case engine.ObjectSequence:
		err = s.db.QueryRowContext(ctx,
			`SELECT sql FROM duckdb_sequences() WHERE `+schemaDBFilter+` AND schema_name = ? AND sequence_name = ?`,
			schema, obj.Name).Scan(&ddl)
	default:
		return "", engine.NewUserError(engine.ErrDDLUnsupported, kind.String())
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", engine.NewUserError(engine.ErrDDLNotFound, obj.Name)
	}
	if err != nil {
		return "", err
	}
	if !ddl.Valid || strings.TrimSpace(ddl.String) == "" {
		return "", engine.NewUserError(engine.ErrDDLNotFound, obj.Name)
	}
	return ddl.String, nil
}

func (s *duckSession) stats(ctx context.Context, schema string, kind engine.ObjectKind, table string) (*protocol.ObjectStatsResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	if kind != engine.ObjectTable {
		return nil, engine.NewUserError(engine.ErrStatsTableOnly, "")
	}
	schema, err := s.resolveSchemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	out := &protocol.ObjectStatsResult{
		ExactRowsSQL: "SELECT COUNT(*) FROM " + qualifiedName(schema, table),
	}
	rowsSQL := `SELECT estimated_size, column_count, index_count FROM duckdb_tables()
		WHERE ` + schemaDBFilter + ` AND schema_name = ? AND table_name = ?`
	var estimated, columnCount, indexCount sql.NullInt64
	if err := s.db.QueryRowContext(ctx, rowsSQL, schema, table).Scan(&estimated, &columnCount, &indexCount); err != nil {
		return nil, err
	}
	out.SQL = append(out.SQL, rowsSQL)
	if estimated.Valid {
		n := estimated.Int64
		out.Rows = &n
	}
	if columnCount.Valid {
		n := columnCount.Int64
		out.Columns = &n
	}
	if indexCount.Valid {
		out.Extra = append(out.Extra, protocol.ObjectStat{Key: "statDuckDBIndexCount", Value: fmt.Sprint(indexCount.Int64)})
	}

	sizeSQL := `SELECT total_blocks, free_blocks, block_size, database_size, wal_size, memory_usage, memory_limit
		FROM pragma_database_size() WHERE database_name = current_database()`
	var totalBlocks, freeBlocks, blockSize sql.NullInt64
	var databaseSize, walSize, memoryUsage, memoryLimit sql.NullString
	if err := s.db.QueryRowContext(ctx, sizeSQL).Scan(
		&totalBlocks, &freeBlocks, &blockSize, &databaseSize, &walSize, &memoryUsage, &memoryLimit,
	); err != nil {
		return nil, err
	}
	out.SQL = append(out.SQL, sizeSQL)
	if totalBlocks.Valid && blockSize.Valid {
		bytes := totalBlocks.Int64 * blockSize.Int64
		out.Extra = append(out.Extra, protocol.ObjectStat{Key: "statDuckDBDatabaseBytes", Value: fmt.Sprint(bytes)})
	}
	addInt := func(key string, v sql.NullInt64) {
		if v.Valid {
			out.Extra = append(out.Extra, protocol.ObjectStat{Key: key, Value: fmt.Sprint(v.Int64)})
		}
	}
	addString := func(key string, v sql.NullString) {
		if v.Valid && v.String != "" {
			out.Extra = append(out.Extra, protocol.ObjectStat{Key: key, Value: v.String})
		}
	}
	addInt("statDuckDBBlockSize", blockSize)
	addInt("statDuckDBFreeBlocks", freeBlocks)
	addString("statDuckDBDatabaseSize", databaseSize)
	addString("statDuckDBWALSize", walSize)
	addString("statDuckDBMemoryUsage", memoryUsage)
	addString("statDuckDBMemoryLimit", memoryLimit)
	return out, nil
}

func (s *duckSession) foreignKeys(ctx context.Context, schema, table string) ([]protocol.ForeignKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	schema, err := s.resolveSchemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	query := `SELECT unnest(constraint_column_names), referenced_table, unnest(referenced_column_names)
		FROM duckdb_constraints()
		WHERE ` + schemaDBFilter + ` AND schema_name = ? AND table_name = ?
		  AND constraint_type = 'FOREIGN KEY'`
	rows, err := s.db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ForeignKey
	for rows.Next() {
		var fk protocol.ForeignKey
		var refTable, refColumn sql.NullString
		if err := rows.Scan(&fk.Column, &refTable, &refColumn); err != nil {
			return nil, err
		}
		fk.RefSchema = schema
		fk.RefTable = refTable.String
		fk.RefColumn = refColumn.String
		out = append(out, fk)
	}
	return out, rows.Err()
}

func (s *duckSession) sequenceValues(ctx context.Context, schema string) ([]protocol.SequenceValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	schema, err := s.resolveSchemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	query := `SELECT sequence_name, last_value, increment_by FROM duckdb_sequences()
		WHERE ` + schemaDBFilter + ` AND schema_name = ?
		  AND last_value IS NOT NULL
		ORDER BY sequence_name`
	rows, err := s.db.QueryContext(ctx, query, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.SequenceValue
	for rows.Next() {
		var v protocol.SequenceValue
		if err := rows.Scan(&v.Name, &v.Last, &v.Increment); err != nil {
			return nil, err
		}
		v.Schema = schema
		v.Called = true
		inc := v.Increment
		if inc == 0 {
			inc = 1
		}
		v.RestoreSQL = "ALTER SEQUENCE " + qualifiedName(schema, v.Name) + " RESTART WITH " + strconv.FormatInt(v.Last+inc, 10)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *duckSession) resolveSchemaLocked(ctx context.Context, schema string) (string, error) {
	schema = strings.TrimSpace(schema)
	if schema != "" {
		return schema, nil
	}
	var current string
	if err := s.db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&current); err != nil {
		return "", err
	}
	return current, nil
}

func qualifiedName(schema, table string) string {
	if schema == "" {
		return quoteIdent(table)
	}
	return quoteIdent(schema) + "." + quoteIdent(table)
}

func parseIndexColumns(ddl string) []string {
	ddl = strings.TrimSpace(ddl)
	open := -1
	if on := strings.Index(strings.ToUpper(ddl), " ON "); on >= 0 {
		if p := strings.Index(ddl[on+4:], "("); p >= 0 {
			open = on + 4 + p
		}
	}
	if open < 0 {
		open = strings.LastIndex(ddl, "(")
	}
	if open < 0 {
		return nil
	}
	depth := 0
	closeAt := -1
	for i := open; i < len(ddl); i++ {
		switch ddl[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeAt = i
			}
		}
		if closeAt >= 0 {
			break
		}
	}
	if closeAt <= open {
		return nil
	}
	body := ddl[open+1 : closeAt]
	var out []string
	var current strings.Builder
	quote := byte(0)
	for i := 0; i < len(body); i++ {
		c := body[i]
		if quote != 0 {
			current.WriteByte(c)
			if c == quote {
				if i+1 < len(body) && body[i+1] == quote {
					current.WriteByte(body[i+1])
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
			current.WriteByte(c)
		case ',':
			if col := cleanIndexColumn(current.String()); col != "" {
				out = append(out, col)
			}
			current.Reset()
		default:
			current.WriteByte(c)
		}
	}
	if col := cleanIndexColumn(current.String()); col != "" {
		out = append(out, col)
	}
	return out
}

func cleanIndexColumn(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	if strings.ContainsAny(s, " ()+-*/") {
		// 表达式索引没有可靠的列数组；保留原文没有意义，交回空列。
		return ""
	}
	return s
}
