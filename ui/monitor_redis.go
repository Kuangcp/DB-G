package ui

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
)

type redisMonitorRow struct {
	section string
	key     string
	value   string
}

// redisServerInfoKeys 是 ARDM 风格服务信息表优先展示的字段。
var redisServerInfoKeys = []string{
	"redis_version", "redis_mode", "os", "arch_bits", "multiplexing_api",
	"process_id", "run_id", "tcp_port", "uptime_in_days", "config_file",
}

func redisServerRows(detail *engine.MonitorDetail) []redisMonitorRow {
	if detail == nil {
		return nil
	}
	var sec *engine.InfoSection
	for i := range detail.Info {
		if strings.EqualFold(detail.Info[i].Name, "server") {
			sec = &detail.Info[i]
			break
		}
	}
	if sec == nil {
		return nil
	}
	byKey := make(map[string]string, len(sec.Values))
	for _, v := range sec.Values {
		byKey[v.Name] = v.Value
	}
	out := make([]redisMonitorRow, 0, len(redisServerInfoKeys))
	for _, key := range redisServerInfoKeys {
		if val, ok := byKey[key]; ok {
			out = append(out, redisMonitorRow{section: sec.Name, key: key, value: val})
		}
	}
	if len(out) == 0 {
		for _, v := range sec.Values {
			out = append(out, redisMonitorRow{section: sec.Name, key: v.Name, value: v.Value})
		}
	}
	return out
}

func redisInfoRows(detail *engine.MonitorDetail, filter string) []redisMonitorRow {
	if detail == nil {
		return nil
	}
	filter = strings.ToLower(strings.TrimSpace(filter))
	var out []redisMonitorRow
	for _, sec := range detail.Info {
		if strings.EqualFold(sec.Name, "keyspace") {
			continue // 键空间已单独成表
		}
		for _, v := range sec.Values {
			if filter != "" {
				hay := strings.ToLower(sec.Name + " " + v.Name + " " + v.Value)
				if !strings.Contains(hay, filter) {
					continue
				}
			}
			out = append(out, redisMonitorRow{section: sec.Name, key: v.Name, value: v.Value})
		}
	}
	return out
}

// redisTableRightGap 让表格内部的滚动条与监控页滚动条错开，避免两条并在一起。
const redisTableRightGap float32 = 12

// monitorRedisPanels 渲染 ARDM 风格的 Redis 服务信息、键空间与 INFO 表。
func (a *root) monitorRedisPanels(t *monitorTab) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t.detailErr != "" {
		ui.Text(t.detailErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(t.detailErr)
	}
	if t.detail == nil {
		return
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, warn := range t.detail.Warnings {
		ui.Text(warn).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(warn)
	}

	// 服务信息。
	ui.Column().Style(s.Gap(4), s.Margin(6, 0, 0, 0)).Children(func() {
		ui.Text(locales.MonitorRedisServer()).Style(s.FontSize(12), s.FontWeight(s.Bold))
		server := redisServerRows(t.detail)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(server) == 0 {
			ui.Text(locales.MonitorRedisEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			return
		}
		cols := []ui.TableColumn{
			{Title: locales.MonitorRedisName(), Width: 260},
			{Title: locales.MonitorRedisValue()},
		}
		// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: legacyTable(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
		legacyTable(&t.serverList, cols, len(server), func(row, col int) {
			if row < 0 || row >= len(server) {
				return
			}
			r := server[row]
			text := r.key
			if col == 1 {
				text = r.value
			}
			ui.Text(text).Style(s.FontSize(12), s.SingleLine(true)).Tooltip(text)
		}).Style(s.Height(280), s.Margin(0, redisTableRightGap, 0, 0))
	})

	// 按 DB 的键空间统计；行数少时不要把表格撑得过高。
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(locales.MonitorRedisKeyspace()).Style(s.FontSize(12), s.FontWeight(s.Bold))
		ks := t.detail.Keyspaces
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(ks) == 0 {
			ui.Text(locales.MonitorRedisEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			return
		}
		cols := []ui.TableColumn{
			{Title: locales.MonitorRedisDB(), Width: 90},
			{Title: locales.MonitorRedisKeys(), Width: 120},
			{Title: locales.MonitorRedisExpires(), Width: 120},
			{Title: locales.MonitorRedisAvgTTL(), Width: 140},
		}
		h := float32(36 + 28*len(ks))
		if h < 120 {
			h = 120
		} else if h > 260 {
			h = 260
		}
		// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: legacyTable(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
		// TODO(mygo 1.0): .Height(h) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		legacyTable(&t.keyspaceList, cols, len(ks), func(row, col int) {
			if row < 0 || row >= len(ks) {
				return
			}
			stat := ks[row]
			var text string
			switch col {
			case 0:
				text = stat.Database
			case 1:
				text = strconv.FormatInt(stat.Keys, 10)
			case 2:
				text = strconv.FormatInt(stat.Expires, 10)
			case 3:
				if stat.AvgTTL > 0 {
					text = formatMonitorDuration(stat.AvgTTL)
				} else {
					text = "—"
				}
			}
			ui.Text(text).Style(s.FontSize(12), s.SingleLine(true))
		}).Style(s.Height(h), s.Margin(0, redisTableRightGap, 0, 0))
	})

	// 慢日志。
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(locales.MonitorRedisSlowlog()).Style(s.FontSize(12), s.FontWeight(s.Bold))
		slow := t.detail.Slowlog
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(slow) == 0 {
			ui.Text(locales.MonitorRedisEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			return
		}
		cols := []ui.TableColumn{
			{Title: locales.MonitorRedisSlowID(), Width: 70},
			{Title: locales.MonitorRedisSlowTime(), Width: 170},
			{Title: locales.MonitorRedisSlowDuration(), Width: 100},
			{Title: locales.MonitorRedisSlowClient(), Width: 160},
			{Title: locales.MonitorRedisSlowCommand()},
		}
		// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: legacyTable(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
		legacyTable(&t.slowlogList, cols, len(slow), func(row, col int) {
			if row < 0 || row >= len(slow) {
				return
			}
			e := slow[row]
			var text string
			switch col {
			case 0:
				text = strconv.FormatInt(e.ID, 10)
			case 1:
				text = e.At.Format("2006-01-02 15:04:05")
			case 2:
				text = formatMonitorDuration(e.Duration)
			case 3:
				text = e.Client
			default:
				text = escapeControlChars(strings.Join(e.Args, " "))
			}
			ui.Text(text).Style(s.FontSize(12), s.SingleLine(true)).Tooltip(text)
		}).Style(s.Height(280), s.Margin(0, redisTableRightGap, 0, 0))
	})

	// 完整 INFO：过滤框保持单行高度，表格给足空间并在内部滚动。
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(locales.MonitorRedisInfo()).Style(s.FontSize(12), s.FontWeight(s.Bold))
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep t.infoFilter in a *ui.Signal and pass it
		ui.TextInput(ptrSignal(&t.infoFilter)).Placeholder(locales.MonitorRedisFilter()).
			Style(s.Padding(3, 6), s.Radius(4), s.Width(s.Fill))
		info := redisInfoRows(t.detail, t.infoFilter)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(info) == 0 {
			ui.Text(locales.MonitorRedisEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			return
		}
		cols := []ui.TableColumn{
			{Title: locales.MonitorRedisSection(), Width: 140},
			{Title: locales.MonitorRedisName(), Width: 240},
			{Title: locales.MonitorRedisValue()},
		}
		// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: legacyTable(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
		legacyTable(&t.infoList, cols, len(info), func(row, col int) {
			if row < 0 || row >= len(info) {
				return
			}
			r := info[row]
			var text string
			switch col {
			case 0:
				text = r.section
			case 1:
				text = r.key
			default:
				text = r.value
			}
			ui.Text(text).Style(s.FontSize(12), s.SingleLine(true)).Tooltip(text)
		}).Style(s.Height(420), s.Margin(0, redisTableRightGap, 0, 0))
	})
}
