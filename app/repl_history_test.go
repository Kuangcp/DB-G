package app

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestReplHistoryPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history", "repl.json")
	h := OpenReplHistory(path)
	if got := h.Load("c1", "db0"); len(got) != 0 {
		t.Fatalf("empty history = %v", got)
	}
	for _, cmd := range []string{"PING", "GET a"} {
		if err := h.Add("c1", "db0", cmd); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Add("c1", "db0", "GET a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Add("c1", "db1", "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	if got := h.Load("c1", "db0"); !reflect.DeepEqual(got, []string{"PING", "GET a"}) {
		t.Fatalf("db0 history = %v", got)
	}
	// 重新打开文件后仍在。
	if got := OpenReplHistory(path).Load("c1", "db1"); !reflect.DeepEqual(got, []string{"SELECT 1"}) {
		t.Fatalf("db1 history = %v", got)
	}
}

func TestReplHistoryCapAndCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repl.json")
	h := OpenReplHistory(path)
	for i := 0; i < ReplHistoryKeep+50; i++ {
		if err := h.Add("c", "db0", fmt.Sprintf("CMD %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	got := h.Load("c", "db0")
	if len(got) != ReplHistoryKeep || got[0] != "CMD 50" {
		t.Fatalf("capped history len=%d first=%q", len(got), got[0])
	}

	if err := os.WriteFile(path, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := h.Load("c", "db0"); len(got) != 0 {
		t.Fatalf("corrupt file = %v", got)
	}
	if err := h.Add("c", "db0", "PING"); err != nil {
		t.Fatal(err)
	}
	if got := h.Load("c", "db0"); !reflect.DeepEqual(got, []string{"PING"}) {
		t.Fatalf("recovered history = %v", got)
	}
}
