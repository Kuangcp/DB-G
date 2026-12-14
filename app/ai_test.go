package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAIPrefsDefaultsAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	vault, err := LoadVault(storePath)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ai.json")

	prefs, warn := LoadAIPrefs(path, vault)
	if warn != "" {
		t.Fatalf("missing file must not warn: %q", warn)
	}
	if prefs.BaseURL != DefaultAIBaseURL {
		t.Fatalf("default base: %q", prefs.BaseURL)
	}
	if prefs.AllowHistory || prefs.AllowErrorLogs || prefs.AllowSampleRows || prefs.AllowDDL {
		t.Fatalf("egress must default off: %+v", prefs)
	}
	if prefs.ChatTemperature != 0.2 || prefs.ChatMaxTokens != 4096 ||
		prefs.CompletionMaxTokens != 160 || prefs.FixMaxTokens != 4096 || prefs.RewriteMaxTokens != 1600 {
		t.Fatalf("task defaults: %+v", prefs)
	}
	if !prefs.AgentApproval || prefs.AgentMaxRounds != 6 || prefs.AgentMaxToolCalls != 8 ||
		prefs.AgentMaxTotalToolCalls != 12 || prefs.AgentMaxToolResultTokens != 6000 ||
		prefs.AgentMaxRunSeconds != 600 || prefs.AgentMaxTotalTokens != 200000 ||
		prefs.AgentMaxOutputTokens != 32000 || prefs.AgentRestrictConnections ||
		len(prefs.AgentAllowedConnections) != 0 {
		t.Fatalf("agent defaults: %+v", prefs)
	}

	prefs.Model = "qwen2.5-coder:7b"
	prefs.APIKey = "sk-secret"
	prefs.AllowHistory = true
	prefs.AllowDDL = true
	prefs.AllowSampleRows = true
	prefs.ContextWindow = 16384
	prefs.CompletionModel = "tiny"
	prefs.FixModel = "smart"
	prefs.ChatTemperature = 0.7
	prefs.ChatMaxTokens = 2048
	prefs.CompletionMaxTokens = 320
	prefs.FixMaxTokens = 2048
	prefs.RewriteMaxTokens = 4096
	prefs.ReasoningEffort = "low"
	if err := SaveAIPrefs(path, vault, prefs); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sk-secret") {
		t.Fatalf("API key must be encrypted on disk: %s", data)
	}
	got, warn := LoadAIPrefs(path, vault)
	if warn != "" {
		t.Fatal(warn)
	}
	if got.APIKey != "sk-secret" || got.Model != prefs.Model || !got.AllowHistory ||
		!got.AllowDDL || !got.AllowSampleRows || got.ContextWindow != 16384 ||
		got.CompletionModel != "tiny" || got.FixModel != "smart" ||
		got.ChatTemperature != 0.7 || got.ChatMaxTokens != 2048 ||
		got.CompletionMaxTokens != 320 || got.FixMaxTokens != 2048 || got.RewriteMaxTokens != 4096 ||
		got.ReasoningEffort != "low" {
		t.Fatalf("round trip: %+v", got)
	}
	if got.APIKeyEnc == "" {
		t.Fatal("encrypted key must be kept")
	}
}

func TestNormalizeAIPrefsMigratesOldOutputLimits(t *testing.T) {
	legacy := NormalizeAIPrefs(AIPrefs{ChatMaxTokens: 1200, FixMaxTokens: 1200, RewriteMaxTokens: 1600})
	if legacy.ChatMaxTokens != 4096 || legacy.FixMaxTokens != 4096 {
		t.Fatalf("legacy limits not raised: %+v", legacy)
	}
	if legacy.PrefsVersion != aiPrefsVersion {
		t.Fatalf("prefs version: %d", legacy.PrefsVersion)
	}
	// 升级后用户主动选回 1200 不该再被改掉。
	custom := NormalizeAIPrefs(AIPrefs{
		ChatMaxTokens: 1200, FixMaxTokens: 1200, RewriteMaxTokens: 1600,
		PrefsVersion: aiPrefsVersion, ReasoningEffort: "bogus",
		AgentMaxRounds: 99, AgentMaxToolCalls: 99,
		AgentMaxTotalToolCalls: 99, AgentMaxToolResultTokens: 99999,
		AgentMaxRunSeconds: 99999, AgentMaxTotalTokens: 9999999, AgentMaxOutputTokens: 9999999,
		AgentAllowedConnections: []string{" a ", "a", "", "b"},
		MCPClientServers: []MCPClientServer{
			{Name: " fs ", Command: "npx", AllowTools: []string{" read ", "read"}},
			{Name: "fs", Command: "dup"},
			{Name: "", Command: "bad"},
		},
	})
	if custom.ChatMaxTokens != 1200 || custom.FixMaxTokens != 1200 {
		t.Fatalf("explicit limits overwritten: %+v", custom)
	}
	if custom.ReasoningEffort != "" {
		t.Fatalf("unknown reasoning effort kept: %q", custom.ReasoningEffort)
	}
	if custom.AgentMaxRounds != 12 || custom.AgentMaxToolCalls != 16 ||
		custom.AgentMaxTotalToolCalls != 32 || custom.AgentMaxToolResultTokens != 32000 {
		t.Fatalf("agent limits not clamped: %+v", custom)
	}
	if custom.AgentMaxRunSeconds != 3600 || custom.AgentMaxTotalTokens != 2000000 ||
		custom.AgentMaxOutputTokens != 200000 {
		t.Fatalf("agent run limits not clamped: %+v", custom)
	}
	if len(custom.AgentAllowedConnections) != 2 || custom.AgentAllowedConnections[0] != "a" ||
		custom.AgentAllowedConnections[1] != "b" {
		t.Fatalf("agent allowlist not normalized: %+v", custom.AgentAllowedConnections)
	}
	if len(custom.MCPClientServers) != 1 || custom.MCPClientServers[0].Name != "fs" ||
		len(custom.MCPClientServers[0].AllowTools) != 1 || custom.MCPClientServers[0].AllowTools[0] != "read" {
		t.Fatalf("MCP clients not normalized: %+v", custom.MCPClientServers)
	}
}

func TestAIConversationStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := AIConversationPath(dir, "ws-1")
	store := AIConversationStore{
		ActiveID: "second",
		Conversations: []AIConversation{
			{ID: "first", Messages: []AIMessageRecord{{Role: "user", Text: "第一条", Done: true}}},
			{ID: "second", Messages: []AIMessageRecord{
				{Role: "user", Text: "hi", Done: true},
				{Role: "assistant", Text: "SELECT 1;", Done: true},
			}},
		},
	}
	if err := SaveAIConversations(path, store); err != nil {
		t.Fatal(err)
	}
	got, warn := LoadAIConversations(path)
	if warn != "" {
		t.Fatal(warn)
	}
	if got.Version != 2 || got.ActiveID != "second" || len(got.Conversations) != 2 {
		t.Fatalf("store: %+v", got)
	}
	if got.Conversations[0].Title != "第一条" {
		t.Fatalf("title: %q", got.Conversations[0].Title)
	}
}

func TestLoadAIConversationsMigratesLegacy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.json")
	legacy := `{"version":1,"messages":[{"role":"user","text":"old chat","done":true}]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	got, warn := LoadAIConversations(path)
	if warn != "" {
		t.Fatal(warn)
	}
	if len(got.Conversations) != 1 || got.Conversations[0].ID != "default" ||
		got.Conversations[0].Title != "old chat" {
		t.Fatalf("migrated: %+v", got)
	}
}

func TestLoadAIPrefsMigratesLegacyOutputLimits(t *testing.T) {
	dir := t.TempDir()
	vault, err := LoadVault(filepath.Join(dir, "connections.json"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ai.json")
	legacy := `{"baseURL":"http://127.0.0.1:3425/v1","chatMaxTokens":1200,"fixMaxTokens":1200,"rewriteMaxTokens":1600}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	prefs, warn := LoadAIPrefs(path, vault)
	if warn != "" {
		t.Fatal(warn)
	}
	if prefs.ChatMaxTokens != 4096 || prefs.FixMaxTokens != 4096 || prefs.RewriteMaxTokens != 1600 {
		t.Fatalf("legacy limits: %+v", prefs)
	}
	if prefs.PrefsVersion != aiPrefsVersion {
		t.Fatalf("prefs version: %d", prefs.PrefsVersion)
	}
}
