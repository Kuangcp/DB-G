package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"db-g/plugin/protocol"
)

func (s *session) schemaOrDefault(schema string) string {
	if schema = strings.TrimSpace(schema); schema != "" {
		return schema
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.schema != "" {
		return s.schema
	}
	return "dbo"
}

func (s *session) Schemas(ctx context.Context) ([]string, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
		SELECT name
		FROM sys.schemas
		WHERE schema_id < 16384
		  AND name NOT IN ('sys', 'INFORMATION_SCHEMA', 'guest')
		ORDER BY name`)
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

func (s *session) UseSchema(ctx context.Context, schema string) error {
	schema = strings.TrimSpace(schema)
	if schema == "" {
		return errors.New("sqlserver: schema is empty")
	}
	db, err := s.getDB()
	if err != nil {
		return err
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sys.schemas WHERE name = @p1`, schema).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("sqlserver: schema %q does not exist", schema)
	}
	s.mu.Lock()
	s.schema = schema
	s.mu.Unlock()
	return nil
}

func (s *session) ActiveSchema(ctx context.Context) (string, error) {
	if _, err := s.getDB(); err != nil {
		return "", err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.schema != "" {
		return s.schema, nil
	}
	return "dbo", nil
}

func pageBounds(offset, limit int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 500
	}
	if limit > 2000 {
		limit = 2000
	}
	return offset, limit
}

func (s *session) ObjectCounts(ctx context.Context, schema string) (map[string]int, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.schemaOrDefault(schema)
	const q = `
		SELECT
			(SELECT COUNT(*) FROM sys.tables t JOIN sys.schemas s ON t.schema_id=s.schema_id WHERE s.name=@p1 AND t.is_ms_shipped=0),
			(SELECT COUNT(*) FROM sys.views v JOIN sys.schemas s ON v.schema_id=s.schema_id WHERE s.name=@p1 AND v.is_ms_shipped=0),
			(SELECT COUNT(*) FROM sys.objects o JOIN sys.schemas s ON o.schema_id=s.schema_id WHERE s.name=@p1 AND o.is_ms_shipped=0 AND o.type IN ('FN','IF','TF','FS','FT')),
			(SELECT COUNT(*) FROM sys.procedures p JOIN sys.schemas s ON p.schema_id=s.schema_id WHERE s.name=@p1 AND p.is_ms_shipped=0),
			(SELECT COUNT(*) FROM sys.triggers tr JOIN sys.objects o ON tr.parent_id=o.object_id JOIN sys.schemas s ON o.schema_id=s.schema_id WHERE s.name=@p1 AND tr.parent_class=1 AND o.is_ms_shipped=0),
			(SELECT COUNT(*) FROM sys.sequences sq JOIN sys.schemas s ON sq.schema_id=s.schema_id WHERE s.name=@p1 )`
	var tables, views, functions, procedures, triggers, sequences int
	if err := db.QueryRowContext(ctx, q, schema).Scan(&tables, &views, &functions, &procedures, &triggers, &sequences); err != nil {
		return nil, err
	}
	return map[string]int{
		"table": tables, "view": views, "function": functions,
		"procedure": procedures, "trigger": triggers, "sequence": sequences,
	}, nil
}

func (s *session) ObjectsPage(ctx context.Context, schema, kind string, offset, limit int) ([]protocol.Object, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.schemaOrDefault(schema)
	offset, limit = pageBounds(offset, limit)
	paging := fmt.Sprintf(" OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", offset, limit)
	var q string
	switch kind {
	case "table":
		q = `SELECT t.name FROM sys.tables t JOIN sys.schemas s ON t.schema_id=s.schema_id WHERE s.name=@p1 AND t.is_ms_shipped=0 ORDER BY t.name` + paging
	case "view":
		q = `SELECT v.name FROM sys.views v JOIN sys.schemas s ON v.schema_id=s.schema_id WHERE s.name=@p1 AND v.is_ms_shipped=0 ORDER BY v.name` + paging
	case "function":
		q = `SELECT o.name FROM sys.objects o JOIN sys.schemas s ON o.schema_id=s.schema_id WHERE s.name=@p1 AND o.is_ms_shipped=0 AND o.type IN ('FN','IF','TF','FS','FT') ORDER BY o.name` + paging
	case "procedure":
		q = `SELECT p.name FROM sys.procedures p JOIN sys.schemas s ON p.schema_id=s.schema_id WHERE s.name=@p1 AND p.is_ms_shipped=0 ORDER BY p.name` + paging
	case "trigger":
		q = `SELECT tr.name, o.name FROM sys.triggers tr JOIN sys.objects o ON tr.parent_id=o.object_id JOIN sys.schemas s ON o.schema_id=s.schema_id WHERE s.name=@p1 AND tr.parent_class=1 AND o.is_ms_shipped=0 ORDER BY tr.name` + paging
	case "sequence":
		q = `SELECT sq.name FROM sys.sequences sq JOIN sys.schemas s ON sq.schema_id=s.schema_id WHERE s.name=@p1  ORDER BY sq.name` + paging
	default:
		return nil, fmt.Errorf("sqlserver: unsupported object kind %q", kind)
	}
	rows, err := db.QueryContext(ctx, q, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Object
	for rows.Next() {
		obj := protocol.Object{Kind: kind, Schema: schema}
		if kind == "trigger" {
			if err := rows.Scan(&obj.Name, &obj.Owner); err != nil {
				return nil, err
			}
		} else if err := rows.Scan(&obj.Name); err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

func (s *session) Columns(ctx context.Context, schema, table string) ([]protocol.Column, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.schemaOrDefault(schema)
	const q = `
		SELECT c.name, ty.name, c.max_length, c.precision, c.scale,
		       c.is_nullable, c.is_identity, c.is_computed,
		       CASE WHEN pk.column_id IS NULL THEN 0 ELSE 1 END
		FROM sys.columns c
		JOIN sys.objects o ON c.object_id=o.object_id
		JOIN sys.schemas s ON o.schema_id=s.schema_id
		JOIN sys.types ty ON c.user_type_id=ty.user_type_id
		LEFT JOIN (
			SELECT ic.object_id, ic.column_id
			FROM sys.index_columns ic
			JOIN sys.indexes i ON ic.object_id=i.object_id AND ic.index_id=i.index_id
			WHERE i.is_primary_key=1
		) pk ON pk.object_id=c.object_id AND pk.column_id=c.column_id
		WHERE s.name=@p1 AND o.name=@p2
		ORDER BY c.column_id`
	rows, err := db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Column
	for rows.Next() {
		var name, typeName string
		var maxLen, precision, scale int64
		var nullable, identity, computed bool
		var pk int
		if err := rows.Scan(&name, &typeName, &maxLen, &precision, &scale, &nullable, &identity, &computed, &pk); err != nil {
			return nil, err
		}
		out = append(out, protocol.Column{
			Name: name, Type: formatSQLType(typeName, maxLen, precision, scale),
			Nullable: nullable, PrimaryKey: pk != 0, Generated: identity || computed,
		})
	}
	return out, rows.Err()
}

func formatSQLType(name string, maxLen, precision, scale int64) string {
	l := strings.ToLower(strings.TrimSpace(name))
	switch l {
	case "nvarchar", "nchar":
		if maxLen == -1 {
			return l + "(max)"
		}
		if maxLen > 0 {
			return fmt.Sprintf("%s(%d)", l, maxLen/2)
		}
	case "varchar", "varbinary", "char", "binary":
		if maxLen == -1 && (l == "varchar" || l == "varbinary") {
			return l + "(max)"
		}
		if maxLen > 0 {
			return fmt.Sprintf("%s(%d)", l, maxLen)
		}
	case "decimal", "numeric":
		return fmt.Sprintf("%s(%d,%d)", l, precision, scale)
	case "datetime2", "time", "datetimeoffset":
		if scale >= 0 && scale <= 7 {
			return fmt.Sprintf("%s(%d)", l, scale)
		}
	}
	return l
}

func (s *session) Indexes(ctx context.Context, schema, table string) ([]protocol.Index, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.schemaOrDefault(schema)
	const q = `
		SELECT i.name, i.type_desc, i.is_unique, i.is_primary_key,
		       COALESCE(i.filter_definition, N''),
		       c.name, ic.key_ordinal, ic.is_included_column, ic.is_descending_key
		FROM sys.indexes i
		JOIN sys.objects o ON i.object_id=o.object_id
		JOIN sys.schemas s ON o.schema_id=s.schema_id
		JOIN sys.index_columns ic ON i.object_id=ic.object_id AND i.index_id=ic.index_id
		JOIN sys.columns c ON ic.object_id=c.object_id AND ic.column_id=c.column_id
		WHERE s.name=@p1 AND o.name=@p2 AND i.name IS NOT NULL AND i.is_hypothetical=0
		ORDER BY i.index_id, ic.is_included_column, ic.key_ordinal, ic.index_column_id`
	rows, err := db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var order []string
	byName := map[string]*protocol.Index{}
	for rows.Next() {
		var name, typeDesc, filter, col string
		var unique, primary, included, descending bool
		var keyOrdinal int64
		if err := rows.Scan(&name, &typeDesc, &unique, &primary, &filter, &col, &keyOrdinal, &included, &descending); err != nil {
			return nil, err
		}
		idx := byName[name]
		if idx == nil {
			idx = &protocol.Index{
				Name: name, Unique: unique, Primary: primary,
				Type: strings.ToLower(typeDesc), Predicate: filter,
			}
			byName[name] = idx
			order = append(order, name)
		}
		if descending {
			col += " DESC"
		}
		idx.Columns = append(idx.Columns, col)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]protocol.Index, 0, len(order))
	for _, name := range order {
		out = append(out, *byName[name])
	}
	return out, nil
}

func (s *session) ForeignKeys(ctx context.Context, schema, table string) ([]protocol.ForeignKey, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.schemaOrDefault(schema)
	const q = `
		SELECT pc.name, rs.name, rt.name, rc.name
		FROM sys.foreign_key_columns fkc
		JOIN sys.foreign_keys fk ON fkc.constraint_object_id=fk.object_id
		JOIN sys.objects pt ON fkc.parent_object_id=pt.object_id
		JOIN sys.schemas ps ON pt.schema_id=ps.schema_id
		JOIN sys.columns pc ON fkc.parent_object_id=pc.object_id AND fkc.parent_column_id=pc.column_id
		JOIN sys.objects rt ON fkc.referenced_object_id=rt.object_id
		JOIN sys.schemas rs ON rt.schema_id=rs.schema_id
		JOIN sys.columns rc ON fkc.referenced_object_id=rc.object_id AND fkc.referenced_column_id=rc.column_id
		WHERE ps.name=@p1 AND pt.name=@p2
		ORDER BY fk.name, fkc.constraint_column_id`
	rows, err := db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ForeignKey
	for rows.Next() {
		var fk protocol.ForeignKey
		if err := rows.Scan(&fk.Column, &fk.RefSchema, &fk.RefTable, &fk.RefColumn); err != nil {
			return nil, err
		}
		out = append(out, fk)
	}
	return out, rows.Err()
}

func (s *session) SequenceValues(ctx context.Context, schema string) ([]protocol.SequenceValue, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.schemaOrDefault(schema)
	const q = `
		SELECT sq.name, CONVERT(bigint, sq.increment),
		       COALESCE(CONVERT(bigint, sq.current_value), CONVERT(bigint, sq.start_value)),
		       CASE WHEN sq.current_value IS NULL THEN 0 ELSE 1 END
		FROM sys.sequences sq
		JOIN sys.schemas sc ON sq.schema_id=sc.schema_id
		WHERE sc.name=@p1
		ORDER BY sq.name`
	rows, err := db.QueryContext(ctx, q, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.SequenceValue
	for rows.Next() {
		var name string
		var inc, last, calledInt int64
		if err := rows.Scan(&name, &inc, &last, &calledInt); err != nil {
			return nil, err
		}
		called := calledInt != 0
		next := last
		if called {
			next = last + inc
		}
		out = append(out, protocol.SequenceValue{
			Schema: schema, Name: name, Last: last, Increment: inc, Called: called,
			RestoreSQL: fmt.Sprintf("ALTER SEQUENCE %s.%s RESTART WITH %d",
				quoteIdent(schema), quoteIdent(name), next),
		})
	}
	return out, rows.Err()
}

func (s *session) ObjectDDL(ctx context.Context, schema string, object protocol.Object) (string, error) {
	db, err := s.getDB()
	if err != nil {
		return "", err
	}
	schema = s.schemaOrDefault(schema)
	switch object.Kind {
	case "table":
		return s.tableDDL(ctx, db, schema, object.Name)
	case "sequence":
		return s.sequenceDDL(ctx, db, schema, object.Name)
	case "view", "procedure", "function", "trigger":
		pred := sqlModuleTypePredicate(object.Kind)
		if pred == "" {
			break
		}
		const q = `
			SELECT m.definition
			FROM sys.sql_modules m
			JOIN sys.objects o ON m.object_id=o.object_id
			JOIN sys.schemas s ON o.schema_id=s.schema_id
			WHERE s.name=@p1 AND o.name=@p2 AND `
		var def sql.NullString
		err := db.QueryRowContext(ctx, q+pred, schema, object.Name).Scan(&def)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && strings.TrimSpace(def.String) == "") {
			return "", ddlNotFound(schema, object.Name)
		}
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(def.String) + "\n", nil
	default:
		return "", fmt.Errorf("sqlserver: unsupported DDL object kind %q", object.Kind)
	}
	return "", fmt.Errorf("sqlserver: unsupported DDL object kind %q", object.Kind)
}

func sqlModuleTypePredicate(kind string) string {
	switch kind {
	case "view":
		return "o.type = 'V'"
	case "procedure":
		return "o.type IN ('P','PC')"
	case "function":
		return "o.type IN ('FN','IF','TF','FS','FT')"
	case "trigger":
		return "o.type = 'TR'"
	}
	return ""
}

func ddlNotFound(schema, name string) error {
	return &protocol.RPCError{Code: "ddl_not_found", Message: fmt.Sprintf("DDL not found for %s.%s", schema, name)}
}

func (s *session) tableDDL(ctx context.Context, db *sql.DB, schema, table string) (string, error) {
	const q = `
		SELECT c.name, ty.name, c.max_length, c.precision, c.scale, c.is_nullable,
		       c.is_identity, c.is_computed,
		       COALESCE(CONVERT(nvarchar(128), ic.seed_value), N''),
		       COALESCE(CONVERT(nvarchar(128), ic.increment_value), N''),
		       COALESCE(dc.definition, N''),
		       COALESCE(cc.definition, N'')
		FROM sys.columns c
		JOIN sys.objects o ON c.object_id=o.object_id
		JOIN sys.schemas s ON o.schema_id=s.schema_id
		JOIN sys.types ty ON c.user_type_id=ty.user_type_id
		LEFT JOIN sys.identity_columns ic ON c.object_id=ic.object_id AND c.column_id=ic.column_id
		LEFT JOIN sys.default_constraints dc ON c.default_object_id=dc.object_id
		LEFT JOIN sys.computed_columns cc ON c.object_id=cc.object_id AND c.column_id=cc.column_id
		WHERE s.name=@p1 AND o.name=@p2 AND o.type IN ('U','V')
		ORDER BY c.column_id`
	rows, err := db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var name, typeName, seed, increment, defaultExpr, computedExpr string
		var maxLen, precision, scale int64
		var nullable, identity, computed bool
		if err := rows.Scan(&name, &typeName, &maxLen, &precision, &scale, &nullable, &identity, &computed,
			&seed, &increment, &defaultExpr, &computedExpr); err != nil {
			return "", err
		}
		if computed && strings.TrimSpace(computedExpr) != "" {
			cols = append(cols, fmt.Sprintf("    %s AS %s", quoteIdent(name), strings.TrimSpace(computedExpr)))
			continue
		}
		line := fmt.Sprintf("    %s %s", quoteIdent(name), formatSQLType(typeName, maxLen, precision, scale))
		if identity {
			if strings.TrimSpace(seed) == "" || strings.TrimSpace(increment) == "" {
				line += " IDENTITY(1,1)"
			} else {
				line += fmt.Sprintf(" IDENTITY(%s,%s)", seed, increment)
			}
		}
		if nullable {
			line += " NULL"
		} else {
			line += " NOT NULL"
		}
		if strings.TrimSpace(defaultExpr) != "" {
			line += " DEFAULT " + defaultExpr
		}
		cols = append(cols, line)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(cols) == 0 {
		return "", ddlNotFound(schema, table)
	}
	pkCols, err := s.primaryKeyColumns(ctx, db, schema, table)
	if err != nil {
		return "", err
	}
	if len(pkCols) > 0 {
		parts := make([]string, len(pkCols))
		for i, col := range pkCols {
			parts[i] = quoteIdent(col) + " ASC"
		}
		cols = append(cols, fmt.Sprintf("    CONSTRAINT %s PRIMARY KEY CLUSTERED (%s)",
			quoteIdent("PK_"+table), strings.Join(parts, ", ")))
	}
	return fmt.Sprintf("CREATE TABLE %s.%s (\n%s\n);\n", quoteIdent(schema), quoteIdent(table), strings.Join(cols, ",\n")), nil
}

func (s *session) primaryKeyColumns(ctx context.Context, db *sql.DB, schema, table string) ([]string, error) {
	const q = `
		SELECT c.name
		FROM sys.indexes i
		JOIN sys.objects o ON i.object_id=o.object_id
		JOIN sys.schemas s ON o.schema_id=s.schema_id
		JOIN sys.index_columns ic ON i.object_id=ic.object_id AND i.index_id=ic.index_id
		JOIN sys.columns c ON ic.object_id=c.object_id AND ic.column_id=c.column_id
		WHERE i.is_primary_key=1 AND s.name=@p1 AND o.name=@p2
		ORDER BY ic.key_ordinal`
	rows, err := db.QueryContext(ctx, q, schema, table)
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

func (s *session) sequenceDDL(ctx context.Context, db *sql.DB, schema, name string) (string, error) {
	const q = `
		SELECT CONVERT(nvarchar(128), sq.data_type),
		       CONVERT(nvarchar(128), sq.start_value),
		       CONVERT(nvarchar(128), sq.increment),
		       CONVERT(nvarchar(128), sq.minimum_value),
		       CONVERT(nvarchar(128), sq.maximum_value),
		       sq.is_cycling
		FROM sys.sequences sq
		JOIN sys.schemas sc ON sq.schema_id=sc.schema_id
		WHERE sc.name=@p1 AND sq.name=@p2`
	var dataType, start, inc, min, max string
	var cycling bool
	err := db.QueryRowContext(ctx, q, schema, name).Scan(&dataType, &start, &inc, &min, &max, &cycling)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ddlNotFound(schema, name)
	}
	if err != nil {
		return "", err
	}
	cycle := "NO CYCLE"
	if cycling {
		cycle = "CYCLE"
	}
	return fmt.Sprintf("CREATE SEQUENCE %s.%s\n    AS %s\n    START WITH %s\n    INCREMENT BY %s\n    MINVALUE %s\n    MAXVALUE %s\n    %s;\n",
		quoteIdent(schema), quoteIdent(name), dataType, start, inc, min, max, cycle), nil
}

func (s *session) ObjectStats(ctx context.Context, schema, kind, name string) (*protocol.ObjectStatsResult, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.schemaOrDefault(schema)
	var id sql.NullInt64
	if err := db.QueryRowContext(ctx,
		`SELECT OBJECT_ID(QUOTENAME(@p1) + N'.' + QUOTENAME(@p2))`, schema, name).Scan(&id); err != nil {
		return nil, err
	}
	if !id.Valid {
		return nil, &protocol.RPCError{Code: protocol.CodeResourceNotFound, Message: fmt.Sprintf("object %s.%s not found", schema, name)}
	}
	const pagesQ = `
		SELECT COALESCE(SUM(CASE WHEN ps.index_id IN (0,1) THEN ps.row_count ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN ps.index_id IN (0,1) THEN CONVERT(bigint, ps.in_row_data_page_count + ps.lob_used_page_count + ps.row_overflow_used_page_count) ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN ps.index_id > 1 THEN CONVERT(bigint, ps.in_row_data_page_count + ps.lob_used_page_count + ps.row_overflow_used_page_count) ELSE 0 END), 0)
		FROM sys.dm_db_partition_stats ps
		WHERE ps.object_id=@p1`
	var rowCount, dataPages, indexPages int64
	var dataBytes, indexBytes *int64
	if err := db.QueryRowContext(ctx, pagesQ, id.Int64).Scan(&rowCount, &dataPages, &indexPages); err != nil {
		// 普通用户可能没有 VIEW DATABASE STATE；退回 sys.partitions 估算行数，字节数留空。
		var fallbackRows int64
		if ferr := db.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(CASE WHEN p.index_id IN (0,1) THEN p.rows ELSE 0 END), 0)
			FROM sys.partitions p WHERE p.object_id=@p1`, id.Int64).Scan(&fallbackRows); ferr != nil {
			return nil, err
		}
		rowCount = fallbackRows
	} else {
		data := dataPages * 8192
		index := indexPages * 8192
		dataBytes = &data
		indexBytes = &index
	}
	var colCount int64
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sys.columns WHERE object_id=@p1`, id.Int64).Scan(&colCount); err != nil {
		return nil, err
	}
	var typeDesc string
	var created, modified sql.NullString
	_ = db.QueryRowContext(ctx, `
		SELECT o.type_desc, CONVERT(nvarchar(33), o.create_date, 126), CONVERT(nvarchar(33), o.modify_date, 126)
		FROM sys.objects o WHERE o.object_id=@p1`, id.Int64).Scan(&typeDesc, &created, &modified)
	extra := []protocol.ObjectStat{
		{Key: "object_type", Value: typeDesc},
		{Key: "schema", Value: schema},
	}
	if created.Valid {
		extra = append(extra, protocol.ObjectStat{Key: "created", Value: created.String})
	}
	if modified.Valid {
		extra = append(extra, protocol.ObjectStat{Key: "modified", Value: modified.String})
	}
	return &protocol.ObjectStatsResult{
		Rows: &rowCount, Columns: &colCount, DataBytes: dataBytes, IndexBytes: indexBytes,
		Extra: extra,
		SQL: []string{
			fmt.Sprintf("SELECT OBJECT_ID(QUOTENAME(%s) + N'.' + QUOTENAME(%s))", quoteLiteral(schema), quoteLiteral(name)),
			"SELECT SUM(row_count), SUM(page counts) FROM sys.dm_db_partition_stats WHERE object_id = ...",
			"SELECT COUNT(*) FROM sys.columns WHERE object_id = ...",
		},
		ExactRowsSQL: "SELECT COUNT(*) FROM " + quoteIdent(schema) + "." + quoteIdent(name),
	}, nil
}

func quoteIdent(name string) string {
	return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
}

func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
