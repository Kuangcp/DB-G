package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadSkillsAndLoadBody(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "explain-plan", "SKILL.md"), `---
name: explain-plan
description: Read a query plan.
---
# Explain plan
Look for seq scans.
`)
	writeFile(t, filepath.Join(root, "manual", "SKILL.md"), `---
name: manual-only
description: Only explicit.
disable-model-invocation: true
---
manual
`)
	writeFile(t, filepath.Join(root, "bad", "SKILL.md"), "no frontmatter\n")
	skills := LoadSkills([]string{root})
	if skills.ModelCount() != 1 {
		t.Fatalf("model count = %d", skills.ModelCount())
	}
	ctx := skills.Contexts()
	if len(ctx) != 1 || ctx[0].Name != "explain-plan" {
		t.Fatalf("contexts: %+v", ctx)
	}
	body, err := skills.Load("explain-plan")
	if err != nil || !strings.Contains(body, "seq scans") || !strings.Contains(body, "SKILL.md") {
		t.Fatalf("body=%q err=%v", body, err)
	}
	if _, err := skills.Load("manual-only"); err == nil {
		t.Fatal("disable-model-invocation must reject model load")
	}
	if len(skills.Warnings()) == 0 {
		t.Fatal("missing description should produce a warning")
	}
	list := skills.List()
	if len(list) != 2 {
		t.Fatalf("list: %+v", list)
	}
	for _, sk := range list {
		if sk.Name == "manual-only" && (!sk.Disabled || !strings.Contains(sk.Body, "manual")) {
			t.Fatalf("manual skill: %+v", sk)
		}
	}
}

func TestLoadInstructionsOrderAndOverride(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, "AGENTS.md")
	workspace := filepath.Join(dir, "ai", "instructions", "ws.md")
	project := filepath.Join(dir, "project")
	writeFile(t, global, "global rules")
	writeFile(t, workspace, "workspace rules")
	writeFile(t, filepath.Join(project, "AGENTS.md"), "base rules")
	writeFile(t, filepath.Join(project, "AGENTS.override.md"), "override rules")

	files := LoadInstructions(global, workspace, project)
	if len(files) != 3 {
		t.Fatalf("files: %+v", files)
	}
	if files[0].Text != "global rules" || files[1].Text != "workspace rules" {
		t.Fatalf("order: %+v", files)
	}
	if files[2].Text != "override rules" {
		t.Fatalf("override not used: %+v", files[2])
	}
}

func TestLoadInstructionsTruncates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	writeFile(t, path, strings.Repeat("x", maxInstructionFile+10))
	files := LoadInstructions(path, "", "")
	if len(files) != 1 || !files[0].Truncated || len(files[0].Text) != maxInstructionFile {
		t.Fatalf("files: %+v", files)
	}
}

func TestSaveInstructionFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ai", "instructions", "ws.md")
	if err := SaveInstructionFile(path, "rules"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "rules" {
		t.Fatalf("data = %q", data)
	}
}
