package metrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReportWriteJSONRoundTrip(t *testing.T) {
	r := NewReport("headless")
	r.Add(Case{Suite: "editor", Case: "typing", Size: 3000, Unit: "frame", Samples: 30, P50Ms: 5.8, P99Ms: 7.9})
	r.Finish()

	path := filepath.Join(t.TempDir(), "perf", "run.json")
	if err := r.WriteJSON(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Report
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Schema != ReportSchema || got.Kind != "headless" {
		t.Fatalf("header = %d/%q", got.Schema, got.Kind)
	}
	if len(got.Cases) != 1 || got.Cases[0].P99Ms != 7.9 || got.Cases[0].Samples != 30 {
		t.Fatalf("cases = %+v", got.Cases)
	}
	if got.Env.GoVersion == "" || got.Env.NumCPU == 0 || got.Env.OS != runtime.GOOS {
		t.Fatalf("env = %+v", got.Env)
	}
}

func TestCaptureEnvShortRevisionAndFallbacks(t *testing.T) {
	env := CaptureEnv()
	if env.Host == "" {
		t.Fatalf("host should never be empty: %+v", env)
	}
	if len(env.Revision) > 7 {
		t.Fatalf("revision %q should be short", env.Revision)
	}
	if env.OS != runtime.GOOS || env.Arch != runtime.GOARCH || env.NumCPU == 0 {
		t.Fatalf("env = %+v", env)
	}
}
