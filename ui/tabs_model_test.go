package ui

import "testing"

// 标签条按 Key 保留行：改一个控制台名只更新该行绑定，不重建标签条节点。
func TestTabStripForStoreUpdatesInPlace(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, err := m.Create(prof.ID, "查询一")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(prof.ID, "查询二"); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1000, 700)
	tt.Frame()
	if _, ok := tt.Find("查询一"); !ok {
		t.Fatalf("tab label missing: %q", tt.Texts())
	}
	made := tt.Stats().Made

	if err := m.Rename(rec.ID, "改名"); err != nil {
		t.Fatal(err)
	}
	a.syncTabStrip()
	tt.Tester.Frame()
	tt.Tester.Frame()
	if _, ok := tt.Find("改名"); !ok {
		t.Fatalf("renamed tab not rendered: %q", tt.Texts())
	}
	if got := tt.Stats().Made; got != made {
		t.Fatalf("tab strip rebuilt: nodes %d -> %d", made, got)
	}
}
