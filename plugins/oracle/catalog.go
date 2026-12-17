package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"db-g/plugin/protocol"
)

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func (s *session) resolveSchema(schema string) string {
	if v := strings.TrimSpace(schema); v != "" {
		return v
	}
	return s.currentSchema()
}

func (s *session) Schemas(ctx context.Context) ([]string, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT username FROM all_users ORDER BY username`)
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
	name := strings.TrimSpace(schema)
	if name == "" {
		return errors.New("oracle: schema name is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.db == nil {
		return errors.New("oracle: session is closed")
	}
	db := s.db
	actual, err := lookupOracleUser(ctx, db, name)
	if err != nil {
		// 未加引号的 Oracle 用户名通常大写；尝试大写后报原始名称不存在。
		if upper := strings.ToUpper(name); upper != name {
			if found, err2 := lookupOracleUser(ctx, db, upper); err2 == nil {
				actual, err = found, nil
			}
		}
	}
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "ALTER SESSION SET CURRENT_SCHEMA = "+quoteIdent(actual)); err != nil {
		return err
	}
	s.schema = actual
	return nil
}

func lookupOracleUser(ctx context.Context, db *sql.DB, name string) (string, error) {
	var actual string
	err := db.QueryRowContext(ctx, `SELECT username FROM all_users WHERE username = :1`, name).Scan(&actual)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("oracle: schema %q not found", name)
	}
	return actual, err
}

func (s *session) ActiveSchema(context.Context) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || s.db == nil {
		return "", errors.New("oracle: session is closed")
	}
	return s.schema, nil
}

func oracleObjectsBase(kind string) (string, error) {
	switch kind {
	case "table":
		return `SELECT t.table_name AS name, t.owner AS schema_name, CAST(NULL AS VARCHAR2(128)) AS owner_name
			FROM all_tables t
			WHERE t.owner = :1 AND t.nested = 'NO' AND t.table_name NOT LIKE 'BIN$%'
			  AND NOT EXISTS (SELECT 1 FROM all_mviews m WHERE m.owner = t.owner AND m.mview_name = t.table_name)
			ORDER BY t.table_name`, nil
	case "view":
		return `SELECT v.view_name AS name, v.owner AS schema_name, CAST(NULL AS VARCHAR2(128)) AS owner_name
			FROM all_views v WHERE v.owner = :1 ORDER BY v.view_name`, nil
	case "materialized-view":
		return `SELECT m.mview_name AS name, m.owner AS schema_name, CAST(NULL AS VARCHAR2(128)) AS owner_name
			FROM all_mviews m WHERE m.owner = :1 ORDER BY m.mview_name`, nil
	case "function":
		return `SELECT o.object_name AS name, o.owner AS schema_name, CAST(NULL AS VARCHAR2(128)) AS owner_name
			FROM all_objects o
			WHERE o.owner = :1 AND o.object_type = 'FUNCTION' AND o.subobject_name IS NULL
			ORDER BY o.object_name`, nil
	case "procedure":
		return `SELECT o.object_name AS name, o.owner AS schema_name, CAST(NULL AS VARCHAR2(128)) AS owner_name
			FROM all_objects o
			WHERE o.owner = :1 AND o.object_type = 'PROCEDURE' AND o.subobject_name IS NULL
			ORDER BY o.object_name`, nil
	case "sequence":
		return `SELECT s.sequence_name AS name, s.sequence_owner AS schema_name, CAST(NULL AS VARCHAR2(128)) AS owner_name
			FROM all_sequences s WHERE s.sequence_owner = :1 ORDER BY s.sequence_name`, nil
	case "trigger":
		return `SELECT tr.trigger_name AS name, tr.owner AS schema_name, tr.table_name AS owner_name
			FROM all_triggers tr WHERE tr.owner = :1 ORDER BY tr.trigger_name`, nil
	case "index":
		return `SELECT i.index_name AS name, i.owner AS schema_name, i.table_name AS owner_name
			FROM all_indexes i WHERE i.owner = :1 AND i.index_type NOT LIKE 'LOB%'
			ORDER BY i.index_name`, nil
	}
	return "", fmt.Errorf("oracle: unsupported object kind %q", kind)
}

func oraclePagedQuery(base string) string {
	return "SELECT name, schema_name, owner_name FROM (" +
		"SELECT x.*, ROWNUM AS rn FROM (" + base + ") x WHERE ROWNUM <= :3" +
		") WHERE rn > :2"
}

func (s *session) ObjectsPage(ctx context.Context, schema, kind string, offset, limit int) ([]protocol.Object, error) {
	base, err := oracleObjectsBase(kind)
	if err != nil {
		return nil, err
	}
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.resolveSchema(schema)
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = defaultPageSize
	}
	if limit > 5000 {
		limit = 5000
	}
	query := oraclePagedQuery(base)
	rows, err := db.QueryContext(ctx, query, schema, offset, offset+limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Object
	for rows.Next() {
		var name, schemaName string
		var owner sql.NullString
		if err := rows.Scan(&name, &schemaName, &owner); err != nil {
			return nil, err
		}
		out = append(out, protocol.Object{
			Kind: kind, Name: name, Schema: schemaName, Owner: owner.String,
		})
	}
	return out, rows.Err()
}

func (s *session) ObjectCounts(ctx context.Context, schema string) (map[string]int, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.resolveSchema(schema)
	const query = `SELECT
 (SELECT COUNT(*) FROM all_tables t WHERE t.owner = :1 AND t.nested = 'NO' AND t.table_name NOT LIKE 'BIN$%'
    AND NOT EXISTS (SELECT 1 FROM all_mviews m WHERE m.owner = t.owner AND m.mview_name = t.table_name)),
 (SELECT COUNT(*) FROM all_views v WHERE v.owner = :2),
 (SELECT COUNT(*) FROM all_indexes i WHERE i.owner = :3 AND i.index_type NOT LIKE 'LOB%'),
 (SELECT COUNT(*) FROM all_triggers tr WHERE tr.owner = :4),
 (SELECT COUNT(*) FROM all_objects o WHERE o.owner = :5 AND o.object_type = 'FUNCTION' AND o.subobject_name IS NULL),
 (SELECT COUNT(*) FROM all_objects o WHERE o.owner = :6 AND o.object_type = 'PROCEDURE' AND o.subobject_name IS NULL),
 (SELECT COUNT(*) FROM all_sequences q WHERE q.sequence_owner = :7),
 (SELECT COUNT(*) FROM all_mviews m WHERE m.owner = :8)
 FROM dual`
	values := make([]int64, 8)
	dest := []any{&values[0], &values[1], &values[2], &values[3], &values[4], &values[5], &values[6], &values[7]}
	if err := db.QueryRowContext(ctx, query, schema, schema, schema, schema, schema, schema, schema, schema).Scan(dest...); err != nil {
		return nil, err
	}
	keys := []string{"table", "view", "index", "trigger", "function", "procedure", "sequence", "materialized-view"}
	out := make(map[string]int, len(keys))
	for i, key := range keys {
		out[key] = int(values[i])
	}
	return out, nil
}

func (s *session) Columns(ctx context.Context, schema, table string) ([]protocol.Column, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.resolveSchema(schema)
	const query = `SELECT c.column_name, c.data_type, c.data_length, c.char_length, c.data_precision, c.data_scale, c.nullable,
 CASE WHEN EXISTS (
   SELECT 1 FROM all_constraints co
   JOIN all_cons_columns cc ON cc.owner = co.owner AND cc.constraint_name = co.constraint_name AND cc.table_name = co.table_name
   WHERE co.owner = c.owner AND co.table_name = c.table_name AND co.constraint_type = 'P' AND cc.column_name = c.column_name
 ) THEN 1 ELSE 0 END AS is_primary_key
FROM all_tab_columns c
WHERE c.owner = :1 AND c.table_name = :2
ORDER BY c.column_id`
	rows, err := db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Column
	for rows.Next() {
		var name, dataType, nullable string
		var dataLen, charLen, precision, scale sql.NullInt64
		var pk int64
		if err := rows.Scan(&name, &dataType, &dataLen, &charLen, &precision, &scale, &nullable, &pk); err != nil {
			return nil, err
		}
		out = append(out, protocol.Column{
			Name:       name,
			Type:       formatOracleType(dataType, dataLen, charLen, precision, scale),
			Nullable:   !strings.EqualFold(nullable, "N"),
			PrimaryKey: pk != 0,
		})
	}
	return out, rows.Err()
}

func formatOracleType(dataType string, dataLen, charLen, precision, scale sql.NullInt64) string {
	t := strings.ToLower(strings.TrimSpace(dataType))
	switch t {
	case "varchar2", "nvarchar2", "char", "nchar":
		if charLen.Valid && charLen.Int64 > 0 {
			return fmt.Sprintf("%s(%d)", t, charLen.Int64)
		}
		if dataLen.Valid && dataLen.Int64 > 0 {
			return fmt.Sprintf("%s(%d)", t, dataLen.Int64)
		}
		return t
	case "raw":
		if dataLen.Valid && dataLen.Int64 > 0 {
			return fmt.Sprintf("raw(%d)", dataLen.Int64)
		}
		return t
	case "number":
		if precision.Valid {
			if scale.Valid && scale.Int64 != 0 {
				return fmt.Sprintf("number(%d,%d)", precision.Int64, scale.Int64)
			}
			return fmt.Sprintf("number(%d)", precision.Int64)
		}
		return "number"
	case "float":
		if precision.Valid && precision.Int64 > 0 {
			return fmt.Sprintf("float(%d)", precision.Int64)
		}
		return "float"
	default:
		if strings.Contains(t, "(") {
			return t
		}
		if t == "timestamp" && scale.Valid {
			return fmt.Sprintf("timestamp(%d)", scale.Int64)
		}
		return t
	}
}

func (s *session) Indexes(ctx context.Context, schema, table string) ([]protocol.Index, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.resolveSchema(schema)
	const query = `SELECT i.index_name, i.index_type, i.uniqueness, i.table_name, ic.column_name, ic.column_position, ic.descend,
 CASE WHEN EXISTS (
   SELECT 1 FROM all_constraints co WHERE co.owner = i.owner AND co.index_name = i.index_name AND co.constraint_type = 'P'
 ) THEN 1 ELSE 0 END AS is_primary
FROM all_indexes i
JOIN all_ind_columns ic ON i.owner = ic.index_owner AND i.index_name = ic.index_name
WHERE i.owner = :1 AND i.table_name = :2
ORDER BY i.index_name, ic.column_position`
	rows, err := db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Index
	for rows.Next() {
		var name, idxType, uniqueness, tbl, column, descend string
		var pos, primary int64
		if err := rows.Scan(&name, &idxType, &uniqueness, &tbl, &column, &pos, &descend, &primary); err != nil {
			return nil, err
		}
		if strings.EqualFold(descend, "DESC") {
			column += " DESC"
		}
		if len(out) == 0 || out[len(out)-1].Name != name {
			out = append(out, protocol.Index{
				Name: name, Unique: strings.EqualFold(uniqueness, "UNIQUE"),
				Primary: primary != 0, Type: strings.ToLower(idxType),
			})
		}
		out[len(out)-1].Columns = append(out[len(out)-1].Columns, column)
	}
	return out, rows.Err()
}

func (s *session) ForeignKeys(ctx context.Context, schema, table string) ([]protocol.ForeignKey, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.resolveSchema(schema)
	const query = `SELECT cc.column_name, rc.owner, rc.table_name, rcc.column_name
FROM all_constraints c
JOIN all_cons_columns cc ON cc.owner = c.owner AND cc.constraint_name = c.constraint_name AND cc.table_name = c.table_name
JOIN all_constraints rc ON rc.owner = c.r_owner AND rc.constraint_name = c.r_constraint_name AND rc.constraint_type IN ('P','U')
JOIN all_cons_columns rcc ON rcc.owner = rc.owner AND rcc.constraint_name = rc.constraint_name
  AND rcc.table_name = rc.table_name AND rcc.position = cc.position
WHERE c.owner = :1 AND c.table_name = :2 AND c.constraint_type = 'R'
ORDER BY c.constraint_name, cc.position`
	rows, err := db.QueryContext(ctx, query, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ForeignKey
	for rows.Next() {
		var col, refSchema, refTable, refCol string
		if err := rows.Scan(&col, &refSchema, &refTable, &refCol); err != nil {
			return nil, err
		}
		out = append(out, protocol.ForeignKey{
			Column: col, RefSchema: refSchema, RefTable: refTable, RefColumn: refCol,
		})
	}
	return out, rows.Err()
}

func (s *session) SequenceValues(ctx context.Context, schema string) ([]protocol.SequenceValue, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.resolveSchema(schema)
	const query = `SELECT sequence_owner, sequence_name, last_number, increment_by
FROM all_sequences WHERE sequence_owner = :1 ORDER BY sequence_name`
	rows, err := db.QueryContext(ctx, query, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.SequenceValue
	for rows.Next() {
		var owner, name string
		var last, inc sql.NullFloat64
		if err := rows.Scan(&owner, &name, &last, &inc); err != nil {
			return nil, err
		}
		lastVal := int64(0)
		if last.Valid {
			lastVal = int64(last.Float64)
		}
		incVal := int64(1)
		if inc.Valid && inc.Float64 != 0 {
			incVal = int64(inc.Float64)
		}
		next := lastVal + incVal
		out = append(out, protocol.SequenceValue{
			Schema: owner, Name: name, Last: lastVal, Increment: incVal, Called: true,
			RestoreSQL: fmt.Sprintf("ALTER SEQUENCE %s.%s RESTART START WITH %d",
				quoteIdent(owner), quoteIdent(name), next),
		})
	}
	return out, rows.Err()
}

func oracleDDLType(kind string) string {
	switch kind {
	case "table":
		return "TABLE"
	case "view":
		return "VIEW"
	case "materialized-view":
		return "MATERIALIZED_VIEW"
	case "index":
		return "INDEX"
	case "sequence":
		return "SEQUENCE"
	case "procedure":
		return "PROCEDURE"
	case "function":
		return "FUNCTION"
	case "trigger":
		return "TRIGGER"
	}
	return ""
}

func ensureDDLSemicolon(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if !strings.HasSuffix(s, ";") {
		s += ";"
	}
	return s
}

func (s *session) ObjectDDL(ctx context.Context, schema string, object protocol.Object) (string, error) {
	db, err := s.getDB()
	if err != nil {
		return "", err
	}
	schema = s.resolveSchema(schema)
	ddlType := oracleDDLType(object.Kind)
	if ddlType == "" {
		return "", fmt.Errorf("oracle: unsupported object kind %q", object.Kind)
	}
	var ddl sql.NullString
	err = db.QueryRowContext(ctx,
		`SELECT DBMS_METADATA.GET_DDL(:1, :2, :3) FROM dual`,
		ddlType, object.Name, schema).Scan(&ddl)
	if err == nil && ddl.Valid && strings.TrimSpace(ddl.String) != "" {
		return ensureDDLSemicolon(ddl.String), nil
	}
	fallback, ferr := fallbackOracleDDL(ctx, db, schema, object.Kind, object.Name)
	if ferr == nil && strings.TrimSpace(fallback) != "" {
		return ensureDDLSemicolon(fallback), nil
	}
	if err != nil {
		return "", fmt.Errorf("oracle ddl: %w", err)
	}
	return "", ferr
}

func fallbackOracleDDL(ctx context.Context, db *sql.DB, schema, kind, name string) (string, error) {
	switch kind {
	case "table":
		return fallbackOracleTableDDL(ctx, db, schema, name)
	case "view":
		var text sql.NullString
		err := db.QueryRowContext(ctx, `SELECT text FROM all_views WHERE owner = :1 AND view_name = :2`, schema, name).Scan(&text)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("CREATE OR REPLACE VIEW %s.%s AS\n%s", quoteIdent(schema), quoteIdent(name), strings.TrimSpace(text.String)), nil
	case "materialized-view":
		var query sql.NullString
		err := db.QueryRowContext(ctx, `SELECT query FROM all_mviews WHERE owner = :1 AND mview_name = :2`, schema, name).Scan(&query)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("CREATE MATERIALIZED VIEW %s.%s AS\n%s", quoteIdent(schema), quoteIdent(name), strings.TrimSpace(query.String)), nil
	case "procedure", "function":
		return fallbackOracleRoutineDDL(ctx, db, schema, strings.ToUpper(kind), name)
	case "trigger":
		return fallbackOracleTriggerDDL(ctx, db, schema, name)
	case "sequence":
		return fallbackOracleSequenceDDL(ctx, db, schema, name)
	case "index":
		return fallbackOracleIndexDDL(ctx, db, schema, name)
	}
	return "", fmt.Errorf("oracle: unsupported object kind %q", kind)
}

type oracleColumnDef struct {
	name, dataType                     string
	dataLen, charLen, precision, scale sql.NullInt64
	nullable                           string
}

func fallbackOracleTableDDL(ctx context.Context, db *sql.DB, schema, table string) (string, error) {
	const q = `SELECT c.column_name, c.data_type, c.data_length, c.char_length, c.data_precision, c.data_scale, c.nullable
FROM all_tab_columns c WHERE c.owner = :1 AND c.table_name = :2 ORDER BY c.column_id`
	rows, err := db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var cols []oracleColumnDef
	for rows.Next() {
		var c oracleColumnDef
		if err := rows.Scan(&c.name, &c.dataType, &c.dataLen, &c.charLen, &c.precision, &c.scale, &c.nullable); err != nil {
			return "", err
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	pkCols, err := oraclePrimaryKeyColumns(ctx, db, schema, table)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s.%s (\n", quoteIdent(schema), quoteIdent(table))
	for i, c := range cols {
		b.WriteString("    ")
		b.WriteString(quoteIdent(c.name))
		b.WriteByte(' ')
		b.WriteString(formatOracleType(c.dataType, c.dataLen, c.charLen, c.precision, c.scale))
		if strings.EqualFold(c.nullable, "N") {
			b.WriteString(" NOT NULL")
		}
		if i < len(cols)-1 || len(pkCols) > 0 {
			b.WriteString(",\n")
		} else {
			b.WriteByte('\n')
		}
	}
	if len(pkCols) > 0 {
		b.WriteString("    CONSTRAINT ")
		b.WriteString(quoteIdent("pk_" + table))
		b.WriteString(" PRIMARY KEY (")
		for i, c := range pkCols {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(quoteIdent(c))
		}
		b.WriteString(")\n")
	}
	b.WriteString(")")
	return b.String(), nil
}

func oraclePrimaryKeyColumns(ctx context.Context, db *sql.DB, schema, table string) ([]string, error) {
	const q = `SELECT cc.column_name
FROM all_constraints co
JOIN all_cons_columns cc ON cc.owner = co.owner AND cc.constraint_name = co.constraint_name AND cc.table_name = co.table_name
WHERE co.owner = :1 AND co.table_name = :2 AND co.constraint_type = 'P'
ORDER BY cc.position`
	rows, err := db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			return nil, err
		}
		out = append(out, col)
	}
	return out, rows.Err()
}

func fallbackOracleRoutineDDL(ctx context.Context, db *sql.DB, schema, sourceType, name string) (string, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT text FROM all_source WHERE owner = :1 AND name = :2 AND type = :3 ORDER BY line`,
		schema, name, sourceType)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		b.WriteString(line)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if strings.TrimSpace(b.String()) == "" {
		return "", fmt.Errorf("oracle: source for %s %s.%s not found", sourceType, schema, name)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func fallbackOracleTriggerDDL(ctx context.Context, db *sql.DB, schema, name string) (string, error) {
	const q = `SELECT trigger_type, triggering_event, table_owner, table_name, when_clause, trigger_body
FROM all_triggers WHERE owner = :1 AND trigger_name = :2`
	var triggerType, event, tableOwner, tableName, body string
	var whenClause sql.NullString
	if err := db.QueryRowContext(ctx, q, schema, name).Scan(&triggerType, &event, &tableOwner, &tableName, &whenClause, &body); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE OR REPLACE TRIGGER %s.%s\n", quoteIdent(schema), quoteIdent(name))
	fmt.Fprintf(&b, "%s %s ON %s.%s\n", triggerType, event, quoteIdent(tableOwner), quoteIdent(tableName))
	if strings.TrimSpace(whenClause.String) != "" {
		fmt.Fprintf(&b, "WHEN (%s)\n", strings.TrimSpace(whenClause.String))
	}
	b.WriteString(body)
	return b.String(), nil
}

func fallbackOracleSequenceDDL(ctx context.Context, db *sql.DB, schema, name string) (string, error) {
	const q = `SELECT TO_CHAR(min_value), TO_CHAR(max_value), TO_CHAR(increment_by), cycle_flag, TO_CHAR(last_number)
FROM all_sequences WHERE sequence_owner = :1 AND sequence_name = :2`
	var minV, maxV, inc, cycle, last sql.NullString
	if err := db.QueryRowContext(ctx, q, schema, name).Scan(&minV, &maxV, &inc, &cycle, &last); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE SEQUENCE %s.%s", quoteIdent(schema), quoteIdent(name))
	if minV.Valid && minV.String != "" {
		fmt.Fprintf(&b, " MINVALUE %s", minV.String)
	}
	if maxV.Valid && maxV.String != "" {
		fmt.Fprintf(&b, " MAXVALUE %s", maxV.String)
	}
	if inc.Valid && inc.String != "" {
		fmt.Fprintf(&b, " INCREMENT BY %s", inc.String)
	}
	if last.Valid && last.String != "" {
		fmt.Fprintf(&b, " START WITH %s", last.String)
	}
	if strings.EqualFold(cycle.String, "Y") {
		b.WriteString(" CYCLE")
	} else {
		b.WriteString(" NOCYCLE")
	}
	return b.String(), nil
}

func fallbackOracleIndexDDL(ctx context.Context, db *sql.DB, schema, name string) (string, error) {
	const q = `SELECT i.uniqueness, i.index_type, i.table_name, ic.column_name, ic.descend
FROM all_indexes i
JOIN all_ind_columns ic ON i.owner = ic.index_owner AND i.index_name = ic.index_name
WHERE i.owner = :1 AND i.index_name = :2
ORDER BY ic.column_position`
	rows, err := db.QueryContext(ctx, q, schema, name)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var uniqueness, indexType, table string
	var cols []string
	for rows.Next() {
		var col, descend string
		if err := rows.Scan(&uniqueness, &indexType, &table, &col, &descend); err != nil {
			return "", err
		}
		entry := quoteIdent(col)
		if strings.EqualFold(descend, "DESC") {
			entry += " DESC"
		}
		cols = append(cols, entry)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(cols) == 0 {
		return "", fmt.Errorf("oracle: index %s.%s not found", schema, name)
	}
	var b strings.Builder
	b.WriteString("CREATE ")
	if strings.EqualFold(uniqueness, "UNIQUE") {
		b.WriteString("UNIQUE ")
	}
	if strings.Contains(strings.ToUpper(indexType), "BITMAP") {
		b.WriteString("BITMAP ")
	}
	fmt.Fprintf(&b, "INDEX %s.%s ON %s.%s (", quoteIdent(schema), quoteIdent(name), quoteIdent(schema), quoteIdent(table))
	b.WriteString(strings.Join(cols, ", "))
	b.WriteString(")")
	return b.String(), nil
}

func (s *session) ObjectStats(ctx context.Context, schema, kind, name string) (*protocol.ObjectStatsResult, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	schema = s.resolveSchema(schema)
	var objectType, created, modified sql.NullString
	err = db.QueryRowContext(ctx,
		`SELECT object_type, TO_CHAR(created, 'YYYY-MM-DD HH24:MI:SS'), TO_CHAR(last_ddl_time, 'YYYY-MM-DD HH24:MI:SS')
		 FROM all_objects WHERE owner = :1 AND object_name = :2 AND ROWNUM = 1`,
		schema, name).Scan(&objectType, &created, &modified)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("oracle: object %s.%s not found", schema, name)
	}
	if err != nil {
		return nil, err
	}
	out := &protocol.ObjectStatsResult{}
	var colCount int64
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM all_tab_columns WHERE owner = :1 AND table_name = :2`, schema, name).Scan(&colCount); err == nil {
		out.Columns = &colCount
	}
	if kind == "table" || kind == "materialized-view" {
		var numRows, blocks, avgLen sql.NullFloat64
		if err := db.QueryRowContext(ctx,
			`SELECT num_rows, blocks, avg_row_len FROM all_tables WHERE owner = :1 AND table_name = :2`,
			schema, name).Scan(&numRows, &blocks, &avgLen); err == nil {
			if numRows.Valid {
				v := int64(numRows.Float64)
				out.Rows = &v
			}
			if blocks.Valid {
				out.Extra = append(out.Extra, protocol.ObjectStat{Key: "Blocks", Value: strconv.FormatInt(int64(blocks.Float64), 10)})
			}
			if avgLen.Valid {
				out.Extra = append(out.Extra, protocol.ObjectStat{Key: "Avg Row Length", Value: strconv.FormatInt(int64(avgLen.Float64), 10)})
			}
		}
	}
	var dataBytes sql.NullFloat64
	if err := db.QueryRowContext(ctx,
		`SELECT SUM(bytes) FROM all_segments WHERE owner = :1 AND segment_name = :2`, schema, name).Scan(&dataBytes); err == nil && dataBytes.Valid {
		v := int64(dataBytes.Float64)
		out.DataBytes = &v
	}
	var indexBytes sql.NullFloat64
	if err := db.QueryRowContext(ctx,
		`SELECT SUM(s.bytes) FROM all_segments s
		 JOIN all_indexes i ON i.owner = s.owner AND i.index_name = s.segment_name
		 WHERE i.owner = :1 AND i.table_name = :2`, schema, name).Scan(&indexBytes); err == nil && indexBytes.Valid {
		v := int64(indexBytes.Float64)
		out.IndexBytes = &v
	}
	if objectType.Valid {
		out.Extra = append([]protocol.ObjectStat{{Key: "Type", Value: objectType.String}}, out.Extra...)
	}
	if created.Valid && created.String != "" {
		out.Extra = append(out.Extra, protocol.ObjectStat{Key: "Created", Value: created.String})
	}
	if modified.Valid && modified.String != "" {
		out.Extra = append(out.Extra, protocol.ObjectStat{Key: "Last DDL", Value: modified.String})
	}
	out.SQL = []string{
		fmt.Sprintf("SELECT COUNT(*) FROM all_tab_columns WHERE owner = %s AND table_name = %s", quoteLiteral(schema), quoteLiteral(name)),
		fmt.Sprintf("SELECT num_rows, blocks, avg_row_len FROM all_tables WHERE owner = %s AND table_name = %s", quoteLiteral(schema), quoteLiteral(name)),
	}
	out.ExactRowsSQL = fmt.Sprintf("SELECT COUNT(*) FROM %s.%s", quoteIdent(schema), quoteIdent(name))
	return out, nil
}
