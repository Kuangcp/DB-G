package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
	mcpserver "db-g/mcp"
)

// mcpState 是设置页「MCP」分区的瞬态状态。
type mcpState struct {
	Prefs     app.MCPPrefs
	PrefsPath string
	Manager   *mcpserver.Manager
	Warn      string
	ShowToken bool
	// AllowScroll 固定高度数据源列表的滚动位置；数据源多时不拉长设置页。
	AllowScroll *ui.ScrollState
}

const mcpAllowListHeight float32 = 200

func (a *root) initMCP(path string) {
	a.mcp.PrefsPath = path
	a.mcp.Prefs, a.mcp.Warn = app.LoadMCPPrefs(path, a.ai.Vault)
	if a.store != nil {
		a.mcp.Manager = mcpserver.NewManager(a.store, a.history, app.Version())
	}
}

// applyMCP 按当前设置启动/停止 MCP。只有 GUI 窗口 attach 后才会走到这里。
func (a *root) applyMCP() {
	if a.mcp.Manager == nil {
		return
	}
	prefs := a.mcp.Prefs
	if !prefs.Enabled {
		a.mcp.Manager.Apply(mcpserver.Config{Enabled: false})
		a.settingsChanged()
		return
	}
	if strings.TrimSpace(prefs.Token) == "" {
		if prefs.TokenEnc != "" {
			// 密文在但解不开：不静默换令牌，否则已有客户端会莫名其妙失效。
			a.mcp.Manager.Apply(mcpserver.Config{Enabled: false})
			a.setSettingsNotice("mcp", locales.McpTokenUnavailable(a.mcp.Warn), true)
			a.settingsChanged()
			return
		}
		generated, err := app.EnsureMCPToken(&prefs, a.ai.Vault)
		if err != nil {
			a.setSettingsNotice("mcp", locales.McpTokenUnavailable(err.Error()), true)
			a.settingsChanged()
			return
		}
		if generated {
			a.mcp.Prefs = prefs
			a.saveMCPPrefs()
		}
	}
	err := a.mcp.Manager.Apply(mcpserver.Config{
		Enabled: true,
		Port:    prefs.Port,
		Allow:   prefs.Allow,
		Token:   prefs.Token,
	})
	if err != nil {
		a.setSettingsNotice("mcp", locales.McpStartFailed(err.Error()), true)
	} else {
		a.setSettingsNotice("mcp", "", false)
	}
	a.settingsChanged()
}

func (a *root) saveMCPPrefs() {
	if a.mcp.PrefsPath == "" {
		return
	}
	if err := app.SaveMCPPrefs(a.mcp.PrefsPath, a.ai.Vault, a.mcp.Prefs); err != nil {
		a.setSettingsNotice("mcp", locales.McpSaveFailed(err.Error()), true)
	}
}

func (a *root) setMCPEnabled(on bool) {
	a.mcp.Prefs.Enabled = on
	a.saveMCPPrefs()
	a.applyMCP()
}

func (a *root) setMCPPort(port int) {
	a.mcp.Prefs.Port = port
	a.mcp.Prefs = app.NormalizeMCPPrefs(a.mcp.Prefs)
	a.saveMCPPrefs()
	a.applyMCP()
}

func (a *root) setMCPAllow(id string, on bool) {
	allow := a.mcp.Prefs.Allow[:0]
	found := false
	for _, existing := range a.mcp.Prefs.Allow {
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
	a.mcp.Prefs.Allow = allow
	if !on && a.mcp.Manager != nil {
		a.mcp.Manager.Forget(id)
	}
	a.saveMCPPrefs()
	a.applyMCP()
}

func (a *root) rotateMCPToken() {
	token, err := app.NewMCPToken()
	if err != nil {
		a.setSettingsNotice("mcp", locales.McpTokenUnavailable(err.Error()), true)
		return
	}
	a.mcp.Prefs.Token = token
	a.mcp.Prefs.TokenEnc = ""
	a.saveMCPPrefs()
	a.applyMCP()
}

func (a *root) mcpSection() {
	c := ui.Current()
	cr := controlRadius()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.McpTitle()).Style(s.FontWeight(s.Bold))
		ui.Text(locales.McpReadonlyBadge()).Style(s.FontSize(11), s.TextColor(s.Palette.Success))
		ui.Spacer()
	})
	ui.Text(locales.McpHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Text(locales.McpGuiOnly()).Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
	ui.Text(locales.McpReadonlyHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	enabled := ui.NewSignal(a.mcp.Prefs.Enabled)
	ui.Checkbox(enabled, locales.McpEnable()).OnChange(func() {
		a.setMCPEnabled(enabled.Peek())
	})

	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.McpPort()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Width(90))
		port := ui.NewSignal(float64(a.mcp.Prefs.Port))
		bindChange(port, func(v float64) { a.setMCPPort(int(v)) })
		ui.NumberInput(port, 1024, 65535, 1).
			Label(locales.McpPortLabel()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Text(locales.McpPortHint(a.mcp.Prefs.Port)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})

	ui.Text(locales.McpStatus()).Style(s.FontWeight(s.Bold))
	if a.mcp.Manager != nil {
		status := a.mcp.Manager.Status()
		switch {
		case status.Running:
			ui.Text(locales.McpStatusRunning(status.URL)).Style(s.FontSize(11), s.TextColor(s.Palette.Success), s.SingleLine(true))
		case status.Err != "":
			ui.Text(locales.McpStatusError(status.Err)).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(status.Err)
		default:
			ui.Text(locales.McpStatusStopped()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
	}
	if a.mcp.Warn != "" {
		ui.Text(a.mcp.Warn).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(a.mcp.Warn)
	}

	ui.Divider()
	ui.Text(locales.McpAllow()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.McpAllowHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	if a.mcp.AllowScroll == nil {
		a.mcp.AllowScroll = ui.NewScrollState()
	}
	var eligibleProfiles []app.ConnProfile
	if a.store != nil {
		for _, p := range a.store.List() {
			if mcpserver.Eligible(p) {
				eligibleProfiles = append(eligibleProfiles, p)
			}
		}
	}
	if len(eligibleProfiles) == 0 {
		ui.Text(locales.McpNoEligible()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	} else {
		ui.ScrollView().TrackScroll(a.mcp.AllowScroll).
			Style(s.Width(s.Fill), s.Height(mcpAllowListHeight), s.Background(s.Palette.Background),
				s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(cr)).
			Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(2)).Children(func() {
					for _, p := range eligibleProfiles {
						p := p
						on := ui.NewSignal(slicesContains(a.mcp.Prefs.Allow, p.ID))
						ui.Checkbox(on, p.Name).Tooltip(p.Kind).OnChange(func() {
							a.setMCPAllow(p.ID, on.Peek())
						})
					}
				})
			})
	}

	ui.Divider()
	ui.Text(locales.McpToken()).Style(s.FontWeight(s.Bold))
	if strings.TrimSpace(a.mcp.Prefs.Token) == "" {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(locales.McpTokenMissing()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			ui.Spacer()
			ui.Button(locales.McpRotateToken()).Style(s.FontSize(11)).OnClick(func() {
				a.rotateMCPToken()
			})
		})
	} else {
		token := a.mcp.Prefs.Token
		shown := token
		if !a.mcp.ShowToken {
			shown = strings.Repeat("•", min(len(token), 32))
		}
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(shown).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			ui.Spacer()
			showLabel := locales.McpShowToken()
			if a.mcp.ShowToken {
				showLabel = locales.McpHideToken()
			}
			ui.Button(showLabel).Style(s.FontSize(11)).OnClick(func() {
				a.mcp.ShowToken = !a.mcp.ShowToken
				a.settingsChanged()
			})
			ui.Button(locales.McpCopyToken()).Style(s.FontSize(11)).OnClick(func() {
				c.WriteClipboard(token)
			})
			ui.Button(locales.McpRotateToken()).Style(s.FontSize(11)).OnClick(func() {
				a.rotateMCPToken()
			})
		})
	}
	ui.Text(locales.McpTokenHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	ui.Divider()
	ui.Text(locales.McpCopyConfig()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.McpClientConfigHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	if cfg, err := mcpserver.ClientConfig(a.mcp.Prefs.Port, a.mcp.Prefs.Token); err == nil {
		ui.Button(locales.McpCopyConfig()).Style(s.Radius(cr)).Disabled(a.mcp.Prefs.Token == "").OnClick(func() {
			c.WriteClipboard(cfg)
		})
	}
	ui.Text(locales.McpCopyStdioConfig()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.McpStdioHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	configDir := ""
	if app.ConfigDirOverridden() {
		configDir = app.AppConfigDir()
	}
	if cfg, err := mcpserver.ClientConfigStdio("db-g", configDir); err == nil {
		ui.Button(locales.McpCopyStdioConfig()).Style(s.Radius(cr)).Disabled(a.mcp.Prefs.Token == "").OnClick(func() {
			c.WriteClipboard(cfg)
		})
	}
	a.settingsNoticeLine("mcp")
}

func slicesContains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
