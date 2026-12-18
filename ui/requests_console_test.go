package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"db-g/app"
	"db-g/engine"
)

type requestsFakeSession struct {
	mu  sync.Mutex
	got []string
}

func (s *requestsFakeSession) Open(context.Context) error { return nil }
func (s *requestsFakeSession) Close() error               { return nil }
func (s *requestsFakeSession) Caps() engine.Capabilities  { return 0 }
func (s *requestsFakeSession) RunStatement(_ context.Context, sql string) (*engine.QueryResult, error) {
	s.mu.Lock()
	s.got = append(s.got, sql)
	s.mu.Unlock()
	return &engine.QueryResult{
		IsQuery: true, Columns: []string{"value"}, Rows: [][]any{{sql}},
	}, nil
}

func (s *requestsFakeSession) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.got...)
}

func waitRequestsIdle(t *testing.T, a *root, sess *requestsFakeSession, want int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.drainPostQueue()
		got := sess.snapshot()
		running := false
		for _, rt := range a.tabs.Consoles {
			if rt.Running() {
				running = true
				break
			}
		}
		if len(got) >= want && !running {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %d requests, got %q", want, sess.snapshot())
	return nil
}

func TestRequestsConsoleExecutesCursorAndSelection(t *testing.T) {
	const kind = "test-requests-ui"
	sess := &requestsFakeSession{}
	if err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "Requests", Console: engine.SyntaxRequests,
	}, func(engine.Profile) (engine.Session, error) { return sess, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal(kind) })

	a := newConsoleRoot(t)
	if err := a.store.Add(app.ConnProfile{Name: "ES", Kind: kind, Host: "127.0.0.1", Port: 9200}); err != nil {
		t.Fatal(err)
	}
	p := a.store.List()[0]
	a.testSetSession(p.ID, sess)
	rec, err := a.consoleMgr().Create(p.ID, "req")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	if got := a.consoleSyntaxForConn(p.ID); got != engine.SyntaxRequests {
		t.Fatalf("console syntax = %v", got)
	}

	text := "GET /_cluster/health\n\nPOST /logs/_search\n{\"query\":{\"match_all\":{}}}\n\nGET /_cat/indices?format=json"
	a.setActiveText(text)
	// 光标放在第二条请求里：只执行当前请求。
	off := strings.Index(text, "POST /logs/_search")
	a.setSelection(off, off)
	a.runSQL()
	got := waitRequestsIdle(t, a, sess, 1)
	if got[0] != "POST /logs/_search\n{\"query\":{\"match_all\":{}}}" {
		t.Fatalf("cursor request = %q", got[0])
	}

	// 选中全部：按空行拆成 3 条请求顺序执行。
	a.setSelection(0, len(text))
	a.runSQL()
	got = waitRequestsIdle(t, a, sess, 4)
	want := []string{
		"POST /logs/_search\n{\"query\":{\"match_all\":{}}}",
		"GET /_cluster/health",
		"POST /logs/_search\n{\"query\":{\"match_all\":{}}}",
		"GET /_cat/indices?format=json",
	}
	if len(got) != len(want) {
		t.Fatalf("executed %d requests: %q", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("request %d = %q, want %q", i, got[i], want[i])
		}
	}
}
