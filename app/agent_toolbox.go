package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"db-g/ai"
	"db-g/engine"
)

const agentMetadataTTL = 60 * time.Second

// AgentToolbox 是一次原生 agent 运行的多数据源只读工具集。
// 连接在首次调用时懒打开只读会话，run 结束时统一关闭。
type AgentToolbox struct {
	Profiles  []ConnProfile
	DefaultID string
	History   *History
	Skills    *SkillSet
	// External 是可选的只读外部工具集（如 MCP client）；nil 时不影响内置工具。
	External ExternalToolExecutor
	// Open 可在测试中替换；nil 时按生产只读 profile 打开独立会话。
	Open func(context.Context, ConnProfile) (engine.Session, error)

	mu       sync.Mutex
	sessions map[string]engine.Session
	openFn   func(context.Context, ConnProfile) (engine.Session, error)

	cacheMu sync.Mutex
	cache   map[string]agentCacheEntry
}

type agentCacheEntry struct {
	value   string
	expires time.Time
}

// ExternalToolExecutor 是内置只读工具之外的外部工具集（当前用于 MCP client）。
type ExternalToolExecutor interface {
	Specs() []ai.ToolSpec
	Handles(name string) bool
	Execute(ctx context.Context, call ai.ToolCall) (string, error)
	Close()
}

// NewAgentToolbox 创建多数据源只读工具集；DefaultID 是未显式指定连接时的默认项。
func NewAgentToolbox(profiles []ConnProfile, defaultID string, history *History) *AgentToolbox {
	open := func(ctx context.Context, p ConnProfile) (engine.Session, error) {
		s, err := engine.Open(EngineProfile(p, true))
		if err != nil {
			return nil, err
		}
		openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := s.Open(openCtx); err != nil {
			_ = s.Close()
			return nil, err
		}
		return s, nil
	}
	return &AgentToolbox{
		Profiles: profiles, DefaultID: defaultID, History: history,
		sessions: map[string]engine.Session{}, openFn: open,
		cache: map[string]agentCacheEntry{},
	}
}

// Specs 返回带可选 connection 参数的多数据源工具定义。
func (t *AgentToolbox) Specs() []ai.ToolSpec {
	specs := AgentToolSpecsWithSkills(t.Skills)
	if t != nil && t.External != nil {
		specs = append(specs, t.External.Specs()...)
	}
	return specs
}

// Execute 按 connection 名称选择数据源；未指定时使用当前连接。
func (t *AgentToolbox) Execute(ctx context.Context, call ai.ToolCall) (string, error) {
	if t == nil {
		return "", errors.New("no tool context")
	}
	if t.External != nil && t.External.Handles(call.Name) {
		return t.External.Execute(ctx, call)
	}
	switch call.Name {
	case "list_connections":
		return marshalToolOutput(t.connectionsOutput())
	case "load_skill":
		if t.Skills == nil {
			return "", errors.New("no skills are available")
		}
		return t.Skills.Load(skillArgument(call.Arguments))
	case "fetch_more":
		var args struct {
			Connection string `json:"connection"`
			Cursor     string `json:"cursor"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		cursor, err := DecodeQueryCursor(args.Cursor)
		if err != nil {
			return "", err
		}
		name := strings.TrimSpace(args.Connection)
		if name == "" {
			name = cursor.Connection
		}
		prof, err := t.resolve(name)
		if err != nil {
			return "", err
		}
		sess, err := t.session(ctx, prof)
		if err != nil {
			return "", err
		}
		child := &ReadOnlyToolbox{
			Session: sess, ConnID: prof.ID, ConnName: prof.Name, ConnKind: prof.Kind,
			History: t.History, Skills: t.Skills, MaskColumns: prof.AIMaskColumns,
		}
		return child.Execute(ctx, call)
	}
	prof, err := t.resolve(connectionArgument(call.Arguments))
	if err != nil {
		return "", err
	}
	cacheKey := ""
	if ToolCacheable(call.Name) {
		cacheKey = prof.ID + "\x00" + call.Name + "\x00" + call.Arguments
		if value, ok := t.cacheGet(cacheKey); ok {
			t.auditToolCall(prof, call, toolAuditSQL(call), 0, 0, nil)
			return value, nil
		}
	}
	sess, err := t.session(ctx, prof)
	if err != nil {
		t.auditToolCall(prof, call, toolAuditSQL(call), 0, 0, err)
		return "", err
	}
	child := &ReadOnlyToolbox{
		Session: sess, ConnID: prof.ID, ConnName: prof.Name, ConnKind: prof.Kind,
		History: t.History, Skills: t.Skills, MaskColumns: prof.AIMaskColumns,
	}
	start := time.Now()
	value, err := child.Execute(ctx, call)
	if ToolCacheable(call.Name) {
		t.auditToolCall(prof, call, toolAuditSQL(call), time.Since(start), 0, err)
	}
	if err == nil && cacheKey != "" {
		t.cachePut(cacheKey, value)
	}
	return value, err
}

// ToolConcurrency 允许 agent 在同一轮并行执行多个只读工具；驱动会话自身串行化同连接语句。
func (t *AgentToolbox) ToolConcurrency() int {
	return 4
}

// AuditTool 记录参数校验失败或用户拒绝的调用；真正执行的查询由 ReadOnlyToolbox 写，
// 元数据由 Execute 写。
func (t *AgentToolbox) AuditTool(_ context.Context, audit ToolAudit) {
	if t == nil || t.History == nil {
		return
	}
	if t.External != nil && t.External.Handles(audit.Call.Name) {
		return
	}
	if audit.Call.Name == "list_connections" || audit.Call.Name == "load_skill" {
		return
	}
	prof, err := t.resolveForAudit(audit.Call)
	if err != nil || prof.ID == "" {
		return
	}
	err = audit.Err
	if err == nil && audit.Reason != "" {
		err = errors.New(audit.Reason)
	}
	t.auditToolCall(prof, audit.Call, toolAuditSQL(audit.Call), audit.Duration, 0, err)
}

func (t *AgentToolbox) auditToolCall(prof ConnProfile, call ai.ToolCall, sql string, dur time.Duration, rows int, err error) {
	if t == nil || t.History == nil || prof.ID == "" {
		return
	}
	entry := HistoryEntry{
		ConnID: prof.ID, ConnName: prof.Name, SQL: sql, DurMS: dur.Milliseconds(),
		OK: err == nil, Rows: rows, Source: "ai", Tool: call.Name,
	}
	if err != nil {
		entry.Err = RedactDSN(err.Error())
		LogWarn("ai", "tool failed", "tool", call.Name, "conn", prof.Name, "dur_ms", entry.DurMS, "err", entry.Err)
	} else {
		LogInfo("ai", "tool ok", "tool", call.Name, "conn", prof.Name, "dur_ms", entry.DurMS)
	}
	if herr := t.History.Add(entry); herr != nil {
		LogWarn("ai", "tool history write failed", "tool", call.Name, "err", herr.Error())
	}
}

func (t *AgentToolbox) resolveForAudit(call ai.ToolCall) (ConnProfile, error) {
	name := connectionArgument(call.Arguments)
	if call.Name == "fetch_more" {
		var args struct {
			Connection string `json:"connection"`
			Cursor     string `json:"cursor"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(call.Arguments)), &args) == nil {
			if args.Connection != "" {
				name = args.Connection
			} else if cursor, err := DecodeQueryCursor(args.Cursor); err == nil {
				name = cursor.Connection
			}
		}
	}
	return t.resolve(name)
}

func toolAuditSQL(call ai.ToolCall) string {
	args := strings.Join(strings.Fields(call.Arguments), " ")
	switch call.Name {
	case "run_query", "explain_query":
		var parsed struct {
			SQL string `json:"sql"`
		}
		if json.Unmarshal([]byte(call.Arguments), &parsed) == nil {
			if sql := strings.TrimSpace(parsed.SQL); sql != "" {
				return aiToolClipN(sql, 2000)
			}
		}
	case "fetch_more":
		var parsed struct {
			Cursor string `json:"cursor"`
		}
		if json.Unmarshal([]byte(call.Arguments), &parsed) == nil {
			if cursor, err := DecodeQueryCursor(parsed.Cursor); err == nil {
				if sql := strings.TrimSpace(cursor.SQL); sql != "" {
					return aiToolClipN(sql, 2000)
				}
			}
		}
	}
	if args == "" {
		return call.Name
	}
	return aiToolClipN(call.Name+" "+args, 2000)
}

// Close 关闭本次 agent 打开的全部只读会话。
func (t *AgentToolbox) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	sessions := t.sessions
	t.sessions = map[string]engine.Session{}
	t.mu.Unlock()
	for _, s := range sessions {
		_ = s.Close()
	}
	if t.External != nil {
		t.External.Close()
		t.External = nil
	}
	t.cacheMu.Lock()
	t.cache = map[string]agentCacheEntry{}
	t.cacheMu.Unlock()
}

func (t *AgentToolbox) cacheGet(key string) (string, bool) {
	if t == nil || key == "" {
		return "", false
	}
	t.cacheMu.Lock()
	defer t.cacheMu.Unlock()
	entry, ok := t.cache[key]
	if !ok {
		return "", false
	}
	if !entry.expires.After(time.Now()) {
		delete(t.cache, key)
		return "", false
	}
	return entry.value, true
}

func (t *AgentToolbox) cachePut(key, value string) {
	if t == nil || key == "" {
		return
	}
	t.cacheMu.Lock()
	defer t.cacheMu.Unlock()
	if t.cache == nil {
		t.cache = map[string]agentCacheEntry{}
	}
	now := time.Now()
	for k, entry := range t.cache {
		if !entry.expires.After(now) {
			delete(t.cache, k)
		}
	}
	if len(t.cache) >= 256 {
		for k := range t.cache {
			delete(t.cache, k)
			break
		}
	}
	t.cache[key] = agentCacheEntry{value: value, expires: now.Add(agentMetadataTTL)}
}

func (t *AgentToolbox) connectionsOutput() ListConnectionsOutput {
	out := ListConnectionsOutput{Connections: []ConnectionInfo{}}
	for _, p := range t.Profiles {
		info := ConnectionInfo{Name: p.Name, Kind: p.Kind}
		for _, tag := range p.Tags {
			info.Tags = append(info.Tags, tag.Label)
		}
		out.Connections = append(out.Connections, info)
	}
	return out
}

func (t *AgentToolbox) resolve(name string) (ConnProfile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		for _, p := range t.Profiles {
			if p.ID == t.DefaultID {
				return p, nil
			}
		}
		if len(t.Profiles) == 1 {
			return t.Profiles[0], nil
		}
		return ConnProfile{}, errors.New("connection is required; call list_connections first")
	}
	var found *ConnProfile
	for i := range t.Profiles {
		if strings.EqualFold(t.Profiles[i].Name, name) {
			if found != nil {
				return ConnProfile{}, fmt.Errorf("connection name %q is ambiguous; rename the datasource", name)
			}
			found = &t.Profiles[i]
		}
	}
	if found == nil {
		return ConnProfile{}, fmt.Errorf("datasource %q is not available to the agent", name)
	}
	return *found, nil
}

func (t *AgentToolbox) session(ctx context.Context, p ConnProfile) (engine.Session, error) {
	t.mu.Lock()
	if s := t.sessions[p.ID]; s != nil {
		t.mu.Unlock()
		return s, nil
	}
	// 释放 map 锁再打开会话；打开完成后重新检查，避免审批/重试并发时重复建连。
	open := t.Open
	if open == nil {
		open = t.openFn
	}
	t.mu.Unlock()
	if open == nil {
		return nil, errors.New("no session opener")
	}
	sess, err := open(ctx, p)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	if existing := t.sessions[p.ID]; existing != nil {
		t.mu.Unlock()
		_ = sess.Close()
		return existing, nil
	}
	t.sessions[p.ID] = sess
	t.mu.Unlock()
	return sess, nil
}

func connectionArgument(raw string) string {
	var args struct {
		Connection string `json:"connection"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(raw)), &args)
	return args.Connection
}

func skillArgument(raw string) string {
	var args struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(raw)), &args)
	return args.Name
}

// AgentToolSpecsWithSkills 是带可选 connection 参数的工具定义。
func AgentToolSpecsWithSkills(skills *SkillSet) []ai.ToolSpec {
	return ToolSpecs(true, skills)
}
