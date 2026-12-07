package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// 统计弹窗固定尺寸：维度数量随数据源变化，面板不跟着一弹一弹。
const (
	statsPanelWidth  = 680
	statsPanelHeight = 560
)

// showStats 取表的统计信息并弹窗（headless 同步，有窗口时后台 + Update）。
func (a *root) showStats(p app.ConnProfile, o engine.DBObject) {
	// 统计只对表开放：视图要展开成结果集才有行数，代价不可控。
	if o.Kind != engine.ObjectTable {
		return
	}
	// 先把弹窗按「加载中」打开：建连/取数的网络等待都在后台，不卡界面。
	a.modal.StatsOpen, a.modal.StatsLoading = true, true
	a.bumpTabs()
	a.modal.StatsTitle, a.modal.StatsKind = o.Name, p.Kind
	a.modal.Stats, a.modal.StatsErr, a.modal.StatsSQLOpen = nil, "", false
	a.connectAsync(p, func(err error) {
		if err != nil {
			a.setStatsNote(app.ErrorText(err))
			return
		}
		a.loadStats(p, o)
	})
}

// loadStats 在会话就绪后读统计并填弹窗；headless 同步，有窗口时后台 + Update。
func (a *root) loadStats(p app.ConnProfile, o engine.DBObject) {
	sess := a.sessionFor(p.ID)
	var (
		stats       *engine.ObjectStats
		err         error
		unsupported bool
	)
	a.runBackground(func() {
		if sess == nil || !sess.Caps().Has(engine.CapObjectStats) {
			unsupported = true
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stats, err = engine.ObjectStatsOf(ctx, sess, o.Schema, o.Kind, o.Name)
		if errors.Is(err, engine.ErrUnsupported) {
			unsupported = true
		}
	}, func() {
		if unsupported {
			a.setStatsNote(locales.StatsUnsupported())
			return
		}
		if err != nil {
			a.setStatsNote(locales.StatsFailed(app.ErrorText(err)))
			app.LogWarn("catalog", "stats load failed", "object", o.Name, "err", err.Error())
			return
		}
		a.setStats(stats)
	})
}

// setStats 把统计结果装进弹窗；SQL 默认折叠，但缓冲区先备好，复制不受折叠影响。
func (a *root) setStats(stats *engine.ObjectStats) {
	a.modal.Stats, a.modal.StatsErr, a.modal.StatsLoading = stats, "", false
	a.bumpTabs()
	view := a.statsSQLView()
	view.Buffer.SetLanguage(sqlLanguageForKind(a.modal.StatsKind))
	view.Buffer.Reset(joinStatsSQL(stats))
}

// setStatsNote 在弹窗里显示一行提示（不支持 / 读取失败）。
func (a *root) setStatsNote(msg string) {
	a.modal.Stats, a.modal.StatsErr, a.modal.StatsLoading = nil, msg, false
	a.bumpTabs()
}

// statsSQLView 返回统计 SQL 的只读高亮视图（首次用时创建）。
func (a *root) statsSQLView() *myeditor.State {
	if a.modal.StatsSQLState == nil {
		a.modal.StatsSQLState = &myeditor.State{
			Buffer:       myeditor.NewBuffer(""),
			ReadOnly:     true,
			LineNumbers:  myeditor.LineNumbersOff,
			NoActiveLine: true,
			NoFolding:    true,
		}
	}
	return a.modal.StatsSQLState
}

// joinStatsSQL 把驱动实际执行的语句拼成可复制的脚本文本。
func joinStatsSQL(stats *engine.ObjectStats) string {
	if stats == nil {
		return ""
	}
	parts := make([]string, 0, len(stats.SQL)+1)
	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		if !strings.HasSuffix(q, ";") {
			q += ";"
		}
		parts = append(parts, q)
	}
	for _, q := range stats.SQL {
		add(q)
	}
	if stats.ExactRowsSQL != "" {
		add("-- " + locales.StatsExactRowsNote() + "\n" + stats.ExactRowsSQL)
	}
	return strings.Join(parts, "\n\n")
}

// statsPanel 渲染统计弹窗：常用指标 + 数据源特有项 + 可折叠、可复制的统计 SQL。
func (a *root) statsPanel() {
	c := ui.Current()
	if !a.modal.StatsOpen {
		return
	}
	t := c.Theme()
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.modal.StatsOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.modal.StatsOpen, func() {
		ui.Text(locales.StatsTitle(a.modal.StatsTitle)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case a.modal.StatsLoading:
			ui.Text(locales.StatsLoading()).Style(s.TextColor(s.Palette.TextMuted))
		case a.modal.StatsErr != "":
			note := ui.Text(a.modal.StatsErr).Style(s.SingleLine(true), s.TextColor(s.Palette.Danger))
			note.Tooltip(a.modal.StatsErr)
		case a.modal.Stats != nil:
			bodyHeight := float32(420)
			if a.modal.StatsSQLOpen {
				bodyHeight = 270
			}
			ui.ScrollView().Style(s.Height(bodyHeight)).Children(func() {
				a.statsBody()
			})
			// TODO(mygo 1.0): .Padding(t.Space(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			header := ui.ButtonBase().Label(locales.StatsSQL()).Style(s.Gap(6), s.Align(s.Center), s.Padding(t.Space(0.75), t.Space(1.5)), s.Radius(t.Space(1)), s.Width(s.Fill))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if legacyHovered(header) {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				header.Style(s.Background(s.Palette.SurfaceHover))
			}
			header.Children(func() {
				ic := ui.Icon(iconChevronDown).Style(s.FontSize(14))
				if !a.modal.StatsSQLOpen {
					// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
					ic.Style(s.Rotate(-90))
				}
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				ic.Style(s.TextColor(s.Palette.TextMuted))
				ui.Text(locales.StatsSQL())
				ui.Spacer()
				n := len(a.modal.Stats.SQL)
				if a.modal.Stats.ExactRowsSQL != "" {
					n++
				}
				if n == 0 {
					ui.Text(locales.StatsSQLEmpty()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				} else {
					ui.Text(locales.StatsSQLCount(n)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
			})
			// TODO(mygo 1.0): this handler changes a.modal.StatsSQLOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			header.OnClick(func() {
				a.modal.StatsSQLOpen = !a.modal.StatsSQLOpen
				a.bumpTabs()
			})
			if a.modal.StatsSQLOpen {
				myeditor.View(a.statsSQLView()).Style(s.Width(s.Fill), s.Height(150))
			}
		}
		ui.Spacer()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.modal.Stats != nil && len(a.modal.Stats.SQL) > 0 {
				ui.Button(locales.HistoryCopySQL()).Tooltip(locales.StatsCopySQLTip()).OnClick(func() {
					c.WriteClipboard(joinStatsSQL(a.modal.Stats))
				})
			}
			// TODO(mygo 1.0): this handler changes a.modal.StatsOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				a.modal.StatsOpen = false
				a.bumpTabs()
			})
		})
	}).Style(s.Width(statsPanelWidth), s.Height(statsPanelHeight))
}

// statsBody 渲染通用指标与数据源特有统计。
func (a *root) statsBody() {
	count := func(v *int64) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatInt(*v, 10)
	}
	size := func(v *int64) (string, string) {
		if v == nil {
			return "—", ""
		}
		return formatByteSize(*v), strconv.FormatInt(*v, 10) + " B"
	}
	statsKV(locales.StatsRows(), count(a.modal.Stats.Rows), "")
	statsKV(locales.StatsColumns(), count(a.modal.Stats.Columns), "")
	value, tip := size(a.modal.Stats.DataBytes)
	statsKV(locales.StatsDataSize(), value, tip)
	value, tip = size(a.modal.Stats.IndexBytes)
	statsKV(locales.StatsIndexSize(), value, tip)
	for _, item := range a.modal.Stats.Extra {
		value, tip = statDisplay(item.Key, item.Value)
		statsKV(statLabel(item.Key), value, tip)
	}
}

// statsKV 是统计面板里的一行：左侧固定宽度的弱化标签 + 右侧值。
func statsKV(label, value, tip string) {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Padding(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Padding(t.Space(0.5), t.Space(0.5))).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Width(150), s.SingleLine(true))
		if value != "" {
			v := ui.Text(value).Style(s.SingleLine(true))
			if tip != "" && tip != value {
				v.Tooltip(tip)
			}
		}
		ui.Spacer()
	})
}

// isByteStat 报告该统计值是否按字节数展示。
func isByteStat(key string) bool {
	switch key {
	case "statSQLitePageSize", "statPostgresTotalBytes", "statClickHouseTotalBytes",
		"statClickHouseUncompressedBytes":
		return true
	}
	return false
}

// statDisplay 把已知统计值格式化成人能读的形式（字节数），未知键原样显示。
func statDisplay(key, value string) (string, string) {
	if isByteStat(key) {
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			return formatByteSize(n), value + " B"
		}
	}
	return value, ""
}

// formatByteSize 把字节数格式化成 B/KiB/MiB/GiB/TiB。
func formatByteSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTP"[exp])
}

// statLabel 返回数据源特有统计项的本地化标签；未知键原样显示。
func statLabel(key string) string {
	switch key {
	case "statSQLitePageSize":
		return locales.StatSQLitePageSize()
	case "statSQLitePageCount":
		return locales.StatSQLitePageCount()
	case "statSQLiteFreelist":
		return locales.StatSQLiteFreelist()
	case "statSQLiteRootPage":
		return locales.StatSQLiteRootPage()
	case "statSQLiteNoAnalyze":
		return locales.StatSQLiteNoAnalyze()
	case "statMySQLEngine":
		return locales.StatMySQLEngine()
	case "statMySQLCollation":
		return locales.StatMySQLCollation()
	case "statMySQLAutoIncrement":
		return locales.StatMySQLAutoIncrement()
	case "statMySQLRowFormat":
		return locales.StatMySQLRowFormat()
	case "statMySQLComment":
		return locales.StatMySQLComment()
	case "statMySQLCreateTime":
		return locales.StatMySQLCreateTime()
	case "statMySQLUpdateTime":
		return locales.StatMySQLUpdateTime()
	case "statPostgresTotalBytes":
		return locales.StatPostgresTotalBytes()
	case "statPostgresLiveTuples":
		return locales.StatPostgresLiveTuples()
	case "statPostgresDeadTuples":
		return locales.StatPostgresDeadTuples()
	case "statPostgresLastVacuum":
		return locales.StatPostgresLastVacuum()
	case "statPostgresLastAutovacuum":
		return locales.StatPostgresLastAutovacuum()
	case "statPostgresLastAnalyze":
		return locales.StatPostgresLastAnalyze()
	case "statPostgresLastAutoanalyze":
		return locales.StatPostgresLastAutoanalyze()
	case "statClickHouseEngine":
		return locales.StatClickHouseEngine()
	case "statClickHouseSortingKey":
		return locales.StatClickHouseSortingKey()
	case "statClickHousePrimaryKey":
		return locales.StatClickHousePrimaryKey()
	case "statClickHouseTotalBytes":
		return locales.StatClickHouseTotalBytes()
	case "statClickHouseParts":
		return locales.StatClickHouseParts()
	case "statClickHouseUncompressedBytes":
		return locales.StatClickHouseUncompressedBytes()
	case "statClickHousePrimaryKeyMemory":
		return locales.StatClickHousePrimaryKeyMemory()
	case "statClickHouseCompressionRatio":
		return locales.StatClickHouseCompressionRatio()
	case "statError":
		return locales.StatError()
	}
	return key
}
