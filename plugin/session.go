package plugin

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"db-g/engine"
	"db-g/plugin/protocol"
)

// Session 是一个插件内会话的宿主侧代理，实现 engine.Session。
//
// 目录/计划/流式/资源等可选接口由 Manager 按 manifest caps 构造的包装器提供；
// 未声明的能力不会出现在包装链里，避免类型断言误判。
type Session struct {
	manager  *Manager
	manifest Manifest
	profile  engine.Profile
	caps     engine.Capabilities

	mu   sync.Mutex
	proc *process
	id   string
	open bool
}

// Open 启动/复用插件进程并打开会话。
func (s *Session) Open(ctx context.Context) error {
	s.mu.Lock()
	if s.open {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	proc, err := s.manager.acquire(ctx, s.manifest)
	if err != nil {
		return err
	}
	id := fmt.Sprintf("%s-%d", s.manifest.ID, s.manager.nextSession.Add(1))
	if err := proc.call(ctx, protocol.MethodSessionOpen, protocol.OpenParams{
		SessionID: id,
		Profile:   wireProfile(s.profile),
	}, nil); err != nil {
		s.manager.release(s.manifest)
		return mapRPCError(err)
	}
	s.mu.Lock()
	s.proc = proc
	s.id = id
	s.open = true
	s.mu.Unlock()
	return nil
}

// Close 关闭会话；即使 RPC 失败也会释放进程引用。
func (s *Session) Close() error {
	s.mu.Lock()
	if !s.open {
		s.mu.Unlock()
		return nil
	}
	proc, id := s.proc, s.id
	s.open = false
	s.proc = nil
	s.mu.Unlock()

	var err error
	if proc != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err = proc.call(ctx, protocol.MethodSessionClose, protocol.SessionParams{SessionID: id}, nil)
		cancel()
	}
	s.manager.release(s.manifest)
	return mapRPCError(err)
}

// RunStatement 在插件中执行一条语句。
func (s *Session) RunStatement(ctx context.Context, sql string) (*engine.QueryResult, error) {
	s.mu.Lock()
	proc, id, open := s.proc, s.id, s.open
	s.mu.Unlock()
	if !open || proc == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	var wire protocol.QueryResult
	err := proc.call(ctx, protocol.MethodSessionRun, protocol.RunParams{
		SessionID:   id,
		SQL:         sql,
		PageSize:    engine.PageSize(ctx),
		BudgetBytes: engine.ResultBudget(ctx),
		TimeoutMS:   timeoutMS(ctx),
	}, &wire)
	if err != nil {
		return nil, mapRPCError(err)
	}
	return resultFromWire(wire)
}

// Caps 返回 manifest 声明的能力位。
func (s *Session) Caps() engine.Capabilities { return s.caps }

func wireProfile(p engine.Profile) protocol.Profile {
	return protocol.Profile{
		Kind: p.Kind, Name: p.Name, DSN: p.DSN,
		Host: p.Host, Port: p.Port, User: p.User, Password: p.Password,
		Database: p.Database, Protocol: p.Protocol, Params: p.Params,
		TLS: p.TLS, TLSCA: p.TLSCA, TLSInsecure: p.TLSInsecure,
		Options: p.Options,
	}
}

func timeoutMS(ctx context.Context) int64 {
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0
	}
	ms := time.Until(deadline).Milliseconds()
	if ms <= 0 {
		return 1
	}
	return ms
}

func resultFromWire(w protocol.QueryResult) (*engine.QueryResult, error) {
	out := &engine.QueryResult{
		Columns:       append([]string(nil), w.Columns...),
		ColumnTypes:   append([]string(nil), w.ColumnTypes...),
		Truncated:     w.Truncated,
		IsQuery:       w.IsQuery,
		Affected:      w.Affected,
		ExecDuration:  time.Duration(w.ExecDurationMS) * time.Millisecond,
		FetchDuration: time.Duration(w.FetchDurationMS) * time.Millisecond,
		HasMore:       w.HasMore,
	}
	if len(w.Rows) > 0 {
		out.Rows = make([][]any, len(w.Rows))
		for i, row := range w.Rows {
			decoded, err := protocol.DecodeRow(row)
			if err != nil {
				return nil, err
			}
			out.Rows[i] = decoded
		}
	}
	return out, nil
}

// mapRPCError 把插件返回的稳定错误码映射成可本地化的 engine.UserError；
// 未知错误保留原始文本，避免丢失数据库诊断。
func mapRPCError(err error) error {
	if err == nil {
		return nil
	}
	var rpc *protocol.RPCError
	if !errors.As(err, &rpc) {
		return err
	}
	switch rpc.Code {
	case string(engine.ErrSessionClosed):
		return engine.NewUserError(engine.ErrSessionClosed, rpc.Message)
	case string(engine.ErrParamsFormat):
		return engine.NewUserError(engine.ErrParamsFormat, rpc.Message)
	case string(engine.ErrDDLNotFound):
		return engine.NewUserError(engine.ErrDDLNotFound, rpc.Message)
	case string(engine.ErrAnalyzeUnsupported):
		return engine.NewUserError(engine.ErrAnalyzeUnsupported, rpc.Message)
	case string(engine.ErrQueryGone):
		return engine.NewUserError(engine.ErrQueryGone, rpc.Message)
	case string(engine.ErrPluginCrashed):
		return engine.NewUserError(engine.ErrPluginCrashed, rpc.Message)
	case protocol.CodeResourceNotFound:
		return engine.NewUserError(engine.ErrResourceNotFound, rpc.Message)
	case protocol.CodeRecordNotFound:
		return engine.NewUserError(engine.ErrRecordNotFound, rpc.Message)
	case protocol.CodeStaleCursor:
		return engine.NewUserError(engine.ErrStaleCursor, rpc.Message)
	case protocol.CodeRecordTooLarge:
		return engine.NewUserError(engine.ErrRecordTooLarge, rpc.Message)
	case protocol.CodeUnsupported:
		return engine.NewUserError(engine.ErrUnsupportedCapability, rpc.Message)
	}
	return err
}
