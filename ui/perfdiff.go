package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
	"db-g/metrics"
)

// perfDiffState 是设置「调试」分区底部的性能报告对比状态。
type perfDiffState struct {
	Kind       int // 0 = perf（headless），1 = perf-ui（窗口压测）
	Loaded     bool
	LoadedKind int
	Files      []perfReportFile
	A, B       string // 文件名，不是路径
	Rows       []metrics.CaseDelta
	AInfo      string
	BInfo      string
	Err        string
	Dir        string // 测试注入；空 = app.AppConfigDir()
	Win        settingsWin
	OpenWin    func(mygo.WindowOptions) settingsWin // 测试注入；nil = 真实窗口
	Version    *ui.Signal[int]
}

func newPerfDiffState() perfDiffState {
	return perfDiffState{Version: ui.NewSignal(0)}
}

func (a *root) bumpPerfDiff() {
	st := &a.settings.PerfDiff
	if st.Version != nil {
		st.Version.Set(st.Version.Peek() + 1)
	}
}

type perfReportFile struct {
	Name string
	Mod  time.Time
}

const perfDiffColorThreshold = 5.0

// ensurePerfDiffFiles 只在分区首次打开或数据集切换时读目录。
func (a *root) ensurePerfDiffFiles() {
	st := &a.settings.PerfDiff
	if !st.Loaded || st.LoadedKind != st.Kind {
		a.loadPerfDiffFiles(false)
	}
}

// perfDiffDir 返回当前数据集的报告目录。
func (a *root) perfDiffDir(kind int) string {
	base := a.settings.PerfDiff.Dir
	if base == "" {
		base = app.AppConfigDir()
	}
	if kind == 1 {
		return filepath.Join(base, "perf-ui")
	}
	return filepath.Join(base, "perf")
}

// loadPerfDiffFiles 按修改时间倒序列出报告；reset 为真时重选默认 A/B。
func (a *root) loadPerfDiffFiles(reset bool) {
	st := &a.settings.PerfDiff
	st.Files = nil
	st.Err = ""
	entries, err := os.ReadDir(a.perfDiffDir(st.Kind))
	if err != nil && !os.IsNotExist(err) {
		st.A, st.B = "", ""
		st.Err = locales.SettingsPerfDiffReadFailed(err.Error())
		st.Loaded, st.LoadedKind = true, st.Kind
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		st.Files = append(st.Files, perfReportFile{Name: e.Name(), Mod: info.ModTime()})
	}
	sort.Slice(st.Files, func(i, j int) bool {
		if !st.Files[i].Mod.Equal(st.Files[j].Mod) {
			return st.Files[i].Mod.After(st.Files[j].Mod)
		}
		return st.Files[i].Name > st.Files[j].Name
	})
	has := func(name string) bool {
		for _, f := range st.Files {
			if f.Name == name {
				return true
			}
		}
		return false
	}
	if reset || !has(st.A) {
		st.A = ""
		if len(st.Files) > 1 {
			st.A = st.Files[1].Name
		} else if len(st.Files) == 1 {
			st.A = st.Files[0].Name
		}
	}
	if reset || !has(st.B) {
		st.B = ""
		if len(st.Files) > 0 {
			st.B = st.Files[0].Name
		}
	}
	st.Loaded, st.LoadedKind = true, st.Kind
}

// openPerfDiff 读取 A/B 报告并打开差异表格。
func (a *root) openPerfDiff() {
	st := &a.settings.PerfDiff
	if st.A == "" || st.B == "" {
		st.Err = locales.SettingsPerfDiffNoSelection()
		a.settingsChanged()
		return
	}
	dir := a.perfDiffDir(st.Kind)
	ar, err := metrics.LoadReport(filepath.Join(dir, st.A))
	if err != nil {
		st.Err = locales.SettingsPerfDiffLoadFailed(st.A, err.Error())
		a.settingsChanged()
		return
	}
	br, err := metrics.LoadReport(filepath.Join(dir, st.B))
	if err != nil {
		st.Err = locales.SettingsPerfDiffLoadFailed(st.B, err.Error())
		a.settingsChanged()
		return
	}
	st.Rows = metrics.CompareReports(ar, br)
	st.AInfo = locales.SettingsPerfDiffAReport(st.A, ar.StartedAt, ar.Env.Revision, ar.Env.MyGoVersion)
	st.BInfo = locales.SettingsPerfDiffBReport(st.B, br.StartedAt, br.Env.Revision, br.Env.MyGoVersion)
	st.Err = ""
	a.requestPerfDiffWindow()
	a.settingsChanged()
}

// requestPerfDiffWindow 打开（或聚焦）独立的对比窗口。窗口创建离开
// 帧构建：有主窗口时排队到主循环，headless 测试由 OpenWin 注入。
func (a *root) requestPerfDiffWindow() {
	st := &a.settings.PerfDiff
	if st.OpenWin != nil {
		a.openPerfDiffWindow()
		return
	}
	if a.hasWindow() {
		win := a.win
		a.safeUpdateOnly(win, func() { a.openPerfDiffWindow() })
	}
}

// openPerfDiffWindow 创建或聚焦对比窗口，并让内容按最新结果重画。
func (a *root) openPerfDiffWindow() {
	st := &a.settings.PerfDiff
	if st.Win != nil {
		st.Win.Focus()
		a.bumpPerfDiff()
		return
	}
	open := st.OpenWin
	if open == nil {
		open = a.newPerfDiffWindow
	}
	st.Win = open(mygo.WindowOptions{
		Title:           locales.SettingsPerfDiffTitle(),
		Width:           1500,
		Height:          960,
		MinWidth:        1240,
		MinHeight:       560,
		StateKey:        "perf-diff",
		Frameless:       true,
		Transparent:     true,
		CornerRadius:    a.settings.ThemePrefs.Radius,
		BackgroundColor: WindowBackgroundColor(a.settings.ThemePrefs),
		Content:         ui.View(a.perfDiffWindowView),
	})
	a.bumpPerfDiff()
}

func (a *root) newPerfDiffWindow(opts mygo.WindowOptions) settingsWin {
	win := mygo.NewWindow(opts)
	win.OnClose(func(*mygo.CloseEvent) {
		a.safeUpdateOnly(win, func() {
			a.settings.PerfDiff.Win = nil
			a.bumpPerfDiff()
		})
	})
	return win
}

// perfDiffSection 是「调试」分区底部的性能报告对比入口。
func (a *root) perfDiffSection() {
	cr := controlRadius()
	st := &a.settings.PerfDiff
	a.ensurePerfDiffFiles()

	ui.Text(locales.SettingsPerfDiff()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsPerfDiffHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	kinds := []string{"perf", "perf-ui"}
	kind := kinds[st.Kind]
	kindSig := ui.NewSignal(kind)
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsPerfDiffSet()).Style(s.Width(perfDiffLabelWidth), s.TextColor(s.Palette.TextMuted))
		ui.Select(kindSig, kinds).Label(locales.SettingsPerfDiffSet()).Style(s.Grow(1)).OnChange(func() {
			next := 0
			if kindSig.Peek() == "perf-ui" {
				next = 1
			}
			if next != st.Kind {
				st.Kind = next
				a.loadPerfDiffFiles(true)
				a.settingsChanged()
			}
		})
	})

	names := make([]string, len(st.Files))
	for i, f := range st.Files {
		names[i] = f.Name
	}
	fileRow := func(label string, value string, set func(string)) {
		sig := ui.NewSignal(value)
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(label).Style(s.Width(perfDiffLabelWidth), s.TextColor(s.Palette.TextMuted))
			sel := ui.Select(sig, names).Label(label).Style(s.Grow(1))
			if len(names) == 0 {
				sel.Disabled(true)
			}
			sel.OnChange(func() { set(sig.Peek()) })
		})
	}
	fileRow(locales.SettingsPerfDiffBaseline(), st.A, func(v string) { st.A = v })
	fileRow(locales.SettingsPerfDiffCurrent(), st.B, func(v string) { st.B = v })

	ui.Text(a.perfDiffDir(st.Kind)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		btn := ui.Button(locales.SettingsPerfDiffShow()).Style(s.Radius(cr))
		if len(st.Files) == 0 {
			btn.Disabled(true)
		}
		btn.OnClick(func() { a.openPerfDiff() })
		if len(st.Files) == 0 && st.Err == "" {
			ui.Text(locales.SettingsPerfDiffEmpty(a.perfDiffDir(st.Kind))).
				Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		}
	})
	if st.Err != "" {
		ui.Text(st.Err).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(st.Err)
	}
}

const perfDiffLabelWidth float32 = 90

// perfDiffWindowView 是独立的 A/B 对比窗口：宽屏表格，尽量一屏看完。
func (a *root) perfDiffWindowView() {
	a.applyTheme()
	st := &a.settings.PerfDiff
	version := func() int {
		if st.Version != nil {
			return st.Version.Get()
		}
		return 0
	}
	ui.DynamicOn(version, func(int) {
		a.setWindowTheme()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			bar := ui.Row().Style(s.Height(TitleBarHeight), s.Width(s.Fill), s.Padding(0, 12), s.Gap(8),
				s.Align(s.Center), s.Background(s.Palette.Surface)).DragWindow()
			bar.Children(func() {
				ui.Text(locales.SettingsPerfDiffTitle()).Style(s.FontWeight(s.Bold), s.FontSize(12.5))
				ui.Spacer()
				ui.DynamicOn(version, func(int) {
					if st.Win != nil {
						windowButtons(st.Win)
					}
				})
			})
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(12), s.Gap(6)).Children(func() {
				if st.AInfo != "" {
					ui.Text(st.AInfo).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
				if st.BInfo != "" {
					ui.Text(st.BInfo).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
				if len(st.Rows) == 0 {
					ui.Text(locales.SettingsPerfDiffNoCases()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					return
				}
				a.perfDiffTable()
			})
		})
	})
	a.windowRim()
}

// perfDiffTableRow 是表格的一行：组间插入空行，组内只有首行显示用例名。
type perfDiffTableRow struct {
	Key    string
	Delta  metrics.CaseDelta
	Spacer bool
	First  bool
}

// perfDiffTableRows 按 suite/case 分组：组间一行间隔，组内首行显示用例名。
func perfDiffTableRows(cases []metrics.CaseDelta) []perfDiffTableRow {
	out := make([]perfDiffTableRow, 0, len(cases)+8)
	last := ""
	for _, d := range cases {
		group := d.Suite + "\x00" + d.Case
		if last != "" && group != last {
			out = append(out, perfDiffTableRow{Key: "gap:" + group, Spacer: true})
		}
		first := group != last
		last = group
		out = append(out, perfDiffTableRow{
			Key:   fmt.Sprintf("%s|%d", group, d.Size),
			Delta: d,
			First: first,
		})
	}
	return out
}

// perfDiffTable 渲染对比行；每个指标的 A→B 与变化率在同一格里。
func (a *root) perfDiffTable() {
	cases := a.settings.PerfDiff.Rows
	rows := perfDiffTableRows(cases)
	cols := []ui.TableColumn{
		{Title: locales.SettingsPerfDiffCase(), Width: 210, Fixed: true},
		{Title: locales.SettingsPerfDiffSize(), Width: 70, Align: s.End},
	}
	for _, m := range cases[0].Metrics {
		cols = append(cols, ui.TableColumn{Title: m.Name + " Δ", Width: 230})
	}
	ui.Table(rows, func(r perfDiffTableRow) string { return r.Key }, cols, func(r perfDiffTableRow, col int) {
		if r.Spacer {
			return
		}
		d := r.Delta
		switch col {
		case 0:
			if r.First {
				ui.Text(d.Suite+"/"+d.Case).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.SingleLine(true)).Tooltip(d.Suite + "/" + d.Case)
			}
		case 1:
			ui.Text(fmt.Sprint(d.Size)).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
		default:
			if col-2 >= len(d.Metrics) {
				return
			}
			m := d.Metrics[col-2]
			color := perfDiffDeltaColor(m.Pct)
			text := fmt.Sprintf("%s → %s  %s", perfDiffValue(m.A, m.AOK, m.Ms, m.Percent), perfDiffValue(m.B, m.BOK, m.Ms, m.Percent), perfDiffPct(m.Pct))
			ui.Text(text).Style(s.FontSize(12.5), s.TextColor(color), s.SingleLine(true)).Tooltip(text)
		}
	}).RowHeight(24).Style(s.Grow(1), s.Width(s.Fill))
}

// perfDiffDeltaColor 与 perfcompare -c 一致：变慢红、变快绿，±5% 内用正文色。
func perfDiffDeltaColor(pct float64) s.Color {
	switch {
	case math.IsNaN(pct):
		return s.Palette.TextMuted
	case pct > perfDiffColorThreshold:
		return s.Palette.Danger
	case pct < -perfDiffColorThreshold:
		return s.Palette.Success
	}
	return s.Palette.Text
}

func perfDiffValue(v float64, ok, ms, percent bool) string {
	if !ok {
		return "—"
	}
	switch {
	case ms:
		return fmt.Sprintf("%.3f ms", v)
	case percent:
		return fmt.Sprintf("%.1f%%", v)
	}
	return fmt.Sprintf("%d", int64(v))
}

func perfDiffPct(p float64) string {
	if math.IsNaN(p) {
		return "—"
	}
	return fmt.Sprintf("%+.1f%%", p)
}
