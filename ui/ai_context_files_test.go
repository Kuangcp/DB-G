package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAIContextLoadsInstructionsAndSkills(t *testing.T) {
	a := newConsoleRoot(t)
	dir := t.TempDir()
	a.ai.PrefsPath = filepath.Join(dir, "ai.json")
	prof := seedConsoleConn(t, a, "ctx")
	rec, err := a.consoleMgr().Create(prof.ID, "Ctx")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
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

	snap := a.chatSnapshot()
	if len(snap.Instructions) == 0 || snap.Instructions[0].Text != "global rules" {
		t.Fatalf("instructions: %+v", snap.Instructions)
	}
	if len(snap.Skills) != 1 || snap.Skills[0].Name != "plan" {
		t.Fatalf("skills: %+v", snap.Skills)
	}
}

func TestAIContextStrictDropsInstructionsAndSkills(t *testing.T) {
	a := newConsoleRoot(t)
	dir := t.TempDir()
	a.ai.PrefsPath = filepath.Join(dir, "ai.json")
	prof := seedConsoleConn(t, a, "strict-ctx")
	prof.AIContextStrict = true
	if err := a.store.Update(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "StrictCtx")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.ai.Prefs.AllowInstructions = true
	a.ai.Prefs.AllowSkills = true
	a.ai.Prefs.EnableTools = true
	_ = os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("secret rules"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "skills", "x"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "skills", "x", "SKILL.md"), []byte("---\nname: x\ndescription: x\n---\nx\n"), 0o600)

	snap := a.chatSnapshot()
	if len(snap.Instructions) != 0 || len(snap.Skills) != 0 {
		t.Fatalf("strict snapshot: %+v", snap)
	}
}
