package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"db-g/app"
	"db-g/engine"
)

// newPerfTree 铺 conns 个数据源 × 每源 perConn 张表，连接与表分组全部展开。
func newPerfTree(t *testing.T, conns, perConn int) *root {
	t.Helper()
	a := newSidebarRoot(t)
	dbPath := filepath.Join(t.TempDir(), "perf.db")
	f, err := os.Create(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	for i := range conns {
		id := fmt.Sprintf("perf-%02d", i)
		if err := a.store.Add(app.ConnProfile{ID: id, Name: id, Kind: "sqlite", Path: dbPath}); err != nil {
			t.Fatal(err)
		}
		objs := make([]engine.DBObject, perConn)
		for j := range objs {
			objs[j] = engine.DBObject{Kind: engine.ObjectTable, Name: fmt.Sprintf("table_%05d", j)}
		}
		a.tree.setDataAt(id, map[engine.ObjectKind][]engine.DBObject{engine.ObjectTable: objs})
		a.tree.setCountsAt(id, map[engine.ObjectKind]int{engine.ObjectTable: perConn})
		a.tree.setConnExpanded(id, true)
		a.tree.setOpen(id+"|"+kindKey(engine.ObjectTable), true)
	}
	return a
}

func TestObjectTreeScrollPerf(t *testing.T) {
	perfGate(t)
	a := newPerfTree(t, 10, 5_000)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	res := perfCase(t, "tree", "scroll", 50_000, 20, func() {
		tt.Scroll(140, 500, 0, 240)
		tt.Frame()
	})
	perfNotes(t, "tree", "scroll", "10 conns x 5000 tables")
	if res.P99 > 12*time.Millisecond {
		t.Fatalf("tree scroll p99 = %v, want <= 12ms", res.P99)
	}
	checkAllocs(t, "tree scroll", res.Allocs, 25_000)
}

func TestObjectTreeSearchPerf(t *testing.T) {
	perfGate(t)
	a := newPerfTree(t, 10, 5_000)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	i := 0
	res := perfCase(t, "tree", "search-typing", 50_000, 200, func() {
		i++
		a.tree.ObjSearch.Set(fmt.Sprintf("table_%05d", i))
		tt.Frame()
	})
	// 整帧渲染（不只搜索本身）：mygo beta.11 下实测约 3k allocs/op，留 2x 余量。
	checkAllocs(t, "tree search-typing", res.Allocs, 10_000)
	perfNotes(t, "tree", "search-typing", "ObjSearch set directly, excludes key handling")
}
