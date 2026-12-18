package app

import (
	"strings"

	"db-g/engine"
)

// EngineProfile 把连接档案翻成引擎 Profile。readOnly 为 true 时驱动会在
// 打开会话时施加只读限制；GUI、测试与 MCP 共用这一处转换，避免各自拼字段。
// SupportsReadOnly 报告数据源能否在会话级施加只读限制。
// 插件与 rqlite 目前没有等价的会话只读实现，不能被 AI/MCP 当作只读源。
func SupportsReadOnly(p ConnProfile) bool {
	if p.Kind == "sqlite" {
		path := strings.TrimSpace(p.Path)
		if path == "" || path == ":memory:" {
			// 独立只读会话无法共享内存库；退回普通聊天，避免看到空库。
			return false
		}
	}
	if engine.ExternalRegistered(p.Kind) {
		return false
	}
	meta, ok := engine.Meta(p.Kind)
	if !ok || meta.Console != engine.SyntaxSQL {
		return false
	}
	switch p.Kind {
	case "sqlite", "mysql", "mariadb", "tidb", "postgres", "timescaledb", "neon", "supabase", "clickhouse":
		return true
	}
	return false
}

func EngineProfile(p ConnProfile, readOnly bool) engine.Profile {
	return engine.Profile{
		Kind: p.Kind, Name: p.Name, DSN: p.Path,
		Host: p.Host, Port: p.Port, User: p.User, Password: p.Password, Database: p.Database,
		Protocol: p.Protocol, Params: p.Params,
		TLS: p.TLS, TLSCA: p.TLSCA, TLSInsecure: p.TLSInsecure,
		ReadOnly: readOnly, Options: MergeConnOptions(p),
	}
}

// MergeConnOptions 把非秘密字段与秘密字段合并为插件可用的 Options。
func MergeConnOptions(p ConnProfile) map[string]string {
	if len(p.Options) == 0 && len(p.Secrets) == 0 {
		return nil
	}
	out := make(map[string]string, len(p.Options)+len(p.Secrets))
	for k, v := range p.Options {
		out[k] = v
	}
	for k, v := range p.Secrets {
		out[k] = v
	}
	return out
}
