package app

import "db-g/engine"

// EngineProfile 把连接档案翻成引擎 Profile。readOnly 为 true 时驱动会在
// 打开会话时施加只读限制；GUI、测试与 MCP 共用这一处转换，避免各自拼字段。
func EngineProfile(p ConnProfile, readOnly bool) engine.Profile {
	return engine.Profile{
		Kind: p.Kind, Name: p.Name, DSN: p.Path,
		Host: p.Host, Port: p.Port, User: p.User, Password: p.Password, Database: p.Database,
		Protocol: p.Protocol, Params: p.Params,
		TLS: p.TLS, TLSCA: p.TLSCA, TLSInsecure: p.TLSInsecure,
		ReadOnly: readOnly,
	}
}
