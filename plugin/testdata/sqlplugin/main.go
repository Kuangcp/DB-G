// Command sqlplugin 是用 SDK 写的关系型插件测试桩。
package main

import (
	"context"
	"fmt"
	"os"
	"sync"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
)

const (
	pluginID      = "io.db-g.sqlplugin"
	pluginVersion = "2.0.0"
)

type handler struct{}

func (handler) Plugin() sdk.Info {
	return sdk.Info{ID: pluginID, Version: pluginVersion, Kinds: []string{"sqlplug"}}
}

func (handler) Open(context.Context, protocol.Profile) (sdk.Session, error) {
	return &session{schema: "main"}, nil
}

type session struct {
	mu     sync.Mutex
	schema string
}

func (s *session) Close() error { return nil }

func (s *session) ServerInfo(context.Context) (*protocol.ServerInfoResult, error) {
	return &protocol.ServerInfoResult{Database: "sqltest", Version: "TestDB 1.0"}, nil
}

func (s *session) Run(_ context.Context, p protocol.RunParams) (*protocol.QueryResult, error) {
	return &protocol.QueryResult{
		Columns: []string{"sql"},
		Rows:    [][]protocol.Value{protocol.EncodeRow([]any{p.SQL})},
		IsQuery: true,
	}, nil
}

func (s *session) Schemas(context.Context) ([]string, error) {
	return []string{"main", "alt"}, nil
}

func (s *session) UseSchema(_ context.Context, schema string) error {
	s.mu.Lock()
	s.schema = schema
	s.mu.Unlock()
	return nil
}

func (s *session) ActiveSchema(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.schema, nil
}

func (s *session) ObjectCounts(_ context.Context, schema string) (map[string]int, error) {
	return map[string]int{"table": 2, "view": 1, "schema:" + schema: 0}, nil
}

func (s *session) ObjectsPage(_ context.Context, schema, kind string, offset, limit int) ([]protocol.Object, error) {
	if offset >= 2 {
		return nil, nil
	}
	return []protocol.Object{{
		Kind: kind, Name: fmt.Sprintf("%s_%d", kind, offset), Schema: schema + "/obj",
		Owner: "owner", Signature: "sig", Comment: "comment",
	}}, nil
}

func (s *session) Columns(_ context.Context, schema, table string) ([]protocol.Column, error) {
	return []protocol.Column{
		{Name: "id", Type: "int", PrimaryKey: true, Comment: schema + "." + table},
		{Name: "name", Type: "text", Nullable: true},
	}, nil
}

func (s *session) Indexes(_ context.Context, _ string, table string) ([]protocol.Index, error) {
	return []protocol.Index{{Name: "pk_" + table, Columns: []string{"id"}, Unique: true, Primary: true, Type: "btree"}}, nil
}

func (s *session) ObjectDDL(_ context.Context, schema string, object protocol.Object) (string, error) {
	return "CREATE TABLE " + schema + "." + object.Name, nil
}

func (s *session) ObjectStats(_ context.Context, schema, kind, name string) (*protocol.ObjectStatsResult, error) {
	rows, cols := int64(42), int64(5)
	return &protocol.ObjectStatsResult{
		Rows: &rows, Columns: &cols,
		Extra:        []protocol.ObjectStat{{Key: schema + "." + kind, Value: name}},
		SQL:          []string{"SELECT 42"},
		ExactRowsSQL: "SELECT count(*) FROM " + schema + "." + name,
	}, nil
}

func (s *session) ForeignKeys(_ context.Context, schema, _ string) ([]protocol.ForeignKey, error) {
	return []protocol.ForeignKey{{Column: "user_id", RefSchema: schema, RefTable: "users", RefColumn: "id"}}, nil
}

func (s *session) SequenceValues(_ context.Context, schema string) ([]protocol.SequenceValue, error) {
	return []protocol.SequenceValue{{Schema: schema, Name: "seq", Last: 7, Increment: 2, Called: true, RestoreSQL: "ALTER SEQUENCE seq RESTART WITH 9"}}, nil
}

func (s *session) Explain(_ context.Context, query string, opts sdk.ExplainOptions) (*protocol.QueryResult, error) {
	return &protocol.QueryResult{
		Columns: []string{"plan"},
		Rows:    [][]protocol.Value{protocol.EncodeRow([]any{fmt.Sprintf("EXPLAIN %v %v %s", opts.Analyze, opts.Buffers, query)})},
		IsQuery: true,
	}, nil
}

func (s *session) Stream(ctx context.Context, _ string, onColumns func([]string) error, onRow func([]any) error) error {
	if err := onColumns([]string{"n", "text"}); err != nil {
		return err
	}
	for i := range 1200 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := onRow([]any{i, fmt.Sprintf("row-%d", i)}); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) BeginTx(context.Context) (sdk.Tx, error) {
	return &tx{}, nil
}

type tx struct{}

func (t *tx) Exec(_ context.Context, query string, args []any) (int64, error) {
	return int64(len(args) + len(query)), nil
}
func (t *tx) Commit() error   { return nil }
func (t *tx) Rollback() error { return nil }

func main() {
	if len(os.Args) > 1 && os.Args[1] != "--stdio" {
		fmt.Fprintln(os.Stderr, "sql plugin expects --stdio")
		os.Exit(2)
	}
	if err := sdk.Serve(handler{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
