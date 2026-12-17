// Command resourceplugin 是用 SDK 写的 v2 资源插件测试桩。
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
)

const (
	pluginID      = "io.db-g.resourceplugin"
	pluginVersion = "2.0.0"
)

type handler struct{}

func (handler) Plugin() sdk.Info {
	return sdk.Info{ID: pluginID, Version: pluginVersion, Kinds: []string{"resource", "resource-basic"}}
}

func (handler) Open(ctx context.Context, p protocol.Profile) (sdk.Session, error) {
	if p.Kind == "resource" && p.Options["endpoint"] == "" {
		return nil, fmt.Errorf("endpoint is required")
	}
	return &session{kind: p.Kind, endpoint: p.Options["endpoint"]}, nil
}

type session struct {
	kind     string
	endpoint string
}

func (s *session) Close() error { return nil }
func (s *session) ServerInfo(context.Context) (*protocol.ServerInfoResult, error) {
	return &protocol.ServerInfoResult{Database: s.endpoint, Version: "2.0"}, nil
}
func (s *session) Run(ctx context.Context, p protocol.RunParams) (*protocol.QueryResult, error) {
	return &protocol.QueryResult{
		Columns: []string{"body"},
		Rows:    [][]protocol.Value{protocol.EncodeRow([]any{p.SQL})},
		IsQuery: true,
	}, nil
}
func (s *session) Roots(context.Context) ([]protocol.Resource, error) {
	return []protocol.Resource{{ID: "idx:one", Kind: "index", Name: "one", HasChildren: false}}, nil
}
func (s *session) Children(_ context.Context, id, cursor, filter string, limit int) (*protocol.ResourcePage, error) {
	return &protocol.ResourcePage{Done: true}, nil
}
func (s *session) ResourceDetail(context.Context, string) (*protocol.ResourceDetail, error) {
	return &protocol.ResourceDetail{Properties: []protocol.Property{{Key: "health", Label: "Health", Value: "green"}}}, nil
}
func (s *session) RecordPage(_ context.Context, id, cursor string, limit int) (*protocol.RecordPage, error) {
	if limit <= 0 || limit > 2 {
		limit = 2
	}
	start := 0
	if strings.HasPrefix(cursor, "r") {
		_, _ = fmt.Sscanf(cursor, "r%d", &start)
	}
	ids := []string{"r0", "r1", "r2"}
	if start >= len(ids) {
		return &protocol.RecordPage{Done: true}, nil
	}
	end := start + limit
	if end > len(ids) {
		end = len(ids)
	}
	rows := make([][]protocol.Value, 0, end-start)
	for _, id := range ids[start:end] {
		rows = append(rows, protocol.EncodeRow([]any{id}))
	}
	next := ""
	done := end == len(ids)
	if !done {
		next = fmt.Sprintf("r%d", end)
	}
	return &protocol.RecordPage{
		Columns: []string{"id"}, Rows: rows, IDs: ids[start:end],
		Cursor: next, Done: done, Total: int64(len(ids)),
	}, nil
}
func (s *session) RecordDetail(ctx context.Context, resourceID, recordID string) (*protocol.RecordDetail, error) {
	body := []byte(`{"id":"` + recordID + `"}`)
	if recordID == "big" {
		body = make([]byte, 1<<20+16)
	}
	return &protocol.RecordDetail{
		Columns: []string{"id"}, Row: protocol.EncodeRow([]any{recordID}),
		Body: body,
	}, nil
}
func (s *session) Health(context.Context) (*protocol.Health, error) {
	return &protocol.Health{Status: "ok", Version: "2.0", Duration: 3}, nil
}

func (s *session) ExportResource(_ context.Context, resourceID, cursor, format string) (*protocol.ResourceExportResult, error) {
	if format != "json" {
		return nil, fmt.Errorf("unsupported format %q", format)
	}
	if cursor == "" {
		return &protocol.ResourceExportResult{Data: []byte("["), Next: "p2", Entries: 1}, nil
	}
	return &protocol.ResourceExportResult{Data: []byte("]"), Done: true, Entries: 1}, nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] != "--stdio" {
		fmt.Fprintln(os.Stderr, "resource plugin expects --stdio")
		os.Exit(2)
	}
	if err := sdk.Serve(handler{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
