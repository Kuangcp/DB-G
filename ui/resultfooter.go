package ui

import (
	"fmt"
	"path/filepath"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// resultFooterHeight 是状态栏固定高度（含底边分隔线），让布局不随内容抖动。
const resultFooterHeight = 9

// runtimeTiming 返回当前结果 tab 的最近一次执行耗时；执行中/未执行返回空串。
func (a *root) runtimeTiming() string {
	rt := a.gridRuntime()
	if rt == nil || rt.Running() {
		return ""
	}
	total := rt.Dur()
	res := rt.Result()
	if total <= 0 && res == nil {
		return ""
	}
	if res != nil && res.IsQuery && res.ExecDuration > 0 {
		return locales.FooterTimingFull(
			formatDuration(total), formatDuration(res.ExecDuration), formatDuration(res.FetchDuration))
	}
	if total <= 0 {
		return ""
	}
	return locales.FooterTiming(formatDuration(total))
}

func formatDuration(d time.Duration) string {
	switch {
	case d <= 0:
		return "0ms"
	case d < time.Millisecond:
		return fmt.Sprintf("%dµs", d.Microseconds())
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	default:
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
}

// resultFooter 是主窗口底栏：当前数据库、版本、数据源标签与最近一次执行耗时。
// 内容只读，常驻在主区域最底部。
func (a *root) resultFooter() {
	ui.Dynamic(func() {
		a.resultVersion.Get()
		a.resultFooterNow()
	})
}

func (a *root) resultFooterNow() {
	ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(s.Palette.Border))
	ui.Row().Style(s.Width(s.Fill), s.Height(resultFooterHeight-1), s.Align(s.Center), s.Gap(10), s.Padding(2, 0)).Children(func() {
		connID := a.activeConnID()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if connID == "" {
			ui.Text(locales.FooterNoDatasource()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			return
		}
		var p app.ConnProfile
		if a.store != nil {
			p, _ = a.store.Get(connID)
		}
		info := a.session.ServerInfo[connID]
		database := info.Database
		if database == "" {
			database = p.Database
			if database == "" && p.Kind == "sqlite" && p.Path != "" {
				database = filepath.Base(p.Path)
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if database != "" {
			ui.Text(locales.FooterDatabase()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			ui.Text(database).Style(s.FontSize(11.5), s.SingleLine(true))
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case info.Version != "":
			ui.Text(locales.FooterVersion()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			ui.Text(info.Version).Style(s.FontSize(11.5), s.SingleLine(true))
		case a.session.ServerInfoErr[connID] != "":
			msg := ui.Text(locales.FooterVersionUnknown()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			msg.Tooltip(a.session.ServerInfoErr[connID])
		case a.connected(connID):
			ui.Text(locales.FooterVersionLoading()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		for _, tag := range p.Tags {
			tagChip(tag)
		}
		ui.Spacer()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if timing := a.runtimeTiming(); timing != "" {
			ui.Text(timing).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !a.connected(connID) {
			ui.Text(locales.FooterNotConnected()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
	})
}
