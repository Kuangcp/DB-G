package plugin

import (
	"context"
	"fmt"
	"time"

	"db-g/engine"
	"db-g/plugin/protocol"
)

// sessionRef 返回当前打开的进程与会话 id；所有可选接口方法都经它发 RPC。
func (s *Session) sessionRef() (*process, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.open || s.proc == nil {
		return nil, "", engine.NewUserError(engine.ErrSessionClosed, "")
	}
	return s.proc, s.id, nil
}

// rpcSession 给请求补上 sessionId 后调用；错误统一映射。
func (s *Session) rpcSession(ctx context.Context, method string, build func(string) any, out any) error {
	proc, id, err := s.sessionRef()
	if err != nil {
		return err
	}
	if err := proc.call(ctx, method, build(id), out); err != nil {
		return mapRPCError(err)
	}
	return nil
}

// serverInfoSession 提供 ServerInfoer；relational 及以上 profile 也经它继承。
type serverInfoSession struct{ *Session }

// ServerInfo 查询插件的数据源版本/当前数据库。
func (s *serverInfoSession) ServerInfo(ctx context.Context) (engine.ServerInfo, error) {
	var wire protocol.ServerInfoResult
	if err := s.rpcSession(ctx, protocol.MethodServerInfo, func(id string) any {
		return protocol.SessionParams{SessionID: id}
	}, &wire); err != nil {
		return engine.ServerInfo{}, err
	}
	return engine.ServerInfo{Database: wire.Database, Version: wire.Version}, nil
}

// relationalSession 提供 schema/对象/列/索引/DDL/统计/外键。
type relationalSession struct{ *serverInfoSession }

func (s *relationalSession) Schemas(ctx context.Context) ([]string, error) {
	var wire protocol.SchemaListResult
	if err := s.rpcSession(ctx, protocol.MethodSchemaList, func(id string) any {
		return protocol.SchemaParams{SessionID: id}
	}, &wire); err != nil {
		return nil, err
	}
	return wire.Schemas, nil
}

func (s *relationalSession) UseSchema(ctx context.Context, schema string) error {
	return s.rpcSession(ctx, protocol.MethodSchemaUse, func(id string) any {
		return protocol.SchemaParams{SessionID: id, Schema: schema}
	}, nil)
}

func (s *relationalSession) ActiveSchema(ctx context.Context) (string, error) {
	var wire protocol.ActiveSchemaResult
	if err := s.rpcSession(ctx, protocol.MethodSchemaActive, func(id string) any {
		return protocol.SchemaParams{SessionID: id}
	}, &wire); err != nil {
		return "", err
	}
	return wire.Schema, nil
}

func (s *relationalSession) ObjectsIn(ctx context.Context, schema string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	return s.ObjectsPage(ctx, schema, kind, 0, 0)
}

func (s *relationalSession) ObjectsPage(ctx context.Context, schema string, kind engine.ObjectKind, offset, limit int) ([]engine.DBObject, error) {
	var wire protocol.ObjectsResult
	if err := s.rpcSession(ctx, protocol.MethodObjectsPage, func(id string) any {
		return protocol.ObjectsPageParams{
			SessionID: id, Schema: schema, Kind: kind.String(), Offset: offset, Limit: limit,
		}
	}, &wire); err != nil {
		return nil, err
	}
	return objectsFromWire(wire.Objects)
}

func (s *relationalSession) ObjectCounts(ctx context.Context, schema string) (map[engine.ObjectKind]int, error) {
	var wire protocol.ObjectCountsResult
	if err := s.rpcSession(ctx, protocol.MethodObjectsCounts, func(id string) any {
		return protocol.SchemaParams{SessionID: id, Schema: schema}
	}, &wire); err != nil {
		return nil, err
	}
	out := make(map[engine.ObjectKind]int, len(wire.Counts))
	for name, n := range wire.Counts {
		kind, ok := engine.ObjectKindFromString(name)
		if !ok {
			continue
		}
		out[kind] = n
	}
	return out, nil
}

func (s *relationalSession) ColumnsIn(ctx context.Context, schema, table string) ([]engine.Column, error) {
	var wire protocol.ColumnsResult
	if err := s.rpcSession(ctx, protocol.MethodColumnsList, func(id string) any {
		return protocol.ObjectsParams{SessionID: id, Schema: schema, Table: table}
	}, &wire); err != nil {
		return nil, err
	}
	out := make([]engine.Column, len(wire.Columns))
	for i, c := range wire.Columns {
		out[i] = engine.Column{
			Name: c.Name, Type: c.Type, Nullable: c.Nullable,
			PrimaryKey: c.PrimaryKey, Generated: c.Generated, Comment: c.Comment,
		}
	}
	return out, nil
}

func (s *relationalSession) IndexesIn(ctx context.Context, schema, table string) ([]engine.Index, error) {
	var wire protocol.IndexesResult
	if err := s.rpcSession(ctx, protocol.MethodIndexesList, func(id string) any {
		return protocol.ObjectsParams{SessionID: id, Schema: schema, Table: table}
	}, &wire); err != nil {
		return nil, err
	}
	out := make([]engine.Index, len(wire.Indexes))
	for i, idx := range wire.Indexes {
		out[i] = engine.Index{
			Name: idx.Name, Columns: idx.Columns, Unique: idx.Unique,
			Primary: idx.Primary, Type: idx.Type, Predicate: idx.Predicate,
		}
	}
	return out, nil
}

func (s *relationalSession) ObjectDDLIn(ctx context.Context, schema string, obj engine.DBObject) (string, error) {
	var wire protocol.DDLResult
	if err := s.rpcSession(ctx, protocol.MethodDDLGet, func(id string) any {
		return protocol.DDLParams{SessionID: id, Schema: schema, Object: objectToWire(obj)}
	}, &wire); err != nil {
		return "", err
	}
	return wire.SQL, nil
}

func (s *relationalSession) ObjectStatsIn(ctx context.Context, schema string, kind engine.ObjectKind, name string) (*engine.ObjectStats, error) {
	var wire protocol.ObjectStatsResult
	if err := s.rpcSession(ctx, protocol.MethodStatsGet, func(id string) any {
		return protocol.ObjectsParams{SessionID: id, Schema: schema, Table: name, Kind: kind.String()}
	}, &wire); err != nil {
		return nil, err
	}
	out := &engine.ObjectStats{
		Rows: wire.Rows, Columns: wire.Columns, DataBytes: wire.DataBytes,
		IndexBytes: wire.IndexBytes, ExactRowsSQL: wire.ExactRowsSQL,
		SQL: append([]string(nil), wire.SQL...),
	}
	for _, item := range wire.Extra {
		out.Extra = append(out.Extra, engine.ObjectStat{Key: item.Key, Value: item.Value})
	}
	return out, nil
}

func (s *relationalSession) ForeignKeys(ctx context.Context, schema, table string) ([]engine.ForeignKey, error) {
	var wire protocol.ForeignKeysResult
	if err := s.rpcSession(ctx, protocol.MethodForeignKeysList, func(id string) any {
		return protocol.ObjectsParams{SessionID: id, Schema: schema, Table: table}
	}, &wire); err != nil {
		return nil, err
	}
	out := make([]engine.ForeignKey, len(wire.Keys))
	for i, k := range wire.Keys {
		out[i] = engine.ForeignKey{
			Column: k.Column, RefSchema: k.RefSchema, RefTable: k.RefTable, RefColumn: k.RefColumn,
		}
	}
	return out, nil
}

func (s *relationalSession) SequenceValues(ctx context.Context, schema string) ([]engine.SequenceValue, error) {
	var wire protocol.SequenceValuesResult
	if err := s.rpcSession(ctx, protocol.MethodSequenceValues, func(id string) any {
		return protocol.SchemaParams{SessionID: id, Schema: schema}
	}, &wire); err != nil {
		return nil, err
	}
	out := make([]engine.SequenceValue, len(wire.Values))
	for i, v := range wire.Values {
		out[i] = engine.SequenceValue{
			Schema: v.Schema, Name: v.Name, Last: v.Last,
			Increment: v.Increment, Called: v.Called, RestoreSQL: v.RestoreSQL,
		}
	}
	return out, nil
}

func (s *relationalSession) RestoreSequenceSQL(v engine.SequenceValue) string {
	return v.RestoreSQL
}

// explainSession 提供 PlanExplainer。
type explainSession struct{ *relationalSession }

func (s *explainSession) Explain(ctx context.Context, sql string, opts engine.ExplainOptions) (*engine.QueryResult, error) {
	var wire protocol.QueryResult
	if err := s.rpcSession(ctx, protocol.MethodSessionExplain, func(id string) any {
		return protocol.ExplainParams{SessionID: id, SQL: sql, Analyze: opts.Analyze, Buffers: opts.Buffers, TimeoutMS: timeoutMS(ctx)}
	}, &wire); err != nil {
		return nil, err
	}
	return resultFromWire(wire)
}

// streamSession 提供 RowStreamer；v1 用 chunk 通知，不做显式 ack 背压，
// 由管道与分块大小限制内存。
type streamSession struct{ *explainSession }

func (s *streamSession) Stream(ctx context.Context, query string, onColumns func([]string) error, onRow func([]any) error) error {
	proc, id, err := s.sessionRef()
	if err != nil {
		return err
	}
	if onRow == nil {
		return fmt.Errorf("plugin stream: nil row callback")
	}
	err = proc.stream(ctx, protocol.StreamParams{
		SessionID: id, SQL: query, ChunkRows: 500, ChunkBytes: 256 << 10, TimeoutMS: timeoutMS(ctx),
	}, func(chunk protocol.StreamChunk) error {
		if len(chunk.Columns) > 0 && onColumns != nil {
			if err := onColumns(chunk.Columns); err != nil {
				return err
			}
			onColumns = nil
		}
		for _, row := range chunk.Rows {
			values, err := protocol.DecodeRow(row)
			if err != nil {
				return err
			}
			if err := onRow(values); err != nil {
				return err
			}
		}
		return nil
	})
	return mapRPCError(err)
}

// txSession 在 streamSession 之上提供显式事务（结果编辑提交用）。
type txSession struct{ *streamSession }

// Begin 开启一个插件侧事务。
func (s *txSession) Begin(ctx context.Context) (engine.Tx, error) {
	var wire protocol.TxBeginResult
	if err := s.rpcSession(ctx, protocol.MethodTxBegin, func(id string) any {
		return protocol.SessionParams{SessionID: id}
	}, &wire); err != nil {
		return nil, err
	}
	if wire.TxID == "" {
		return nil, fmt.Errorf("plugin: empty transaction id")
	}
	return &remoteTx{session: s, id: wire.TxID}, nil
}

type remoteTx struct {
	session *txSession
	id      string
}

func (t *remoteTx) Exec(ctx context.Context, query string, args ...any) (int64, error) {
	values := make([]protocol.Value, len(args))
	for i, arg := range args {
		values[i] = protocol.EncodeValue(arg)
	}
	var wire protocol.TxExecResult
	err := t.session.rpcSession(ctx, protocol.MethodTxExec, func(id string) any {
		return protocol.TxExecParams{SessionID: id, TxID: t.id, SQL: query, Args: values, TimeoutMS: timeoutMS(ctx)}
	}, &wire)
	return wire.Affected, err
}

func (t *remoteTx) Commit() error { return t.finish(protocol.MethodTxCommit) }

func (t *remoteTx) Rollback() error { return t.finish(protocol.MethodTxRollback) }

func (t *remoteTx) finish(method string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return t.session.rpcSession(ctx, method, func(id string) any {
		return protocol.TxParams{SessionID: id, TxID: t.id}
	}, nil)
}

func objectsFromWire(list []protocol.Object) ([]engine.DBObject, error) {
	out := make([]engine.DBObject, 0, len(list))
	for _, o := range list {
		kind, ok := engine.ObjectKindFromString(o.Kind)
		if !ok {
			return nil, fmt.Errorf("plugin: unknown object kind %q", o.Kind)
		}
		out = append(out, engine.DBObject{
			Kind: kind, Name: o.Name, Schema: o.Schema,
			Owner: o.Owner, Signature: o.Signature, Comment: o.Comment,
		})
	}
	return out, nil
}

func objectToWire(obj engine.DBObject) protocol.Object {
	return protocol.Object{
		Kind: obj.Kind.String(), Name: obj.Name, Schema: obj.Schema,
		Owner: obj.Owner, Signature: obj.Signature, Comment: obj.Comment,
	}
}
