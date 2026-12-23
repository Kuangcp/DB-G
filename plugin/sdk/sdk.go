// Package sdk 是 db-g sidecar 插件的 stdio 服务端框架。
//
// 插件只依赖标准库与本包；本包只依赖 plugin/protocol，不 import engine/app/ui。
// 它负责 JSONL 读写、请求分发、取消、panic 捕获与稳定错误码映射。
package sdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"db-g/plugin/protocol"
)

const maxLine = 16 << 20

// Info 是插件握手自报信息。
type Info struct {
	ID      string
	Version string
	Kinds   []string
}

// Handler 是插件入口；Open 为每个连接返回一个会话。
type Handler interface {
	Plugin() Info
	Open(ctx context.Context, profile protocol.Profile) (Session, error)
}

// ToolRunner 让只贡献工具、不提供数据库会话的插件复用同一个 Serve。
// 工具没有会话：每次 tool.run 自带全部 Values，插件不得依赖上一次调用。
type ToolRunner interface {
	RunTool(ctx context.Context, p protocol.ToolRunParams) (*protocol.ToolRunResult, error)
}

// Session 是插件会话的必选部分。
type Session interface {
	Close() error
}

// Runner 实现查询执行（console=sql/document/commands）。
type Runner interface {
	Run(ctx context.Context, params protocol.RunParams) (*protocol.QueryResult, error)
}

// SchemaLister 列出可切换的 schema/数据库。
type SchemaLister interface {
	Schemas(ctx context.Context) ([]string, error)
}

// SchemaSwitcher 切换并返回当前 schema/数据库。
type SchemaSwitcher interface {
	UseSchema(ctx context.Context, schema string) error
	ActiveSchema(ctx context.Context) (string, error)
}

// ObjectCounter 返回某 schema 下各对象类型数量；map key 使用 protocol.Object.Kind。
type ObjectCounter interface {
	ObjectCounts(ctx context.Context, schema string) (map[string]int, error)
}

// ObjectPager 分页枚举某类对象。
type ObjectPager interface {
	ObjectsPage(ctx context.Context, schema, kind string, offset, limit int) ([]protocol.Object, error)
}

// ColumnProvider 返回表的列。
type ColumnProvider interface {
	Columns(ctx context.Context, schema, table string) ([]protocol.Column, error)
}

// IndexProvider 返回表的索引。
type IndexProvider interface {
	Indexes(ctx context.Context, schema, table string) ([]protocol.Index, error)
}

// DDLProvider 返回对象 DDL。
type DDLProvider interface {
	ObjectDDL(ctx context.Context, schema string, object protocol.Object) (string, error)
}

// StatsProvider 返回对象统计信息。
type StatsProvider interface {
	ObjectStats(ctx context.Context, schema, kind, name string) (*protocol.ObjectStatsResult, error)
}

// ForeignKeyProvider 返回表的外键。
type ForeignKeyProvider interface {
	ForeignKeys(ctx context.Context, schema, table string) ([]protocol.ForeignKey, error)
}

// SequenceProvider 返回 schema 下序列的当前值。
type SequenceProvider interface {
	SequenceValues(ctx context.Context, schema string) ([]protocol.SequenceValue, error)
}

// ExplainOptions 是执行计划选项。
type ExplainOptions struct {
	Analyze bool
	Buffers bool
}

// Explainer 生成执行计划。
type Explainer interface {
	Explain(ctx context.Context, query string, opts ExplainOptions) (*protocol.QueryResult, error)
}

// Streamer 流式读取查询；SDK 负责按 chunk 大小封包和发送 stream.chunk 通知。
// onColumns 在首行前调用一次；onRow 接受未编码的驱动行值。
type Streamer interface {
	Stream(ctx context.Context, query string, onColumns func([]string) error, onRow func([]any) error) error
}

// TxSession 开启插件侧事务（结果编辑用）。
type TxSession interface {
	BeginTx(ctx context.Context) (Tx, error)
}

// Tx 是插件侧显式事务；SDK 生成事务 id 并路由后续操作。
type Tx interface {
	Exec(ctx context.Context, query string, args []any) (int64, error)
	Commit() error
	Rollback() error
}

// ServerInfoer 实现 server.info。
type ServerInfoer interface {
	ServerInfo(ctx context.Context) (*protocol.ServerInfoResult, error)
}

// ResourceProvider 实现资源树。
type ResourceProvider interface {
	Roots(ctx context.Context) ([]protocol.Resource, error)
	Children(ctx context.Context, id, cursor, filter string, limit int) (*protocol.ResourcePage, error)
	ResourceDetail(ctx context.Context, id string) (*protocol.ResourceDetail, error)
}

// ResourceActionProvider 实现资源节点上的右键操作。
type ResourceActionProvider interface {
	RunResourceAction(ctx context.Context, resourceID, action string) (*protocol.ResourceActionResult, error)
}

// ResourceExportProvider 实现资源范围导出。
type ResourceExportProvider interface {
	ExportResource(ctx context.Context, resourceID, cursor, format string) (*protocol.ResourceExportResult, error)
}

// RecordProvider 实现记录分页与详情。
type RecordProvider interface {
	RecordPage(ctx context.Context, resourceID, cursor string, limit int) (*protocol.RecordPage, error)
	RecordDetail(ctx context.Context, resourceID, recordID string) (*protocol.RecordDetail, error)
}

// HealthProvider 实现健康检查。
type HealthProvider interface {
	Health(ctx context.Context) (*protocol.Health, error)
}

// ToolPlugin 是只贡献工具的插件便利入口：不需要实现任何会话。
type ToolPlugin struct {
	Info
	Run func(ctx context.Context, p protocol.ToolRunParams) (*protocol.ToolRunResult, error)
}

// Plugin 返回握手信息。
func (t *ToolPlugin) Plugin() Info { return t.Info }

// Open 永远失败：工具插件没有数据库会话。
func (t *ToolPlugin) Open(context.Context, protocol.Profile) (Session, error) {
	return nil, errors.New("plugin provides no sessions")
}

// RunTool 调用 Run。
func (t *ToolPlugin) RunTool(ctx context.Context, p protocol.ToolRunParams) (*protocol.ToolRunResult, error) {
	if t.Run == nil {
		return nil, &protocol.RPCError{Code: protocol.CodeUnsupported, Message: protocol.MethodToolRun}
	}
	return t.Run(ctx, p)
}

// StringValue 读取工具 Values 里的字符串控件；缺失或类型不符返回空串。
func StringValue(values map[string]any, id string) string {
	v, _ := values[id].(string)
	return v
}

// BoolValue 读取工具 Values 里的开关控件；缺失或类型不符返回 false。
func BoolValue(values map[string]any, id string) bool {
	v, _ := values[id].(bool)
	return v
}

// Serve 在 stdin/stdout 上运行插件，直到 stdin 关闭或收到 shutdown。
func Serve(h Handler) error {
	return serve(os.Stdin, os.Stdout, h)
}

type sdkTx struct {
	sessionID string
	tx        Tx
}

type server struct {
	h   Handler
	enc *json.Encoder
	mu  sync.Mutex
	wg  sync.WaitGroup

	sessMu   sync.Mutex
	sessions map[string]Session
	cancelMu sync.Mutex
	cancels  map[int64]context.CancelFunc

	txMu   sync.Mutex
	txs    map[string]*sdkTx
	nextTx int64
}

func serve(r io.Reader, w io.Writer, h Handler) error {
	s := &server{h: h, enc: json.NewEncoder(w), sessions: map[string]Session{}, cancels: map[int64]context.CancelFunc{}, txs: map[string]*sdkTx{}}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxLine)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg protocol.Message
		if err := json.Unmarshal(line, &msg); err != nil {
			fmt.Fprintf(os.Stderr, "sdk: invalid message: %v\n", err)
			continue
		}
		if msg.ID == nil {
			s.handleNotification(msg)
			continue
		}
		s.wg.Add(1)
		go func(id int64, msg protocol.Message) {
			defer s.wg.Done()
			s.handle(id, msg)
		}(*msg.ID, msg)
	}
	err := scanner.Err()
	s.wg.Wait()
	s.closeAll()
	return err
}

func (s *server) handleNotification(msg protocol.Message) {
	switch msg.Method {
	case protocol.MethodCancel:
		var p protocol.CancelParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return
		}
		s.cancelMu.Lock()
		cancel := s.cancels[p.ID]
		s.cancelMu.Unlock()
		if cancel != nil {
			cancel()
		}
	case protocol.MethodShutdown:
		s.closeAll()
	}
}

func (s *server) handle(id int64, msg protocol.Message) {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelMu.Lock()
	s.cancels[id] = cancel
	s.cancelMu.Unlock()
	defer func() {
		cancel()
		s.cancelMu.Lock()
		delete(s.cancels, id)
		s.cancelMu.Unlock()
		if r := recover(); r != nil {
			s.write(id, nil, &protocol.RPCError{Code: "plugin_crashed", Message: fmt.Sprint(r)})
		}
	}()
	result, rpcErr := s.dispatch(ctx, msg)
	s.write(id, result, rpcErr)
}

func (s *server) dispatch(ctx context.Context, msg protocol.Message) (any, *protocol.RPCError) {
	switch msg.Method {
	case protocol.MethodHello:
		var p protocol.HelloParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		if p.Protocol != protocol.ProtocolVersion {
			return nil, &protocol.RPCError{Code: "plugin_protocol", Message: fmt.Sprintf("protocol %d, want %d", p.Protocol, protocol.ProtocolVersion)}
		}
		info := s.h.Plugin()
		return protocol.HelloResult{
			PluginID: info.ID, PluginVersion: info.Version,
			Protocol: protocol.ProtocolVersion, Kinds: info.Kinds,
		}, nil
	case protocol.MethodPing:
		return struct{}{}, nil
	case protocol.MethodToolRun:
		var p protocol.ToolRunParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		runner, ok := s.h.(ToolRunner)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		out, err := runner.RunTool(ctx, p)
		if err != nil {
			return nil, rpcError(err)
		}
		return out, nil
	case protocol.MethodSessionOpen:
		var p protocol.OpenParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, err := s.h.Open(ctx, p.Profile)
		if err != nil {
			return nil, rpcError(err)
		}
		s.sessMu.Lock()
		if _, exists := s.sessions[p.SessionID]; exists {
			s.sessMu.Unlock()
			_ = sess.Close()
			return nil, &protocol.RPCError{Code: "plugin_error", Message: "duplicate session id"}
		}
		s.sessions[p.SessionID] = sess
		s.sessMu.Unlock()
		return struct{}{}, nil
	case protocol.MethodSessionClose:
		var p protocol.SessionParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		s.sessMu.Lock()
		sess := s.sessions[p.SessionID]
		delete(s.sessions, p.SessionID)
		s.sessMu.Unlock()
		s.rollbackTxsFor(p.SessionID)
		if sess != nil {
			if err := sess.Close(); err != nil {
				return nil, rpcError(err)
			}
		}
		return struct{}{}, nil
	case protocol.MethodSessionRun:
		var p protocol.RunParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		r, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		runner, ok := r.(Runner)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		out, err := runner.Run(ctx, p)
		if err != nil {
			return nil, rpcError(err)
		}
		return out, nil
	case protocol.MethodSchemaList:
		var p protocol.SchemaParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		lister, ok := sess.(SchemaLister)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		schemas, err := lister.Schemas(ctx)
		if err != nil {
			return nil, rpcError(err)
		}
		active := ""
		if sw, ok := sess.(SchemaSwitcher); ok {
			active, _ = sw.ActiveSchema(ctx)
		}
		return protocol.SchemaListResult{Schemas: schemas, Active: active}, nil
	case protocol.MethodSchemaUse:
		var p protocol.SchemaParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		sw, ok := sess.(SchemaSwitcher)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		if err := sw.UseSchema(ctx, p.Schema); err != nil {
			return nil, rpcError(err)
		}
		return struct{}{}, nil
	case protocol.MethodSchemaActive:
		var p protocol.SchemaParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		sw, ok := sess.(SchemaSwitcher)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		active, err := sw.ActiveSchema(ctx)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.ActiveSchemaResult{Schema: active}, nil
	case protocol.MethodObjectsCounts:
		var p protocol.SchemaParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		counter, ok := sess.(ObjectCounter)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		counts, err := counter.ObjectCounts(ctx, p.Schema)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.ObjectCountsResult{Counts: counts}, nil
	case protocol.MethodObjectsPage:
		var p protocol.ObjectsPageParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		pager, ok := sess.(ObjectPager)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		objects, err := pager.ObjectsPage(ctx, p.Schema, p.Kind, p.Offset, p.Limit)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.ObjectsResult{Objects: objects}, nil
	case protocol.MethodColumnsList:
		var p protocol.ObjectsParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(ColumnProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		cols, err := provider.Columns(ctx, p.Schema, p.Table)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.ColumnsResult{Columns: cols}, nil
	case protocol.MethodIndexesList:
		var p protocol.ObjectsParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(IndexProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		idx, err := provider.Indexes(ctx, p.Schema, p.Table)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.IndexesResult{Indexes: idx}, nil
	case protocol.MethodDDLGet:
		var p protocol.DDLParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(DDLProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		ddl, err := provider.ObjectDDL(ctx, p.Schema, p.Object)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.DDLResult{SQL: ddl}, nil
	case protocol.MethodStatsGet:
		var p protocol.ObjectsParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(StatsProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		stats, err := provider.ObjectStats(ctx, p.Schema, p.Kind, p.Table)
		if err != nil {
			return nil, rpcError(err)
		}
		return stats, nil
	case protocol.MethodForeignKeysList:
		var p protocol.ObjectsParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(ForeignKeyProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		keys, err := provider.ForeignKeys(ctx, p.Schema, p.Table)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.ForeignKeysResult{Keys: keys}, nil
	case protocol.MethodSequenceValues:
		var p protocol.SchemaParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(SequenceProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		values, err := provider.SequenceValues(ctx, p.Schema)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.SequenceValuesResult{Values: values}, nil
	case protocol.MethodSessionExplain:
		var p protocol.ExplainParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		explainer, ok := sess.(Explainer)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		ctx, cancel := timeoutContext(ctx, p.TimeoutMS)
		defer cancel()
		out, err := explainer.Explain(ctx, p.SQL, ExplainOptions{Analyze: p.Analyze, Buffers: p.Buffers})
		if err != nil {
			return nil, rpcError(err)
		}
		return out, nil
	case protocol.MethodTxBegin:
		var p protocol.SessionParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		txSession, ok := sess.(TxSession)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		// 请求级 ctx 在响应后立即取消；事务生命周期必须独立于 BeginTx 这一次 RPC，
		// 否则 database/sql 会在事务刚创建后把它回滚。
		tx, err := txSession.BeginTx(context.WithoutCancel(ctx))
		if err != nil {
			return nil, rpcError(err)
		}
		if tx == nil {
			return nil, &protocol.RPCError{Code: "plugin_error", Message: "sdk: nil transaction"}
		}
		id := s.addTx(p.SessionID, tx)
		return protocol.TxBeginResult{TxID: id}, nil
	case protocol.MethodTxExec:
		var p protocol.TxExecParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		entry, rpcErr := s.tx(p.SessionID, p.TxID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		args := make([]any, len(p.Args))
		for i, v := range p.Args {
			arg, err := protocol.DecodeValue(v)
			if err != nil {
				return nil, rpcError(err)
			}
			args[i] = arg
		}
		ctx, cancel := timeoutContext(ctx, p.TimeoutMS)
		defer cancel()
		affected, err := entry.tx.Exec(ctx, p.SQL, args)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.TxExecResult{Affected: affected}, nil
	case protocol.MethodTxCommit, protocol.MethodTxRollback:
		var p protocol.TxParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		entry, rpcErr := s.tx(p.SessionID, p.TxID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		var err error
		if msg.Method == protocol.MethodTxCommit {
			err = entry.tx.Commit()
		} else {
			err = entry.tx.Rollback()
		}
		s.removeTx(p.TxID)
		if err != nil {
			return nil, rpcError(err)
		}
		return struct{}{}, nil
	case protocol.MethodServerInfo:
		var p protocol.SessionParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		info, ok := sess.(ServerInfoer)
		if !ok {
			return protocol.ServerInfoResult{}, nil
		}
		out, err := info.ServerInfo(ctx)
		if err != nil {
			return nil, rpcError(err)
		}
		return out, nil
	case protocol.MethodResourcesRoots:
		var p protocol.ResourcesRootsParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(ResourceProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		roots, err := provider.Roots(ctx)
		if err != nil {
			return nil, rpcError(err)
		}
		return protocol.ResourcesRootsResult{Resources: roots}, nil
	case protocol.MethodResourcesChildren:
		var p protocol.ResourcesChildrenParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(ResourceProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		page, err := provider.Children(ctx, p.ID, p.Cursor, p.Filter, p.Limit)
		if err != nil {
			return nil, rpcError(err)
		}
		return page, nil
	case protocol.MethodResourcesDetail:
		var p protocol.ResourceDetailParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(ResourceProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		detail, err := provider.ResourceDetail(ctx, p.ID)
		if err != nil {
			return nil, rpcError(err)
		}
		return detail, nil
	case protocol.MethodResourcesAction:
		var p protocol.ResourceActionParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(ResourceActionProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		result, err := provider.RunResourceAction(ctx, p.ID, p.Action)
		if err != nil {
			return nil, rpcError(err)
		}
		return result, nil
	case protocol.MethodResourcesExport:
		var p protocol.ResourceExportParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(ResourceExportProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		page, err := provider.ExportResource(ctx, p.ResourceID, p.Cursor, p.Format)
		if err != nil {
			return nil, rpcError(err)
		}
		return page, nil
	case protocol.MethodRecordsPage:
		var p protocol.RecordsPageParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(RecordProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		page, err := provider.RecordPage(ctx, p.ResourceID, p.Cursor, p.Limit)
		if err != nil {
			return nil, rpcError(err)
		}
		return page, nil
	case protocol.MethodRecordsDetail:
		var p protocol.RecordsDetailParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(RecordProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		detail, err := provider.RecordDetail(ctx, p.ResourceID, p.RecordID)
		if err != nil {
			return nil, rpcError(err)
		}
		return detail, nil
	case protocol.MethodSessionStream:
		var p protocol.StreamParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		streamer, ok := sess.(Streamer)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		chunkRows := p.ChunkRows
		if chunkRows <= 0 {
			chunkRows = 500
		}
		chunkBytes := p.ChunkBytes
		if chunkBytes <= 0 {
			chunkBytes = 256 << 10
		}
		ctx, cancel := timeoutContext(ctx, p.TimeoutMS)
		defer cancel()
		requestID := int64(0)
		if msg.ID != nil {
			requestID = *msg.ID
		}
		var (
			columns   []string
			rows      [][]protocol.Value
			rowBytes  int
			colsSent  bool
			totalRows int64
		)
		flush := func() error {
			if len(rows) == 0 && colsSent {
				return nil
			}
			chunk := protocol.StreamChunk{RequestID: requestID, Rows: rows}
			if !colsSent {
				chunk.Columns = append([]string(nil), columns...)
				colsSent = true
			}
			if err := s.writeNotification(protocol.MethodStreamChunk, chunk); err != nil {
				return err
			}
			rows = nil
			rowBytes = 0
			return nil
		}
		err := streamer.Stream(ctx, p.SQL,
			func(cols []string) error {
				columns = append([]string(nil), cols...)
				return nil
			},
			func(row []any) error {
				encoded := protocol.EncodeRow(row)
				size := 0
				for _, v := range encoded {
					size += len(v.V) + len(v.T) + 16
				}
				if len(rows) > 0 && (len(rows) >= chunkRows || rowBytes+size > chunkBytes) {
					if err := flush(); err != nil {
						return err
					}
				}
				rows = append(rows, encoded)
				totalRows++
				rowBytes += size
				if len(rows) >= chunkRows || rowBytes >= chunkBytes {
					return flush()
				}
				return nil
			})
		if err != nil {
			return nil, rpcError(err)
		}
		if err := flush(); err != nil {
			return nil, rpcError(err)
		}
		return protocol.StreamResult{Rows: totalRows}, nil
	case protocol.MethodHealthGet:
		var p protocol.HealthParams
		if err := decode(msg.Params, &p); err != nil {
			return nil, err
		}
		sess, rpcErr := s.session(p.SessionID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		provider, ok := sess.(HealthProvider)
		if !ok {
			return nil, unsupported(msg.Method)
		}
		health, err := provider.Health(ctx)
		if err != nil {
			return nil, rpcError(err)
		}
		return health, nil
	}
	return nil, unsupported(msg.Method)
}

func (s *server) session(id string) (Session, *protocol.RPCError) {
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	sess := s.sessions[id]
	if sess == nil {
		return nil, &protocol.RPCError{Code: "session_closed", Message: id}
	}
	return sess, nil
}

func (s *server) closeAll() {
	s.sessMu.Lock()
	list := make([]Session, 0, len(s.sessions))
	for id, sess := range s.sessions {
		list = append(list, sess)
		delete(s.sessions, id)
	}
	s.sessMu.Unlock()
	s.txMu.Lock()
	for _, entry := range s.txs {
		_ = entry.tx.Rollback()
	}
	s.txs = map[string]*sdkTx{}
	s.txMu.Unlock()
	for _, sess := range list {
		_ = sess.Close()
	}
}

func (s *server) addTx(sessionID string, tx Tx) string {
	s.txMu.Lock()
	defer s.txMu.Unlock()
	s.nextTx++
	id := fmt.Sprintf("tx-%d", s.nextTx)
	if s.txs == nil {
		s.txs = map[string]*sdkTx{}
	}
	s.txs[id] = &sdkTx{sessionID: sessionID, tx: tx}
	return id
}

func (s *server) tx(sessionID, id string) (*sdkTx, *protocol.RPCError) {
	s.txMu.Lock()
	defer s.txMu.Unlock()
	entry := s.txs[id]
	if entry == nil || entry.sessionID != sessionID {
		return nil, &protocol.RPCError{Code: "tx_not_found", Message: id}
	}
	return entry, nil
}

func (s *server) removeTx(id string) {
	s.txMu.Lock()
	delete(s.txs, id)
	s.txMu.Unlock()
}

func (s *server) rollbackTxsFor(sessionID string) {
	s.txMu.Lock()
	var list []Tx
	for id, entry := range s.txs {
		if entry.sessionID == sessionID {
			list = append(list, entry.tx)
			delete(s.txs, id)
		}
	}
	s.txMu.Unlock()
	for _, tx := range list {
		_ = tx.Rollback()
	}
}

func timeoutContext(ctx context.Context, ms int64) (context.Context, context.CancelFunc) {
	if ms <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
}

func (s *server) writeNotification(method string, params any) error {
	note, err := protocol.NewNotification(method, params)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enc.Encode(note)
}

func (s *server) write(id int64, result any, rpcErr *protocol.RPCError) {
	resp := protocol.Response{Version: protocol.Version, ID: id, Error: rpcErr}
	if rpcErr == nil {
		raw, err := json.Marshal(result)
		if err != nil {
			resp.Error = &protocol.RPCError{Code: "plugin_protocol", Message: err.Error()}
		} else {
			resp.Result = raw
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.enc.Encode(resp)
}

func decode(raw []byte, out any) *protocol.RPCError {
	if err := json.Unmarshal(raw, out); err != nil {
		return &protocol.RPCError{Code: "params_format", Message: err.Error()}
	}
	return nil
}

func rpcError(err error) *protocol.RPCError {
	if err == nil {
		return nil
	}
	var rpc *protocol.RPCError
	if errors.As(err, &rpc) {
		return rpc
	}
	return &protocol.RPCError{Code: "plugin_error", Message: err.Error()}
}

func unsupported(method string) *protocol.RPCError {
	return &protocol.RPCError{Code: protocol.CodeUnsupported, Message: method}
}
