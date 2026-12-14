package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"db-g/ai"
	_ "db-g/driver/sqlite"
	"db-g/engine"
)

func TestAgentToolboxSelectsConnections(t *testing.T) {
	dir := t.TempDir()
	onePath, twoPath := filepath.Join(dir, "one.db"), filepath.Join(dir, "two.db")
	for _, p := range []string{onePath, twoPath} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	one, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "one", DSN: onePath})
	if err != nil {
		t.Fatal(err)
	}
	if err := one.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := one.RunStatement(t.Context(), "CREATE TABLE one_t (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := one.RunStatement(t.Context(), "INSERT INTO one_t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	_ = one.Close()
	two, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "two", DSN: twoPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := two.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := two.RunStatement(t.Context(), "CREATE TABLE two_t (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO two_t VALUES (7, 'bob')",
		"INSERT INTO two_t VALUES (8, 'carol')",
		"INSERT INTO two_t VALUES (9, 'dave')",
	} {
		if _, err := two.RunStatement(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	_ = two.Close()

	hist := OpenHistory(filepath.Join(dir, "history"))
	profiles := []ConnProfile{
		{ID: "one", Name: "one", Kind: "sqlite", Path: onePath},
		{ID: "two", Name: "two", Kind: "sqlite", Path: twoPath},
	}
	tools := NewAgentToolbox(profiles, "one", hist)
	if len(tools.Specs()) != 10 {
		t.Fatalf("specs: %+v", tools.Specs())
	}
	conns, err := tools.Execute(context.Background(), aiCall("list_connections", `{}`))
	if err != nil || !strings.Contains(conns, `"name":"two"`) || !strings.Contains(conns, `"name":"one"`) {
		t.Fatalf("connections=%s err=%v", conns, err)
	}
	tables, err := tools.Execute(context.Background(), aiCall("list_tables", `{"connection":"two"}`))
	if err != nil || !strings.Contains(tables, `"two_t"`) {
		t.Fatalf("tables=%s err=%v", tables, err)
	}
	rows, err := tools.Execute(context.Background(), aiCall("run_query", `{"connection":"two","sql":"SELECT id,name FROM two_t ORDER BY id","maxRows":1,"offset":0}`))
	if err != nil || !strings.Contains(rows, `"bob"`) {
		t.Fatalf("rows=%s err=%v", rows, err)
	}
	var pageOut QueryOutput
	if err := json.Unmarshal([]byte(rows), &pageOut); err != nil || pageOut.NextCursor == "" {
		t.Fatalf("cursor: %s err=%v", rows, err)
	}
	more, err := tools.Execute(context.Background(), aiCall("fetch_more", fmt.Sprintf(`{"cursor":%q}`, pageOut.NextCursor)))
	if err != nil || !strings.Contains(more, `"carol"`) || !strings.Contains(more, `"offset":1`) {
		t.Fatalf("fetch more=%s err=%v", more, err)
	}
	if _, err := tools.Execute(context.Background(), aiCall("fetch_more", fmt.Sprintf(`{"connection":"one","cursor":%q}`, pageOut.NextCursor))); err == nil {
		t.Fatal("cross-connection cursor must be rejected")
	}
	defaultRows, err := tools.Execute(context.Background(), aiCall("run_query", `{"sql":"SELECT id FROM one_t"}`))
	if err != nil || !strings.Contains(defaultRows, `"rowCount":1`) {
		t.Fatalf("default rows=%s err=%v", defaultRows, err)
	}
	if _, err := tools.Execute(context.Background(), aiCall("run_query", `{"connection":"missing","sql":"SELECT 1"}`)); err == nil {
		t.Fatal("missing connection must fail")
	}
	calls := hist.List("two", 10)
	if len(calls) == 0 {
		t.Fatal("two connection query was not audited")
	}
	seenTwo, seenOne := false, false
	for _, e := range hist.List("two", 10) {
		if e.Source == "ai" && e.ConnID == "two" {
			seenTwo = true
		}
	}
	for _, e := range hist.List("one", 10) {
		if e.Source == "ai" && e.ConnID == "one" {
			seenOne = true
		}
	}
	if !seenTwo || !seenOne {
		t.Fatalf("audit per connection: two=%v one=%v", seenTwo, seenOne)
	}
	tools.mu.Lock()
	opened := len(tools.sessions)
	tools.mu.Unlock()
	if opened != 2 {
		t.Fatalf("opened sessions = %d", opened)
	}
	tools.Close()
	tools.mu.Lock()
	opened = len(tools.sessions)
	tools.mu.Unlock()
	if opened != 0 {
		t.Fatalf("sessions after close = %d", opened)
	}
}

func TestAgentToolboxAuditsMetadataAndDenials(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	seed, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "seed", DSN: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.RunStatement(t.Context(), "CREATE TABLE users (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	_ = seed.Close()

	hist := OpenHistory(filepath.Join(dir, "history"))
	tools := NewAgentToolbox([]ConnProfile{{
		ID: "audit", Name: "audit", Kind: "sqlite", Path: path,
	}}, "audit", hist)
	defer tools.Close()

	if _, err := tools.Execute(t.Context(), aiCall("list_tables", `{}`)); err != nil {
		t.Fatal(err)
	}
	var metadata *HistoryEntry
	for i := range hist.List("audit", 20) {
		e := hist.List("audit", 20)[i]
		if e.Tool == "list_tables" && e.Source == "ai" && e.OK {
			metadata = &e
			break
		}
	}
	if metadata == nil || !strings.Contains(metadata.SQL, "list_tables") {
		t.Fatalf("metadata call not audited: %+v", hist.List("audit", 20))
	}

	tools.AuditTool(t.Context(), ToolAudit{
		Call:   ai.ToolCall{Name: "run_query", Arguments: `{"sql":"SELECT 1"}`},
		Err:    errors.New("denied by user"),
		Reason: "denied",
	})
	var denied *HistoryEntry
	for _, e := range hist.List("audit", 20) {
		if e.Tool == "run_query" && !e.OK && strings.Contains(e.Err, "denied") {
			x := e
			denied = &x
			break
		}
	}
	if denied == nil || denied.Source != "ai" {
		t.Fatalf("denied call not audited: %+v", hist.List("audit", 20))
	}
}

func TestAgentToolboxCachesMetadata(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	seed, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "seed", DSN: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.RunStatement(t.Context(), "CREATE TABLE users (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	_ = seed.Close()

	tools := NewAgentToolbox([]ConnProfile{{
		ID: "cache", Name: "cache", Kind: "sqlite", Path: path,
	}}, "cache", nil)
	opens := 0
	tools.Open = func(ctx context.Context, p ConnProfile) (engine.Session, error) {
		opens++
		sess, err := engine.Open(EngineProfile(p, true))
		if err != nil {
			return nil, err
		}
		if err := sess.Open(ctx); err != nil {
			_ = sess.Close()
			return nil, err
		}
		return sess, nil
	}
	defer tools.Close()

	for i := 0; i < 2; i++ {
		out, err := tools.Execute(t.Context(), aiCall("list_tables", `{}`))
		if err != nil || !strings.Contains(out, `"users"`) {
			t.Fatalf("list_tables #%d = %q err=%v", i+1, out, err)
		}
	}
	if opens != 1 {
		t.Fatalf("metadata cache should reuse the session: opens=%d", opens)
	}
}

type fakeExternalTools struct {
	spec   ai.ToolSpec
	calls  int
	closed bool
}

func (f *fakeExternalTools) Specs() []ai.ToolSpec     { return []ai.ToolSpec{f.spec} }
func (f *fakeExternalTools) Handles(name string) bool { return name == f.spec.Name }
func (f *fakeExternalTools) Execute(context.Context, ai.ToolCall) (string, error) {
	f.calls++
	return `{"external":true}`, nil
}
func (f *fakeExternalTools) Close() { f.closed = true }

func TestAgentToolboxRoutesExternalTools(t *testing.T) {
	ext := &fakeExternalTools{spec: ai.ToolSpec{Name: "mcp_fs_read", Description: "read"}}
	tools := NewAgentToolbox(nil, "", nil)
	tools.External = ext
	defer tools.Close()
	specs := tools.Specs()
	found := false
	for _, spec := range specs {
		if spec.Name == "mcp_fs_read" {
			found = true
		}
	}
	if !found {
		t.Fatalf("external spec missing: %+v", specs)
	}
	out, err := tools.Execute(t.Context(), aiCall("mcp_fs_read", `{}`))
	if err != nil || out != `{"external":true}` || ext.calls != 1 {
		t.Fatalf("external execute = %q err=%v calls=%d", out, err, ext.calls)
	}
}
