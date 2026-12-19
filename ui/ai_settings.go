package ui

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/app"
	"db-g/locales"
)

// aiModelsTimeout 是 /models 请求的超时；失败就退回手动输入模型名。
const aiModelsTimeout = 8 * time.Second

// aiSection 是设置窗口的 AI 分区：先填服务地址与密钥，再选模型。
func (a *root) aiSection() {
	cr := controlRadius()
	t := themeOf(ui.Current())
	form := a.ai.Settings
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiAssistant()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Text(locales.AiSettingsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})

	ui.Text(locales.AiBaseURL()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.TextInput(form.BaseURL).
		Placeholder(app.DefaultAIBaseURL).
		Label(locales.AiBaseURLLabel()).
		Style(s.Radius(cr)).OnChange(func() {
		a.aiFormChanged()
		a.invalidateAIModels()
	})
	ui.Text(locales.AiBaseURLHint()).Style(s.FontSize(11), s.TextColor(s.Palette.
		TextMuted))

	ui.Text(locales.AiAPIKey()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// 密码框自己按 Fill 高度画眼睛按钮，必须给它一个有界的行高；
	// 直接放在滚动列里会塌成一条，占位文字和密文点重叠。
	ui.Box().Style(s.Height(t.Space(8))).Children(func() {
		passwordSignalField(form.APIKey, &a.ai.ShowKey, cr, "sk-…", "AI API Key", a.settingsChanged).OnChange(func() {
			a.aiFormChanged()
			a.invalidateAIModels()
		})
	})
	ui.Text(locales.AiAPIKeyHint()).Style(s.FontSize(11), s.TextColor(s.Palette.
		TextMuted))

	// 地址与密钥就绪后自动拉一次模型列表；失败/未返回时保留手动输入。
	a.maybeFetchAIModels()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiModel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		ui.Spacer()
		switch {
		case a.ai.ModelsLoading:
			ui.Spinner()
			ui.Text(locales.AiModelsLoading()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		case a.ai.ModelsErr != "":
			ui.Text(locales.AiModelsFailed()).Style(s.FontSize(11), s.TextColor(s.Palette.Warning), s.SingleLine(true)).Tooltip(a.ai.ModelsErr)
		case len(a.ai.Models) > 0:
			ui.Text(locales.AiModelsReady()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		iconButtonPlain(iconRefresh, locales.AiFetchModels(), s.Transparent).
			Disabled(a.ai.ModelsLoading || strings.TrimSpace(a.ai.Prefs.BaseURL) == "").OnClick(func() {
			a.fetchAIModels()
		})
	})
	options := a.aiModelOptions()
	if len(options) > 0 {
		ui.Combobox(form.Model, options).
			Placeholder(locales.AiSelectModel()).
			Label(locales.AiModelLabel()).
			Style(s.Radius(cr), s.Width(s.Fill)).OnChange(func() {
			a.aiFormChanged()
		})
	} else {
		ui.TextInput(form.Model).
			Placeholder(locales.AiModelPlaceholder()).
			Label(locales.AiModelLabel()).
			Style(s.Radius(cr)).OnChange(func() {
			a.aiFormChanged()
		})
	}

	// 任务级模型：留空继承聊天模型。
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiCompletionModel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(130))
		ui.Spacer()
		ui.TextInput(form.CompletionModel).
			Placeholder(locales.AiModelInherit()).Label(locales.AiCompletionModel()).
			Style(s.Radius(cr), s.Width(s.Fill)).OnChange(func() {
			a.aiFormChanged()
		})
	})
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiFixModel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(130))
		ui.Spacer()
		ui.TextInput(form.FixModel).
			Placeholder(locales.AiModelInherit()).Label(locales.AiFixModel()).
			Style(s.Radius(cr), s.Width(s.Fill)).OnChange(func() {
			a.aiFormChanged()
		})
	})

	ui.Divider()
	ui.Text(locales.AiTaskParams()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.AiTaskParamsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	taskNum := func(label string, sig *ui.Signal[float64], lo, hi, step int) {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(160))
			ui.Spacer()
			ui.NumberInput(sig, float64(lo), float64(hi), float64(step)).
				Label(label).Style(s.Width(110), s.Radius(cr)).OnChange(func() {
				a.aiFormChanged()
			})
		})
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiChatTemperature()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(160))
		ui.Spacer()
		ui.NumberInput(form.ChatTemp, 0.1, 2, 0.1).
			Label(locales.AiChatTemperature()).Style(s.Width(110), s.Radius(cr)).OnChange(func() {
			a.aiFormChanged()
		})
	})
	taskNum(locales.AiChatMaxTokens(), form.ChatMax, 256, 32768, 64)
	taskNum(locales.AiCompletionMaxTokens(), form.CompletionMax, 32, 4096, 32)
	taskNum(locales.AiFixMaxTokens(), form.FixMax, 256, 8192, 64)
	taskNum(locales.AiRewriteMaxTokens(), form.RewriteMax, 256, 8192, 64)

	// 推理强度：留空跟随服务端；调低可给最终回答留出更多输出额度。
	effortLabels := aiReasoningLabels()
	a.ai.ReasoningLabel = aiReasoningLabel(a.ai.Prefs.ReasoningEffort)
	reasonSel := ui.NewSignal(a.ai.ReasoningLabel)
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiReasoningEffort()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(160))
		ui.Spacer()
		ui.Combobox(reasonSel, effortLabels).
			Label(locales.AiReasoningEffort()).
			Style(s.Width(160), s.Radius(cr)).OnChange(func() {
			a.ai.ReasoningLabel = reasonSel.Peek()
			a.ai.Prefs.ReasoningEffort = aiReasoningEffort(a.ai.ReasoningLabel)
			a.saveAIPrefs()
		})
	})
	ui.Text(locales.AiReasoningEffortHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	// 上下文窗口只影响提示词裁剪，不会改模型本身；0 表示用默认 8192。
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiContextWindow()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(160))
		ui.NumberInput(form.ContextWindow, 2048, 131072, 1024).
			Label(locales.AiContextWindowLabel()).Style(s.Width(110), s.Radius(cr)).OnChange(func() {
			a.aiFormChanged()
		})
		ui.Text(locales.AiContextWindowValue(ai.DefaultContextWindow)).Style(s.FontSize(11), s.TextColor(s.Palette.
			TextMuted))
	})
	ui.Text(locales.AiContextWindowHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	ui.Divider()
	ui.Text(locales.AiAgentTitle()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.AiAgentBudgetHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Checkbox(form.AgentApproval, locales.AiAgentApproval()).OnChange(func() { a.aiFormChanged() })
	taskNum(locales.AiAgentMaxRounds(), form.AgentRounds, 1, 12, 1)
	taskNum(locales.AiAgentMaxToolCalls(), form.AgentToolCalls, 1, 16, 1)
	taskNum(locales.AiAgentMaxTotalToolCalls(), form.AgentTotalCalls, 1, 32, 1)
	taskNum(locales.AiAgentMaxToolResultTokens(), form.AgentResultTokens, 1000, 32000, 500)
	taskNum(locales.AiAgentMaxRunSeconds(), form.AgentRunSeconds, 30, 3600, 30)
	taskNum(locales.AiAgentMaxTotalTokens(), form.AgentTotalTokens, 8000, 2000000, 10000)
	taskNum(locales.AiAgentMaxOutputTokens(), form.AgentOutputTokens, 1000, 200000, 1000)
	ui.Checkbox(form.AgentRestrict, locales.AiAgentRestrictConnections()).Tooltip(locales.AiAgentRestrictHint()).OnChange(func() {
		a.aiFormChanged()
	})
	ui.Text(locales.AiAgentRestrictHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	if form.AgentRestrict.Peek() {
		a.aiAgentAllowList()
	}
	ui.Divider()
	ui.Text(locales.AiMCPClientsTitle()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.AiMCPClientsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.TextArea(form.MCPClients).Lines(4, 10).Style(s.Width(s.Fill))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Spacer()
		ui.Button(locales.AiMCPClientsApply()).Style(s.FontSize(11)).OnClick(func() {
			a.applyMCPClients()
		})
	})

	ui.Divider()
	ui.Text(locales.AiPrivacyHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))
	ui.Checkbox(form.AllowHistory, locales.AiAllowHistory()).OnChange(func() { a.aiFormChanged() })
	ui.Checkbox(form.AllowErrorLogs, locales.AiAllowErrors()).OnChange(func() { a.aiFormChanged() })
	ui.Checkbox(form.AllowSampleRows, locales.AiAllowSamples()).OnChange(func() { a.aiFormChanged() })
	ui.Checkbox(form.AllowDDL, locales.AiAllowDDL()).OnChange(func() { a.aiFormChanged() })
	ui.Checkbox(form.EnableTools, locales.AiEnableTools()).Tooltip(locales.AiEnableToolsHint()).OnChange(func() { a.aiFormChanged() })
	ui.Text(locales.AiEnableToolsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Checkbox(form.AllowInstructions, locales.AiAllowInstructions()).Tooltip(locales.AiInstructionsHint()).OnChange(func() { a.aiFormChanged() })
	ui.Text(locales.AiInstructionsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiProjectRoot()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Width(130))
		ui.Spacer()
		ui.TextInput(form.ProjectRoot).
			Placeholder(locales.AiProjectRootPlaceholder()).Label(locales.AiProjectRoot()).
			Style(s.Radius(cr), s.Width(s.Fill)).OnChange(func() { a.aiFormChanged() })
	})
	ui.Text(locales.AiProjectRootHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Checkbox(form.AllowSkills, locales.AiAllowSkills()).Tooltip(locales.AiSkillsHint()).OnChange(func() { a.aiFormChanged() })
	ui.Text(locales.AiSkillsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Checkbox(form.AITitle, locales.AiAutoTitle()).OnChange(func() { a.aiFormChanged() })
	a.aiContextSection()
	if a.ai.Warn != "" {
		ui.Text(a.ai.Warn).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(a.ai.Warn)
	}
}

// aiAgentAllowList 渲染 agent 可见数据源的多选列表；只列出支持会话只读的连接。
func (a *root) aiAgentAllowList() {
	if a.store == nil {
		return
	}
	ui.Text(locales.AiAgentAllowedConnections()).Style(s.FontSize(12), s.FontWeight(s.Bold))
	rows := 0
	for _, p := range a.store.List() {
		if p.AIContextStrict || !app.SupportsReadOnly(p) {
			continue
		}
		rows++
		p := p
		on := ui.NewSignal(a.agentConnAllowed(p.ID))
		ui.Checkbox(on, p.Name+" · "+p.Kind).Style(s.FontSize(11)).OnChange(func() {
			a.setAgentAllowed(p.ID, on.Peek())
		})
	}
	if rows == 0 {
		ui.Text(locales.AiAgentAllowedEmpty()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	}
}

func (a *root) setAgentAllowed(id string, on bool) {
	allow := a.ai.Prefs.AgentAllowedConnections[:0]
	found := false
	for _, existing := range a.ai.Prefs.AgentAllowedConnections {
		if existing == id {
			found = true
			if on {
				allow = append(allow, existing)
			}
			continue
		}
		allow = append(allow, existing)
	}
	if on && !found {
		allow = append(allow, id)
	}
	a.ai.Prefs.AgentAllowedConnections = allow
	a.aiFormChanged()
}

func (a *root) applyMCPClients() {
	raw := strings.TrimSpace(a.ai.Settings.MCPClients.Peek())
	if raw == "" {
		raw = "[]"
	}
	var servers []app.MCPClientServer
	if err := json.Unmarshal([]byte(raw), &servers); err != nil {
		a.ai.Warn = locales.AiMCPClientsInvalid(err.Error())
		a.settingsChanged()
		return
	}
	servers = app.NormalizeMCPClientServers(servers)
	a.ai.Prefs.MCPClientServers = servers
	if servers == nil {
		servers = []app.MCPClientServer{}
	}
	if data, err := json.MarshalIndent(servers, "", "  "); err == nil {
		a.ai.Settings.MCPClients.Set(string(data))
	}
	a.ai.Warn = ""
	a.saveAIPrefs()
	a.settingsChanged()
}

// aiFormChanged 把 AI 设置表单写回持久化偏好并落盘。
func (a *root) aiFormChanged() {
	a.ai.Settings.write(&a.ai.Prefs)
	a.saveAIPrefs()
}

// invalidateAIModels 丢弃旧的模型列表；地址/密钥改动后重新自动获取。
func (a *root) invalidateAIModels() {
	a.ai.ModelsSeq++
	a.ai.Models, a.ai.ModelsKey, a.ai.ModelsErr = nil, "", ""
	a.ai.ModelsLoading = false
}

// aiModelsFingerprint 标识一次模型列表请求；密钥不会出现在日志里。
func (a *root) aiModelsFingerprint() string {
	return strings.TrimSpace(a.ai.Prefs.BaseURL) + "\x00" + a.ai.Prefs.APIKey
}

// aiCanFetchModels 报告当前配置是否值得请求 /models：填了密钥，
// 或者指向本机 Ollama（本地服务通常不需要密钥）。
func (a *root) aiCanFetchModels() bool {
	base := strings.TrimSpace(a.ai.Prefs.BaseURL)
	if base == "" {
		return false
	}
	if strings.TrimSpace(a.ai.Prefs.APIKey) != "" {
		return true
	}
	return strings.Contains(base, "127.0.0.1") || strings.Contains(base, "localhost") ||
		strings.Contains(base, "[::1]")
}

// maybeFetchAIModels 在设置页首次显示、或地址/密钥改完后自动拉一次列表。
func (a *root) maybeFetchAIModels() {
	if a.headless() && a.ai.TestProvider == nil {
		return // headless 测试不主动访问网络
	}
	if a.ai.ModelsLoading || len(a.ai.Models) > 0 || a.ai.ModelsErr != "" {
		return
	}
	if !a.aiCanFetchModels() || a.ai.ModelsKey == a.aiModelsFingerprint() {
		return
	}
	a.fetchAIModels()
}

// aiModelOptions 返回下拉选项；把当前手填的模型也放进去，避免被列表吞掉。
func (a *root) aiModelOptions() []string {
	opts := append([]string(nil), a.ai.Models...)
	if m := strings.TrimSpace(a.ai.Prefs.Model); m != "" && !slices.Contains(opts, m) {
		opts = append([]string{m}, opts...)
	}
	return opts
}

// fetchAIModels 通过 OpenAI 协议的 GET /models 获取模型列表；失败时 UI 退回手动输入。
func (a *root) fetchAIModels() {
	base := strings.TrimSpace(a.ai.Prefs.BaseURL)
	if base == "" {
		a.ai.ModelsErr = locales.AiBaseURLRequired()
		return
	}
	key := a.aiModelsFingerprint()
	apiKey := a.ai.Prefs.APIKey
	testProvider := a.ai.TestProvider
	a.ai.ModelsSeq++
	seq := a.ai.ModelsSeq
	a.ai.ModelsKey = key
	a.ai.ModelsLoading, a.ai.ModelsErr = true, ""
	run := func() ([]string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), aiModelsTimeout)
		defer cancel()
		if testProvider != nil {
			return testProvider.Models(ctx)
		}
		provider := ai.NewOpenAIProvider(ai.OpenAIConfig{BaseURL: base, APIKey: apiKey})
		return provider.Models(ctx)
	}
	apply := func(models []string, err error) {
		if a.ai.ModelsSeq != seq {
			return
		}
		a.ai.ModelsLoading = false
		if err != nil {
			a.ai.Models, a.ai.ModelsErr = nil, err.Error()
			return
		}
		a.ai.Models, a.ai.ModelsErr = models, ""
		if len(models) == 0 {
			a.ai.ModelsErr = locales.AiNoModelsReturned()
		}
	}
	var (
		models []string
		err    error
	)
	a.runBackgroundLight(func() {
		models, err = run()
	}, func() {
		apply(models, err)
		a.updateSettingsWindow()
	})
}
