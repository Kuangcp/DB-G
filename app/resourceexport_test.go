package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"db-g/engine"
)

type fakeExportSession struct {
	pages        []*engine.ResourceExportPage
	calls        []string
	formats      []string
	ids          []engine.ResourceID
	failOnCall   int
	err          error
	repeatCursor bool
}

func (s *fakeExportSession) Open(context.Context) error { return nil }
func (s *fakeExportSession) Close() error               { return nil }
func (s *fakeExportSession) Caps() engine.Capabilities  { return engine.CapResources }
func (s *fakeExportSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{IsQuery: true}, nil
}
func (s *fakeExportSession) ExportResource(_ context.Context, id engine.ResourceID, cursor string, opts engine.ResourceExportOptions) (*engine.ResourceExportPage, error) {
	call := len(s.calls)
	s.calls = append(s.calls, cursor)
	s.formats = append(s.formats, opts.Format)
	s.ids = append(s.ids, id)
	if s.failOnCall > 0 && call == s.failOnCall {
		return nil, s.err
	}
	if s.repeatCursor {
		return &engine.ResourceExportPage{Data: []byte("x"), Next: "same", Entries: 1}, nil
	}
	if call >= len(s.pages) {
		return &engine.ResourceExportPage{Done: true}, nil
	}
	return s.pages[call], nil
}

type plainExportSession struct{}

func (plainExportSession) Open(context.Context) error { return nil }
func (plainExportSession) Close() error               { return nil }
func (plainExportSession) Caps() engine.Capabilities  { return engine.CapResources }
func (plainExportSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{IsQuery: true}, nil
}

func TestWriteResourceExportFileWritesPagesAtomically(t *testing.T) {
	sess := &fakeExportSession{pages: []*engine.ResourceExportPage{
		{Data: []byte("hello"), Next: "c2", Entries: 2},
		{Data: []byte(" world"), Done: true, Entries: 1},
	}}
	path := filepath.Join(t.TempDir(), "sub", "etc.json")
	var progress []ResourceExportProgress
	res, err := WriteResourceExportFile(context.Background(), path, sess, "root",
		engine.ResourceExportOptions{Format: "json"}, func(p ResourceExportProgress) {
			progress = append(progress, p)
		})
	if err != nil {
		t.Fatal(err)
	}
	if res.Keys != 3 || res.Bytes != 11 {
		t.Fatalf("result = %+v", res)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "hello world" {
		t.Fatalf("file = %q err=%v", data, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
	if len(sess.calls) != 2 || sess.calls[0] != "" || sess.calls[1] != "c2" {
		t.Fatalf("cursors = %v", sess.calls)
	}
	if len(sess.formats) != 2 || sess.formats[0] != "json" || len(sess.ids) != 2 || sess.ids[0] != "root" {
		t.Fatalf("opts = %v ids=%v", sess.formats, sess.ids)
	}
	if len(progress) != 2 || progress[0].Keys != 2 || progress[1].Keys != 3 || progress[1].Bytes != 11 {
		t.Fatalf("progress = %+v", progress)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 || entries[0].Name() != "etc.json" {
		t.Fatalf("temp files left: %v err=%v", entries, err)
	}
}

func TestWriteResourceExportFileCleansTempOnFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "etc.json")
	sess := &fakeExportSession{
		pages:      []*engine.ResourceExportPage{{Data: []byte("partial"), Next: "c2", Entries: 1}},
		failOnCall: 1,
		err:        errors.New("boom"),
	}
	if _, err := WriteResourceExportFile(context.Background(), path, sess, "", engine.ResourceExportOptions{}, nil); err == nil || err.Error() != "boom" {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target should not exist: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temp files left: %v err=%v", entries, err)
	}
}

func TestWriteResourceExportFileRejectsBadSessions(t *testing.T) {
	dir := t.TempDir()
	if _, err := WriteResourceExportFile(context.Background(), filepath.Join(dir, "a.json"), plainExportSession{}, "", engine.ResourceExportOptions{}, nil); err == nil {
		t.Fatal("missing exporter must fail")
	}
	sess := &fakeExportSession{repeatCursor: true, pages: []*engine.ResourceExportPage{{Data: []byte("x"), Entries: 1}}}
	if _, err := WriteResourceExportFile(context.Background(), filepath.Join(dir, "b.json"), sess, "", engine.ResourceExportOptions{}, nil); err == nil {
		t.Fatal("repeated cursor must fail")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed exports left files: %v err=%v", entries, err)
	}
}

func TestWriteResourceExportFileCanceled(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sess := &fakeExportSession{pages: []*engine.ResourceExportPage{{Done: true}}}
	if _, err := WriteResourceExportFile(ctx, filepath.Join(dir, "c.json"), sess, "", engine.ResourceExportOptions{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(sess.calls) != 0 {
		t.Fatalf("canceled export must not call plugin: %v", sess.calls)
	}
}
