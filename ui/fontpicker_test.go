package ui

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

func useSystemFonts(t *testing.T, fonts ...ui.FontFamily) {
	t.Helper()
	old := loadSystemFonts
	loadSystemFonts = func() []ui.FontFamily { return fonts }
	t.Cleanup(func() { loadSystemFonts = old })
}

func TestFontOptionsFilterOrderAndLimit(t *testing.T) {
	all := []ui.FontFamily{
		{Name: "Arial"},
		{Name: "JetBrains Mono", Monospaced: true},
		{Name: "PingFang SC"},
	}
	got := fontOptions(all, "MONO", false)
	if len(got) != 1 || got[0].Name != "JetBrains Mono" {
		t.Fatalf("filtered: %v", got)
	}
	got = fontOptions(all, "", true)
	names := make([]string, len(got))
	for i, f := range got {
		names[i] = f.Name
	}
	if names[0] != "JetBrains Mono" || names[1] != "Arial" || names[2] != "PingFang SC" {
		t.Fatalf("monospaced first: %v", names)
	}
	many := make([]ui.FontFamily, 100)
	for i := range many {
		many[i] = ui.FontFamily{Name: fmt.Sprintf("Font %03d", i)}
	}
	if got := fontOptions(many, "", false); len(got) != 80 {
		t.Fatalf("limit: %d fonts", len(got))
	}
}

func TestFontPickerFiltersAndChooses(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.FontPrefsPath = filepath.Join(t.TempDir(), "fonts.json")
	a.settings.FontPrefs.Editor.Family = ""
	useSystemFonts(t,
		ui.FontFamily{Name: "Arial"},
		ui.FontFamily{Name: "JetBrains Mono", Monospaced: true},
	)
	tt := openSettingsSection(t, a, locales.SettingsFonts())
	tt.Frame()
	if err := tt.Click(locales.SettingsFontChooseSystem()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("JetBrains Mono") || !tt.HasText("Arial") {
		t.Fatalf("system fonts missing: %q", tt.Texts())
	}
	tt.Type("jet")
	if !tt.HasText("JetBrains Mono") {
		t.Fatalf("filtered list lost the match: %q", tt.Texts())
	}
	if tt.HasText("Arial") {
		t.Fatalf("filtered list kept a mismatch: %q", tt.Texts())
	}
	if got := a.settings.FontPrefs.Editor.Family; got != "jet" {
		t.Fatalf("typed family = %q", got)
	}
	if err := tt.Click("JetBrains Mono"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.settings.FontPrefs.Editor.Family; got != "JetBrains Mono" {
		t.Fatalf("chosen family = %q", got)
	}
	if got := a.code.state.Font.Family; got != "JetBrains Mono" {
		t.Fatalf("editor family = %q", got)
	}
	prefs, _ := app.LoadFontPrefs(a.settings.FontPrefsPath)
	if prefs.Editor.Family != "JetBrains Mono" {
		t.Fatalf("saved family = %q", prefs.Editor.Family)
	}
}

// TestFontPickerKeepsArrowInLine checks that the system-font button sits to
// the right of the field, not on a row of its own.
func TestFontPickerKeepsArrowInLine(t *testing.T) {
	a := newConsoleRoot(t)
	value := ""
	tt := newTester(t, func() {
		a.fontPicker(&value, "Test font", "pick a font", false)
	}, 420, 120)
	tt.Frame()
	input, ok := tt.Find("Test font")
	if !ok {
		t.Fatalf("font field missing: %q", tt.Texts())
	}
	arrow, ok := tt.Find(locales.SettingsFontChooseSystem())
	if !ok {
		t.Fatalf("font button missing: %q", tt.Texts())
	}
	if arrow.Y >= input.Y+input.H || input.Y >= arrow.Y+arrow.H {
		t.Fatalf("font button on another row: field=%v button=%v", input, arrow)
	}
	if arrow.X < input.X+input.W {
		t.Fatalf("font button not right of the field: field=%v button=%v", input, arrow)
	}
}
