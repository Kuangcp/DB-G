package ui

import (
	"testing"
)

func TestRunSQLWarnsRiskyStatement(t *testing.T) {
	a := newConsoleRoot(t)
	seedConsoleConn(t, a, "本地")
	a.setActiveText("update users set name = 'x'")
	a.runSQL()
	if !a.modal.GuardOpen || a.modal.GuardBlocked || len(a.modal.GuardRisks) != 1 {
		t.Fatalf("guard: %+v", a)
	}
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("高危 SQL 提醒") || !tt.HasText("仍然执行") {
		t.Fatalf("guard modal missing: %q", tt.Texts())
	}
}

func TestRunSQLBlocksRiskyStatementOnConnection(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(prof.ID, "删除")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	p, _ := a.store.Get(prof.ID)
	p.GuardBlock = true
	if err := a.store.Update(p); err != nil {
		t.Fatal(err)
	}
	a.setActiveText("delete from users")
	a.runSQL()
	if !a.modal.GuardOpen || !a.modal.GuardBlocked || a.consoleErr == "" {
		t.Fatalf("blocked: open=%v blocked=%v err=%q", a.modal.GuardOpen, a.modal.GuardBlocked, a.consoleErr)
	}
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("已阻断高危 SQL") || tt.HasText("仍然执行") {
		t.Fatalf("blocked modal: %q", tt.Texts())
	}
}

// 关闭后再次触发高危 SQL，确认弹窗必须重新出现（开关信号不能停在旧的 false）。
func TestGuardModalReopensAfterClose(t *testing.T) {
	a := newConsoleRoot(t)
	seedConsoleConn(t, a, "本地")
	a.setActiveText("update users set name = 'x'")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()

	a.runSQL()
	tt.Frame()
	if !tt.HasText("高危 SQL 提醒") {
		t.Fatalf("首次运行应弹确认: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if a.modal.GuardOpen {
		t.Fatal("取消后应关闭")
	}

	a.runSQL()
	tt.Frame()
	if !tt.HasText("高危 SQL 提醒") {
		t.Fatalf("再次运行必须立刻重新弹确认: %q", tt.Texts())
	}
}
