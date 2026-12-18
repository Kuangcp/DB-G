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
	if t.detailErr != "" {
		ui.Text(t.detailErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(t.detailErr)
	}
	if t.detail == nil {
		return
	}
	for _, warn := range t.detail.Warnings {
		ui.Text(warn).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(warn)
	}

	// 服务信息。
	ui.Column().Style(s.Gap(4), s.Margin(6, 0, 0, 0)).Children(func() {
		ui.Text(locales.MonitorRedisServer()).Style(s.FontSize(12), s.FontWeight(s.Bold))
		server := t.redisServer.Items()
		ui.Show(func() bool { return len(server.Get()) == 0 }, func() {
			ui.Text(locales.MonitorRedisEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		}, func() {
			cols := []ui.TableColumn{
				{Title: locales.MonitorRedisName(), Width: 260},
				{Title: locales.MonitorRedisValue()},
			}
			ui.Table(server, func(r redisMonitorRow) string { return r.section + "|" + r.key }, cols, func(r redisMonitorRow, col int) {
				text := r.key
				if col == 1 {
					text = r.value
				}
				ui.Text(text).Style(s.FontSize(12), s.SingleLine(true)).Tooltip(text)
			}).Style(s.Height(redisMonitorTableHeight(len(server.Peek()), 100, 240)), s.Margin(0, redisTableRightGap, 0, 0))
		})
	})

	// 按 DB 的键空间统计；行数少时不要把表格撑得过高。
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(locales.MonitorRedisKeyspace()).Style(s.FontSize(12), s.FontWeight(s.Bold))
		ks := t.redisKeyspace.Items()
		ui.Show(func() bool { return len(ks.Get()) == 0 }, func() {
			ui.Text(locales.MonitorRedisEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		}, func() {
			cols := []ui.TableColumn{
				{Title: locales.MonitorRedisDB(), Width: 90},
				{Title: locales.MonitorRedisKeys(), Width: 120},
				{Title: locales.MonitorRedisExpires(), Width: 120},
				{Title: locales.MonitorRedisAvgTTL(), Width: 140},
			}
			ui.Table(ks, func(stat engine.KeyspaceStat) string { return stat.Database }, cols, func(stat engine.KeyspaceStat, col int) {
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
			}).Style(s.Height(redisMonitorTableHeight(len(ks.Peek()), 120, 260)), s.Margin(0, redisTableRightGap, 0, 0))
		})
	})

	// 慢日志。
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(locales.MonitorRedisSlowlog()).Style(s.FontSize(12), s.FontWeight(s.Bold))
		slow := t.redisSlow.Items()
		ui.Show(func() bool { return len(slow.Get()) == 0 }, func() {
			ui.Text(locales.MonitorRedisEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		}, func() {
			cols := []ui.TableColumn{
				{Title: locales.MonitorRedisSlowID(), Width: 70},
				{Title: locales.MonitorRedisSlowTime(), Width: 170},
				{Title: locales.MonitorRedisSlowDuration(), Width: 100},
				{Title: locales.MonitorRedisSlowClient(), Width: 160},
				{Title: locales.MonitorRedisSlowCommand()},
			}
			ui.Table(slow, func(e engine.SlowlogEntry) int64 { return e.ID }, cols, func(e engine.SlowlogEntry, col int) {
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
			}).Style(s.Height(redisMonitorTableHeight(len(slow.Peek()), 100, 240)), s.Margin(0, redisTableRightGap, 0, 0))
		})
	})

	// 完整 INFO：过滤框保持单行高度，表格给足空间并在内部滚动。
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(locales.MonitorRedisInfo()).Style(s.FontSize(12), s.FontWeight(s.Bold))
		ui.TextInput(t.infoSig).Placeholder(locales.MonitorRedisFilter()).
			Style(s.Padding(3, 6), s.Radius(4), s.Width(s.Fill))
		info := ui.NewMemoFunc(func() []indexedRow[redisMonitorRow] {
			all := t.redisInfo.Items().Get()
			filter := strings.ToLower(strings.TrimSpace(t.infoSig.Get()))
			out := make([]redisMonitorRow, 0, len(all))
			for _, r := range all {
				if filter != "" {
					hay := strings.ToLower(r.section + " " + r.key + " " + r.value)
					if !strings.Contains(hay, filter) {
						continue
					}
				}
				out = append(out, r)
			}
			return indexedRows(out)
		}, nil)
		ui.Show(func() bool { return len(info.Get()) == 0 }, func() {
			ui.Text(locales.MonitorRedisEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		}, func() {
			cols := []ui.TableColumn{
				{Title: locales.MonitorRedisSection(), Width: 140},
				{Title: locales.MonitorRedisName(), Width: 240},
				{Title: locales.MonitorRedisValue()},
			}
			ui.Table(info, func(r indexedRow[redisMonitorRow]) int { return r.Index }, cols, func(r indexedRow[redisMonitorRow], col int) {
				row := r.Row
				var text string
				switch col {
				case 0:
					text = row.section
				case 1:
					text = row.key
				default:
					text = row.value
				}
				ui.Text(text).Style(s.FontSize(12), s.SingleLine(true)).Tooltip(text)
			}).Style(s.Height(redisMonitorTableHeight(len(info.Peek()), 120, 320)), s.Margin(0, redisTableRightGap, 0, 0))
		})
	})
}

// redisMonitorTableHeight 按行数收窄表格，避免短表把下方面板挤出视口。
func redisMonitorTableHeight(rows int, minH, maxH float32) float32 {
	h := float32(36 + 28*rows)
	if h < minH {
		h = minH
	}
	if h > maxH {
		h = maxH
	}
	return h
}
