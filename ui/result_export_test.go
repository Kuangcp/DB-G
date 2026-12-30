package ui

import (
	"path/filepath"
	"testing"
	"time"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func TestExportIconOpensDialog(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(resultWith([]string{"id"}, []any{int64(1)}), "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click(locales.ExportMenu()); err != nil {
		t.Fatalf("export icon button: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		locales.ExportDialogTitle(),
		locales.ExportFormat(),
		locales.ExportRows(),
		locales.ExportDelimiter(),
		locales.ExportQuote(),
		locales.ExportHeader(),
		locales.ExportRowLimit(),
		locales.ExportAction(),
	} {
		if !tt.HasText(want) {
			t.Fatalf("export dialog missing %q: %q", want, tt.Texts())
		}
	}
	if !a.exportState.Open {
		t.Fatal("export dialog must stay open")
	}
	if got := &a.exportState; got.Format.Get() != "csv" || got.Delimiter.Get() != "," || got.Quote.Get() != `"` || !got.Header.Get() || got.RowLimit.Get() != 0 || got.Selection {
		t.Fatalf("default export state: %+v", got)
	}
}

func TestExportDialogUsesSavedPrefsAndSelection(t *testing.T) {
	a := newTestRoot()
	a.settings.ExportPrefs = app.ExportPrefs{Format: "jsonl", Delimiter: ";", Quote: "'", Header: false, RowLimit: 25}
	a.openExportDialog()
	if got := &a.exportState; got.Format.Get() != "jsonl" || got.Delimiter.Get() != ";" || got.Quote.Get() != "'" || got.Header.Get() || got.RowLimit.Get() != 25 {
		t.Fatalf("saved prefs not applied: %+v", got)
	}
	a.openExportSelectionDialog([]int{0, 2}, []int{0, 1})
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText(locales.ExportSelectionDialogTitle()) || !tt.HasText(locales.ExportSelectionSummary(2, 2)) {
		t.Fatalf("selection dialog missing: %q", tt.Texts())
	}
	if !a.exportState.Selection || len(a.exportState.SelRows) != 2 || len(a.exportState.SelCols) != 2 {
		t.Fatalf("selection state: %+v", &a.exportState)
	}
}

func TestExportBusyIndicator(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"id"},
		Rows:    [][]any{{int64(1)}},
	}, "")
	a.exportState.Busy = true
	a.exportState.Full.Set(true)
	a.exportState.Format.Set("csv")
	a.exportState.Rows.Store(1234)
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("正在全量导出 CSV") || !tt.HasText("已写 1234 行") {
		t.Fatalf("busy export indicator missing: %q", tt.Texts())
	}

	a.setDialogFlag(&a.exportState.CloseConfirm, true)
	tt.Frame()
	if !tt.HasText("正在导出，确定退出？") || !tt.HasText("继续导出") || !tt.HasText("仍要退出") {
		t.Fatalf("close confirmation missing: %q", tt.Texts())
	}
}

func TestExportDefaultName(t *testing.T) {
	now := time.Date(2026, 11, 18, 9, 10, 59, 0, time.Local)
	if got := exportDefaultName(now, ".json"); got != "20261118-0910.json" {
		t.Fatalf("json name: %q", got)
	}
	if got := exportDefaultName(now, ".sql"); got != "20261118-0910.sql" {
		t.Fatalf("sql name: %q", got)
	}
}

func TestExportDialogConfirmPersistsPrefs(t *testing.T) {
	a := newRootWithStore(filepath.Join(t.TempDir(), "connections.json"))
	a.con.SetOutcome(resultWith([]string{"id"}, []any{int64(1)}), "")
	a.openExportDialog()
	st := &a.exportState
	st.Format.Set("jsonl")
	st.Delimiter.Set(";")
	st.Quote.Set("'")
	st.Header.Set(false)
	st.RowLimit.Set(40)
	a.confirmExportDialog()
	if st.Open {
		t.Fatal("confirm must close the dialog")
	}
	want := app.ExportPrefs{Format: "jsonl", Delimiter: ";", Quote: "'", Header: false, RowLimit: 40}
	if a.settings.ExportPrefs != want {
		t.Fatalf("in-memory prefs = %+v", a.settings.ExportPrefs)
	}
	got, warn := app.LoadExportPrefs(a.settings.ExportPrefsPath)
	if warn != "" || got != want {
		t.Fatalf("persisted prefs = %+v warn=%q", got, warn)
	}
}
