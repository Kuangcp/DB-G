package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/app"
)

// aiState 是 AI 助手/补全/修复/改写与执行计划的状态。
type aiState struct {
	Prefs     app.AIPrefs
	Settings  *aiSettingsForm
	ShowKey   bool   // API Key 是否显示明文（纯瞬态）
	PrefsPath string // ai.json 的位置（空 = 不落盘）
	// ReasoningLabel 是设置页「推理强度」下拉框的本地化文本；纯瞬态，
	// 保存的是 Prefs.ReasoningEffort 的原始值。
	ReasoningLabel string
	Warn           string

	Models        []string // /models 返回的模型列表
	ModelsLoading bool
	ModelsErr     string
	ModelsSeq     int    // 异步获取轮次；旧结果作废
	ModelsKey     string // 已请求过的 baseURL+key 指纹

	Vault        *app.Vault
	TestProvider ai.Provider // 测试注入；nil = 按 Prefs 创建
	Chat         aiChatState
	TokenScale   map[string]float64 // model → 实际/估算比例

	LintOpen   bool
	LintReport aiSQLReport
	DDL        map[string]aiDDLEntry      // 相关表 DDL 缓存
	Relations  map[string]aiRelationEntry // 相关表外键缓存

	Fix        aiFixState
	Completion aiCompletionState
	Plan       planState
	Debug      aiDebugState
	Rewrite    aiRewriteState
	Context    aiContextState
	// TestApprove 供 headless 测试注入工具审批结果；nil 时 headless 自动允许。
	TestApprove func(ai.ToolCall) bool

	LayoutVersion *ui.Signal[int] // AI 面板开关/分屏变化版本
	ChatVersion   *ui.Signal[int] // AI 会话内容变化版本
}

func newAIState() aiState {
	return aiState{
		Settings:      newAISettingsForm(),
		Chat:          aiChatState{split: ui.NewSignal(float32(68)), input: ui.NewSignal(""), historyQuery: ui.NewSignal("")},
		Rewrite:       aiRewriteState{open: ui.NewSignal(false)},
		Debug:         aiDebugState{body: ui.NewSignal("")},
		Context:       aiContextState{global: ui.NewSignal(""), workspace: ui.NewSignal(""), previewBody: ui.NewSignal("")},
		LayoutVersion: ui.NewSignal(0),
		ChatVersion:   ui.NewSignal(0),
	}
}
