package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
func (a *root) healthGroup() {
	c := ui.Current()
	cr := controlRadius()
	if a.health.Report.CheckedAt.IsZero() {
		a.runHealthChecks()
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsHealthTitle()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Button(locales.SettingsHealthRecheck()).Style(s.Radius(cr)).OnClick(func() {
			a.runHealthChecks()
		})
		ui.Button(locales.SettingsHealthCopyReport()).Style(s.Radius(cr)).OnClick(func() {
			c.WriteClipboard(a.health.Report.Text())
			a.toastInfo(locales.SettingsHealthCopied())
		})
	})
	ui.Text(locales.SettingsHealthHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, it := range a.health.Report.Items {
		color := s.Palette.Success
		switch it.State {
		case app.HealthWarn:
			color = s.Palette.Warning
		case app.HealthFail:
			color = s.Palette.Danger
		}
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("●").Style(s.TextColor(color), s.FontSize(11))
			ui.Text(healthItemLabel(it.Key)).Style(s.FontSize(12))
			detail := ui.Text(it.Detail).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			detail.Tooltip(it.Detail)
			ui.Spacer()
		})
	}

	ui.Divider()
	ui.Text(locales.SettingsHealthProbeTitle()).Style(s.FontWeight(s.Bold))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep a.health.Prefs.ProbeOnStartup in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.Checkbox(ptrSignal(&a.health.Prefs.ProbeOnStartup), locales.SettingsHealthProbeOnStartup())) {
			a.saveHealthPrefs()
		}
		count := float64(a.health.Prefs.ProbeCount)
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep count in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&count), app.MinHealthProbeCount, app.MaxHealthProbeCount, 1).
			Label(locales.SettingsHealthProbeCount()).Style(s.Width(settingsNumberWidth), s.Radius(cr))) {
			a.health.Prefs.ProbeCount = int(count)
			a.saveHealthPrefs()
		}
		ui.Spacer()
		ui.Button(locales.SettingsHealthProbeAll()).Style(s.Radius(cr)).OnClick(func() {
			a.probeAllConnections()
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.store != nil {
		for _, p := range a.store.List() {
			row := ui.Row().Style(s.Gap(8), s.Align(s.Center))
			row.Children(func() {
				ui.Text(p.Name).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1))
				ui.Text(a.probeText(p.ID)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				ui.Button(locales.SettingsHealthProbe()).Style(s.Radius(cr)).OnClick(func() {
					a.probeConnAsync(p)
				})
			})
		}
	}

	ui.Divider()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsHealthRecentErrors()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(a.recentLogErrors(1)) > 0 {
			ui.Button(locales.SettingsHealthCopyAll()).Style(s.Radius(cr)).OnClick(func() {
				all := a.recentLogErrors(20)
				lines := make([]string, 0, len(all))
				for _, e := range all {
					lines = append(lines, e.Raw)
				}
				c.WriteClipboard(strings.Join(lines, "\n"))
				a.toastInfo(locales.SettingsHealthCopied())
			})
		}
	})
	entries := a.recentLogErrors(10)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(entries) == 0 {
		ui.Text(locales.SettingsHealthNoErrors()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, e := range entries {
		label := e.Time.Format("15:04:05") + " [" + e.Tag + "] " + e.Message
		row := ui.Button(label).Style(s.Radius(cr), s.FontSize(11), s.SingleLine(true)).Tooltip(e.Raw)
		row.OnClick(func() {
			c.WriteClipboard(e.Raw)
			a.toastInfo(locales.SettingsHealthCopied())
		})
	}
	ui.Text(locales.SettingsHealthBudget(
		fmt.Sprint(a.settings.ResultPrefs.BudgetMB), fmt.Sprint(a.settings.ResultPrefs.PageSize)),
	).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
}
