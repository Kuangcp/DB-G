package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"db-g/engine"
)

type fakeSession struct {
	mu    sync.Mutex
	got   string
	block chan struct{}
}

func (f *fakeSession) Open(context.Context) error { return nil }
func (f *fakeSession) Close() error               { return nil }
func (f *fakeSession) Caps() engine.Capabilities  { return 0 }
func (f *fakeSession) Cancel() bool               { return false }

func (f *fakeSession) RunStatement(ctx context.Context, q string) (*engine.QueryResult, error) {
	f.mu.Lock()
	f.got = q
	f.mu.Unlock()
	if f.block != nil {
		select {
		case <-f.block:
			return &engine.QueryResult{IsQuery: true, Columns: []string{"ok"}, Rows: [][]any{{"y"}}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &engine.QueryResult{Affected: 3}, nil
}

func waitFor(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", d)
}

func TestRunCompletes(t *testing.T) {
	f := &fakeSession{}
	c := NewConsole()
	if !c.Run(f, "UPDATE t SET x=1") {
		t.Fatal("Run must start")
	}
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if c.Err() != "" {
		t.Fatalf("err: %s", c.Err())
	}
	if got := c.Result(); got == nil || got.Affected != 3 {
		t.Fatalf("result: %+v", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.got != "UPDATE t SET x=1" {
		t.Fatalf("sql = %q", f.got)
	}
}

func TestRunRequiresSession(t *testing.T) {
	c := NewConsole()
	if c.Run(nil, "SELECT 1") {
		t.Fatal("nil session must refuse")
	}
}

func TestRunGuards(t *testing.T) {
	f := &fakeSession{block: make(chan struct{})}
	c := NewConsole()
	if !c.Run(f, "SELECT 1") {
		t.Fatal("first run must start")
	}
	if c.Run(f, "SELECT 2") {
		t.Fatal("second run while running must refuse")
	}
	close(f.block)
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if c.Run(f, "") {
		t.Fatal("empty query must refuse")
	}
}

func TestCancelStopsRun(t *testing.T) {
	f := &fakeSession{block: make(chan struct{})}
	c := NewConsole()
	if !c.Run(f, "SELECT slow") {
		t.Fatal("run must start")
	}
	c.Cancel()
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if !strings.Contains(c.Err(), "context canceled") {
		t.Fatalf("err = %q", c.Err())
	}
}

func TestCancelLeavesNoStaleResult(t *testing.T) {
	f := &fakeSession{block: make(chan struct{})}
	c := NewConsole()
	if !c.Run(f, "SELECT 1") {
		t.Fatal("first run")
	}
	if c.Run(f, "SELECT 2") {
		t.Fatal("a running console must reject a second run")
	}
	c.Cancel()
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if c.Result() != nil || c.Err() == "" {
		t.Fatalf("cancel must surface an error and no result: %+v %q", c.Result(), c.Err())
	}
	f2 := &fakeSession{}
	if !c.Run(f2, "SELECT 3") {
		t.Fatal("must be runnable again after cancel")
	}
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if c.Err() != "" {
		t.Fatalf("err after rerun: %q", c.Err())
	}
}

func TestRunTimeoutFires(t *testing.T) {
	f := &fakeSession{block: make(chan struct{})}
	c := NewConsole()
	if !c.RunTimeout(f, "SELECT slow", 30*time.Millisecond) {
		t.Fatal("run must start")
	}
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if !strings.Contains(c.Err(), "查询超时") {
		t.Fatalf("err = %q", c.Err())
	}
	if c.Result() != nil {
		t.Fatalf("timeout must not keep a result: %+v", c.Result())
	}
	// 超时后同一 Console 仍可继续执行。
	f2 := &fakeSession{}
	if !c.Run(f2, "SELECT 1") {
		t.Fatal("must be runnable again after timeout")
	}
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if c.Err() != "" {
		t.Fatalf("err after rerun: %q", c.Err())
	}
}

func TestAbortIfInvalidatesStuckRun(t *testing.T) {
	f := &fakeSession{block: make(chan struct{})}
	c := NewConsole()
	if !c.Run(f, "SELECT slow") {
		t.Fatal("run must start")
	}
	gen := c.Generation()
	if !c.AbortIf(gen, "已强制停止") {
		t.Fatal("abort must apply to the running generation")
	}
	if c.Running() || !strings.Contains(c.Err(), "强制停止") || c.Result() != nil {
		t.Fatalf("after abort: running=%v err=%q result=%v", c.Running(), c.Err(), c.Result())
	}
	if c.AbortIf(gen, "again") {
		t.Fatal("the same generation must not abort twice")
	}
	close(f.block) // 释放旧查询；它完成时不能把结果写回
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if c.Result() != nil || !strings.Contains(c.Err(), "强制停止") {
		t.Fatalf("stale result must be ignored: %+v %q", c.Result(), c.Err())
	}
}

type progressSession struct {
	started chan struct{}
	release chan struct{}
}

func (p *progressSession) Open(context.Context) error { return nil }
func (p *progressSession) Close() error               { return nil }
func (p *progressSession) Caps() engine.Capabilities  { return 0 }
func (p *progressSession) Cancel() bool               { return false }
func (p *progressSession) RunStatement(ctx context.Context, _ string) (*engine.QueryResult, error) {
	engine.ReportProgress(ctx, engine.QueryProgress{Rows: 7, Bytes: 2048})
	close(p.started)
	<-p.release
	return nil, context.Canceled
}

func TestProgressAndCancelingState(t *testing.T) {
	p := &progressSession{started: make(chan struct{}), release: make(chan struct{})}
	c := NewConsole()
	if !c.Run(p, "SELECT slow") {
		t.Fatal("run must start")
	}
	<-p.started
	if rows, bytes := c.Progress(); rows != 7 || bytes != 2048 {
		t.Fatalf("progress: %d %d", rows, bytes)
	}
	c.Cancel()
	if !c.Canceling() {
		t.Fatal("cancel must be visible immediately")
	}
	close(p.release)
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
}

type budgetSession struct {
	got int
}

func (s *budgetSession) Open(context.Context) error { return nil }
func (s *budgetSession) Close() error               { return nil }
func (s *budgetSession) Caps() engine.Capabilities  { return 0 }
func (s *budgetSession) RunStatement(ctx context.Context, _ string) (*engine.QueryResult, error) {
	s.got = engine.ResultBudget(ctx)
	return &engine.QueryResult{Affected: 1}, nil
}

func TestConsolePassesResultBudget(t *testing.T) {
	c := NewConsole()
	c.SetResultBudgetMB(16)
	s := &budgetSession{}
	if !c.Run(s, "UPDATE t SET x=1") {
		t.Fatal("run must start")
	}
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if s.got != 16<<20 {
		t.Fatalf("session saw budget %d, want %d", s.got, 16<<20)
	}
}

// 执行期间保留上一份结果：刷新时 UI 仍能画旧网格，表节点不被拆掉。
func TestConsoleKeepsLastResultWhileRunning(t *testing.T) {
	f := &fakeSession{block: make(chan struct{})}
	c := NewConsole()
	before := &engine.QueryResult{IsQuery: true, Columns: []string{"a"}, Rows: [][]any{{1}}}
	c.SetOutcome(before, "")
	if c.LastResult() != nil {
		t.Fatalf("last before any run: %+v", c.LastResult())
	}
	if !c.Run(f, "SELECT 1") {
		t.Fatal("Run must start")
	}
	if c.Result() != nil {
		t.Fatalf("result must clear while running: %+v", c.Result())
	}
	if got := c.LastResult(); got != before {
		t.Fatalf("last result while running: %+v", got)
	}
	close(f.block)
	waitFor(t, 2*time.Second, func() bool { return !c.Running() })
	if got := c.Result(); got == nil || got.IsQuery != true {
		t.Fatalf("new result: %+v", got)
	}
	if got := c.LastResult(); got != before {
		t.Fatalf("last result after run must stay the previous one: %+v", got)
	}
}

func TestProgressPublisherThrottleAndRouting(t *testing.T) {
	c := NewConsole()
	var progress, normal int
	c.SetPublisher(func(f func()) { normal++; f() })
	c.SetProgressPublisher(func(f func()) { progress++; f() })
	c.mu.Lock()
	c.running = true
	c.mu.Unlock()

	// 首次进度立即上报；同一时间窗内的后续上报被合并。
	c.reportProgress(engine.QueryProgress{Rows: 7, Bytes: 100})
	c.reportProgress(engine.QueryProgress{Rows: 9, Bytes: 200})
	if progress != 1 || normal != 0 {
		t.Fatalf("progress=%d normal=%d, want progress=1 normal=0", progress, normal)
	}
	if rows, _ := c.Progress(); rows != 7 {
		t.Fatalf("progress state rows = %d, want 7", rows)
	}
	// 超过间隔后的进度继续上报，并只走进度通道。
	c.mu.Lock()
	c.progAt = time.Now().Add(-progressPublishInterval)
	c.mu.Unlock()
	c.reportProgress(engine.QueryProgress{Rows: 10, Bytes: 300})
	if progress != 2 || normal != 0 {
		t.Fatalf("after interval: progress=%d normal=%d, want 2/0", progress, normal)
	}
	if rows, _ := c.Progress(); rows != 10 {
		t.Fatalf("progress state rows = %d, want 10", rows)
	}

	// 未设置进度通道时沿用普通通知通道，保持旧调用方兼容。
	c2 := NewConsole()
	var fallback int
	c2.SetPublisher(func(f func()) { fallback++; f() })
	c2.mu.Lock()
	c2.running = true
	c2.mu.Unlock()
	c2.reportProgress(engine.QueryProgress{Rows: 1, Bytes: 1})
	if fallback != 1 {
		t.Fatalf("fallback publish count = %d, want 1", fallback)
	}
}
