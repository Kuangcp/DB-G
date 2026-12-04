package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunHealthChecksClean(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	logPath := filepath.Join(dir, "app.log")
	if err := os.WriteFile(logPath, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep := RunHealthChecks(storePath, logPath)
	if !rep.OK() {
		t.Fatalf("clean health report has failures: %s", rep.Text())
	}
	if len(rep.Items) == 0 {
		t.Fatal("expected health items")
	}
	text := rep.Text()
	for _, want := range []string{DisplayName, "[ok] " + HealthConfigDir, "[ok] " + HealthResultBudget} {
		if !strings.Contains(text, want) {
			t.Fatalf("report missing %q:\n%s", want, text)
		}
	}
}

func TestRunHealthChecksCorruptStore(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	if err := os.WriteFile(storePath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep := RunHealthChecks(storePath, filepath.Join(dir, "app.log"))
	state := appHealthState(t, rep, HealthStore)
	if state != HealthWarn && state != HealthFail {
		t.Fatalf("corrupt store state = %v", state)
	}
}

func TestRunHealthChecksSecretKey(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	keyPath := SecretKeyPath(storePath)
	if err := os.WriteFile(keyPath, make([]byte, 16), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := appHealthState(t, RunHealthChecks(storePath, filepath.Join(dir, "app.log")), HealthSecretKey); got != HealthFail {
		t.Fatalf("short key state = %v", got)
	}
	if err := os.WriteFile(keyPath, make([]byte, 32), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := appHealthState(t, RunHealthChecks(storePath, filepath.Join(dir, "app.log")), HealthSecretKey); got != HealthWarn {
		t.Fatalf("loose key state = %v", got)
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := appHealthState(t, RunHealthChecks(storePath, filepath.Join(dir, "app.log")), HealthSecretKey); got != HealthOK {
		t.Fatalf("good key state = %v", got)
	}
}

func TestRunHealthChecksMissingExternalFile(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "connections.json")
	raw := `{"connections":[{"id":"c1","name":"local","kind":"sqlite","path":"` + filepath.ToSlash(filepath.Join(dir, "a.db")) + `"}],"consoles":[{"id":"k1","connectionID":"c1","name":"q","external":true,"filePath":"` + filepath.ToSlash(filepath.Join(dir, "missing.sql")) + `"}]}`
	if err := os.WriteFile(storePath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	rep := RunHealthChecks(storePath, filepath.Join(dir, "app.log"))
	if got := appHealthState(t, rep, HealthExternalSQL); got != HealthWarn {
		t.Fatalf("missing external file state = %v\n%s", got, rep.Text())
	}
}

func appHealthState(t *testing.T, rep HealthReport, key string) HealthState {
	t.Helper()
	for _, it := range rep.Items {
		if it.Key == key {
			return it.State
		}
	}
	t.Fatalf("health item %q missing", key)
	return HealthOK
}
