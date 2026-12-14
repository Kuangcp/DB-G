package app

import (
	"path/filepath"
	"strings"

	"db-g/locales"
)

// DefaultAIBaseURL 是本地 Ollama 的 OpenAI-compatible 地址。
const DefaultAIBaseURL = "http://127.0.0.1:11434/v1"

// AIPrefs 是 AI 助手配置；APIKey 只在内存里明文，落盘走 Vault 加密。
type AIPrefs struct {
	BaseURL string `json:"baseURL"`
	Model   string `json:"model"`
	// APIKey 是运行时明文；不直接序列化。
	APIKey string `json:"-"`
	// APIKeyEnc 是落盘的 enc:v1:… 密文。
	APIKeyEnc       string `json:"apiKey,omitempty"`
	AllowHistory    bool   `json:"allowHistory"`
	AllowErrorLogs  bool   `json:"allowErrorLogs"`
	AllowSampleRows bool   `json:"allowSampleRows"`
	// AllowDDL 为 true 时发送当前 SQL 引用表的 DDL（默认关）。
	AllowDDL bool `json:"allowDDL"`
	// EnableTools 允许 AI 在回答前调用只读 DB 工具（默认关）。
	EnableTools bool `json:"enableTools,omitempty"`
	// AllowInstructions 发送 AGENTS.md/工作区说明（默认关）。
	AllowInstructions bool `json:"allowInstructions,omitempty"`
	// AllowSkills 允许 AI 扫描并使用 Skill（默认关）。
	AllowSkills bool `json:"allowSkills,omitempty"`
	// ProjectRoot 是显式绑定的项目根目录；空 = 不读取项目级 AGENTS.md。
	ProjectRoot string `json:"projectRoot,omitempty"`
	// AITitle 为 true 时用模型生成会话标题；默认用首条消息截取。
	AITitle bool `json:"aiTitle,omitempty"`
	// AgentApproval 要求在 Agent 执行查询/计划/统计前确认。
	AgentApproval bool `json:"agentApproval"`
	// Agent 预算；0 在读取时补默认值。
	AgentMaxRounds           int `json:"agentMaxRounds,omitempty"`
	AgentMaxToolCalls        int `json:"agentMaxToolCalls,omitempty"`
	AgentMaxTotalToolCalls   int `json:"agentMaxTotalToolCalls,omitempty"`
	AgentMaxToolResultTokens int `json:"agentMaxToolResultTokens,omitempty"`
	// 整次调查的硬上限；0 在读取时补默认值。
	AgentMaxRunSeconds   int `json:"agentMaxRunSeconds,omitempty"`
	AgentMaxTotalTokens  int `json:"agentMaxTotalTokens,omitempty"`
	AgentMaxOutputTokens int `json:"agentMaxOutputTokens,omitempty"`
	// AgentRestrictConnections 为 true 时，agent 只能看到 AgentAllowedConnections 里的数据源。
	AgentRestrictConnections bool     `json:"agentRestrictConnections,omitempty"`
	AgentAllowedConnections  []string `json:"agentAllowedConnections,omitempty"`
	// MCPClientServers 是显式配置的外部只读 MCP server（stdio）。
	MCPClientServers []MCPClientServer `json:"mcpClientServers,omitempty"`
	// ContextWindow 是模型上下文窗口（token）；0 = 使用 ai.DefaultContextWindow。
	ContextWindow int `json:"contextWindow,omitempty"`
	// 任务级模型：空串表示继承主 Model。
	CompletionModel string `json:"completionModel,omitempty"`
	FixModel        string `json:"fixModel,omitempty"`
	// 任务级生成参数；0 在读取时补默认值。
	ChatTemperature     float64 `json:"chatTemperature,omitempty"`
	ChatMaxTokens       int     `json:"chatMaxTokens,omitempty"`
	CompletionMaxTokens int     `json:"completionMaxTokens,omitempty"`
	FixMaxTokens        int     `json:"fixMaxTokens,omitempty"`
	RewriteMaxTokens    int     `json:"rewriteMaxTokens,omitempty"`
	// ReasoningEffort 透传给推理模型的 reasoning_effort；空串跟随服务端默认。
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	// PrefsVersion 记录生成参数默认值的版本，用于一次性升级旧默认值。
	PrefsVersion int `json:"prefsVersion,omitempty"`
}

// aiPrefsVersion 是任务生成参数的默认值版本。1 把旧的 1200 输出上限
// 提升到适合推理模型的值；更早的配置文件没有 prefsVersion。
const aiPrefsVersion = 1

// DefaultAIPrefs 返回默认配置：本地 Ollama，默认只发表结构、当前 SQL 与结果形状。
func DefaultAIPrefs() AIPrefs {
	return AIPrefs{
		BaseURL:                  DefaultAIBaseURL,
		ChatTemperature:          0.2,
		ChatMaxTokens:            4096,
		CompletionMaxTokens:      160,
		FixMaxTokens:             4096,
		RewriteMaxTokens:         1600,
		AgentApproval:            true,
		AgentMaxRounds:           6,
		AgentMaxToolCalls:        8,
		AgentMaxTotalToolCalls:   12,
		AgentMaxToolResultTokens: 6000,
		AgentMaxRunSeconds:       600,
		AgentMaxTotalTokens:      200000,
		AgentMaxOutputTokens:     32000,
	}
}

// NormalizeAIPrefs 给旧 ai.json 缺失的任务参数补默认值；只一次性升级
// 旧版 1200 输出上限，之后用户选择的值不再改动。
func NormalizeAIPrefs(p AIPrefs) AIPrefs {
	if p.ChatTemperature < 0.1 || p.ChatTemperature > 2 {
		p.ChatTemperature = 0.2
	}
	if p.ChatMaxTokens <= 0 {
		p.ChatMaxTokens = 4096
	}
	if p.CompletionMaxTokens <= 0 {
		p.CompletionMaxTokens = 160
	}
	if p.FixMaxTokens <= 0 {
		p.FixMaxTokens = 4096
	}
	if p.RewriteMaxTokens <= 0 {
		p.RewriteMaxTokens = 1600
	}
	// 推理模型会先把输出额度花在思考上；旧的 1200 默认值经常导致空回答。
	if p.PrefsVersion < aiPrefsVersion {
		if p.ChatMaxTokens == 1200 {
			p.ChatMaxTokens = 4096
		}
		if p.FixMaxTokens == 1200 {
			p.FixMaxTokens = 4096
		}
		p.PrefsVersion = aiPrefsVersion
	}
	switch p.ReasoningEffort {
	case "", "minimal", "low", "medium", "high", "max":
	default:
		p.ReasoningEffort = ""
	}
	if p.AgentMaxRounds <= 0 {
		p.AgentMaxRounds = 6
	} else if p.AgentMaxRounds > 12 {
		p.AgentMaxRounds = 12
	}
	if p.AgentMaxToolCalls <= 0 {
		p.AgentMaxToolCalls = 8
	} else if p.AgentMaxToolCalls > 16 {
		p.AgentMaxToolCalls = 16
	}
	if p.AgentMaxTotalToolCalls <= 0 {
		p.AgentMaxTotalToolCalls = 12
	} else if p.AgentMaxTotalToolCalls > 32 {
		p.AgentMaxTotalToolCalls = 32
	}
	if p.AgentMaxToolResultTokens <= 0 {
		p.AgentMaxToolResultTokens = 6000
	} else if p.AgentMaxToolResultTokens > 32000 {
		p.AgentMaxToolResultTokens = 32000
	}
	if p.AgentMaxRunSeconds <= 0 {
		p.AgentMaxRunSeconds = 600
	} else if p.AgentMaxRunSeconds > 3600 {
		p.AgentMaxRunSeconds = 3600
	}
	if p.AgentMaxTotalTokens <= 0 {
		p.AgentMaxTotalTokens = 200000
	} else if p.AgentMaxTotalTokens > 2000000 {
		p.AgentMaxTotalTokens = 2000000
	}
	if p.AgentMaxOutputTokens <= 0 {
		p.AgentMaxOutputTokens = 32000
	} else if p.AgentMaxOutputTokens > 200000 {
		p.AgentMaxOutputTokens = 200000
	}
	if p.AgentMaxOutputTokens > p.AgentMaxTotalTokens {
		p.AgentMaxOutputTokens = p.AgentMaxTotalTokens
	}
	p.AgentAllowedConnections = normalizeAIConnIDs(p.AgentAllowedConnections)
	p.MCPClientServers = NormalizeMCPClientServers(p.MCPClientServers)
	return p
}

// MCPClientServer 是显式配置的外部 MCP server；只接受 stdio command。
type MCPClientServer struct {
	Name       string   `json:"name"`
	Command    string   `json:"command"`
	Args       []string `json:"args,omitempty"`
	AllowTools []string `json:"allowTools,omitempty"`
}

// NormalizeMCPClientServers 去空白/重名，拒绝没有 name 或 command 的项，最多 8 个。
func NormalizeMCPClientServers(in []MCPClientServer) []MCPClientServer {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]MCPClientServer, 0, len(in))
	for _, server := range in {
		server.Name = strings.TrimSpace(server.Name)
		server.Command = strings.TrimSpace(server.Command)
		if server.Name == "" || server.Command == "" || seen[strings.ToLower(server.Name)] {
			continue
		}
		seen[strings.ToLower(server.Name)] = true
		args := make([]string, 0, len(server.Args))
		for _, arg := range server.Args {
			args = append(args, strings.TrimSpace(arg))
		}
		server.Args = args
		allow := make([]string, 0, len(server.AllowTools))
		allowSeen := map[string]bool{}
		for _, name := range server.AllowTools {
			name = strings.TrimSpace(name)
			if name == "" || allowSeen[name] {
				continue
			}
			allowSeen[name] = true
			allow = append(allow, name)
		}
		server.AllowTools = allow
		out = append(out, server)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func normalizeAIConnIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// DefaultAIPrefsPath 返回 ai.json 路径。
func DefaultAIPrefsPath() string {
	return filepath.Join(AppConfigDir(), "ai.json")
}

// LoadAIPrefs 读取配置；文件不存在返回默认值。第二个返回值是需要展示的警告。
func LoadAIPrefs(path string, vault *Vault) (AIPrefs, string) {
	prefs := DefaultAIPrefs()
	if strings.TrimSpace(path) == "" {
		return prefs, ""
	}
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		if !found {
			return prefs, locales.AppAIReadFailed(err.Error())
		}
		return DefaultAIPrefs(), locales.AppAICorrupt(err.Error())
	}
	if !found {
		return prefs, ""
	}
	prefs = NormalizeAIPrefs(prefs)
	if prefs.BaseURL == "" {
		prefs.BaseURL = DefaultAIBaseURL
	}
	if prefs.APIKeyEnc != "" {
		key, err := vault.Decrypt(prefs.APIKeyEnc)
		if err != nil {
			return prefs, locales.AppAIKeyDecryptFailed(err.Error())
		}
		prefs.APIKey = key
	}
	return prefs, ""
}

// SaveAIPrefs 保存配置；API Key 用 Vault 加密后写盘。
func SaveAIPrefs(path string, vault *Vault, prefs AIPrefs) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	prefs = NormalizeAIPrefs(prefs)
	if prefs.APIKey != "" {
		enc, err := vault.Encrypt(prefs.APIKey)
		if err != nil {
			return err
		}
		prefs.APIKeyEnc = enc
	} else {
		prefs.APIKeyEnc = ""
	}
	return saveJSONFile(path, prefs, 0o700)
}
