package ui

import (
	"strconv"
	"strings"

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
func (a *root) monitorRedisPanels(c *ui.Context, t *monitorTab) {
	th := c.Theme()
	if t.detailErr != "" {
		ui.Text(c, t.detailErr).FontSize(11).TextColor(th.Danger).SingleLine().Tooltip(t.detailErr)
	}
	if t.detail == nil {
		return
	}
	for _, warn := range t.detail.Warnings {
		ui.Text(c, warn).FontSize(11).TextColor(th.TextMuted).SingleLine().Tooltip(warn)
	}

	// 服务信息。
	ui.Column(c).Gap(4).MarginTop(6).Children(func() {
		ui.Text(c, locales.MonitorRedisServer()).FontSize(12).Bold()
		server := redisServerRows(t.detail)
		if len(server) == 0 {
			ui.Text(c, locales.MonitorRedisEmpty()).FontSize(11.5).TextColor(th.TextMuted)
			return
		}
		cols := []ui.TableColumn{
			{Title: locales.MonitorRedisName(), Width: 260},
			{Title: locales.MonitorRedisValue()},
		}
		ui.Table(c, &t.serverList, cols, len(server), func(row, col int) {
			if row < 0 || row >= len(server) {
				return
			}
			r := server[row]
			text := r.key
			if col == 1 {
				text = r.value
			}
			ui.Text(c, text).FontSize(12).SingleLine().Tooltip(text)
		}).Height(280).MarginRight(redisTableRightGap)
	})

	// 按 DB 的键空间统计；行数少时不要把表格撑得过高。
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, locales.MonitorRedisKeyspace()).FontSize(12).Bold()
		ks := t.detail.Keyspaces
		if len(ks) == 0 {
			ui.Text(c, locales.MonitorRedisEmpty()).FontSize(11.5).TextColor(th.TextMuted)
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
		ui.Table(c, &t.keyspaceList, cols, len(ks), func(row, col int) {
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
			ui.Text(c, text).FontSize(12).SingleLine()
		}).Height(h).MarginRight(redisTableRightGap)
	})

	// 慢日志。
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, locales.MonitorRedisSlowlog()).FontSize(12).Bold()
		slow := t.detail.Slowlog
		if len(slow) == 0 {
			ui.Text(c, locales.MonitorRedisEmpty()).FontSize(11.5).TextColor(th.TextMuted)
			return
		}
		cols := []ui.TableColumn{
			{Title: locales.MonitorRedisSlowID(), Width: 70},
			{Title: locales.MonitorRedisSlowTime(), Width: 170},
			{Title: locales.MonitorRedisSlowDuration(), Width: 100},
			{Title: locales.MonitorRedisSlowClient(), Width: 160},
			{Title: locales.MonitorRedisSlowCommand()},
		}
		ui.Table(c, &t.slowlogList, cols, len(slow), func(row, col int) {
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
			ui.Text(c, text).FontSize(12).SingleLine().Tooltip(text)
		}).Height(280).MarginRight(redisTableRightGap)
	})

	// 完整 INFO：过滤框保持单行高度，表格给足空间并在内部滚动。
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, locales.MonitorRedisInfo()).FontSize(12).Bold()
		ui.TextInput(c, &t.infoFilter).Placeholder(locales.MonitorRedisFilter()).
			Padding(3, 6).Radius(4).FillWidth()
		info := redisInfoRows(t.detail, t.infoFilter)
		if len(info) == 0 {
			ui.Text(c, locales.MonitorRedisEmpty()).FontSize(11.5).TextColor(th.TextMuted)
			return
		}
		cols := []ui.TableColumn{
			{Title: locales.MonitorRedisSection(), Width: 140},
			{Title: locales.MonitorRedisName(), Width: 240},
			{Title: locales.MonitorRedisValue()},
		}
		ui.Table(c, &t.infoList, cols, len(info), func(row, col int) {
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
			ui.Text(c, text).FontSize(12).SingleLine().Tooltip(text)
		}).Height(420).MarginRight(redisTableRightGap)
	})
}
