package ui

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/app"
	"db-g/locales"
)

// aiSettingsForm 是 AI 设置分区里可编辑字段的信号视图模型。
// 打开设置时从 a.ai.Prefs 装载，改动后写回并落盘。
type aiSettingsForm struct {
	BaseURL           *ui.Signal[string]
	APIKey            *ui.Signal[string]
	Model             *ui.Signal[string]
	CompletionModel   *ui.Signal[string]
	FixModel          *ui.Signal[string]
	ChatTemp          *ui.Signal[float64]
	ChatMax           *ui.Signal[float64]
	CompletionMax     *ui.Signal[float64]
	FixMax            *ui.Signal[float64]
	RewriteMax        *ui.Signal[float64]
	ContextWindow     *ui.Signal[float64]
	AllowHistory      *ui.Signal[bool]
	AllowErrorLogs    *ui.Signal[bool]
	AllowSampleRows   *ui.Signal[bool]
	AllowDDL          *ui.Signal[bool]
	EnableTools       *ui.Signal[bool]
	AllowInstructions *ui.Signal[bool]
	AllowSkills       *ui.Signal[bool]
	ProjectRoot       *ui.Signal[string]
	AITitle           *ui.Signal[bool]
	AgentApproval     *ui.Signal[bool]
	AgentRounds       *ui.Signal[float64]
	AgentToolCalls    *ui.Signal[float64]
	AgentTotalCalls   *ui.Signal[float64]
	AgentResultTokens *ui.Signal[float64]
	AgentRunSeconds   *ui.Signal[float64]
	AgentTotalTokens  *ui.Signal[float64]
	AgentOutputTokens *ui.Signal[float64]
	AgentRestrict     *ui.Signal[bool]
	MCPClients        *ui.Signal[string]
}

func newAISettingsForm() *aiSettingsForm {
	return &aiSettingsForm{
		BaseURL:           ui.NewSignal(""),
		APIKey:            ui.NewSignal(""),
		Model:             ui.NewSignal(""),
		CompletionModel:   ui.NewSignal(""),
		FixModel:          ui.NewSignal(""),
		ChatTemp:          ui.NewSignal(0.2),
		ChatMax:           ui.NewSignal(float64(4096)),
		CompletionMax:     ui.NewSignal(float64(160)),
		FixMax:            ui.NewSignal(float64(4096)),
		RewriteMax:        ui.NewSignal(float64(1600)),
		ContextWindow:     ui.NewSignal(float64(0)),
		AllowHistory:      ui.NewSignal(false),
		AllowErrorLogs:    ui.NewSignal(false),
		AllowSampleRows:   ui.NewSignal(false),
		AllowDDL:          ui.NewSignal(false),
		EnableTools:       ui.NewSignal(false),
		AllowInstructions: ui.NewSignal(false),
		AllowSkills:       ui.NewSignal(false),
		ProjectRoot:       ui.NewSignal(""),
		AITitle:           ui.NewSignal(false),
		AgentApproval:     ui.NewSignal(true),
		AgentRounds:       ui.NewSignal(6.0),
		AgentToolCalls:    ui.NewSignal(8.0),
		AgentTotalCalls:   ui.NewSignal(12.0),
		AgentResultTokens: ui.NewSignal(6000.0),
		AgentRunSeconds:   ui.NewSignal(600.0),
		AgentTotalTokens:  ui.NewSignal(200000.0),
		AgentOutputTokens: ui.NewSignal(32000.0),
		AgentRestrict:     ui.NewSignal(false),
		MCPClients:        ui.NewSignal("[]"),
	}
}

// load 用持久化偏好覆盖表单（打开设置时调用）。
func (f *aiSettingsForm) load(p app.AIPrefs) {
	p = app.NormalizeAIPrefs(p)
	f.BaseURL.Set(p.BaseURL)
	f.APIKey.Set(p.APIKey)
	f.Model.Set(p.Model)
	f.CompletionModel.Set(p.CompletionModel)
	f.FixModel.Set(p.FixModel)
	f.ChatTemp.Set(p.ChatTemperature)
	f.ChatMax.Set(float64(p.ChatMaxTokens))
	f.CompletionMax.Set(float64(p.CompletionMaxTokens))
	f.FixMax.Set(float64(p.FixMaxTokens))
	f.RewriteMax.Set(float64(p.RewriteMaxTokens))
	win := p.ContextWindow
	if win <= 0 {
		win = ai.DefaultContextWindow
	}
	f.ContextWindow.Set(float64(win))
	f.AllowHistory.Set(p.AllowHistory)
	f.AllowErrorLogs.Set(p.AllowErrorLogs)
	f.AllowSampleRows.Set(p.AllowSampleRows)
	f.AllowDDL.Set(p.AllowDDL)
	f.EnableTools.Set(p.EnableTools)
	f.AllowInstructions.Set(p.AllowInstructions)
	f.AllowSkills.Set(p.AllowSkills)
	f.ProjectRoot.Set(p.ProjectRoot)
	f.AITitle.Set(p.AITitle)
	f.AgentApproval.Set(p.AgentApproval)
	f.AgentRounds.Set(float64(p.AgentMaxRounds))
	f.AgentToolCalls.Set(float64(p.AgentMaxToolCalls))
	f.AgentTotalCalls.Set(float64(p.AgentMaxTotalToolCalls))
	f.AgentResultTokens.Set(float64(p.AgentMaxToolResultTokens))
	f.AgentRunSeconds.Set(float64(p.AgentMaxRunSeconds))
	f.AgentTotalTokens.Set(float64(p.AgentMaxTotalTokens))
	f.AgentOutputTokens.Set(float64(p.AgentMaxOutputTokens))
	f.AgentRestrict.Set(p.AgentRestrictConnections)
	servers := p.MCPClientServers
	if servers == nil {
		servers = []app.MCPClientServer{}
	}
	data, _ := json.MarshalIndent(servers, "", "  ")
	f.MCPClients.Set(string(data))
}

// write 把表单当前值写回持久化偏好（不落盘）。
func (f *aiSettingsForm) write(p *app.AIPrefs) {
	p.BaseURL = f.BaseURL.Peek()
	p.APIKey = f.APIKey.Peek()
	p.Model = f.Model.Peek()
	p.CompletionModel = f.CompletionModel.Peek()
	p.FixModel = f.FixModel.Peek()
	p.ChatTemperature = f.ChatTemp.Peek()
	p.ChatMaxTokens = int(f.ChatMax.Peek())
	p.CompletionMaxTokens = int(f.CompletionMax.Peek())
	p.FixMaxTokens = int(f.FixMax.Peek())
	p.RewriteMaxTokens = int(f.RewriteMax.Peek())
	p.ContextWindow = int(f.ContextWindow.Peek())
	p.AllowHistory = f.AllowHistory.Peek()
	p.AllowErrorLogs = f.AllowErrorLogs.Peek()
	p.AllowSampleRows = f.AllowSampleRows.Peek()
	p.AllowDDL = f.AllowDDL.Peek()
	p.EnableTools = f.EnableTools.Peek()
	p.AllowInstructions = f.AllowInstructions.Peek()
	p.AllowSkills = f.AllowSkills.Peek()
	p.ProjectRoot = strings.TrimSpace(f.ProjectRoot.Peek())
	p.AITitle = f.AITitle.Peek()
	p.AgentApproval = f.AgentApproval.Peek()
	p.AgentMaxRounds = int(f.AgentRounds.Peek())
	p.AgentMaxToolCalls = int(f.AgentToolCalls.Peek())
	p.AgentMaxTotalToolCalls = int(f.AgentTotalCalls.Peek())
	p.AgentMaxToolResultTokens = int(f.AgentResultTokens.Peek())
	p.AgentMaxRunSeconds = int(f.AgentRunSeconds.Peek())
	p.AgentMaxTotalTokens = int(f.AgentTotalTokens.Peek())
	p.AgentMaxOutputTokens = int(f.AgentOutputTokens.Peek())
	p.AgentRestrictConnections = f.AgentRestrict.Peek()
}

// aiReasoningEfforts 是 reasoning_effort 的取值；界面用本地化标签展示。
var aiReasoningEfforts = []string{"", "minimal", "low", "medium", "high", "max"}

func aiReasoningLabels() []string {
	return []string{
		locales.AiReasoningAuto(), locales.AiReasoningMinimal(), locales.AiReasoningLow(),
		locales.AiReasoningMedium(), locales.AiReasoningHigh(), locales.AiReasoningMax(),
	}
}

func aiReasoningLabel(effort string) string {
	labels := aiReasoningLabels()
	for i, v := range aiReasoningEfforts {
		if v == effort {
			return labels[i]
		}
	}
	return labels[0]
}

func aiReasoningEffort(label string) string {
	for i, l := range aiReasoningLabels() {
		if l == label {
			return aiReasoningEfforts[i]
		}
	}
	return ""
}
