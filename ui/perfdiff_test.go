package ui

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"

	"db-g/locales"
	"db-g/metrics"
)

func TestPerfDiffSettingsComparesReports(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.PerfDiff.Dir = t.TempDir()
	dir := filepath.Join(a.settings.PerfDiff.Dir, "perf")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, mod time.Time, p99 float64) {
		r := &metrics.Report{
			StartedAt: "2026-12-19T01:00:00Z",
			Env:       metrics.Env{Revision: name},
			Cases: []metrics.Case{{
				Suite: "editor", Case: "typing", Size: 3000,
				P50Ms: 5, P95Ms: 8, P99Ms: p99, AllocsPerOp: 100,
			}},
		}
		path := filepath.Join(dir, name)
		if err := r.WriteJSON(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	write("old.json", now.Add(-2*time.Hour), 10)
	write("new.json", now.Add(-time.Hour), 12)

	win := &fakeSettingsWin{}
	a.settings.PerfDiff.OpenWin = func(o mygo.WindowOptions) settingsWin {
		win.options = o
		return win
	}

	tt := openSettingsSection(t, a, locales.SettingsDebug())
	tt.SetSize(720, 1200)
	tt.Frame()
	tt.Scroll(360, 300, 0, 4000)
	tt.Frame()
	if !tt.HasText(locales.SettingsPerfDiff()) {
		t.Fatalf("perf diff controls missing: %q", tt.Texts())
	}
	st := &a.settings.PerfDiff
	if st.A != "old.json" || st.B != "new.json" {
		t.Fatalf("default selection A=%q B=%q, want old.json/new.json", st.A, st.B)
	}

	if err := tt.Click(locales.SettingsPerfDiffShow()); err != nil {
		t.Fatalf("open comparison: %v", err)
	}
	if win.options.Width != 1500 || win.options.Height != 960 {
		t.Fatalf("comparison window size = %dx%d", win.options.Width, win.options.Height)
	}
	if a.settings.PerfDiff.Win != win {
		t.Fatal("comparison window not attached")
	}

	wt := newTester(t, a.perfDiffWindowView, 1500, 960)
	wt.Frame()
	if !wt.HasText(locales.SettingsPerfDiffTitle()) {
		t.Fatalf("comparison window missing title: %q", wt.Texts())
	}
	if !wt.HasText("editor/typing") {
		t.Fatalf("comparison rows missing: %q", wt.Texts())
	}
	if r, ok := wt.Find("editor/typing"); !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 1500 || r.Y+r.H > 960 {
		t.Fatalf("comparison row outside the window: %+v ok=%v", r, ok)
	}
	if len(st.Rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(st.Rows))
	}
	pct := st.Rows[0].Metrics[2].Pct
	if pct < 19.9 || pct > 20.1 {
		t.Fatalf("p99 change = %v, want +20%%", pct)
	}
}

func TestPerfDiffEmptyDirectory(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.PerfDiff.Dir = t.TempDir()
	tt := openSettingsSection(t, a, locales.SettingsDebug())
	tt.SetSize(720, 1200)
	tt.Frame()
	tt.Scroll(360, 300, 0, 4000)
	tt.Frame()
	if !tt.HasText(locales.SettingsPerfDiffEmpty(a.perfDiffDir(0))) {
		t.Fatalf("empty reports hint missing: %q", tt.Texts())
	}
	if a.settings.PerfDiff.Win != nil {
		t.Fatal("comparison window should stay closed without reports")
	}
}

func TestPerfDiffDeltaColor(t *testing.T) {
	if got := perfDiffDeltaColor(10); got != s.Palette.Danger {
		t.Fatalf("slower = %v, want danger", got)
	}
	if got := perfDiffDeltaColor(-10); got != s.Palette.Success {
		t.Fatalf("faster = %v, want success", got)
	}
	if got := perfDiffDeltaColor(2); got != s.Palette.Text {
		t.Fatalf("noise = %v, want text", got)
	}
	if got := perfDiffDeltaColor(math.NaN()); got != s.Palette.TextMuted {
		t.Fatalf("missing = %v, want muted", got)
	}
}

func TestPerfDiffTableRowsGroupByCase(t *testing.T) {
	rows := perfDiffTableRows([]metrics.CaseDelta{
		{Suite: "editor", Case: "typing", Size: 3000},
		{Suite: "editor", Case: "typing", Size: 12000},
		{Suite: "editor", Case: "scroll", Size: 3000},
	})
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	if !rows[0].First || rows[1].First || !rows[2].Spacer || !rows[3].First {
		t.Fatalf("grouping = %+v", rows)
	}
}
