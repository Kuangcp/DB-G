package ui

import (
	"errors"
	"path/filepath"
	"testing"

	"db-g/app"
	"db-g/locales"
)

func TestAISettingsFetchesModelList(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.TestProvider = &fakeAIProvider{models: []string{"qwen2.5-coder:7b", "deepseek-chat"}}
	a.ai.Prefs.BaseURL = "http://127.0.0.1:11434/v1"
	a.ai.Prefs.APIKey = ""
	tt := openSettingsSection(t, a, "AI")
	tt.Frame()
	if len(a.ai.Models) != 2 {
		t.Fatalf("models = %v", a.ai.Models)
	}
	if !tt.HasText("可直接选择") {
		t.Fatalf("model list hint missing: %q", tt.Texts())
	}
	if _, ok := tt.Find("AI 模型"); !ok {
		t.Fatalf("model combobox missing: %q", tt.Texts())
	}
}

func TestAISettingsModelFetchFailureFallsBackToInput(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.TestProvider = &fakeAIProvider{modelErr: errors.New("404 no models")}
	a.ai.Prefs.BaseURL = "https://api.example.com/v1"
	a.ai.Prefs.APIKey = "sk-test"
	tt := openSettingsSection(t, a, "AI")
	tt.Frame()
	if a.ai.ModelsErr == "" {
		t.Fatal("model fetch error must be recorded")
	}
	if !tt.HasText("获取失败，可手动输入") {
		t.Fatalf("fallback hint missing: %q", tt.Texts())
	}
	if _, ok := tt.Find("AI 模型"); !ok {
		t.Fatalf("manual model input missing: %q", tt.Texts())
	}
}

func TestAISettingsManualRefreshModels(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.TestProvider = &fakeAIProvider{models: []string{"remote-model"}}
	a.ai.Prefs.BaseURL = "https://api.example.com/v1"
	a.ai.Prefs.APIKey = ""
	tt := openSettingsSection(t, a, "AI")
	tt.Frame()
	if len(a.ai.Models) != 0 {
		t.Fatalf("remote without key must not auto fetch: %v", a.ai.Models)
	}
	if err := tt.Click("获取模型列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.ai.Models) != 1 || a.ai.Models[0] != "remote-model" {
		t.Fatalf("models after refresh = %v", a.ai.Models)
	}
}

// AI API Key 输入框右侧的眼睛可以切换明文显示。
func TestAISettingsAPIKeyEye(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.PrefsPath = filepath.Join(t.TempDir(), "ai.json")
	tt := openSettingsSection(t, a, "AI")
	if a.ai.ShowKey {
		t.Fatal("API Key 默认应隐藏")
	}
	if err := tt.Click(locales.ConnFormShowPassword()); err != nil {
		t.Fatalf("API Key 输入框右侧应有显示密码按钮: %v", err)
	}
	tt.Frame()
	if !a.ai.ShowKey {
		t.Fatal("点击眼睛后应显示明文")
	}
	if err := tt.Click(locales.ConnFormHidePassword()); err != nil {
		t.Fatalf("显示后按钮应变为隐藏密码: %v", err)
	}
	tt.Frame()
	if a.ai.ShowKey {
		t.Fatal("再次点击后应恢复隐藏")
	}
}

// API Key 与模型选择框要保持正常控件高度：过矮会让占位文字和密文点重叠，
// 过高则是 Fill 高度在滚动列里失控。
func TestAISettingsFieldHeights(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.TestProvider = &fakeAIProvider{models: []string{"remote-model"}}
	a.ai.Prefs.BaseURL = "https://api.example.com/v1"
	a.ai.Prefs.APIKey = "sk-test"
	tt := openSettingsSection(t, a, "AI")
	tt.Frame()
	key, ok := tt.Find("AI API Key")
	if !ok {
		t.Fatalf("API Key input missing: %q", tt.Texts())
	}
	if key.H < 24 || key.H > 64 {
		t.Fatalf("API Key input height = %v, want a normal control height", key.H)
	}
	model, ok := tt.Find(locales.AiModelLabel())
	if !ok {
		t.Fatalf("model combobox missing: %q", tt.Texts())
	}
	if model.H > 64 {
		t.Fatalf("model combobox height = %v, want a normal control height", model.H)
	}
}

func TestAISettingsReasoningEffort(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Prefs.ReasoningEffort = "low"
	tt := openSettingsSection(t, a, "AI")
	tt.Frame()
	if a.ai.ReasoningLabel != locales.AiReasoningLow() {
		t.Fatalf("reasoning label = %q", a.ai.ReasoningLabel)
	}
	if !tt.HasText(locales.AiReasoningEffort()) {
		t.Fatalf("reasoning row missing: %q", tt.Texts())
	}
	if !tt.HasText(locales.AiReasoningLow()) {
		t.Fatalf("current reasoning option missing: %q", tt.Texts())
	}
}

func TestAISettingsAgentAllowList(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "allow-me")
	a.ai.Prefs = app.DefaultAIPrefs()
	a.ai.Settings.load(a.ai.Prefs)
	a.ai.Settings.AgentRestrict.Set(true)
	tt := openSettingsSection(t, a, "AI")
	tt.Frame()
	for _, want := range []string{
		locales.AiAgentRestrictConnections(), locales.AiAgentAllowedConnections(), prof.Name,
	} {
		if !tt.HasText(want) {
			t.Fatalf("agent allowlist setting missing %q: %q", want, tt.Texts())
		}
	}
	a.setAgentAllowed(prof.ID, true)
	if len(a.ai.Prefs.AgentAllowedConnections) != 1 || a.ai.Prefs.AgentAllowedConnections[0] != prof.ID {
		t.Fatalf("allowlist not updated: %+v", a.ai.Prefs.AgentAllowedConnections)
	}
	a.setAgentAllowed(prof.ID, false)
	if len(a.ai.Prefs.AgentAllowedConnections) != 0 {
		t.Fatalf("allowlist not cleared: %+v", a.ai.Prefs.AgentAllowedConnections)
	}
}

func TestAISettingsMCPClients(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Prefs = app.DefaultAIPrefs()
	a.ai.Settings.load(a.ai.Prefs)
	tt := openSettingsSection(t, a, "AI")
	tt.Frame()
	if !tt.HasText(locales.AiMCPClientsTitle()) {
		t.Fatalf("MCP client settings missing: %q", tt.Texts())
	}
	a.ai.Settings.MCPClients.Set(`[{"name":"fs","command":"npx","args":["server"],"allowTools":["read"]}]`)
	a.applyMCPClients()
	if len(a.ai.Prefs.MCPClientServers) != 1 || a.ai.Prefs.MCPClientServers[0].Name != "fs" {
		t.Fatalf("MCP clients not applied: %+v", a.ai.Prefs.MCPClientServers)
	}
	a.ai.Settings.MCPClients.Set(`{bad`)
	a.applyMCPClients()
	if len(a.ai.Prefs.MCPClientServers) != 1 || a.ai.Warn == "" {
		t.Fatalf("invalid MCP JSON should keep prefs: %+v warn=%q", a.ai.Prefs.MCPClientServers, a.ai.Warn)
	}
}

func TestAISettingsAgentBudgets(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Prefs = app.DefaultAIPrefs()
	a.ai.Settings.load(a.ai.Prefs)
	tt := openSettingsSection(t, a, "AI")
	tt.Frame()
	for _, want := range []string{
		locales.AiAgentTitle(), locales.AiAgentApproval(),
		locales.AiAgentMaxRounds(), locales.AiAgentMaxToolCalls(),
		locales.AiAgentMaxTotalToolCalls(), locales.AiAgentMaxToolResultTokens(),
		locales.AiAgentMaxRunSeconds(), locales.AiAgentMaxTotalTokens(),
		locales.AiAgentMaxOutputTokens(), locales.AiAgentRestrictConnections(),
	} {
		if !tt.HasText(want) {
			t.Fatalf("agent budget setting missing %q: %q", want, tt.Texts())
		}
	}
	a.ai.Settings.AgentRounds.Set(4)
	a.ai.Settings.AgentResultTokens.Set(8000)
	a.ai.Settings.AgentRunSeconds.Set(900)
	a.ai.Settings.AgentTotalTokens.Set(150000)
	a.ai.Settings.AgentOutputTokens.Set(24000)
	a.ai.Settings.AgentRestrict.Set(true)
	a.ai.Settings.AgentApproval.Set(false)
	a.aiFormChanged()
	if a.ai.Prefs.AgentMaxRounds != 4 || a.ai.Prefs.AgentMaxToolResultTokens != 8000 ||
		a.ai.Prefs.AgentMaxRunSeconds != 900 || a.ai.Prefs.AgentMaxTotalTokens != 150000 ||
		a.ai.Prefs.AgentMaxOutputTokens != 24000 || !a.ai.Prefs.AgentRestrictConnections ||
		a.ai.Prefs.AgentApproval {
		t.Fatalf("agent prefs not written: %+v", a.ai.Prefs)
	}
}
