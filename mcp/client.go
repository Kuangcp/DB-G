package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
)

const (
	mcpClientConnectTimeout = 8 * time.Second
	mcpClientCallTimeout    = 30 * time.Second
	mcpClientMaxText        = 32 << 10
)

// ClientSet 是一次 agent 调查使用的外部只读 MCP 工具集；进程按需启动，调查结束关闭。
type ClientSet struct {
	sessions []*clientSession
	tools    []app.ToolSpec
	byName   map[string]clientTool
}

type clientSession struct {
	name    string
	session *mcpgo.ClientSession
	mu      sync.Mutex
}

type clientTool struct {
	session *clientSession
	name    string
}

// NewClientSet 连接显式配置的 stdio MCP server；失败只记 warning，不影响内置工具。
func NewClientSet(ctx context.Context, servers []app.MCPClientServer) *ClientSet {
	return newClientSet(ctx, servers, connectCommandClient)
}

func newClientSet(ctx context.Context, servers []app.MCPClientServer, connect func(context.Context, app.MCPClientServer) (*mcpgo.ClientSession, error)) *ClientSet {
	if len(servers) == 0 {
		return nil
	}
	set := &ClientSet{byName: map[string]clientTool{}}
	usedNames := map[string]bool{}
	for _, cfg := range servers {
		session, err := connect(ctx, cfg)
		if err != nil {
			app.LogWarn("mcp", "client connect failed", "server", cfg.Name, "err", app.RedactDSN(err.Error()))
			continue
		}
		listCtx, cancel := context.WithTimeout(ctx, mcpClientConnectTimeout)
		tools, err := session.ListTools(listCtx, nil)
		cancel()
		if err != nil {
			_ = session.Close()
			app.LogWarn("mcp", "client list tools failed", "server", cfg.Name, "err", app.RedactDSN(err.Error()))
			continue
		}
		cs := &clientSession{name: cfg.Name, session: session}
		added := 0
		for _, tool := range tools.Tools {
			if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
				continue
			}
			if len(cfg.AllowTools) > 0 && !containsName(cfg.AllowTools, tool.Name) {
				continue
			}
			specName := mcpClientToolName(cfg.Name, tool.Name, usedNames)
			description := strings.TrimSpace(tool.Description)
			if description == "" {
				description = tool.Name
			}
			schema := json.RawMessage(`{"type":"object","properties":{}}`)
			if tool.InputSchema != nil {
				if data, err := json.Marshal(tool.InputSchema); err == nil {
					schema = data
				}
			}
			set.tools = append(set.tools, app.ToolSpec{
				Name: specName, Description: "MCP " + cfg.Name + ": " + description, Parameters: schema,
			})
			set.byName[specName] = clientTool{session: cs, name: tool.Name}
			added++
		}
		if added == 0 {
			_ = session.Close()
			continue
		}
		set.sessions = append(set.sessions, cs)
		app.LogInfo("mcp", "client connected", "server", cfg.Name, "tools", added)
	}
	if len(set.tools) == 0 {
		set.Close()
		return nil
	}
	return set
}

func connectCommandClient(ctx context.Context, cfg app.MCPClientServer) (*mcpgo.ClientSession, error) {
	connectCtx, cancel := context.WithTimeout(ctx, mcpClientConnectTimeout)
	defer cancel()
	cmd := exec.Command(cfg.Command, cfg.Args...)
	client := mcpgo.NewClient(&mcpgo.Implementation{Name: "db-g", Version: app.Version()}, nil)
	return client.Connect(connectCtx, &mcpgo.CommandTransport{
		Command:           cmd,
		TerminateDuration: 2 * time.Second,
	}, nil)
}

func (s *ClientSet) Specs() []app.ToolSpec {
	if s == nil {
		return nil
	}
	return append([]app.ToolSpec(nil), s.tools...)
}

func (s *ClientSet) Handles(name string) bool {
	if s == nil {
		return false
	}
	_, ok := s.byName[name]
	return ok
}

func (s *ClientSet) Execute(ctx context.Context, call app.ToolCall) (string, error) {
	if s == nil {
		return "", errors.New("MCP client is not available")
	}
	tool, ok := s.byName[call.Name]
	if !ok {
		return "", fmt.Errorf("unknown MCP tool %q", call.Name)
	}
	raw := strings.TrimSpace(call.Arguments)
	var args any
	if raw == "" || raw == "null" {
		args = map[string]any{}
	} else if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return "", &app.ToolInputError{Err: err}
	}
	tool.session.mu.Lock()
	defer tool.session.mu.Unlock()
	qctx, cancel := context.WithTimeout(ctx, mcpClientCallTimeout)
	defer cancel()
	start := time.Now()
	res, err := tool.session.session.CallTool(qctx, &mcpgo.CallToolParams{Name: tool.name, Arguments: args})
	dur := time.Since(start)
	if err != nil {
		app.LogWarn("mcp", "client tool failed", "server", tool.session.name, "tool", tool.name, "dur_ms", dur.Milliseconds(), "err", app.RedactDSN(err.Error()))
		return "", err
	}
	text := mcpClientResultText(res)
	if res != nil && res.IsError {
		if text == "" {
			text = "MCP tool returned an error"
		}
		app.LogWarn("mcp", "client tool failed", "server", tool.session.name, "tool", tool.name, "dur_ms", dur.Milliseconds(), "err", app.RedactDSN(text))
		return "", errors.New(text)
	}
	app.LogInfo("mcp", "client tool ok", "server", tool.session.name, "tool", tool.name, "dur_ms", dur.Milliseconds())
	return text, nil
}

func (s *ClientSet) Close() {
	if s == nil {
		return
	}
	for _, cs := range s.sessions {
		if cs != nil && cs.session != nil {
			_ = cs.session.Close()
		}
	}
	s.sessions = nil
	s.tools = nil
	s.byName = nil
}

func mcpClientResultText(res *mcpgo.CallToolResult) string {
	if res == nil {
		return ""
	}
	if res.StructuredContent != nil {
		if data, err := json.Marshal(res.StructuredContent); err == nil {
			return mcpClientClip(string(data))
		}
	}
	parts := make([]string, 0, len(res.Content))
	for _, content := range res.Content {
		switch v := content.(type) {
		case *mcpgo.TextContent:
			parts = append(parts, v.Text)
		default:
			if data, err := json.Marshal(content); err == nil {
				parts = append(parts, string(data))
			}
		}
	}
	return mcpClientClip(strings.Join(parts, "\n"))
}

func mcpClientClip(text string) string {
	if len(text) <= mcpClientMaxText {
		return text
	}
	cut := mcpClientMaxText
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}

func mcpClientToolName(server, tool string, used map[string]bool) string {
	base := "mcp_" + mcpClientNamePart(server) + "_" + mcpClientNamePart(tool)
	if len(base) > 64 {
		base = base[:64]
	}
	name := base
	for i := 2; used[name]; i++ {
		suffix := fmt.Sprintf("_%d", i)
		prefix := base
		if len(prefix)+len(suffix) > 64 {
			prefix = prefix[:64-len(suffix)]
		}
		name = prefix + suffix
	}
	used[name] = true
	return name
}

func mcpClientNamePart(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	part := strings.Trim(b.String(), "_")
	if part == "" {
		return "tool"
	}
	return part
}

func containsName(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}
