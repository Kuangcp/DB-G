package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"db-g/engine"
)

// sequenceDDL 用目录里的属性重建 CREATE SEQUENCE；information_schema.sequences
// 不暴露 CACHE，注释里明确说明这是重建结果。
func sequenceDDL(schema, name, start, min, max, inc string, cycle bool, owner string) string {
	var b strings.Builder
	b.WriteString("-- Reconstructed from information_schema.sequences; CACHE is omitted.\n")
	fmt.Fprintf(&b, "CREATE SEQUENCE %s.%s", quoteIdent(schema), quoteIdent(name))
	if inc != "" {
		b.WriteString(" INCREMENT BY " + inc)
	}
	if min != "" {
		b.WriteString(" MINVALUE " + min)
	}
	if max != "" {
		b.WriteString(" MAXVALUE " + max)
	}
	if start != "" {
		b.WriteString(" START WITH " + start)
	}
	if cycle {
		b.WriteString(" CYCLE")
	}
	if owner != "" {
		b.WriteString(" OWNED BY " + owner)
	}
	b.WriteString(";")
	return b.String()
}

// materializedViewDDL 重建物化视图定义；存储参数与 WITH NO DATA 不在目录里单独暴露。
func materializedViewDDL(schema, name, query string) string {
	return fmt.Sprintf("-- Reconstructed from pg_get_viewdef; storage parameters and WITH NO DATA are not included.\nCREATE MATERIALIZED VIEW %s.%s AS\n%s;",
		quoteIdent(schema), quoteIdent(name), strings.TrimRight(query, "; \t\n"))
}

// ObjectDDLIn 按 schema 取 DDL：对象树跨 schema 时不会拿当前 schema 去查。
func (s *session) ObjectDDLIn(ctx context.Context, schema string, obj engine.DBObject) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.objectDDLLocked(ctx, schema, obj)
}

func (s *session) objectDDLLocked(ctx context.Context, schema string, obj engine.DBObject) (string, error) {
	if s.db == nil {
		return "", engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return "", err
	}
	kind, name := obj.Kind, obj.Name
	if kind == engine.ObjectIndex {
		var def string
		if err := s.db.QueryRowContext(ctx,
			`SELECT indexdef FROM pg_indexes WHERE schemaname = $1 AND indexname = $2`,
			schema, name).Scan(&def); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		return strings.TrimRight(def, "; \t\n") + ";", nil
	}
	if kind == engine.ObjectTrigger {
		args := []any{schema, name}
		q := `SELECT pg_get_triggerdef(t.oid)
FROM pg_trigger t
JOIN pg_class c ON c.oid = t.tgrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND t.tgname = $2 AND NOT t.tgisinternal`
		if obj.Owner != "" {
			q += ` AND c.relname = $3`
			args = append(args, obj.Owner)
		}
		q += ` LIMIT 1`
		var def string
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(&def); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		return strings.TrimRight(def, "; \t\n") + ";", nil
	}
	if kind == engine.ObjectFunction || kind == engine.ObjectProcedure {
		prokind := "f"
		if kind == engine.ObjectProcedure {
			prokind = "p"
		}
		args := []any{schema, name, prokind}
		q := `SELECT pg_get_functiondef(p.oid)
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.proname = $2 AND p.prokind = $3`
		if obj.Signature != "" {
			q += ` AND pg_get_function_identity_arguments(p.oid) = $4`
			args = append(args, obj.Signature)
		}
		q += ` LIMIT 1`
		var def string
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(&def); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		return strings.TrimRight(def, "; \t\n") + ";", nil
	}
	if kind == engine.ObjectSequence {
		var start, min, max, inc, cycle string
		if err := s.db.QueryRowContext(ctx,
			`SELECT start_value, minimum_value, maximum_value, increment, cycle_option
			 FROM information_schema.sequences
			 WHERE sequence_schema = $1 AND sequence_name = $2`, schema, name).
			Scan(&start, &min, &max, &inc, &cycle); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		owner := ""
		var ownerSchema, ownerTable, ownerColumn string
		if err := s.db.QueryRowContext(ctx,
			`SELECT tn.nspname, t.relname, a.attname
			 FROM pg_class c
			 JOIN pg_namespace n ON n.oid = c.relnamespace
			 JOIN pg_depend d ON d.objid = c.oid AND d.classid = 'pg_class'::regclass
			 JOIN pg_class t ON t.oid = d.refobjid
			 JOIN pg_namespace tn ON tn.oid = t.relnamespace
			 JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
			 WHERE n.nspname = $1 AND c.relname = $2
			   AND d.refclassid = 'pg_class'::regclass AND d.deptype IN ('a', 'i')
			 LIMIT 1`, schema, name).Scan(&ownerSchema, &ownerTable, &ownerColumn); err == nil {
			owner = quoteIdent(ownerSchema) + "." + quoteIdent(ownerTable) + "." + quoteIdent(ownerColumn)
		}
		return sequenceDDL(schema, name, start, min, max, inc, cycle == "YES", owner), nil
	}
	if kind == engine.ObjectMaterializedView {
		var def string
		err := s.db.QueryRowContext(ctx,
			`SELECT pg_get_viewdef(format('%I.%I', $1::text, $2::text)::regclass, true)`, schema, name).Scan(&def)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		return materializedViewDDL(schema, name, def), nil
	}
	// Ctrl+Q 不知道对象类型时按表来问；名字其实是视图就切到视图分支，
	// 否则会用 information_schema.columns 拼出一个假的 CREATE TABLE。
	if kind == engine.ObjectTable {
		var relkind string
		if err := s.db.QueryRowContext(ctx,
			`SELECT c.relkind FROM pg_class c
			 JOIN pg_namespace n ON n.oid = c.relnamespace
			 WHERE n.nspname = $1 AND c.relname = $2`,
			schema, name).Scan(&relkind); err == nil && relkind == "v" {
			kind = engine.ObjectView
		}
	}
	if kind == engine.ObjectView {
		var def string
		err := s.db.QueryRowContext(ctx,
			`SELECT 'CREATE OR REPLACE VIEW '||quote_ident($1)||'.'||quote_ident($2)||' AS '||pg_get_viewdef($1||'.'||$2, true)`,
			schema, name).Scan(&def)
		if err != nil {
			return "", err
		}
		return strings.TrimRight(def, "; \t\n") + ";", nil
	}
	if kind != engine.ObjectTable {
		return "", engine.NewUserError(engine.ErrDDLUnsupported, "")
	}
	const q = `
SELECT c.column_name, c.data_type, c.is_nullable = 'YES', coalesce(c.column_default,''), coalesce(c.character_maximum_length,0),
       EXISTS (
         SELECT 1 FROM information_schema.table_constraints tc
         JOIN information_schema.key_column_usage k
           ON k.constraint_name = tc.constraint_name AND k.table_schema = tc.table_schema AND k.table_name = tc.table_name
         WHERE tc.constraint_type='PRIMARY KEY' AND tc.table_schema=$1 AND tc.table_name=$2 AND k.column_name=c.column_name)
FROM information_schema.columns c
WHERE c.table_schema=$1 AND c.table_name=$2 ORDER BY c.ordinal_position`
	rows, err := s.db.QueryContext(ctx, q, schema, name)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	type col struct {
		name, typ, def string
		nullable       bool
		length         int64
		pk             bool
	}
	var cols []col
	for rows.Next() {
		var c col
		if err := rows.Scan(&c.name, &c.typ, &c.nullable, &c.def, &c.length, &c.pk); err != nil {
			return "", err
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(cols) == 0 {
		return "", engine.NewUserError(engine.ErrDDLNotFound, name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s.%s (\n", quoteIdent(schema), quoteIdent(name))
	var pks []string
	for i, c := range cols {
		typ := c.typ
		if c.length > 0 {
			typ = fmt.Sprintf("%s(%d)", typ, c.length)
		}
		fmt.Fprintf(&b, "  %s %s", quoteIdent(c.name), typ)
		if !c.nullable {
			b.WriteString(" NOT NULL")
		}
		if c.def != "" {
			b.WriteString(" DEFAULT " + c.def)
		}
		if c.pk {
			pks = append(pks, quoteIdent(c.name))
		}
		if i < len(cols)-1 || len(pks) > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	if len(pks) > 0 {
		fmt.Fprintf(&b, "  PRIMARY KEY (%s)\n", strings.Join(pks, ", "))
	}
	b.WriteString(");")
	return b.String(), nil
}

func quoteIdent(s string) string { return engine.QuoteIdent("postgres", s) }

// ColumnsIn 按 schema 列出列；多 schema 补全走这里。
func (s *session) ColumnsIn(ctx context.Context, schema, table string) ([]engine.Column, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.columnsLocked(ctx, schema, table)
}

func (s *session) columnsLocked(ctx context.Context, schema, table string) ([]engine.Column, error) {
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	generatedExpr := "false"
	if s.generationSupported(ctx) {
		generatedExpr = "c.is_generated = 'ALWAYS'"
	}
	q := fmt.Sprintf(`
SELECT c.column_name, c.data_type, c.is_nullable, %s,
       EXISTS (
         SELECT 1 FROM information_schema.table_constraints tc
         JOIN information_schema.key_column_usage k
           ON k.constraint_name = tc.constraint_name
          AND k.table_schema = tc.table_schema
          AND k.table_name = tc.table_name
         WHERE tc.constraint_type = 'PRIMARY KEY'
           AND tc.table_schema = $1
           AND tc.table_name = c.table_name
           AND k.column_name = c.column_name
       ),
       COALESCE(d.description, '')
FROM information_schema.columns c
LEFT JOIN pg_catalog.pg_namespace n ON n.nspname = c.table_schema
LEFT JOIN pg_catalog.pg_class cl ON cl.relnamespace = n.oid AND cl.relname = c.table_name
LEFT JOIN pg_catalog.pg_description d
       ON d.objoid = cl.oid AND d.objsubid = c.ordinal_position
WHERE c.table_schema = $1 AND c.table_name = $2
ORDER BY c.ordinal_position`, generatedExpr)
	rows, err := s.db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	var out []engine.Column
	for rows.Next() {
		var name, typ, nullable, comment string
		var pk, generated bool
		if err := rows.Scan(&name, &typ, &nullable, &generated, &pk, &comment); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, engine.Column{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: pk, Generated: generated, Comment: comment})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	// information_schema.columns 不包含物化视图；退回 pg_attribute 取列。
	generatedFallback := "false"
	if s.generationSupported(ctx) {
		generatedFallback = "a.attgenerated <> ''"
	}
	fallback := fmt.Sprintf(`
SELECT a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull, %s,
       COALESCE(d.description, '')
FROM pg_catalog.pg_attribute a
JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_description d ON d.objoid = c.oid AND d.objsubid = a.attnum
WHERE n.nspname = $1 AND c.relname = $2 AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attnum`, generatedFallback)
	rows, err = s.db.QueryContext(ctx, fallback, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, typ, comment string
		var notNull, generated bool
		if err := rows.Scan(&name, &typ, &notNull, &generated, &comment); err != nil {
			return nil, err
		}
		out = append(out, engine.Column{Name: name, Type: typ, Nullable: !notNull, Generated: generated, Comment: comment})
	}
	return out, rows.Err()
}

// generationSupported 报告服务端是否支持生成列目录字段（PG 12+）。
func (s *session) generationSupported(ctx context.Context) bool {
	s.generationOnce.Do(func() {
		var v int
		if err := s.db.QueryRowContext(ctx,
			`SELECT current_setting('server_version_num')::int`).Scan(&v); err != nil {
			return
		}
		s.generationOK = v >= 120000
	})
	return s.generationOK
}

// Indexes 列出一个表的索引。

// IndexesIn 按 schema 列出索引。
func (s *session) IndexesIn(ctx context.Context, schema, table string) ([]engine.Index, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.indexesLocked(ctx, schema, table)
}

func (s *session) indexesLocked(ctx context.Context, schema, table string) ([]engine.Index, error) {
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	const q = `
SELECT i.relname, ix.indisunique, ix.indisprimary, am.amname,
       pg_get_indexdef(i.oid, k.ord::int, true),
       COALESCE(pg_get_expr(ix.indpred, ix.indrelid), '')
FROM pg_catalog.pg_class t
JOIN pg_catalog.pg_namespace n ON n.oid = t.relnamespace
JOIN pg_catalog.pg_index ix ON ix.indrelid = t.oid
JOIN pg_catalog.pg_class i ON i.oid = ix.indexrelid
JOIN pg_catalog.pg_am am ON am.oid = i.relam
CROSS JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY AS k(attnum, ord)
WHERE n.nspname = $1 AND t.relname = $2
ORDER BY i.relname, k.ord`
	rows, err := s.db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.Index
	at := map[string]int{}
	for rows.Next() {
		var name, typ, column, predicate string
		var unique, primary bool
		if err := rows.Scan(&name, &unique, &primary, &typ, &column, &predicate); err != nil {
			return nil, err
		}
		i, ok := at[name]
		if !ok {
			i = len(out)
			at[name] = i
			out = append(out, engine.Index{Name: name, Unique: unique, Primary: primary, Type: typ, Predicate: predicate})
		}
		out[i].Columns = append(out[i].Columns, column)
	}
	return out, rows.Err()
}
