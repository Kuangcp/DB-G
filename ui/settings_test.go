package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	"db-g/sql"
)

// openSettingsSection 打开设置窗口并切到指定分区。
func openSettingsSection(t *testing.T, a *root, label string) *testRootTester {
	t.Helper()
	tt := newTester(t, a.settingsView, 720, 520)
	tt.Frame()
	if err := tt.Click(label); err != nil {
		t.Fatalf("切到「%s」分区: %v", label, err)
	}
	tt.Frame()
	return tt
}

func TestSettingsViewShowsPerformanceControls(t *testing.T) {
	a := newConsoleRoot(t)
	tt := openSettingsSection(t, a, "调试")
	for _, want := range []string{locales.SettingsDevPerf(), "行数=", "3k", "12k", "100k", "刷新"} {
		if !tt.HasText(want) {
			t.Fatalf("settings view missing %q: %q", want, tt.Texts())
		}
	}
}

func TestTopBarDropsDebugControls(t *testing.T) {
	a := newConsoleRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	for _, gone := range []string{"3k", "12k", "100k"} {
		if tt.HasText(gone) {
			t.Fatalf("top bar must not show %q any more: %q", gone, tt.Texts())
		}
	}
	if !tt.HasText("设置") {
		t.Fatalf("settings button missing: %q", tt.Texts())
	}
	if !tt.HasText("查找") {
		t.Fatalf("find controls must stay in the toolbar: %q", tt.Texts())
	}
}

func TestSettingsPresetWritesActiveConsole(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(prof.ID, "预设")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := openSettingsSection(t, a, "调试")
	tt.Scroll(360, 300, 0, 900) // 渲染与健康检查占用更多高度，滚到预设区
	tt.Frame()
	if err := tt.Click("3k"); err != nil {
		t.Fatal(err)
	}
	want := sql.BuildSQL(3_000)
	if got := a.activeText(); got != want {
		t.Fatalf("preset must fill the editor: got %d runes, want %d", len([]rune(got)), len([]rune(want)))
	}
	text, err := app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store}.Read(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if text != want {
		t.Fatalf("preset must be saved to the console file: got %d runes", len([]rune(text)))
	}
}

func TestSettingsPresetNeedsActiveConsole(t *testing.T) {
	a := newConsoleRoot(t)
	before := a.activeText()
	tt := openSettingsSection(t, a, "调试")
	tt.Scroll(360, 300, 0, 900)
	tt.Frame()
	_ = tt.Click("12k")
	if got := a.activeText(); got != before {
		t.Fatalf("preset must do nothing without an active console: %d runes", len([]rune(got)))
	}
}

type fakeSettingsWin struct {
	focuses  int
	updates  int
	options  mygo.WindowOptions
	position [2]int
	size     [2]int
	gotPos   bool
	gotSize  bool
}

func (f *fakeSettingsWin) Focus()            { f.focuses++ }
func (f *fakeSettingsWin) Update(func())     { f.updates++ }
func (f *fakeSettingsWin) Minimize()         {}
func (f *fakeSettingsWin) IsMaximized() bool { return false }
func (f *fakeSettingsWin) ToggleMaximize()   {}
func (f *fakeSettingsWin) Close()            {}
func (f *fakeSettingsWin) SetTitle(string)   {}
func (f *fakeSettingsWin) SetBackgroundColor(string) error {
	return nil
}
func (f *fakeSettingsWin) SetPosition(x, y int) {
	f.position, f.gotPos = [2]int{x, y}, true
}
func (f *fakeSettingsWin) SetSize(w, h int) {
	f.size, f.gotSize = [2]int{w, h}, true
}

type fakeWindowStates struct {
	states map[string]mygo.WindowState
}

func (f fakeWindowStates) LoadWindowStates() (map[string]mygo.WindowState, error) {
	return f.states, nil
}

func (f fakeWindowStates) SaveWindowStates(map[string]mygo.WindowState) error { return nil }

func TestSettingsWindowRestoresPositionAndSize(t *testing.T) {
	open := func(t *testing.T, st mygo.WindowState) *fakeSettingsWin {
		t.Helper()
		a := newConsoleRoot(t)
		a.SetWindowStateStore(fakeWindowStates{states: map[string]mygo.WindowState{settingsStateKey: st}})
		f := &fakeSettingsWin{}
		a.settings.OpenWin = func(mygo.WindowOptions) settingsWin { return f }
		a.openSettings()
		return f
	}

	f := open(t, mygo.WindowState{X: 120, Y: 80, Width: 900, Height: 700})
	if !f.gotPos || f.position != [2]int{120, 80} {
		t.Fatalf("position = %v (set=%v), want 120,80", f.position, f.gotPos)
	}
	if !f.gotSize || f.size != [2]int{900, 700} {
		t.Fatalf("size = %v (set=%v), want 900x700", f.size, f.gotSize)
	}

	// 最大化时保存的不是普通窗口范围，不能套用。
	f = open(t, mygo.WindowState{X: 120, Y: 80, Width: 900, Height: 700, Maximized: true})
	if f.gotPos || f.gotSize {
		t.Fatalf("maximized state must not set bounds: pos=%v size=%v", f.gotPos, f.gotSize)
	}
}

func TestSettingsButtonOpensSingletonWindow(t *testing.T) {
	a := newConsoleRoot(t)
	var created []*fakeSettingsWin
	a.settings.OpenWin = func(o mygo.WindowOptions) settingsWin {
		f := &fakeSettingsWin{options: o}
		created = append(created, f)
		return f
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if len(created) != 1 {
		t.Fatalf("设置 must open exactly one window: %d", len(created))
	}
	if created[0].options.Title != "设置 — "+app.DisplayName {
		t.Fatalf("window options: %+v", created[0].options)
	}
	if !created[0].options.Frameless || created[0].options.StateKey != "settings" {
		t.Fatalf("settings window must be frameless and remembered: %+v", created[0].options)
	}
	// 再点一次：聚焦已有窗口，不新建
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if len(created) != 1 || created[0].focuses == 0 {
		t.Fatalf("second click must focus the existing window: created=%d focuses=%d", len(created), created[0].focuses)
	}
	// 关窗后清空单例，再点能重开
	a.settings.Win = nil
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if len(created) != 2 {
		t.Fatalf("closed window must be recreated: %d", len(created))
	}
}

func TestSettingsHasRefreshCompletionsButton(t *testing.T) {
	a := newConsoleRoot(t)
	tt := openSettingsSection(t, a, "调试")
	if !tt.HasText("刷新补全缓存") {
		t.Fatalf("refresh completions button missing: %q", tt.Texts())
	}
}

func TestSettingsShowsLogPath(t *testing.T) {
	a := newConsoleRoot(t)
	dir := initTestLogs(t)
	tt := openSettingsSection(t, a, "调试")
	if !tt.HasText(dir) {
		t.Fatalf("settings must show the log dir %q: %q", dir, tt.Texts())
	}
	if !tt.HasText("打开日志目录") {
		t.Fatalf("open-log button missing: %q", tt.Texts())
	}
	if !tt.HasText(locales.SettingsDevPerf()) || !tt.HasText("3k") {
		t.Fatalf("developer tools must be appended to the debug section: %q", tt.Texts())
	}
}

// 设置窗口是左右布局：左侧导航切换右侧内容。
func TestSettingsSectionsSwitch(t *testing.T) {
	a := newConsoleRoot(t)
	tt := openSettingsSection(t, a, "调试")
	if !tt.HasText("打开日志目录") {
		t.Fatalf("调试分区内容缺失: %q", tt.Texts())
	}
	if tt.HasText("字号") {
		t.Fatalf("调试分区不该显示编辑器的字号: %q", tt.Texts())
	}
	// 再切回字体
	if err := tt.Click("字体"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("字号") {
		t.Fatalf("字体分区内容缺失: %q", tt.Texts())
	}
}

// 字号改大后立刻应用到编辑器，并落盘。
func TestEditorFontSizeAppliesAndSaves(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.FontPrefsPath = filepath.Join(t.TempDir(), "fonts.json")
	tt := openSettingsSection(t, a, "字体")
	if got := a.code.state.Font.Size; got != 13 {
		t.Fatalf("默认字号 %v", got)
	}
	if err := tt.Click("Increase"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.code.state.Font.Size; got != 14 {
		t.Fatalf("点 + 之后编辑器字号应为 14，实际 %v", got)
	}
	prefs, warn := app.LoadFontPrefs(a.settings.FontPrefsPath)
	if warn != "" {
		t.Fatal(warn)
	}
	if prefs.Editor.Size != 14 {
		t.Fatalf("没落盘: %+v", prefs)
	}
	// 恢复默认
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.code.state.Font.Size; got != 13 {
		t.Fatalf("恢复默认后字号应为 13，实际 %v", got)
	}
}

// 字体族写进去就会落到编辑器和预览上。
func TestEditorFontFamilyApplies(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.FontPrefsPath = filepath.Join(t.TempDir(), "fonts.json")
	_ = openSettingsSection(t, a, "字体")
	a.settings.FontPrefs.Editor.Family = "JetBrains Mono"
	a.applyFontPrefs()
	if got := a.code.state.Font.Family; got != "JetBrains Mono" {
		t.Fatalf("字体族没应用: %q", got)
	}
	prefs, _ := app.LoadFontPrefs(a.settings.FontPrefsPath)
	if prefs.Editor.Family != "JetBrains Mono" {
		t.Fatalf("没落盘: %+v", prefs)
	}
}

// 三个区域各有字体控件，功能界面字体落到主题上。
func TestFontSectionCoversThreeAreas(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.FontPrefsPath = filepath.Join(t.TempDir(), "fonts.json")
	tt := openSettingsSection(t, a, "字体")
	for _, want := range []string{"编辑区", "结果区", "控制台标签", "功能界面"} {
		if !tt.HasText(want) {
			t.Fatalf("字体分区缺少 %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("预览") {
		t.Fatalf("字体分区不应再有预览: %q", tt.Texts())
	}
	a.settings.FontPrefs.UI = "Noto Sans CJK SC"
	a.applyFontPrefs()
	var got string
	tt = newTester(t, func() {
		c := ui.Current()
		a.applyTheme()
		got = ui.Untrack(func() string { return c.Theme().Font })
		ui.Text("x")
	}, 400, 200)
	tt.Frame()
	if got != "Noto Sans CJK SC" {
		t.Fatalf("功能界面字体没进入主题: %q", got)
	}
	prefs, _ := app.LoadFontPrefs(a.settings.FontPrefsPath)
	if prefs.UI != "Noto Sans CJK SC" {
		t.Fatalf("没落盘: %+v", prefs)
	}
}

// 窗口左下角显示版本号。
func TestSettingsShowsVersion(t *testing.T) {
	a := newConsoleRoot(t)
	tt := newTester(t, a.settingsView, 720, 520)
	tt.Frame()
	if !tt.HasText(app.Version()) {
		t.Fatalf("缺少版本号 %q: %q", app.Version(), tt.Texts())
	}
}

// 外观分区：默认项齐全，切换模式/强调色/密度即时生效并落盘。
func TestAppearanceSectionControls(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.ThemePath = filepath.Join(t.TempDir(), "theme.json")
	tt := openSettingsSection(t, a, "外观")
	tt.SetSize(720, 900)
	tt.Frame()
	for _, want := range []string{"跟随系统", "浅色", "深色", "强调色", "密度", "预览", "恢复默认", "导出主题…", "导入主题…"} {
		if !tt.HasText(want) {
			t.Fatalf("appearance section missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("深色"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.ThemePrefs.Mode != app.ThemeModeDark {
		t.Fatalf("mode: %+v", a.settings.ThemePrefs)
	}
	if got, _ := app.LoadThemePrefs(a.settings.ThemePath); got.Mode != app.ThemeModeDark {
		t.Fatalf("persisted mode: %+v", got)
	}
	if err := tt.Click("强调色：紫"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ThemePrefs.Accent != "violet" {
		t.Fatalf("accent: %+v", a.settings.ThemePrefs)
	}
	if err := tt.Click("强调色：青绿"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ThemePrefs.Accent != "teal" {
		t.Fatalf("accent: %+v", a.settings.ThemePrefs)
	}
	if err := tt.Click("紧凑"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ThemePrefs.Density != app.ThemeDensityCompact {
		t.Fatalf("density: %+v", a.settings.ThemePrefs)
	}
}

// 调试分区：渲染方式（三档 + Vulkan 呈现）与其它调试项一起。
func TestDebugSectionRendererControls(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.ThemePath = filepath.Join(t.TempDir(), "theme.json")
	tt := openSettingsSection(t, a, "调试")
	tt.SetSize(720, 1000)
	tt.Frame()
	for _, want := range []string{"渲染", "自动选择", "硬件渲染", "软件渲染", "Vulkan 呈现方式", "自动", "同步文件", "等待 GPU"} {
		if !tt.HasText(want) {
			t.Fatalf("debug section missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("软件渲染"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ThemePrefs.Renderer != app.RendererSoftware || !a.settings.ThemePrefs.SoftwareRender {
		t.Fatalf("software renderer not selected: %+v", a.settings.ThemePrefs)
	}
	if err := tt.Click("硬件渲染"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ThemePrefs.Renderer != app.RendererGPU || a.settings.ThemePrefs.SoftwareRender {
		t.Fatalf("hardware renderer not selected: %+v", a.settings.ThemePrefs)
	}
	if err := tt.Click("等待 GPU"); err != nil {
		t.Fatal(err)
	}
	if got := a.settings.ThemePrefs.VulkanPresent; got != app.VulkanPresentFence {
		t.Fatalf("vulkan present: %q", got)
	}
	if got, _ := app.LoadThemePrefs(a.settings.ThemePath); got.Renderer != app.RendererGPU || got.VulkanPresent != app.VulkanPresentFence {
		t.Fatalf("persisted rendering: %+v", got)
	}
}

// 恢复默认清空覆盖项。
func TestAppearanceReset(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.ThemePath = filepath.Join(t.TempDir(), "theme.json")
	a.setThemePrefs(app.ThemePrefs{Mode: "dark", Accent: "violet", Density: "compact", Radius: 10, FontSize: 16})
	tt := openSettingsSection(t, a, "外观")
	tt.SetSize(720, 900)
	tt.Frame()
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ThemePrefs != app.DefaultThemePrefs() {
		t.Fatalf("reset: %+v", a.settings.ThemePrefs)
	}
}

// 主题文件导出/导入往返（对话框之外的实现）。
func TestThemeExportImport(t *testing.T) {
	a := newConsoleRoot(t)
	path := filepath.Join(t.TempDir(), "theme.json")
	a.setThemePrefs(app.ThemePrefs{Mode: "light", Accent: "#7c3aed", Density: "roomy", Radius: 4, FontSize: 15})
	if err := exportThemeFile(path, a.settings.ThemePrefs); err != nil {
		t.Fatal(err)
	}
	a.setThemePrefs(app.DefaultThemePrefs())
	prefs, warn, err := importThemeFile(path)
	if err != nil || len(warn) != 0 {
		t.Fatalf("import: warn=%v err=%v", warn, err)
	}
	a.applyImportedTheme(prefs, warn)
	want := app.ThemePrefs{Mode: "light", Scheme: app.ThemeSchemeDefault, Accent: "#7c3aed", Density: "roomy", Radius: 4, FontSize: 15, Renderer: app.RendererAuto}
	if a.settings.ThemePrefs != want {
		t.Fatalf("imported: %+v want %+v", a.settings.ThemePrefs, want)
	}
}

func TestSettingsTitleBarControls(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.Win = &fakeSettingsWin{}
	tt := newTester(t, a.settingsView, 760, 600)
	tt.Frame()
	for _, label := range []string{"设置", "最小化", "最大化", "关闭窗口"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("settings title bar missing %q: %q", label, tt.Texts())
		}
	}
}

// clickNumberPlus 点指定数字输入框右侧的 +；同页有多个 Increase 时按输入框位置定位。
func clickNumberPlus(t *testing.T, tt *testRootTester, label string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("找不到数字输入框 %q: %v", label, tt.Texts())
	}
	tt.ClickAt(r.X+r.W-10, r.Y+r.H/2)
	tt.Frame()
}

// clickRestoreAtTitle 点标题行右端的「恢复默认」；同页有两个时按标题的纵向位置定位。
func clickRestoreAtTitle(t *testing.T, tt *testRootTester, title string) {
	t.Helper()
	heading, ok := tt.Find(title)
	if !ok {
		t.Fatalf("找不到标题 %q: %v", title, tt.Texts())
	}
	btn, ok := tt.Find(locales.SettingsRestoreDefaults())
	if !ok {
		t.Fatalf("找不到「恢复默认」: %v", tt.Texts())
	}
	tt.ClickAt(btn.X+btn.W/2, heading.Y+heading.H/2)
	tt.Frame()
}

func TestTreeHideEmptySettingHidesZeroGroups(t *testing.T) {
	a := newSidebarRoot(t)
	a.settings.TreePrefsPath = filepath.Join(t.TempDir(), "tree.json")
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, treeFakeSession{objs: []engine.DBObject{
		{Kind: engine.ObjectTable, Name: "users"},
	}})
	openTreeConnForTest(t, a, stored)
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("表 (1)") || !tt.HasText("视图 (0)") || !tt.HasText("触发器 (0)") {
		t.Fatalf("default tree groups missing: %q", tt.Texts())
	}
	stt := openSettingsSection(t, a, locales.SettingsWorkspace())
	if !stt.HasText(locales.SettingsTreeTitle()) || !stt.HasText(locales.SettingsTreeHideEmpty()) {
		t.Fatalf("tree settings section missing: %q", stt.Texts())
	}
	cb, ok := stt.AccessByRole(ui.RoleCheckBox, locales.SettingsTreeHideEmpty())
	if !ok {
		t.Fatalf("hide-empty checkbox missing: %q", stt.Texts())
	}
	stt.ClickAt(cb.Bounds.X+cb.Bounds.W/2, cb.Bounds.Y+cb.Bounds.H/2)
	stt.Frame()
	if !a.settings.TreePrefs.HideEmpty {
		t.Fatal("hide-empty pref not toggled")
	}
	prefs, warn := app.LoadTreePrefs(a.settings.TreePrefsPath)
	if warn != "" || !prefs.HideEmpty {
		t.Fatalf("tree prefs not saved: %+v warn=%q", prefs, warn)
	}
	tt.Frame()
	if !tt.HasText("表 (1)") {
		t.Fatalf("non-empty group should stay: %q", tt.Texts())
	}
	if tt.HasText("视图 (0)") || tt.HasText("触发器 (0)") {
		t.Fatalf("empty groups should be hidden: %q", tt.Texts())
	}
}

func TestResultBudgetSettingAppliesAndSaves(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.ResultPrefsPath = filepath.Join(t.TempDir(), "results.json")
	if got := a.settings.ResultPrefs.BudgetMB; got != 8 {
		t.Fatalf("default budget = %d", got)
	}
	if got := a.newConsole().ResultBudgetMB(); got != 8 {
		t.Fatalf("new console budget = %d", got)
	}
	tt := openSettingsSection(t, a, locales.SettingsWorkspace())
	for _, want := range []string{"结果大小预算", "每页行数", "MB", "恢复默认"} {
		if !tt.HasText(want) {
			t.Fatalf("结果分区缺少 %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Increase"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.settings.ResultPrefs.BudgetMB; got != 9 {
		t.Fatalf("budget after + = %d, want 9MB", got)
	}
	if got := a.runtime("live").ResultBudgetMB(); got != 9 {
		t.Fatalf("live console budget = %d, want 9MB", got)
	}
	prefs, warn := app.LoadResultPrefs(a.settings.ResultPrefsPath)
	if warn != "" || prefs.BudgetMB != 9 {
		t.Fatalf("not saved: %+v warn=%q", prefs, warn)
	}
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.settings.ResultPrefs.BudgetMB; got != 8 {
		t.Fatalf("budget after reset = %d", got)
	}
	if got := a.runtime("live").ResultBudgetMB(); got != 8 {
		t.Fatalf("live console budget after reset = %d", got)
	}
}

func TestTabFontSizeAppliesAndSaves(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.FontPrefsPath = filepath.Join(t.TempDir(), "fonts.json")
	if got := a.tabFontSize(); got != float32(app.DefaultTabFontSize) {
		t.Fatalf("默认标签字号 = %v", got)
	}
	a.settings.FontPrefs.TabSize = 15
	a.applyFontPrefs()
	if got := a.tabFontSize(); got != 15 {
		t.Fatalf("标签字号没应用: %v", got)
	}
	prefs, warn := app.LoadFontPrefs(a.settings.FontPrefsPath)
	if warn != "" || prefs.TabSize != 15 {
		t.Fatalf("没落盘: %+v warn=%q", prefs, warn)
	}
}

func TestConsoleSaveDelaySetting(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.ConsolePrefsPath = filepath.Join(t.TempDir(), "console.json")
	tt := openSettingsSection(t, a, locales.SettingsWorkspace())
	if !tt.HasText("自动保存") {
		t.Fatalf("控制台分区缺少自动保存说明: %q", tt.Texts())
	}
	clickNumberPlus(t, tt, locales.SettingsSaveDelay())
	if got := a.consoleMgr().SaveDelay; got != 6*time.Second {
		t.Fatalf("save delay = %v, want 6s", got)
	}
	prefs, warn := app.LoadConsolePrefs(a.settings.ConsolePrefsPath)
	if warn != "" || prefs.SaveDelaySeconds != 6 {
		t.Fatalf("not saved: %+v warn=%q", prefs, warn)
	}
	clickRestoreAtTitle(t, tt, locales.SettingsConsoleTitle())
	if got := a.consoleMgr().SaveDelay; got != 5*time.Second {
		t.Fatalf("reset delay = %v, want 5s", got)
	}
}

// 设置窗口右侧滚动到底时，最后一个控件必须完整落在窗口内，不能被底边裁掉。
func TestSettingsContentReachesWindowBottom(t *testing.T) {
	a := newConsoleRoot(t)
	tt := openSettingsSection(t, a, "外观")
	tt.Scroll(500, 300, 0, 2000)
	tt.Frame()
	rect, ok := tt.Find("导入主题…")
	if !ok {
		t.Fatalf("导入主题按钮缺失: %q", tt.Texts())
	}
	if rect.Y+rect.H > 520 {
		t.Fatalf("底部控件被窗口裁掉: rect=%+v height=520", rect)
	}
}

// 字体/结果/控制台分区的数字输入框要留足数字宽度，不能被 −/+ 按钮挤没。
func TestSettingsNumberFieldsWideEnough(t *testing.T) {
	a := newConsoleRoot(t)
	cases := []struct {
		section string
		label   string
	}{
		{locales.SettingsFonts(), locales.SettingsEditorFontSize()},
		{locales.SettingsWorkspace(), locales.SettingsBudget()},
		{locales.SettingsWorkspace(), locales.SettingsSaveDelay()},
	}
	for _, c := range cases {
		tt := openSettingsSection(t, a, c.section)
		rect, ok := tt.Find(c.label)
		if !ok {
			t.Fatalf("分区 %q 找不到数字输入框 %q: %v", c.section, c.label, tt.Texts())
		}
		if rect.W < settingsNumberWidth {
			t.Fatalf("%q 输入框宽 %v，小于 %v", c.label, rect.W, settingsNumberWidth)
		}
	}
}

// 设置窗口左侧导航固定 120px，所有分区标签都在这一列内可见。
func TestSettingsNavWidth(t *testing.T) {
	a := newConsoleRoot(t)
	tt := newTester(t, a.settingsView, 720, 520)
	tt.Frame()
	for _, label := range []string{"外观", "字体", "工作区", "调试"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("缺少分区 %q: %v", label, tt.Texts())
		}
		if r.W != settingsNavWidth {
			t.Fatalf("%q 行宽 %v，应为 %v", label, r.W, settingsNavWidth)
		}
	}
	if err := tt.Click(locales.SettingsWorkspace()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, title := range []string{locales.SettingsTreeTitle(), locales.SettingsResultsTitle(), locales.SettingsConsoleTitle(), locales.SettingsProfiles()} {
		if !tt.HasText(title) {
			t.Fatalf("工作区分区缺少标题 %q: %v", title, tt.Texts())
		}
	}
}

// 调试分区里有健康检查：本地项、探测、最近错误与复制报告。
func TestSettingsHealthSection(t *testing.T) {
	a := newConsoleRoot(t)
	initTestLogs(t)
	app.LogWarn("exec", "health probe warning")
	app.LogError("conn", "dial failed")
	tt := openSettingsSection(t, a, "调试")
	tt.SetSize(720, 900)
	tt.Frame()
	for _, want := range []string{
		locales.SettingsHealthTitle(),
		locales.HealthItemConfigDir(),
		locales.HealthItemSecretKey(),
		locales.SettingsHealthProbeTitle(),
		locales.SettingsHealthRecentErrors(),
		"health probe warning",
		"dial failed",
	} {
		if !tt.HasText(want) {
			t.Fatalf("health section missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click(locales.SettingsHealthCopyReport()); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); !strings.Contains(got, app.DisplayName) || !strings.Contains(got, "[ok] "+app.HealthConfigDir) {
		t.Fatalf("report clipboard = %q", got)
	}
	// 重新检查
	if err := tt.Click(locales.SettingsHealthRecheck()); err != nil {
		t.Fatal(err)
	}
}

// 探测按钮：headless 下同步跑完，结果写进内存并展示。
func TestSettingsHealthProbe(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tt := openSettingsSection(t, a, "调试")
	tt.SetSize(720, 900)
	tt.Frame()
	if !tt.HasText(locales.SettingsHealthProbeNever()) {
		t.Fatalf("probe state missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.SettingsHealthProbe()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.SettingsHealthProbeOK("")) {
		// 文案带延迟参数，退化为包含「可达」
		if !strings.Contains(strings.Join(tt.Texts(), "\n"), "可达") {
			t.Fatalf("probe result missing: %q", tt.Texts())
		}
	}
	if res, ok := a.health.Probes[p.ID]; !ok || !res.OK {
		t.Fatalf("probe result = %+v ok=%v", res, ok)
	}
}

// 连接多时探测列表限高滚动：最近错误仍留在窗口内，不用滚过整张连接表。
func TestSettingsHealthProbeListScrolls(t *testing.T) {
	a := newConsoleRoot(t)
	path := seedConnFile(t)
	for i := 0; i < 30; i++ {
		if err := a.store.Add(app.ConnProfile{Name: fmt.Sprintf("conn-%02d", i), Kind: "sqlite", Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	tt := openSettingsSection(t, a, "调试")
	tt.Frame()
	if !tt.HasText("conn-00") {
		t.Fatalf("probe list missing the first connection: %q", tt.Texts())
	}
	if !tt.HasText(locales.SettingsHealthRecentErrors()) {
		t.Fatalf("recent errors pushed below the debug page: %q", tt.Texts())
	}
}

// 顶栏错误旁的「复制诊断」：剪贴板得到脱敏诊断行。
func TestTitleBarCopyDiagnostic(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	a.consoleErr = "dial tcp 127.0.0.1:1: connection refused"
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.HealthCopyDiagnostic()); err != nil {
		t.Fatal(err)
	}
	got := tt.Clipboard()
	if !strings.Contains(got, "class=network") || !strings.Contains(got, "kind=sqlite") {
		t.Fatalf("diagnostic clipboard = %q", got)
	}
}

// 设置窗口在句柄接通前先建视图时，标题栏按钮要随后补画。
func TestSettingsTitleBarButtonsAfterAttach(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.Win = nil
	tt := newTester(t, a.settingsView, 760, 600)
	tt.Frame()
	if tt.HasText("最小化") {
		t.Fatalf("buttons shown before a window: %q", tt.Texts())
	}
	a.settings.Win = &fakeSettingsWin{}
	a.bumpWindow()
	tt.Frame()
	if !tt.HasText("最小化") {
		t.Fatalf("buttons missing after attach: %q", tt.Texts())
	}
}
