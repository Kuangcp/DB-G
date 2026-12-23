// Command fakeplugin 是插件宿主测试用的 sidecar。
//
// 它只实现协议 v1 的基础会话，不连接任何数据库；用于验证宿主启动、握手、
// JSONL 往返、错误映射、崩溃与空闲退出。
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"db-g/plugin/protocol"
)

const (
	pluginID      = "io.db-g.fake"
	pluginVersion = "1.0.0"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] != "--stdio" {
		fmt.Fprintln(os.Stderr, "fake plugin expects --stdio")
		os.Exit(2)
	}
	fmt.Fprintln(os.Stderr, "fake plugin started")
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	enc := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var msg protocol.Message
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			continue
		}
		if msg.ID == nil {
			if msg.Method == protocol.MethodShutdown {
				return
			}
			continue
		}
		if msg.Method == protocol.MethodSessionStream {
			stream(enc, msg)
			continue
		}
		result, rpcErr := handle(msg)
		resp := protocol.Response{Version: protocol.Version, ID: *msg.ID}
		if rpcErr != nil {
			resp.Error = rpcErr
		} else {
			raw, err := json.Marshal(result)
			if err != nil {
				resp.Error = &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()}
			} else {
				resp.Result = raw
			}
		}
		if err := enc.Encode(resp); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
	}
}

func handle(msg protocol.Message) (any, *protocol.RPCError) {
	switch msg.Method {
	case protocol.MethodHello:
		return protocol.HelloResult{
			PluginID: pluginID, PluginVersion: pluginVersion,
			Protocol: protocol.ProtocolVersion, Kinds: []string{"fake"},
		}, nil
	case protocol.MethodSessionOpen, protocol.MethodSessionClose:
		return struct{}{}, nil
	case protocol.MethodServerInfo:
		return protocol.ServerInfoResult{Database: "fake", Version: "9.9"}, nil
	case protocol.MethodSchemaList:
		return protocol.SchemaListResult{Schemas: []string{"main", "analytics"}, Active: "main"}, nil
	case protocol.MethodSchemaUse:
		return protocol.ActiveSchemaResult{Schema: "analytics"}, nil
	case protocol.MethodSchemaActive:
		return protocol.ActiveSchemaResult{Schema: "main"}, nil
	case protocol.MethodObjectsCounts:
		return protocol.ObjectCountsResult{Counts: map[string]int{"table": 1, "view": 1}}, nil
	case protocol.MethodObjectsPage:
		var p protocol.ObjectsPageParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()}
		}
		objects := []protocol.Object{
			{Kind: p.Kind, Name: "first", Schema: p.Schema, Comment: "one"},
			{Kind: p.Kind, Name: "second", Schema: p.Schema, Owner: "parent"},
		}
		return protocol.ObjectsResult{Objects: objects}, nil
	case protocol.MethodColumnsList:
		return protocol.ColumnsResult{Columns: []protocol.Column{
			{Name: "id", Type: "BIGINT", PrimaryKey: true},
			{Name: "name", Type: "VARCHAR", Nullable: true, Comment: "label"},
		}}, nil
	case protocol.MethodIndexesList:
		return protocol.IndexesResult{Indexes: []protocol.Index{
			{Name: "idx_name", Columns: []string{"name"}, Unique: true},
		}}, nil
	case protocol.MethodDDLGet:
		return protocol.DDLResult{SQL: `CREATE TABLE "fake" ("id" BIGINT)`}, nil
	case protocol.MethodStatsGet:
		rows, cols := int64(2), int64(4)
		return protocol.ObjectStatsResult{
			Rows: &rows, Columns: &cols, SQL: []string{"SELECT 1"},
			Extra:        []protocol.ObjectStat{{Key: "statDuckDBIndexCount", Value: "1"}},
			ExactRowsSQL: "SELECT COUNT(*) FROM fake",
		}, nil
	case protocol.MethodForeignKeysList:
		return protocol.ForeignKeysResult{Keys: []protocol.ForeignKey{
			{Column: "parent_id", RefSchema: "main", RefTable: "parent", RefColumn: "id"},
		}}, nil
	case protocol.MethodSessionExplain:
		return protocol.QueryResult{
			Columns: []string{"explain_key", "explain_value"},
			Rows: [][]protocol.Value{protocol.EncodeRow([]any{
				"physical_plan", "Projection\n  Seq Scan",
			})},
			IsQuery: true,
		}, nil
	case protocol.MethodSequenceValues:
		return protocol.SequenceValuesResult{Values: []protocol.SequenceValue{
			{Name: "seq", Schema: "main", Last: 4, Increment: 2, Called: true, RestoreSQL: `ALTER SEQUENCE "main"."seq" RESTART WITH 6`},
		}}, nil
	case protocol.MethodSessionRun:
		var p protocol.RunParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()}
		}
		res, rpcErr := run(p)
		return res, rpcErr
	case protocol.MethodToolRun:
		var p protocol.ToolRunParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()}
		}
		switch p.ActionID {
		case "hello":
			input, _ := p.Values["input"].(string)
			return protocol.ToolRunResult{Values: map[string]any{
				"output": "hello:" + input,
				"echo":   input,
			}}, nil
		case "sleep":
			time.Sleep(200 * time.Millisecond)
			return protocol.ToolRunResult{Values: map[string]any{"output": "done"}}, nil
		default:
			return nil, &protocol.RPCError{Code: "plugin_error", Message: "unknown action " + p.ActionID}
		}
	default:
		return nil, &protocol.RPCError{Code: "unknown_method", Message: msg.Method}
	}
}

func run(p protocol.RunParams) (protocol.QueryResult, *protocol.RPCError) {
	switch {
	case p.SQL == "FAIL":
		return protocol.QueryResult{}, &protocol.RPCError{Code: "session_closed", Message: "closed by fake"}
	case p.SQL == "CRASH":
		os.Exit(3)
	case p.SQL == "SLEEP":
		time.Sleep(500 * time.Millisecond)
	}
	if len(p.SQL) >= 6 && p.SQL[:6] == "INSERT" {
		return protocol.QueryResult{IsQuery: false, Affected: 1, ExecDurationMS: 1}, nil
	}
	when := time.Date(2026, 12, 11, 12, 30, 0, 0, time.UTC)
	rows := [][]protocol.Value{
		protocol.EncodeRow([]any{int64(1), "x", []byte{0x01, 0x02}, when, []any{int64(2), "y"}}),
		protocol.EncodeRow([]any{nil, "z", nil, nil, nil}),
	}
	return protocol.QueryResult{
		Columns:     []string{"n", "s", "b", "t", "nested"},
		ColumnTypes: []string{"BIGINT", "VARCHAR", "BLOB", "TIMESTAMP", "LIST"},
		Rows:        rows, IsQuery: true, HasMore: p.PageSize == 2, ExecDurationMS: 2, FetchDurationMS: 3,
	}, nil
}

func stream(enc *json.Encoder, msg protocol.Message) {
	var p protocol.StreamParams
	if err := json.Unmarshal(msg.Params, &p); err != nil {
		writeResponse(enc, *msg.ID, nil, &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()})
		return
	}
	when := time.Date(2026, 12, 11, 12, 30, 0, 0, time.UTC)
	chunks := [][][]protocol.Value{
		{protocol.EncodeRow([]any{int64(1), "x", []byte{1}, when})},
		{protocol.EncodeRow([]any{int64(2), "y", []byte{2}, when})},
	}
	for i, rows := range chunks {
		chunk := protocol.StreamChunk{RequestID: *msg.ID, Rows: rows}
		if i == 0 {
			chunk.Columns = []string{"n", "s", "b", "t"}
		}
		note, err := protocol.NewNotification(protocol.MethodStreamChunk, chunk)
		if err != nil || enc.Encode(note) != nil {
			return
		}
	}
	writeResponse(enc, *msg.ID, protocol.StreamResult{Rows: 2}, nil)
}

func writeResponse(enc *json.Encoder, id int64, result any, rpcErr *protocol.RPCError) {
	resp := protocol.Response{Version: protocol.Version, ID: id, Error: rpcErr}
	if rpcErr == nil {
		raw, err := json.Marshal(result)
		if err != nil {
			resp.Error = &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()}
		} else {
			resp.Result = raw
		}
	}
	_ = enc.Encode(resp)
}
