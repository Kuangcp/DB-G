package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// healthState 是「设置 → 调试 → 健康检查」的内存状态（不落盘，除偏好外）。
type healthState struct {
	Path   string // health.json
	Prefs  app.HealthPrefs
	Report app.HealthReport
	Probes map[string]app.ProbeResult
	Busy   bool

	// 最近错误按 1 秒 TTL 缓存：设置页每帧都渲染，不能每帧读日志文件。
	Recent   []app.LogEntry
	RecentAt time.Time
}

// recentLogErrors 返回缓存的最近错误（1 秒内复用）。
func (a *root) recentLogErrors(limit int) []app.LogEntry {
	if time.Since(a.health.RecentAt) > time.Second {
		a.health.Recent, _ = app.RecentLogErrors(app.LogPath(), 20)
		a.health.RecentAt = time.Now()
	}
	if limit > len(a.health.Recent) {
		limit = len(a.health.Recent)
	}
	return a.health.Recent[:limit]
}

// healthItemLabel 把 app 的稳定 key 翻成当前语言。
func healthItemLabel(key string) string {
	switch key {
	case app.HealthConfigDir:
		return locales.HealthItemConfigDir()
	case app.HealthLogFile:
		return locales.HealthItemLogFile()
	case app.HealthStore:
		return locales.HealthItemStore()
	case app.HealthSecretKey:
		return locales.HealthItemSecretKey()
	case app.HealthExternalSQL:
		return locales.HealthItemExternalSQL()
	case app.HealthResultPrefs:
		return locales.HealthItemResultPrefs()
	case app.HealthResultBudget:
		return locales.HealthItemResultBudget()
	}
	return key
}

// runHealthChecks 重新跑本地检查并记日志；不弹窗，结果只进设置页。
func (a *root) runHealthChecks() {
	storePath := ""
	if a.store != nil {
		storePath = a.store.Path()
	}
	a.health.Report = app.RunHealthChecks(storePath, app.LogPath())
	for _, it := range a.health.Report.Items {
		if it.State == app.HealthOK {
			continue
		}
		app.LogWarn("health", "check degraded", "item", it.Key, "detail", it.Detail)
	}
}

// saveHealthPrefs 持久化探测偏好；写失败只提示，不阻断。
func (a *root) saveHealthPrefs() {
	a.health.Prefs = app.NormalizeHealthPrefs(a.health.Prefs)
	if a.health.Path == "" {
		return
	}
	if err := app.SaveHealthPrefs(a.health.Path, a.health.Prefs); err != nil {
		a.setSettingsNotice("health", err.Error(), true)
	}
}

// probeConnAsync 在后台探测一个连接；结果回投 UI 线程。只做可达性检查，不建会话。
func (a *root) probeConnAsync(p app.ConnProfile) {
	a.probeOne(p, nil)
}

// probeOne 探测一个连接，done（可为 nil）在结果写回后调用。
func (a *root) probeOne(p app.ConnProfile, done func()) {
	if a.health.Probes == nil {
		a.health.Probes = map[string]app.ProbeResult{}
	}
	var res app.ProbeResult
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		res = app.ProbeConn(ctx, p)
	}, func() {
		a.health.Probes[p.ID] = res
		app.LogInfo("health", "probe", "kind", p.Kind, "name", p.Name,
			"ok", res.OK, "latency_ms", res.Latency.Milliseconds(), "err", res.Err)
		a.updateSettingsWindow()
		if done != nil {
			done()
		}
	})
}

// probeSeq 顺序探测（同一时刻最多一个）。
func (a *root) probeSeq(conns []app.ConnProfile, i int) {
	if i >= len(conns) {
		a.health.Busy = false
		return
	}
	a.probeOne(conns[i], func() { a.probeSeq(conns, i+1) })
}

// probeAllConnections 探测全部数据源（顺序执行）。
func (a *root) probeAllConnections() {
	if a.store == nil {
		return
	}
	conns := a.store.List()
	if len(conns) == 0 {
		return
	}
	a.health.Busy = true
	a.probeSeq(conns, 0)
}

// RunStartupHealthCheck 在窗口就绪后跑一次健康检查；如已开启启动探测，
// 按最近使用排序探测最多 ProbeCount 个连接。失败只体现在 Tooltip 与设置页。
func (a *root) RunStartupHealthCheck() {
	a.runHealthChecks()
	if !a.health.Prefs.ProbeOnStartup || a.store == nil {
		return
	}
	conns := a.store.List()
	sort.SliceStable(conns, func(i, j int) bool { return conns[i].LastUsedAt > conns[j].LastUsedAt })
	n := a.health.Prefs.ProbeCount
	if n <= 0 {
		n = app.DefaultHealthProbeCount
	}
	if len(conns) > n {
		conns = conns[:n]
	}
	if len(conns) > 0 {
		a.health.Busy = true
		a.probeSeq(conns, 0)
	}
}

// probeText 返回某个连接最近的探测结果（未探测时给固定文案）。
func (a *root) probeText(connID string) string {
	res, ok := a.health.Probes[connID]
	if !ok {
		return locales.SettingsHealthProbeNever()
	}
	if res.OK {
		return locales.SettingsHealthProbeOK(formatDuration(res.Latency))
	}
	return locales.SettingsHealthProbeFailed(res.Err)
}

// healthGroup 渲染「健康检查」：本地检查项、连接探测、最近错误与结果预算。
func (a *root) healthGroup(c *ui.Context) {
	cr := controlRadius(c)
	if a.health.Report.CheckedAt.IsZero() {
		a.runHealthChecks()
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.SettingsHealthTitle()).Bold()
		ui.Spacer(c)
		if ui.Button(c, locales.SettingsHealthRecheck()).Radius(cr).Clicked() {
			a.runHealthChecks()
		}
		if ui.Button(c, locales.SettingsHealthCopyReport()).Radius(cr).Clicked() {
			c.WriteClipboard(a.health.Report.Text())
			a.toastInfo(locales.SettingsHealthCopied())
		}
	})
	ui.Text(c, locales.SettingsHealthHint()).FontSize(12).TextColor(c.Theme().TextMuted)
	for _, it := range a.health.Report.Items {
		color := c.Theme().Success
		switch it.State {
		case app.HealthWarn:
			color = c.Theme().Warning
		case app.HealthFail:
			color = c.Theme().Danger
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "●").TextColor(color).FontSize(11)
			ui.Text(c, healthItemLabel(it.Key)).FontSize(12)
			detail := ui.Text(c, it.Detail).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine()
			detail.Tooltip(it.Detail)
			ui.Spacer(c)
		})
	}

	ui.Divider(c)
	ui.Text(c, locales.SettingsHealthProbeTitle()).Bold()
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if ui.Checkbox(c, &a.health.Prefs.ProbeOnStartup, locales.SettingsHealthProbeOnStartup()).Changed() {
			a.saveHealthPrefs()
		}
		count := float64(a.health.Prefs.ProbeCount)
		if ui.NumberInput(c, &count, app.MinHealthProbeCount, app.MaxHealthProbeCount, 1).
			Label(locales.SettingsHealthProbeCount()).Width(settingsNumberWidth).Radius(cr).Changed() {
			a.health.Prefs.ProbeCount = int(count)
			a.saveHealthPrefs()
		}
		ui.Spacer(c)
		if ui.Button(c, locales.SettingsHealthProbeAll()).Radius(cr).Clicked() {
			a.probeAllConnections()
		}
	})
	if a.store != nil {
		for _, p := range a.store.List() {
			row := ui.Row(c).Gap(8).AlignItems(ui.Center)
			row.Children(func() {
				ui.Text(c, p.Name).FontSize(12).SingleLine().Grow(1)
				ui.Text(c, a.probeText(p.ID)).FontSize(11.5).TextColor(c.Theme().TextMuted).SingleLine()
				if ui.Button(c, locales.SettingsHealthProbe()).Radius(cr).Clicked() {
					a.probeConnAsync(p)
				}
			})
		}
	}

	ui.Divider(c)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.SettingsHealthRecentErrors()).Bold()
		ui.Spacer(c)
		if len(a.recentLogErrors(1)) > 0 {
			if ui.Button(c, locales.SettingsHealthCopyAll()).Radius(cr).Clicked() {
				all := a.recentLogErrors(20)
				lines := make([]string, 0, len(all))
				for _, e := range all {
					lines = append(lines, e.Raw)
				}
				c.WriteClipboard(strings.Join(lines, "\n"))
				a.toastInfo(locales.SettingsHealthCopied())
			}
		}
	})
	entries := a.recentLogErrors(10)
	if len(entries) == 0 {
		ui.Text(c, locales.SettingsHealthNoErrors()).FontSize(12).TextColor(c.Theme().TextMuted)
	}
	for _, e := range entries {
		label := e.Time.Format("15:04:05") + " [" + e.Tag + "] " + e.Message
		row := ui.Button(c, label).Radius(cr).FontSize(11).SingleLine().Tooltip(e.Raw)
		if row.Clicked() {
			c.WriteClipboard(e.Raw)
			a.toastInfo(locales.SettingsHealthCopied())
		}
	}
	ui.Text(c, locales.SettingsHealthBudget(
		fmt.Sprint(a.settings.ResultPrefs.BudgetMB), fmt.Sprint(a.settings.ResultPrefs.PageSize)),
	).FontSize(12).TextColor(c.Theme().TextMuted)
}
