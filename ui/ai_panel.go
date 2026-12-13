package ui

import (
	"math"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"db-g/ai"
	"db-g/app"
	"db-g/locales"
)

// aiPanel 是右侧 AI 助手面板。
func (a *root) aiPanel() {
	st := &a.ai.Chat
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface), s.Padding(8), s.Gap(6)).Label(locales.AiPanelLabel()).Children(func() {
		ui.Dynamic(func() {
			a.aiChatVersion.Get()
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				iconChild(iconSparkles, s.Palette.Accent)
				title := a.currentAIConversationTitle()
				if title == "" {
					title = locales.AiAssistant()
				}
				ui.Text(title).Style(s.FontWeight(s.Bold), s.SingleLine(true))
				if a.ai.Prefs.Model != "" {
					ui.Text(a.ai.Prefs.Model).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
				ui.Spacer()
				iconButtonPlain(iconHistory, locales.AiHistory(), s.Palette.TextMuted).OnClick(func() {
					st.showHistory = !st.showHistory
					a.bumpAIChat()
				})
				iconButtonPlain(iconPlus, locales.AiNewConversation(), s.Palette.TextMuted).OnClick(func() {
					a.resetAIChat()
				})
				iconButtonPlain(iconClose, locales.AiClosePanel(), s.Palette.TextMuted).OnClick(func() {
					a.setDialogFlag(&st.open, false)
					a.bumpAILayout()
				})
			})
			if st.showHistory {
				a.aiHistoryList()
			}
			if a.ai.Warn != "" {
				ui.Text(a.ai.Warn).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(a.ai.Warn)
			}
			if st.scroll.Y() >= st.scroll.MaxY() {
				st.scroll.ScrollTo(0, math.MaxFloat32)
			}
			ui.ScrollView().TrackScroll(st.scroll).Style(s.Grow(1)).Children(func() {
				// 右侧留出滚动条宽度（6px 拇指 + 6px 轨道内边距），避免遮住回答文字。
				ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Padding(0, 12, 0, 0)).Children(func() {
					if len(st.messages) == 0 {
						ui.Text(locales.AiEmptyHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
							TextMuted))
					}
					for i := range st.messages {
						a.aiMessage(&st.messages[i])
					}
					if st.streaming {
						ui.Text(locales.AiGenerating()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
					}
				})
			})
			if st.lastCtx != "" || len(a.ai.Debug.entries) > 0 {
				ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
					if st.lastCtx != "" {
						ui.Text(st.lastCtx).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					}
					ui.Spacer()
					ui.Button(locales.AiViewContext()).Style(s.FontSize(10.5)).OnClick(func() {
						a.openAIDebug()
					})
				})
			}
			if st.preparing {
				ui.Text(locales.AiPreparingContext()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
			if !st.lint.Empty() {
				showAILintButton(a, st.lint)
			}
			if st.err != "" {
				ui.Text(st.err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(st.err)
			}
		})
		ui.TextArea(st.input).
			Lines(1, 6).
			Placeholder(locales.AiInputPlaceholder()).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == ui.Ctrl {
					a.sendAI()
					return true
				}
				return false
			}).Label(locales.AiAskLabel()).
			Ref(&st.inputRef)

		ui.Dynamic(func() {
			a.aiChatVersion.Get()
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				if st.streaming {
					ui.Button(locales.AiStop()).OnClick(func() {
						a.stopAI()
						a.bumpAIChat()
					})
				} else {
					ui.PrimaryButton(locales.AiSend()).Disabled(st.input.Peek() == "" || st.preparing).OnClick(func() {
						a.sendAI()
					})
				}
				ui.Button(locales.AiPreviewContext()).Style(s.FontSize(11)).Disabled(st.preparing).OnClick(func() {
					a.openAIPreview()
				})
				ui.Spacer()
				if st.estimate > 0 {
					ui.Text(locales.AiTokenEstimate(st.estimate)).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
				if st.usage.TotalTokens > 0 {
					ui.Text(locales.AiTokenUsage(st.usage.PromptTokens, st.usage.CompletionTokens, st.usage.TotalTokens)).
						Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
				if st.totalUsage.TotalTokens > 0 {
					ui.Text(locales.AiTokenTotal(st.totalUsage.TotalTokens)).
						Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
			})
		})
	})
}

func (a *root) aiMessage(m *aiChatMessage) {
	c := ui.Current()
	t := themeOf(c)
	if m.role == "user" {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			ui.Column().Style(s.MaxWidth(s.Percent(82)), s.Padding(5, 10), s.Radius(t.Space(1.5)), s.Background(s.Palette.
				Accent.Alpha(0.14))).Children(func() {
				ui.Text(m.text).Style(s.FontSize(12.5), s.TextColor(s.Palette.Text)).Selectable()
			})
		})
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		ui.Text("AI").Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.FontWeight(s.Bold))
		for _, note := range m.tools {
			ui.Text(note).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(note)
		}
		if m.text != "" {
			if m.done {
				markdown.View(m.text, &a.ai.Chat.md).Style(s.Width(s.Fill))
			} else {
				markdown.Stream(m.text, true, &a.ai.Chat.md).Style(s.Width(s.Fill))
			}
		}
		if m.err != "" {
			ui.Text(m.err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(m.err)
		}
		if m.done && m.text != "" {
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				iconButtonPlain(iconCopy, locales.AiCopy(), s.Palette.TextMuted).OnClick(func() {
					c.WriteClipboard(m.text)
				})
				if sql, ok := ai.ExtractSQL(m.text); ok {
					ui.Button(locales.AiInsertSQL()).OnClick(func() {
						a.insertAISQL(m.text)
					})
					ui.Button(locales.AiCopySQL()).OnClick(func() {
						c.WriteClipboard(sql)
					})
				}
			})
		}
	})
}

// currentAIConversationTitle 返回当前会话的标题（空 = 新会话）。
func (a *root) currentAIConversationTitle() string {
	for _, conv := range a.ai.Chat.store.Conversations {
		if conv.ID == a.ai.Chat.convID {
			if conv.Title != "" {
				return conv.Title
			}
			return app.AIConversationTitle(conv.Messages)
		}
	}
	return ""
}

// aiHistoryList 是面板内的会话历史列表：按最近消息时间倒排，搜索 + 滚动分页。
func (a *root) aiHistoryList() {
	c := ui.Current()
	st := &a.ai.Chat
	t := themeOf(c)
	convs := append([]app.AIConversation(nil), st.store.Conversations...)
	sort.SliceStable(convs, func(i, j int) bool {
		if convs[i].UpdatedAt != convs[j].UpdatedAt {
			return convs[i].UpdatedAt > convs[j].UpdatedAt
		}
		if convs[i].CreatedAt != convs[j].CreatedAt {
			return convs[i].CreatedAt > convs[j].CreatedAt
		}
		return convs[i].ID > convs[j].ID
	})
	titleOf := func(conv app.AIConversation) string {
		if conv.Title != "" {
			return conv.Title
		}
		if title := app.AIConversationTitle(conv.Messages); title != "" {
			return title
		}
		return locales.AiNewConversation()
	}
	if q := strings.ToLower(strings.TrimSpace(st.historyQuery.Peek())); q != "" {
		filtered := convs[:0]
		for _, conv := range convs {
			if strings.Contains(strings.ToLower(titleOf(conv)), q) {
				filtered = append(filtered, conv)
			}
		}
		convs = filtered
	}
	if st.historyLimit < 20 {
		st.historyLimit = 20
	}
	if st.historyScroll.MaxY() > 0 && st.historyScroll.Y() >= st.historyScroll.MaxY()-24 &&
		st.historyLimit < len(convs) {
		st.historyLimit += 20
	}
	if st.historyLimit > len(convs) {
		st.historyLimit = len(convs)
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		ui.Text(locales.AiHistory()).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted))
		ui.TextInput(st.historyQuery).Placeholder(locales.AiSearchConversations()).Style(s.FontSize(11.5), s.Radius(t.Space(1))).OnChange(func() {
			st.historyLimit = 20
			st.historyScroll.ScrollTo(0, 0)
		})
		ui.ScrollView().TrackScroll(st.historyScroll).Style(s.Width(s.Fill), s.Height(180)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(1), s.Padding(0, 12, 0, 0)).Children(func() {
				if len(convs) == 0 {
					ui.Text(locales.AiNoMatches()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
					return
				}
				limit := st.historyLimit
				if limit > len(convs) {
					limit = len(convs)
				}
				for _, conv := range convs[:limit] {
					label := titleOf(conv)
					btn := ui.ButtonBase().Label(label).Style(s.Justify(s.Start), s.Padding(3, 6), s.Radius(t.Space(1)))
					if conv.ID == st.convID {
						btn.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
					} else {
						btn.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
					}
					btn.Children(func() {
						txt := ui.Text(label).Style(s.FontSize(11.5), s.SingleLine(true))
						if conv.ID == st.convID {
							txt.Style(s.FontWeight(s.Bold)).Style(s.TextColor(s.Palette.Accent))
						}
					})
					btn.OnClick(func() {
						a.stopAI()
						a.selectAIConversation(conv.ID, true)
						st.showHistory = false
					})
				}
				if limit < len(convs) {
					ui.Text(locales.AiLoadMoreHint()).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
			})
		})
	})
}
