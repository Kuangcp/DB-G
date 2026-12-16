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
			a.ai.ChatVersion.Get()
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
					if st.approval != nil || st.streaming {
						a.stopAI()
					}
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
			// 跟随底部要 untracked：这个 Dynamic 会重建面板，若把滚动位置读成
			// 依赖，滚轮/拖动每动一下都会重建整块内容，滚动条在拖动中途被换掉，
			// 表现就是「拖不动」。
			if ui.Untrack(func() bool { return st.scroll.Y() >= st.scroll.MaxY() }) {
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
			if st.approval != nil {
				a.aiApprovalView(st.approval)
			}
			if st.preparing {
				ui.Text(locales.AiPreparingContext()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
			if !st.lint.Empty() {
				showAILintButton(a, st.lint)
			}
			if st.err != "" {
				ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Text(st.err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true), s.Grow(1)).Tooltip(st.err)
					iconButtonPlain(iconClose, locales.CommonClose(), s.Palette.TextMuted).OnClick(func() {
						st.err = ""
						a.bumpAIChat()
					})
				})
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
			a.ai.ChatVersion.Get()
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
				if a.canResumeAI() {
					ui.Button(locales.AiResume()).Style(s.FontSize(11)).OnClick(func() {
						a.resumeAIChat()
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
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("AI").Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.FontWeight(s.Bold))
			if m.budget != "" {
				ui.Spacer()
				ui.Text(m.budget).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(m.budget)
			}
		})
		if len(m.cards) > 0 {
			for i := range m.cards {
				a.aiToolCardView(&m.cards[i])
			}
		} else {
			for _, note := range m.tools {
				ui.Text(note).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(note)
			}
		}
		if m.text != "" {
			if m.done {
				markdown.View(m.text, &a.ai.Chat.md).Style(s.Width(s.Fill))
			} else {
				markdown.Stream(m.text, true, &a.ai.Chat.md).Style(s.Width(s.Fill))
			}
		}
		if m.err != "" {
			ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
				ui.Text(m.err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true), s.Grow(1)).Tooltip(m.err)
				iconButtonPlain(iconClose, locales.CommonClose(), s.Palette.TextMuted).OnClick(func() {
					m.err = ""
					if a.ai.Chat.err != "" {
						a.ai.Chat.err = ""
					}
					a.saveAIChat()
					a.bumpAIChat()
				})
			})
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

func (a *root) aiApprovalView(ap *aiApproval) {
	if ap == nil {
		return
	}
	t := themeOf(ui.Current())
	ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(6, 8), s.Radius(t.Space(1)),
		s.Background(s.Palette.Warning.Alpha(0.10)), s.BorderWidth(1), s.BorderColor(s.Palette.Warning)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			iconChild(iconTerminal, s.Palette.Warning)
			ui.Text(locales.AiApprovalTitle()).Style(s.FontSize(11), s.FontWeight(s.Bold))
			ui.Spacer()
			ui.Text(ap.Call.Name).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
		})
		ui.Text(locales.AiApprovalHint()).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
		if ap.AllowTool != nil {
			ui.Checkbox(ap.AllowTool, locales.AiApprovalAllowTool()).Style(s.FontSize(10.5))
		}
		if ap.AllowAll != nil {
			ui.Checkbox(ap.AllowAll, locales.AiApprovalAllowAll()).Style(s.FontSize(10.5))
		}
		if len(a.settings.Chords["aiApprove"]) > 0 {
			ui.Text(locales.AiApprovalShortcut(a.chordText("aiApprove"))).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
		}
		if args := formatAgentArgs(ap.Call.Arguments); args != "" {
			ui.Text(args).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(ap.Call.Arguments)
		}
		ui.Row().Style(s.Gap(6), s.Justify(s.End)).Children(func() {
			ui.Button(locales.AiDeny()).Style(s.FontSize(11)).OnClick(func() {
				a.resolveAgentApproval(false)
			})
			ui.PrimaryButton(locales.AiApprove()).Style(s.FontSize(11)).OnClick(func() {
				a.resolveAgentApproval(true)
			})
		})
	})
}

func (a *root) aiToolCardView(card *aiToolCard) {
	c := ui.Current()
	t := themeOf(c)
	statusColor, statusLabel := s.Palette.TextMuted, locales.AiToolStopped()
	statusIcon := iconTerminal
	switch card.Status {
	case "running":
		statusColor, statusLabel, statusIcon = s.Palette.Accent, locales.AiToolRunning(), iconTerminal
	case "ok":
		statusColor, statusLabel, statusIcon = s.Palette.Success, locales.AiToolOK(), iconCheck
	case "error":
		statusColor, statusLabel, statusIcon = s.Palette.Danger, locales.AiToolError(), iconClose
	case "denied":
		statusColor, statusLabel, statusIcon = s.Palette.Warning, locales.AiToolDenied(), iconClose
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(3), s.Padding(5, 7), s.Radius(t.Space(1)),
		s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
			iconChild(statusIcon, statusColor)
			ui.Text(card.Name).Style(s.FontSize(11), s.FontWeight(s.Bold))
			ui.Text(statusLabel).Style(s.FontSize(10), s.TextColor(statusColor))
			if card.Cached {
				ui.Text(locales.AiToolCached()).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
			}
			if card.Truncated {
				ui.Text(locales.AiToolTruncated()).Style(s.FontSize(10), s.TextColor(s.Palette.Warning))
			}
			ui.Spacer()
			if card.DurMS > 0 || card.Bytes > 0 {
				ui.Text(locales.AiToolMeta(int(card.DurMS), card.Bytes)).
					Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
			}
			if card.Round > 1 {
				ui.Text(locales.AiToolRound(card.Round)).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
			}
			if card.Full != "" || card.Result != "" {
				icon := iconChevronRight
				tip := locales.AiToolShow()
				if card.Expanded {
					icon = iconChevronDown
					tip = locales.AiToolHide()
				}
				iconButtonPlain(icon, tip, s.Palette.TextMuted).OnClick(func() {
					card.Expanded = !card.Expanded
					a.bumpAIChat()
				})
			}
		})
		if args := formatAgentArgs(card.Args); args != "" {
			ui.Text(args).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(card.Args)
		}
		if card.Evidence != "" {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(locales.AiToolEvidence()+" · "+card.Evidence).
					Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1)).Tooltip(card.Evidence)
				if card.EvidenceSQL != "" {
					ui.Button(locales.AiInsertSQL()).Style(s.FontSize(10)).OnClick(func() {
						if a.insertAISQL(card.EvidenceSQL) {
							a.bumpAIChat()
						}
					})
				}
			})
		}
		if card.Expanded {
			if card.Full != "" {
				ui.Text(card.Full).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted)).Selectable()
			} else if card.Result != "" {
				ui.Text(card.Result).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted)).Selectable()
			}
		} else if card.Result != "" {
			ui.Text(card.Result).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(card.Result)
		}
	})
}

func formatAgentArgs(raw string) string {
	args := strings.Join(strings.Fields(raw), " ")
	if r := []rune(args); len(r) > 120 {
		args = string(r[:120]) + "…"
	}
	return args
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
	// 同上：滚动位置不能进 Dynamic 的依赖，否则拖动滚动条时整块面板反复重建。
	// 加载更多用独立的 Watch 监听滚动位置，只为真正到底时重建一次。
	total := len(convs)
	ui.WatchFunc(func() bool {
		return st.historyScroll.MaxY() > 0 && st.historyScroll.Y() >= st.historyScroll.MaxY()-24
	}, func(near, _ bool) {
		if near && st.historyLimit < total {
			st.historyLimit += 20
			a.bumpAIChat()
		}
	}, nil)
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
