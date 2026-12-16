package ui

import "db-g/app"

// loadPreferences 读取设置相关的本地偏好文件并记录解析告警。
// 新增偏好项只改这里和对应设置文件，不再改 root.go 的启动流程。
func (a *root) loadPreferences(paths app.ConfigPaths) {
	a.settings.KeymapPath = paths.Keymap()
	if warn := a.loadKeymap(); warn != "" {
		a.setSettingsNotice("keymap", warn, true)
	}
	a.applyEditorBindings()

	a.settings.FontPrefsPath = paths.Fonts()
	var fontWarn string
	a.settings.FontPrefs, fontWarn = app.LoadFontPrefs(a.settings.FontPrefsPath)
	if fontWarn != "" {
		a.setSettingsNotice("font", fontWarn, true)
	}
	a.applyFontPrefs()

	a.settings.ResultPrefsPath = paths.Results()
	var resultWarn string
	a.settings.ResultPrefs, resultWarn = app.LoadResultPrefs(a.settings.ResultPrefsPath)
	if resultWarn != "" {
		a.setSettingsNotice("result", resultWarn, true)
	}
	a.applyResultLimits()

	a.settings.ConsolePrefsPath = paths.Console()
	var consoleWarn string
	a.settings.ConsolePrefs, consoleWarn = app.LoadConsolePrefs(a.settings.ConsolePrefsPath)
	if consoleWarn != "" {
		a.setSettingsNotice("console", consoleWarn, true)
	}

	a.settings.TreePrefsPath = paths.Tree()
	var treeWarn string
	a.settings.TreePrefs, treeWarn = app.LoadTreePrefs(a.settings.TreePrefsPath)
	if treeWarn != "" {
		a.setSettingsNotice("tree", treeWarn, true)
	}

	a.settings.SnippetsPath = paths.Snippets()
	var snippetWarn string
	a.settings.Snippets, snippetWarn = app.LoadSnippets(a.settings.SnippetsPath)
	if snippetWarn != "" {
		a.setSettingsNotice("snippet", snippetWarn, true)
	}

	a.settings.LogPrefsPath = paths.Logs()
	var logPrefsWarn string
	a.settings.LogPrefs, logPrefsWarn = app.LoadLogPrefs(a.settings.LogPrefsPath)
	if logPrefsWarn != "" {
		a.setSettingsNotice("debug", logPrefsWarn, true)
	}
	app.SetDebugLogs(a.settings.LogPrefs.Debug)

	a.settings.ExportPrefsPath = paths.Export()
	var exportWarn string
	a.settings.ExportPrefs, exportWarn = app.LoadExportPrefs(a.settings.ExportPrefsPath)
	if exportWarn != "" {
		a.setSettingsNotice("export", exportWarn, true)
	}

	a.settings.ThemePath = paths.Theme()
	var themeWarn string
	a.settings.ThemePrefs, themeWarn = app.LoadThemePrefs(a.settings.ThemePath)
	if themeWarn != "" {
		a.setSettingsNotice("theme", themeWarn, true)
	}

	a.settings.LocalePrefsPath = paths.Locale()
	var localePrefs app.LocalizationPrefs
	var localeWarn string
	localePrefs, localeWarn = app.LoadLocalePrefs(a.settings.LocalePrefsPath)
	if localeWarn != "" {
		a.setSettingsNotice("locale", localeWarn, true)
	}
	a.settings.LocalePref = localePrefs.Locale
}
