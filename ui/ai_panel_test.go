package ui

import (
	"strconv"
	"strings"
	"testing"

	"db-g/app"
)

// 滚动消息列表不能重建 AI 面板：面板的 Dynamic 读取滚动位置会让滚动条
// 在拖动中途被换掉，表现为「很卡、几乎拖不动」。
func TestAIPanelMessageScrollDoesNotRebuild(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Chat.open = true
	var last string
	for i := range 30 {
		last = "消息 " + strconv.Itoa(i) + " " + strings.Repeat("x", 60)
		a.ai.Chat.messages = append(a.ai.Chat.messages, aiChatMessage{role: "assistant", text: last, done: true})
	}
	a.bumpAILayout()
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if a.ai.Chat.scroll.MaxY() <= 0 {
		t.Fatalf("message list should scroll: maxY=%v", a.ai.Chat.scroll.MaxY())
	}
	// 面板打开时自动贴底，最后一条消息在视口里；从它上面往上滚。
	at, ok := tt.Find(last)
	if !ok {
		t.Fatal("last message not found")
	}
	made := tt.Stats().Made
	y0 := a.ai.Chat.scroll.Y()
	tt.Scroll(at.X+10, at.Y+5, 0, -120)
	if got := a.ai.Chat.scroll.Y(); got >= y0 {
		t.Fatalf("wheel should scroll up: y %v -> %v", y0, got)
	}
	if got := tt.Stats().Made; got != made {
		t.Fatalf("scrolling remade the AI panel: made %d -> %d", made, got)
	}
}

// 滚动会话历史列表同样不能重建面板。
func TestAIHistoryScrollDoesNotRebuild(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Chat.open = true
	a.ai.Chat.showHistory = true
	for i := range 30 {
		a.ai.Chat.store.Conversations = append(a.ai.Chat.store.Conversations, app.AIConversation{
			ID:        "c" + strconv.Itoa(i),
			Title:     "会话标题 " + strconv.Itoa(i),
			UpdatedAt: int64(1000 - i),
		})
	}
	a.bumpAILayout()
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if a.ai.Chat.historyScroll.MaxY() <= 0 {
		t.Fatalf("history list should scroll: maxY=%v", a.ai.Chat.historyScroll.MaxY())
	}
	first, ok := tt.Find("会话标题 0")
	if !ok {
		t.Fatal("history entry not found")
	}
	made := tt.Stats().Made
	tt.Scroll(first.X+10, first.Y+5, 0, 60)
	if got := a.ai.Chat.historyScroll.Y(); got <= 0 {
		t.Fatalf("history list should scroll: y=%v", got)
	}
	if got := tt.Stats().Made; got != made {
		t.Fatalf("scrolling history remade the AI panel: made %d -> %d", made, got)
	}
}
