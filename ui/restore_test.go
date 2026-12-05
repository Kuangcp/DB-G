package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

func TestRestoreWorkspaceAndConsole(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	s := app.LoadStore(storePath)
	p := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}
	if err := s.Add(p); err != nil {
		t.Fatal(err)
	}
	prof := s.List()[0]
	m := app.NewConsoleManager(s, app.ConsoleFiles{Dir: s.ConsolesDir(), Store: s})
	rec, err := m.Create(prof.ID, "上次的")
	if err != nil {
		t.Fatal(err)
	}
	m.SetText(rec.ID, "SELECT 100")
	m.SetCaret(rec.ID, 7, 7)
	if err := m.Flush(rec.ID); err != nil {
		t.Fatal(err)
	}
	m.FlushCarets()

	a := newRootWithStore(storePath)
	if a.tabs.ActiveConsole != rec.ID {
		t.Fatalf("active console: %q", a.tabs.ActiveConsole)
	}
	if got := a.activeText(); got != "SELECT 100" {
		t.Fatalf("restored text: %q", got)
	}
	if cs, ce := a.code.CaretRunes(); cs != 7 || ce != 7 {
		t.Fatalf("restored caret: %d,%d", cs, ce)
	}
	if _, ok := a.store.GetConsole(rec.ID); !ok {
		t.Fatal("console metadata must exist")
	}
}

func TestRestoreFallsBackOnInvalidIDs(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	raw := `{"conns":[],"consoles":[],"workspaces":[{"id":"w1","name":"默认","members":[],"lastActiveConsoleID":"gone"}],"activeWorkspaceID":"nowhere"}`
	if err := os.WriteFile(storePath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newRootWithStore(storePath)
	if ws, ok := a.consoleMgr().ActiveWorkspace(); !ok || ws.ID != "w1" {
		t.Fatalf("fallback workspace: %+v %v", ws, ok)
	}
	if _, ok := a.consoleMgr().Active(); ok {
		t.Fatal("no console must be active")
	}
	if a.activeText() != "" {
		t.Fatalf("empty buffer expected: %q", a.activeText())
	}
	if a.tabs.ActiveConsole != "" {
		t.Fatalf("active console must be empty: %q", a.tabs.ActiveConsole)
	}
}

func TestEmptyStoreDoesNotWriteOnStartup(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	a := newRootWithStore(storePath)
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if _, err := os.Stat(storePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("startup must not write config: %v", err)
	}
	if !tt.HasText("在左侧数据源下新建或打开控制台") {
		t.Fatalf("empty hint missing: %q", tt.Texts())
	}
}

func TestFlushAllWritesDirtyConsoles(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(prof.ID, "c")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.setActiveText("SELECT 77")
	a.syncActiveBuffer()
	a.FlushAll()
	text, err := app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store}.Read(rec.ID)
	if err != nil || text != "SELECT 77" {
		t.Fatalf("flush all: %q %v", text, err)
	}
}

// 重启还原视口首行：几百行的控制台退出前停在 61 行，重启后 61 行仍在顶部，
// 光标所在行不会把视口顶掉。
func TestRestoreKeepsVisibleFirstLine(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	s := app.LoadStore(storePath)
	p := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}
	if err := s.Add(p); err != nil {
		t.Fatal(err)
	}
	prof := s.List()[0]
	m := app.NewConsoleManager(s, app.ConsoleFiles{Dir: s.ConsolesDir(), Store: s})
	rec, err := m.Create(prof.ID, "长文")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for i := range 300 {
		lines = append(lines, fmt.Sprintf("SELECT %d;", i+1))
	}
	m.SetText(rec.ID, strings.Join(lines, "\n"))
	if err := m.Flush(rec.ID); err != nil {
		t.Fatal(err)
	}
	m.FlushCarets()

	a := newRootWithStore(storePath)
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	rect, ok := tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("editor missing: %q", tt.Texts())
	}
	// 滚到第 61 行（0 起 60），光标停在视口中间的某一行。
	st := a.code.state
	lh := st.LineTop(1) - st.LineTop(0)
	tt.Wheel(rect.X+rect.W/2, rect.Y+rect.H/2, 0, float32(60*lh))
	tt.Frame()
	scrolledLine := firstVisibleLine(st)
	if scrolledLine < 50 {
		t.Fatalf("滚轮没走远: line=%d scrollY=%.2f", scrolledLine, st.ScrollY())
	}
	caretLine := scrolledLine + 6
	off := 0
	for _, line := range strings.Split(a.activeText(), "\n")[:caretLine] {
		off += len(line) + 1
	}
	a.code.SetSelection(off, off)
	a.syncActiveBuffer()
	tt.Frame()

	a.FlushAll() // 退出前落盘
	restarted := newRootWithStore(storePath)
	tt2 := ui.NewTester(rootView(restarted), 1400, 800)
	tt2.Frame()
	st2 := restarted.code.state
	if got := st2.CursorPos().Line; got != caretLine {
		t.Fatalf("光标未还原: %d want %d", got, caretLine)
	}
	got := firstVisibleLine(st2)
	if diff := got - scrolledLine; diff < -1 || diff > 1 {
		t.Fatalf("视口首行未还原: got %d want %d (scrollY=%.2f)", got, scrolledLine, st2.ScrollY())
	}
	if got == st2.CursorPos().Line {
		t.Fatalf("光标行不应被顶到视口顶部: line=%d", got)
	}
}
