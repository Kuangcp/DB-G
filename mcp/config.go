package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"db-g/app"
	"db-g/engine"
)

// Config 是 MCP server 的运行时配置；Token 只留在内存。
type Config struct {
	Enabled bool
	Port    int
	Allow   []string
	Token   string
}

// NormalizeConfig 修正端口、允许列表与令牌空白。
func NormalizeConfig(c Config) Config {
	if c.Port < 0 || c.Port > 65535 {
		c.Port = app.DefaultMCPPort
	}
	// Port 0 is kept for tests: net.Listen assigns an ephemeral port.
	seen := make(map[string]bool, len(c.Allow))
	out := make([]string, 0, len(c.Allow))
	for _, id := range c.Allow {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	c.Allow = out
	c.Token = strings.TrimSpace(c.Token)
	return c
}

// Eligible 报告一个连接是否能在 P0 的只读 MCP 里暴露。
//
// 插件 kind 暂时排除：宿主还没有把 ReadOnly 传过协议，不能承诺会话只读。
func Eligible(p app.ConnProfile) bool {
	if engine.ExternalRegistered(p.Kind) {
		return false
	}
	meta, ok := engine.Meta(p.Kind)
	if !ok || meta.Console != engine.SyntaxSQL {
		return false
	}
	switch p.Kind {
	case "sqlite", "mysql", "mariadb", "tidb", "postgres", "timescaledb", "neon", "supabase", "clickhouse":
		// These drivers enforce engine.Profile.ReadOnly at session level.
		return true
	}
	// rqlite/插件 currently only have the SQL classifier; keep them out of MCP
	// until their session can be made read-only too.
	return false
}

// ClientConfig 返回可直接粘贴到支持 Streamable HTTP 的 MCP 客户端的 JSON。
func ClientConfig(port int, token string) (string, error) {
	if port <= 0 {
		port = app.DefaultMCPPort
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"db-g": map[string]any{
				"type": "http",
				"url":  fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
				"headers": map[string]string{
					"Authorization": "Bearer " + token,
				},
			},
		},
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}
