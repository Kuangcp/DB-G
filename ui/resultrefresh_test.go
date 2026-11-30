package ui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/engine"
)

// refreshScrollFake 是一次可阻塞的刷新执行：started 后停在 release，再返回 res。
type refreshScrollFake struct {
	started chan struct{}
	release chan struct{}
	res     *engine.QueryResult
}

func (f *refreshScrollFake) Open(context.Context) error { return nil }
func (f *refreshScrollFake) Close() error               { return nil }
func (f *refreshScrollFake) Caps() engine.Capabilities  { return 0 }
func (f *refreshScrollFake) Cancel() bool               { return false }
func (f *refreshScrollFake) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	close(f.started)
	<-f.release
	return f.res, nil
}

// wideScrollResult 造 30 个宽列；tag 只进值，列名不变（刷新时 SQL 相同）。
func wideScrollResult(tag string) *engine.QueryResult {
	cols := make([]string, 30)
	row := make([]any, 30)
	for i := range cols {
		cols[i] = fmt.Sprintf("column_%02d", i)
		row[i] = fmt.Sprintf("v%02d", i)
		if tag == "b" {
			row[i] = fmt.Sprintf("%s-longer-value-%s", row[i], tag)
		}
	}
	return &engine.QueryResult{IsQuery: true, Columns: cols, Rows: [][]any{row, row}}
}

// 刷新（重新执行查询）时结果区保留上一份结果：横向滚到第 7 列后点刷新，
// 刷新前后该列位置不动；新数据更长也不重算列宽，避免列横向跳动。
func TestRefreshKeepsColumnScrollAndWidths(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(wideScrollResult("a"), "")
	tt := ui.NewTester(rootView(a), 1200, 800)
	for range 3 {
		tt.Frame()
	}
	cell, ok := tt.Find("v07")
	if !ok {
		t.Fatalf("cell v07 missing: %q", tt.Texts())
	}
	tt.Scroll(cell.X+5, cell.Y+2, 500, 0)
	for range 3 {
		tt.Frame()
	}
	col7, _ := tt.Find("column_07")
	start := col7.X

	f := &refreshScrollFake{started: make(chan struct{}), release: make(chan struct{}), res: wideScrollResult("b")}
	a.testSetSession("test", f)
	a.startRerun("SELECT 1")
	if !a.isRefreshing(a.con) {
		t.Fatal("rerun must be marked as a refresh")
	}
	<-f.started

	// 查询进行中：上一份结果仍在，表不拆。
	tt.Frame()
	if !tt.HasText("执行中") {
		t.Fatalf("running state missing: %q", tt.Texts())
	}
	if during, ok := tt.Find("column_07"); !ok || during.X != start {
		t.Fatalf("column 7 moved while refreshing: %v (want %v)", during.X, start)
	}

	close(f.release)
	waitFor(t, 2*time.Second, func() bool { return !a.isRefreshing(a.con) })
	for range 3 {
		tt.Frame()
	}
	if res := a.currentRuntime().Result(); res == nil || res.Columns[0] != "column_00" {
		t.Fatalf("refreshed result missing: %+v", res)
	}
	if !tt.HasText("v07-longer-value-b") {
		t.Fatalf("refreshed data missing: %q", tt.Texts())
	}
	if after, ok := tt.Find("column_07"); !ok || after.X != start {
		t.Fatalf("column 7 moved after refresh: %v (want %v)", after.X, start)
	}
}
