package ui

import (
	"context"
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
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiAssistant()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Text(locales.AiSettingsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})

	ui.Text(locales.AiBaseURL()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.TextInput(ptrSignal(&a.ai.Prefs.BaseURL)).
		Placeholder(app.DefaultAIBaseURL).
		Label(locales.AiBaseURLLabel()).
		Style(s.Radius(cr)).OnChange(func() {
		a.saveAIPrefs()
		a.invalidateAIModels()
	})
	ui.Text(locales.AiBaseURLHint()).Style(s.FontSize(11), s.TextColor(s.Palette.
		TextMuted))

	ui.Text(locales.AiAPIKey()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	passwordField(&a.ai.Prefs.APIKey, &a.ai.ShowKey, cr, "sk-…", "AI API Key", a.bumpSettings).OnChange(func() {
		a.saveAIPrefs()
		a.invalidateAIModels()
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
		ui.Combobox(ptrSignal(&a.ai.Prefs.Model), options).
			Placeholder(locales.AiSelectModel()).
			Label(locales.AiModelLabel()).
			Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill)).OnChange(func() {
			a.saveAIPrefs()
		})
	} else {
		ui.TextInput(ptrSignal(&a.ai.Prefs.Model)).
			Placeholder(locales.AiModelPlaceholder()).
			Label(locales.AiModelLabel()).
			Style(s.Radius(cr)).OnChange(func() {
			a.saveAIPrefs()
		})
	}

	// 任务级模型：留空继承聊天模型。
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiCompletionModel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(130))
		ui.Spacer()
		ui.TextInput(ptrSignal(&a.ai.Prefs.CompletionModel)).
			Placeholder(locales.AiModelInherit()).Label(locales.AiCompletionModel()).
			Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill)).OnChange(func() {
			a.saveAIPrefs()
		})
	})
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiFixModel()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(130))
		ui.Spacer()
		ui.TextInput(ptrSignal(&a.ai.Prefs.FixModel)).
			Placeholder(locales.AiModelInherit()).Label(locales.AiFixModel()).
			Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill)).OnChange(func() {
			a.saveAIPrefs()
		})
	})

	ui.Divider()
	ui.Text(locales.AiTaskParams()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.AiTaskParamsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	taskNum := func(label string, v *int, lo, hi, step int) {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(160))
			ui.Spacer()
			n := float64(*v)
			ui.NumberInput(ptrSignal(&n), float64(lo), float64(hi), float64(step)).
				Label(label).Style(s.Width(110), s.Radius(cr)).OnChange(func() {
				*v = int(n)
				a.saveAIPrefs()
			})
		})
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiChatTemperature()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(160))
		ui.Spacer()
		temp := a.ai.Prefs.ChatTemperature
		ui.NumberInput(ptrSignal(&temp), 0.1, 2, 0.1).
			Label(locales.AiChatTemperature()).Style(s.Width(110), s.Radius(cr)).OnChange(func() {
			a.ai.Prefs.ChatTemperature = temp
			a.saveAIPrefs()
		})
	})
	taskNum(locales.AiChatMaxTokens(), &a.ai.Prefs.ChatMaxTokens, 256, 32768, 64)
	taskNum(locales.AiCompletionMaxTokens(), &a.ai.Prefs.CompletionMaxTokens, 32, 4096, 32)
	taskNum(locales.AiFixMaxTokens(), &a.ai.Prefs.FixMaxTokens, 256, 8192, 64)
	taskNum(locales.AiRewriteMaxTokens(), &a.ai.Prefs.RewriteMaxTokens, 256, 8192, 64)

	// 推理强度：留空跟随服务端；调低可给最终回答留出更多输出额度。
	effortValues := []string{"", "minimal", "low", "medium", "high", "max"}
	effortLabels := []string{
		locales.AiReasoningAuto(), locales.AiReasoningMinimal(), locales.AiReasoningLow(),
		locales.AiReasoningMedium(), locales.AiReasoningHigh(), locales.AiReasoningMax(),
	}
	if a.ai.ReasoningLabel == "" {
		a.ai.ReasoningLabel = effortLabels[0]
		if i := slices.Index(effortValues, a.ai.Prefs.ReasoningEffort); i >= 0 {
			a.ai.ReasoningLabel = effortLabels[i]
		}
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiReasoningEffort()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(160))
		ui.Spacer()
		ui.Combobox(ptrSignal(&a.ai.ReasoningLabel), effortLabels).
			Label(locales.AiReasoningEffort()).
			Style(s.Width(160), s.Radius(cr)).OnChange(func() {
			if i := slices.Index(effortLabels, a.ai.ReasoningLabel); i >= 0 {
				a.ai.Prefs.ReasoningEffort = effortValues[i]
			}
			a.saveAIPrefs()
		})
	})
	ui.Text(locales.AiReasoningEffortHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	// 上下文窗口只影响提示词裁剪，不会改模型本身；0 表示用默认 8192。
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiContextWindow()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(160))
		win := float64(a.ai.Prefs.ContextWindow)
		if win <= 0 {
			win = float64(ai.DefaultContextWindow)
		}
		ui.NumberInput(ptrSignal(&win), 2048, 131072, 1024).
			Label(locales.AiContextWindowLabel()).Style(s.Width(110), s.Radius(cr)).OnChange(func() {
			a.ai.Prefs.ContextWindow = int(win)
			a.saveAIPrefs()
		})
		ui.Text(locales.AiContextWindowValue(ai.DefaultContextWindow)).Style(s.FontSize(11), s.TextColor(s.Palette.
			TextMuted))
	})
	ui.Text(locales.AiContextWindowHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	ui.Divider()
	ui.Text(locales.AiPrivacyHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))
	ui.Checkbox(ptrSignal(&a.ai.Prefs.AllowHistory), locales.AiAllowHistory()).OnChange(func() {
		a.saveAIPrefs()
	})
	ui.Checkbox(ptrSignal(&a.ai.Prefs.AllowErrorLogs), locales.AiAllowErrors()).OnChange(func() {
		a.saveAIPrefs()
	})
	ui.Checkbox(ptrSignal(&a.ai.Prefs.AllowSampleRows), locales.AiAllowSamples()).OnChange(func() {
		a.saveAIPrefs()
	})
	ui.Checkbox(ptrSignal(&a.ai.Prefs.AllowDDL), locales.AiAllowDDL()).OnChange(func() {
		a.saveAIPrefs()
	})
	ui.Checkbox(ptrSignal(&a.ai.Prefs.AITitle), locales.AiAutoTitle()).OnChange(func() {
		a.saveAIPrefs()
	})
	if a.ai.Warn != "" {
		ui.Text(a.ai.Warn).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(a.ai.Warn)
	}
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
	a.runBackground(func() {
		models, err = run()
	}, func() {
		apply(models, err)
		a.updateSettingsWindow()
	})
}
