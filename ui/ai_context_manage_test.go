package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"db-g/locales"
)

func TestAIContextSettingsManageAndPreview(t *testing.T) {
	a := newConsoleRoot(t)
	dir := t.TempDir()
	a.ai.PrefsPath = filepath.Join(dir, "ai.json")
	a.ai.Prefs.AllowInstructions = true
	a.ai.Prefs.AllowSkills = true
	a.ai.Prefs.EnableTools = true
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("global rules"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(dir, "skills", "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: plan\ndescription: Plan help.\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	a.loadAIContextFiles(true)
	tt := openSettingsSection(t, a, locales.SettingsAI())
	tt.Frame()
	for _, want := range []string{locales.AiContextManageTitle(), locales.AiGlobalAgents(), "plan"} {
		if !tt.HasText(want) {
			t.Fatalf("settings missing %q: %q", want, tt.Texts())
		}
	}

	a.ai.Context.global.Set("new rules")
	a.saveAIContextFile(true)
	data, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new rules" {
		t.Fatalf("saved: %q", data)
	}

	a.openAIContextPreview()
	tt.Frame()
	if !strings.Contains(a.ai.Context.previewBody.Get(), "new rules") {
		t.Fatalf("preview missing instructions: %q", a.ai.Context.previewBody.Get())
	}
	if !tt.HasText(locales.AiContextPreviewTitle()) {
		t.Fatalf("preview modal missing: %q", tt.Texts())
	}
}
