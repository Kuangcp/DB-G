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

// Session 是插件会话的必选部分。
type Session interface {
	Close() error
}

// Runner 实现查询执行（console=sql/document/commands）。
type Runner interface {
	Run(ctx context.Context, params protocol.RunParams) (*protocol.QueryResult, error)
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

// Serve 在 stdin/stdout 上运行插件，直到 stdin 关闭或收到 shutdown。
func Serve(h Handler) error {
	return serve(os.Stdin, os.Stdout, h)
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
}

func serve(r io.Reader, w io.Writer, h Handler) error {
	s := &server{h: h, enc: json.NewEncoder(w), sessions: map[string]Session{}, cancels: map[int64]context.CancelFunc{}}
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
	for _, sess := range list {
		_ = sess.Close()
	}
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
