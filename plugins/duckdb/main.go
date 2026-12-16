// Command db-g-plugin-duckdb 是 db-g 的 DuckDB sidecar 插件。
//
// 它把 DuckDB 会话、目录、执行计划与流式读取通过 plugin/protocol 暴露给宿主；
// 共享库由插件包内的 lib/ 或 DUCKDB_LIBRARY_PATH 提供，本体不链接/不加载 DuckDB。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"db-g/engine"
	"db-g/plugin/protocol"
)

// pluginVersion 必须与 manifest.json 的 version 保持一致。
const pluginVersion = "1.1.0"

func main() {
	if len(os.Args) > 1 && os.Args[1] != "--stdio" {
		fmt.Fprintln(os.Stderr, "duckdb plugin expects --stdio")
		os.Exit(2)
	}
	if err := serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type server struct {
	mu       sync.Mutex
	sessions map[string]*duckSession

	writeMu sync.Mutex
	enc     *json.Encoder
}

func serve(in io.Reader, out io.Writer) error {
	s := &server{sessions: map[string]*duckSession{}, enc: json.NewEncoder(out)}
	s.enc.SetEscapeHTML(false)
	scanner := newScanner(in)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg protocol.Message
		if err := json.Unmarshal(line, &msg); err != nil {
			fmt.Fprintln(os.Stderr, "invalid message:", err)
			continue
		}
		if msg.ID == nil {
			if msg.Method == protocol.MethodShutdown {
				s.closeAll()
				return nil
			}
			continue
		}
		switch msg.Method {
		case protocol.MethodShutdown:
			s.closeAll()
			s.writeResponse(*msg.ID, struct{}{}, nil)
			return nil
		case protocol.MethodSessionStream:
			s.handleStream(msg)
		default:
			result, rpcErr := s.handle(msg)
			s.writeResponse(*msg.ID, result, rpcErr)
		}
	}
	s.closeAll()
	return scanner.Err()
}

func (s *server) handle(msg protocol.Message) (any, *protocol.RPCError) {
	switch msg.Method {
	case protocol.MethodHello:
		return protocol.HelloResult{
			PluginID:      "io.db-g.duckdb",
			PluginVersion: pluginVersion,
			Protocol:      protocol.ProtocolVersion,
			Kinds:         []string{"duckdb"},
		}, nil
	case protocol.MethodPing:
		return struct{}{}, nil
	case protocol.MethodSessionOpen:
		var p protocol.OpenParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		session, err := openDuckSession(p.Profile)
		if err != nil {
			return nil, rpcError(err)
		}
		s.mu.Lock()
		if _, exists := s.sessions[p.SessionID]; exists {
			s.mu.Unlock()
			_ = session.Close()
			return nil, rpcError(errors.New("duckdb: duplicate session id"))
		}
		s.sessions[p.SessionID] = session
		s.mu.Unlock()
		return struct{}{}, nil
	case protocol.MethodTxBegin:
		var p protocol.SessionParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		id, err := sess.begin(context.Background())
		return protocol.TxBeginResult{TxID: id}, rpcError(err)
	case protocol.MethodTxExec:
		var p protocol.TxExecParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		args := make([]any, len(p.Args))
		for i, v := range p.Args {
			arg, err := protocol.DecodeValue(v)
			if err != nil {
				return nil, rpcError(err)
			}
			args[i] = arg
		}
		n, err := sess.txExec(context.Background(), p.TxID, p.SQL, args, p.TimeoutMS)
		return protocol.TxExecResult{Affected: n}, rpcError(err)
	case protocol.MethodTxCommit:
		var p protocol.TxParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		return struct{}{}, rpcError(sess.txFinish(p.TxID, true))
	case protocol.MethodTxRollback:
		var p protocol.TxParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		return struct{}{}, rpcError(sess.txFinish(p.TxID, false))
	case protocol.MethodSessionClose:
		var p protocol.SessionParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		if sess := s.takeSession(p.SessionID); sess != nil {
			return struct{}{}, rpcError(sess.Close())
		}
		return struct{}{}, nil
	case protocol.MethodSessionRun:
		var p protocol.RunParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		res, err := sess.run(context.Background(), p.SQL, int64(p.PageSize), int64(p.BudgetBytes), p.TimeoutMS)
		return res, rpcError(err)
	case protocol.MethodSessionExplain:
		var p protocol.ExplainParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		res, err := sess.explain(context.Background(), p.SQL, p.Analyze, p.TimeoutMS)
		return res, rpcError(err)
	case protocol.MethodServerInfo:
		var p protocol.SessionParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		res, err := sess.ServerInfo(context.Background())
		return res, rpcError(err)
	case protocol.MethodSchemaList:
		var p protocol.SchemaParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		schemas, err := sess.schemas(context.Background())
		if err != nil {
			return nil, rpcError(err)
		}
		active, _ := sess.ActiveSchema(context.Background())
		return protocol.SchemaListResult{Schemas: schemas, Active: active}, nil
	case protocol.MethodSchemaUse:
		var p protocol.SchemaParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		return struct{}{}, rpcError(sess.UseSchema(context.Background(), p.Schema))
	case protocol.MethodSchemaActive:
		var p protocol.SchemaParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		schema, err := sess.ActiveSchema(context.Background())
		return protocol.ActiveSchemaResult{Schema: schema}, rpcError(err)
	case protocol.MethodObjectsCounts:
		var p protocol.SchemaParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		counts, err := sess.objectCounts(context.Background(), p.Schema)
		return protocol.ObjectCountsResult{Counts: counts}, rpcError(err)
	case protocol.MethodObjectsPage:
		var p protocol.ObjectsPageParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		kind, ok := engine.ObjectKindFromString(p.Kind)
		if !ok {
			return nil, rpcError(fmt.Errorf("duckdb: unknown object kind %q", p.Kind))
		}
		objects, err := sess.objectsPage(context.Background(), p.Schema, kind, p.Offset, p.Limit)
		return protocol.ObjectsResult{Objects: objects}, rpcError(err)
	case protocol.MethodColumnsList:
		var p protocol.ObjectsParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		cols, err := sess.columns(context.Background(), p.Schema, p.Table)
		return protocol.ColumnsResult{Columns: cols}, rpcError(err)
	case protocol.MethodIndexesList:
		var p protocol.ObjectsParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		idxs, err := sess.indexes(context.Background(), p.Schema, p.Table)
		return protocol.IndexesResult{Indexes: idxs}, rpcError(err)
	case protocol.MethodDDLGet:
		var p protocol.DDLParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		ddl, err := sess.ddl(context.Background(), p.Schema, p.Object)
		return protocol.DDLResult{SQL: ddl}, rpcError(err)
	case protocol.MethodStatsGet:
		var p protocol.ObjectsParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		kind, ok := engine.ObjectKindFromString(p.Kind)
		if !ok {
			kind = engine.ObjectTable
		}
		stats, err := sess.stats(context.Background(), p.Schema, kind, p.Table)
		return stats, rpcError(err)
	case protocol.MethodForeignKeysList:
		var p protocol.ObjectsParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		keys, err := sess.foreignKeys(context.Background(), p.Schema, p.Table)
		return protocol.ForeignKeysResult{Keys: keys}, rpcError(err)
	case protocol.MethodSequenceValues:
		var p protocol.SchemaParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, rpcError(err)
		}
		sess := s.getSession(p.SessionID)
		if sess == nil {
			return nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, ""))
		}
		values, err := sess.sequenceValues(context.Background(), p.Schema)
		return protocol.SequenceValuesResult{Values: values}, rpcError(err)
	default:
		return nil, &protocol.RPCError{Code: "unknown_method", Message: msg.Method}
	}
}

func (s *server) handleStream(msg protocol.Message) {
	var p protocol.StreamParams
	if err := json.Unmarshal(msg.Params, &p); err != nil {
		s.writeResponse(*msg.ID, nil, rpcError(err))
		return
	}
	sess := s.getSession(p.SessionID)
	if sess == nil {
		s.writeResponse(*msg.ID, nil, rpcError(engine.NewUserError(engine.ErrSessionClosed, "")))
		return
	}
	rows, err := sess.stream(context.Background(), p.SQL, p.ChunkRows, p.ChunkBytes, p.TimeoutMS, func(chunk protocol.StreamChunk) error {
		chunk.RequestID = *msg.ID
		return s.writeNotification(protocol.MethodStreamChunk, chunk)
	})
	if err != nil {
		s.writeResponse(*msg.ID, nil, rpcError(err))
		return
	}
	s.writeResponse(*msg.ID, protocol.StreamResult{Rows: rows}, nil)
}

func (s *server) getSession(id string) *duckSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

func (s *server) takeSession(id string) *duckSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[id]
	delete(s.sessions, id)
	return sess
}

func (s *server) closeAll() {
	s.mu.Lock()
	sessions := make([]*duckSession, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.sessions = map[string]*duckSession{}
	s.mu.Unlock()
	for _, sess := range sessions {
		_ = sess.Close()
	}
}

func (s *server) writeNotification(method string, params any) error {
	note, err := protocol.NewNotification(method, params)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.enc.Encode(note)
}

func (s *server) writeResponse(id int64, result any, rpcErr *protocol.RPCError) {
	resp := protocol.Response{Version: protocol.Version, ID: id, Error: rpcErr}
	if rpcErr == nil {
		raw, err := json.Marshal(result)
		if err != nil {
			resp.Error = &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()}
		} else {
			resp.Result = raw
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.enc.Encode(resp); err != nil {
		fmt.Fprintln(os.Stderr, "write response:", err)
	}
}

func rpcError(err error) *protocol.RPCError {
	if err == nil {
		return nil
	}
	if ue, ok := engine.AsUserError(err); ok {
		return &protocol.RPCError{Code: string(ue.Code), Message: ue.Arg}
	}
	return &protocol.RPCError{Code: "driver_error", Message: err.Error()}
}

func newScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	return scanner
}
