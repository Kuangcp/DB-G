package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAIConversationsMigratesTitles(t *testing.T) {
	msgs := []AIMessageRecord{{Role: "user", Text: "select id from users"}}
	derived := AIConversationTitle(msgs)
	store := AIConversationStore{Version: aiConversationVersion, Conversations: []AIConversation{
		{ID: "empty", Messages: msgs},
		{ID: "legacy", Title: "新会话", Messages: msgs},
		{ID: "auto", Title: derived, Messages: msgs},
		{ID: "manual", Title: "改写：只查 id", Messages: msgs},
	}}
	path := filepath.Join(t.TempDir(), "conv.json")
	data, err := json.Marshal(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	got, warn := LoadAIConversations(path)
	if warn != "" {
		t.Fatal(warn)
	}
	want := map[string]struct {
		title  string
		locked bool
	}{
		"empty":  {derived, false},
		"legacy": {derived, false},
		"auto":   {derived, false},
		"manual": {"改写：只查 id", true},
	}
	for _, conv := range got.Conversations {
		w := want[conv.ID]
		if conv.Title != w.title || conv.TitleLocked != w.locked {
			t.Fatalf("%s: title=%q locked=%v, want %q %v", conv.ID, conv.Title, conv.TitleLocked, w.title, w.locked)
		}
	}
}

func TestAIConversationKeepsToolNotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conv.json")
	store := AIConversationStore{
		Version:  aiConversationVersion,
		ActiveID: "c1",
		Conversations: []AIConversation{{
			ID: "c1",
			Messages: []AIMessageRecord{{
				Role: "assistant", Text: "answer", Done: true,
				Tools: []string{"→ run_query {\"sql\":\"select 1\"}", "← {\"rows\":1}"},
			}},
		}},
	}
	if err := SaveAIConversations(path, store); err != nil {
		t.Fatal(err)
	}
	got, warn := LoadAIConversations(path)
	if warn != "" {
		t.Fatal(warn)
	}
	if len(got.Conversations) != 1 || len(got.Conversations[0].Messages) != 1 {
		t.Fatalf("store: %+v", got)
	}
	tools := got.Conversations[0].Messages[0].Tools
	if len(tools) != 2 || tools[0] != "→ run_query {\"sql\":\"select 1\"}" {
		t.Fatalf("tools: %+v", tools)
	}
}

func TestAIConversationKeepsToolCards(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conv.json")
	store := AIConversationStore{
		Version:  aiConversationVersion,
		ActiveID: "c1",
		Conversations: []AIConversation{{
			ID: "c1",
			Messages: []AIMessageRecord{{
				Role: "assistant", Text: "answer", Done: true,
				ToolCards: []AIToolRecord{{
					Name: "run_query", Args: `{"sql":"select 1"}`, Status: "ok",
					Result: `{"rows":1}`, DurMS: 12, Bytes: 10, Round: 1, Truncated: true,
				}},
			}},
		}},
	}
	if err := SaveAIConversations(path, store); err != nil {
		t.Fatal(err)
	}
	got, warn := LoadAIConversations(path)
	if warn != "" {
		t.Fatal(warn)
	}
	cards := got.Conversations[0].Messages[0].ToolCards
	if len(cards) != 1 || cards[0].Name != "run_query" || cards[0].Status != "ok" ||
		cards[0].Result != `{"rows":1}` || !cards[0].Truncated {
		t.Fatalf("cards: %+v", cards)
	}
}
