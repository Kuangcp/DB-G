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
	return AgentToolSpecsWithSkills(t.Skills)
}

// Execute 按 connection 名称选择数据源；未指定时使用当前连接。
func (t *AgentToolbox) Execute(ctx context.Context, call ai.ToolCall) (string, error) {
	if t == nil {
		return "", errors.New("no tool context")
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
			History: t.History, Skills: t.Skills,
		}
		return child.Execute(ctx, call)
	}
	prof, err := t.resolve(connectionArgument(call.Arguments))
	if err != nil {
		return "", err
	}
	cacheKey := ""
	if agentMetadataTool(call.Name) {
		cacheKey = prof.ID + "\x00" + call.Name + "\x00" + call.Arguments
		if value, ok := t.cacheGet(cacheKey); ok {
			return value, nil
		}
	}
	sess, err := t.session(ctx, prof)
	if err != nil {
		return "", err
	}
	child := &ReadOnlyToolbox{
		Session: sess, ConnID: prof.ID, ConnName: prof.Name, ConnKind: prof.Kind,
		History: t.History, Skills: t.Skills,
	}
	value, err := child.Execute(ctx, call)
	if err == nil && cacheKey != "" {
		t.cachePut(cacheKey, value)
	}
	return value, err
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
	t.cacheMu.Lock()
	t.cache = map[string]agentCacheEntry{}
	t.cacheMu.Unlock()
}

func agentMetadataTool(name string) bool {
	switch name {
	case "list_schemas", "list_tables", "search_objects", "describe_table", "table_ddl", "table_stats":
		return true
	}
	return false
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
	specs := []ai.ToolSpec{
		{Name: "list_connections", Description: "List datasources available to this agent; use the name as the connection argument.", Parameters: agentToolSchemas["list_connections"]},
		{Name: "list_schemas", Description: "List schemas/databases in a datasource. Omit connection for the current one.", Parameters: agentToolSchemas["list_schemas"]},
		{Name: "list_tables", Description: "List tables and views; nextOffset pages results.", Parameters: agentToolSchemas["list_tables"]},
		{Name: "search_objects", Description: "Search table/view names and comments; nextOffset pages results.", Parameters: agentToolSchemas["search_objects"]},
		{Name: "describe_table", Description: "Describe columns, primary key, foreign keys, and indexes.", Parameters: agentToolSchemas["describe_table"]},
		{Name: "table_ddl", Description: "Return the CREATE statement for a table or view (truncated to 8 KiB).", Parameters: agentToolSchemas["table_ddl"]},
		{Name: "table_stats", Description: "Return estimated row/column/byte statistics for a table when supported.", Parameters: agentToolSchemas["table_stats"]},
		{Name: "run_query", Description: "Run one read-only SQL statement. offset pages SELECT/WITH/VALUES/TABLE queries.", Parameters: agentToolSchemas["run_query"]},
		{Name: "fetch_more", Description: "Read the next page using the nextCursor from a prior run_query/fetch_more result.", Parameters: agentToolSchemas["fetch_more"]},
		{Name: "explain_query", Description: "Run the datasource EXPLAIN for one read-only SQL statement.", Parameters: agentToolSchemas["explain_query"]},
	}
	if skills != nil && skills.ModelCount() > 0 {
		specs = append(specs, ai.ToolSpec{
			Name: "load_skill", Description: "Load the full instructions for an available skill by name.",
			Parameters: aiToolSchemas["load_skill"],
		})
	}
	return specs
}

var agentToolSchemas = map[string]json.RawMessage{
	"list_connections": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
	"list_schemas":     json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"}}}`),
	"list_tables":      json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"pattern":{"type":"string"},"limit":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}}}`),
	"search_objects":   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}},"required":["query"]}`),
	"describe_table":   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
	"table_ddl":        json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"table":{"type":"string"},"kind":{"type":"string","enum":["table","view","materialized-view"]}},"required":["table"]}`),
	"table_stats":      json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
	"run_query":        json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"sql":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200},"offset":{"type":"integer","minimum":0}},"required":["sql"]}`),
	"fetch_more":       json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"cursor":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200}},"required":["cursor"]}`),
	"explain_query":    json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"sql":{"type":"string"}},"required":["sql"]}`),
}
