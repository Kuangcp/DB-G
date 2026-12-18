package ui

import (
	"testing"

	"db-g/engine"
	"db-g/locales"
)

// 信息栏由 Store 字段驱动：受影响行数变化只更新绑定，不重建信息栏节点。
func TestResultInfoUpdatesInPlace(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{IsQuery: false, Affected: 3}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText(locales.ResultAffected(3)) {
		t.Fatalf("affected rows missing: %q", tt.Texts())
	}
	made := tt.Stats().Made

	a.con.SetOutcome(&engine.QueryResult{IsQuery: false, Affected: 7}, "")
	a.syncResultInfo()
	tt.Tester.Frame()
	if !tt.HasText(locales.ResultAffected(7)) {
		t.Fatalf("affected rows not updated: %q", tt.Texts())
	}
	if got := tt.Stats().Made; got != made {
		t.Fatalf("info bar rebuilt: nodes %d -> %d", made, got)
	}
}
