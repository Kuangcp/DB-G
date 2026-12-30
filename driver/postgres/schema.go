package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"db-g/engine"
)

// pgSchemasQuery 列出可切换的 schema（含 pg_catalog / information_schema）；
// 用户 schema 排在系统 schema 前面，临时/TOAST schema 仍排除。
const pgSchemasQuery = `SELECT schema_name FROM information_schema.schemata
	WHERE (schema_name NOT LIKE 'pg_%' OR schema_name = 'pg_catalog')
	ORDER BY schema_name IN ('pg_catalog','information_schema'), schema_name`

// Schemas 列出可切换的 schema（含内置系统 schema）。
func (s *session) Schemas(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	rows, err := s.db.QueryContext(ctx, pgSchemasQuery)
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

// applySchemaLocked 把期望的 schema 设为 search_path 首项（连接池只有一条连接）。
func (s *session) applySchemaLocked(ctx context.Context) error {
	if s.db == nil || s.schema == "" || s.schema == s.applied {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, "SET search_path TO "+quoteIdent(s.schema)); err != nil {
		return err
	}
	s.applied = s.schema
	return nil
}

// UseSchema 切换当前 schema（SET search_path）；未限定 schema 的表名随之解析。
func (s *session) UseSchema(ctx context.Context, schema string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	s.schema = schema
	return s.applySchemaLocked(ctx)
}

// ActiveSchema 返回当前 search_path 的 schema；没有时返回空串。
func (s *session) ActiveSchema(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return "", engine.NewUserError(engine.ErrSessionClosed, "")
	}
	if s.schema != "" {
		return s.schema, nil
	}
	var name sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&name); err != nil {
		return "", err
	}
	if !name.Valid {
		return "", nil
	}
	return name.String, nil
}

// schemaLocked 解析要用的 schema：显式传入优先，其次 UseSchema 设置，最后 current_schema()。
func (s *session) schemaLocked(ctx context.Context, schema string) (string, error) {
	if schema != "" {
		return schema, nil
	}
	if s.schema != "" {
		return s.schema, nil
	}
	var name sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&name); err != nil {
		return "", err
	}
	if !name.Valid {
		return "", nil
	}
	return name.String, nil
}

// pgObjectQuery 统一返回 name, owner, signature, comment 四列；owner 只有触发器有
// （所属表），signature 只有例程有（identity arguments，用于区分重载），comment 取
// 对象注释（pg_description），没有注释时为空。
func pgObjectQuery(kind engine.ObjectKind) (string, error) {
	switch kind {
	case engine.ObjectTable:
		return `SELECT c.relname, '', '',
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind IN ('r', 'p')`, nil
	case engine.ObjectView:
		return `SELECT c.relname, '', '',
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind = 'v'`, nil
	case engine.ObjectIndex:
		return `SELECT c.relname, t.relname, '',
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_index i ON i.indexrelid = c.oid
JOIN pg_class t ON t.oid = i.indrelid
WHERE n.nspname = $1 AND c.relkind = 'i'`, nil
	case engine.ObjectTrigger:
		return `SELECT t.tgname, c.relname, '',
       COALESCE(obj_description(t.oid, 'pg_trigger'), '')
FROM pg_trigger t
JOIN pg_class c ON c.oid = t.tgrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND NOT t.tgisinternal`, nil
	case engine.ObjectFunction:
		return `SELECT p.proname, '', pg_get_function_identity_arguments(p.oid),
       COALESCE(obj_description(p.oid, 'pg_proc'), '')
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.prokind = 'f'`, nil
	case engine.ObjectProcedure:
		return `SELECT p.proname, '', pg_get_function_identity_arguments(p.oid),
       COALESCE(obj_description(p.oid, 'pg_proc'), '')
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.prokind = 'p'`, nil
	case engine.ObjectSequence:
		return `SELECT c.relname, '', '',
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind = 'S'`, nil
	case engine.ObjectMaterializedView:
		return `SELECT matviewname, '', '',
       COALESCE(obj_description(format('%I.%I', schemaname, matviewname)::regclass, 'pg_class'), '')
FROM pg_matviews WHERE schemaname = $1`, nil
	default:
		return "", fmt.Errorf("postgres: unknown object kind %d", kind)
	}
}

// ObjectCounts 只查系统目录的计数，供大库树分组标题使用。
func (s *session) ObjectCounts(ctx context.Context, schema string) (map[engine.ObjectKind]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	out := map[engine.ObjectKind]int{}
	var tables, views int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FILTER (WHERE c.relkind IN ('r', 'p')),
		        count(*) FILTER (WHERE c.relkind = 'v')
		 FROM pg_class c
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = $1`, schema).Scan(&tables, &views); err != nil {
		return nil, err
	}
	out[engine.ObjectTable] = tables
	out[engine.ObjectView] = views
	var indexes int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_indexes WHERE schemaname = $1`, schema).Scan(&indexes); err != nil {
		return nil, err
	}
	out[engine.ObjectIndex] = indexes
	var triggers int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_trigger t
		 JOIN pg_class c ON c.oid = t.tgrelid
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = $1 AND NOT t.tgisinternal`, schema).Scan(&triggers); err != nil {
		return nil, err
	}
	out[engine.ObjectTrigger] = triggers
	var functions, procedures int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FILTER (WHERE p.prokind = 'f'),
		        count(*) FILTER (WHERE p.prokind = 'p')
		 FROM pg_proc p
		 JOIN pg_namespace n ON n.oid = p.pronamespace
		 WHERE n.nspname = $1`, schema).Scan(&functions, &procedures); err != nil {
		return nil, err
	}
	out[engine.ObjectFunction] = functions
	out[engine.ObjectProcedure] = procedures
	var sequences, matviews int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_class c
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = $1 AND c.relkind = 'S'`, schema).Scan(&sequences); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_matviews WHERE schemaname = $1`, schema).Scan(&matviews); err != nil {
		return nil, err
	}
	out[engine.ObjectSequence] = sequences
	out[engine.ObjectMaterializedView] = matviews
	return out, nil
}

// ObjectsPage 按页列出某 schema 的对象；limit <= 0 表示不分页。
func (s *session) ObjectsPage(ctx context.Context, schema string, kind engine.ObjectKind, offset, limit int) ([]engine.DBObject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	q, err := pgObjectQuery(kind)
	if err != nil {
		return nil, err
	}
	q += ` ORDER BY 1, 2, 3`
	args := []any{schema}
	if limit > 0 {
		if offset < 0 {
			offset = 0
		}
		q += ` LIMIT $2 OFFSET $3`
		args = append(args, limit, offset)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.DBObject
	for rows.Next() {
		var name, owner, signature, comment string
		if err := rows.Scan(&name, &owner, &signature, &comment); err != nil {
			return nil, err
		}
		out = append(out, engine.DBObject{Kind: kind, Name: name, Schema: schema, Owner: owner, Signature: signature, Comment: comment})
	}
	return out, rows.Err()
}

// ObjectsIn 列出某 schema 的表/视图/索引/触发器/函数/过程。
func (s *session) ObjectsIn(ctx context.Context, schema string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	return s.ObjectsPage(ctx, schema, kind, 0, 0)
}

// ObjectDDL 尽力拼出建表语句（列/类型/非空/默认/主键）；视图用 pg_get_viewdef。

// SequenceValues 返回 schema 下已经有值的序列；重建数据后用它推进序列。
func (s *session) SequenceValues(ctx context.Context, schema string) ([]engine.SequenceValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT sequencename, last_value FROM pg_sequences
		 WHERE schemaname = $1 AND last_value IS NOT NULL ORDER BY sequencename`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.SequenceValue
	for rows.Next() {
		var name string
		var last int64
		if err := rows.Scan(&name, &last); err != nil {
			return nil, err
		}
		out = append(out, engine.SequenceValue{Schema: schema, Name: name, Last: last, Called: true})
	}
	return out, rows.Err()
}
