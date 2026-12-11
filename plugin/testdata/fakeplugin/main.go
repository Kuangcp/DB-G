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
	case protocol.MethodSessionRun:
		var p protocol.RunParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()}
		}
		res, rpcErr := run(p)
		return res, rpcErr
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
