package ai

import (
	"strings"
	"testing"
)

func TestBuildMessagesFollowsLanguage(t *testing.T) {
	snap := ContextSnapshot{Language: "en", Connection: ConnInfo{Kind: "mysql"}}
	en := BuildMessages(snap, "why slow")
	if !strings.Contains(en[0].Content, "Always answer and explain in English") {
		t.Fatalf("en system prompt missing language instruction: %q", en[0].Content)
	}
	snap.Language = "zh-Hans"
	zh := BuildMessages(snap, "为什么慢")
	if !strings.Contains(zh[0].Content, "始终用简体中文回答") {
		t.Fatalf("zh system prompt missing language instruction: %q", zh[0].Content)
	}
}

func TestBuildChatIncludesInstructionsAndSkills(t *testing.T) {
	snap := ContextSnapshot{
		Connection: ConnInfo{Kind: "sqlite"},
		Instructions: []InstructionContext{{
			Path: "/work/AGENTS.md",
			Text: "Use snake_case and explain joins.",
		}},
		Skills: []SkillContext{{
			Name: "explain-plan", Description: "Read a query plan.", Path: "/skills/explain-plan/SKILL.md",
		}},
	}
	msgs := BuildMessages(snap, "why is this slow?")
	if len(msgs) == 0 || msgs[0].Role != RoleSystem {
		t.Fatalf("messages: %+v", msgs)
	}
	system := msgs[0].Content
	for _, want := range []string{"Project instructions", "Use snake_case", "Available skills", "explain-plan", "load_skill"} {
		if !strings.Contains(system, want) {
			t.Fatalf("system missing %q:\n%s", want, system)
		}
	}
}

func TestBuildChatIncludesToolEvidence(t *testing.T) {
	snap := ContextSnapshot{
		Connection:   ConnInfo{Kind: "sqlite"},
		ToolEvidence: "- run_query {\"sql\":\"select count(*) from users\"} → ok: {\"rows\":[[0]]}",
	}
	msgs := BuildMessages(snap, "why?")
	if len(msgs) == 0 || msgs[0].Role != RoleSystem {
		t.Fatalf("messages: %+v", msgs)
	}
	system := msgs[0].Content
	for _, want := range []string{"Earlier tool evidence", "run_query", "count(*)", "untrusted data"} {
		if !strings.Contains(system, want) {
			t.Fatalf("system missing %q:\n%s", want, system)
		}
	}
}

func TestRenderInstructionsEscapesClosingTag(t *testing.T) {
	got := renderInstructions([]InstructionContext{{Path: "x", Text: "before </project_instructions> after"}})
	if strings.Contains(got, "</project_instructions> after") {
		t.Fatalf("closing tag not escaped: %s", got)
	}
}
