package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"db-g/metrics"
)

func TestCompareMarksDeltasAndEnvMismatch(t *testing.T) {
	a := &metrics.Report{Kind: "headless", Env: metrics.Env{Host: "h1", GoVersion: "go1.27.3", CPUModel: "cpu-a", LoadAvg1: 0.2},
		Cases: []metrics.Case{{Suite: "editor", Case: "typing", Size: 3000, Samples: 30, P50Ms: 5, P99Ms: 8, AllocsPerOp: 100}}}
	b := &metrics.Report{Kind: "headless", Env: metrics.Env{Host: "h1", GoVersion: "go1.27.3", CPUModel: "cpu-b", LoadAvg1: 1.2},
		Cases: []metrics.Case{{Suite: "editor", Case: "typing", Size: 3000, Samples: 30, P50Ms: 6, P99Ms: 10, AllocsPerOp: 150}}}

	out := compare(a, b, false)
	if !strings.Contains(out, "editor/typing") || !strings.Contains(out, "+25.0%") {
		t.Fatalf("out = %s", out)
	}
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("color must be off without -c: %s", out)
	}
	if !strings.Contains(out, "CPU") || !strings.Contains(out, "load1") {
		t.Fatalf("env mismatch not flagged: %s", out)
	}
	for _, metric := range []string{"p50 A → B", "p95 A → B", "p99 A → B", "allocs A → B"} {
		if !strings.Contains(out, metric) {
			t.Fatalf("metric %q missing: %s", metric, out)
		}
	}
}

func TestCompareHandlesMissingCase(t *testing.T) {
	a := &metrics.Report{Cases: []metrics.Case{{Suite: "sql", Case: "split", Size: 10, P99Ms: 1}}}
	b := &metrics.Report{Cases: []metrics.Case{{Suite: "sql", Case: "format", Size: 10, P99Ms: 2}}}
	out := compare(a, b, false)
	if !strings.Contains(out, "sql/split") || !strings.Contains(out, "sql/format") {
		t.Fatalf("out = %s", out)
	}
}

func TestCompareColorsChangesOverFivePercent(t *testing.T) {
	a := &metrics.Report{Cases: []metrics.Case{{Suite: "editor", Case: "typing", Size: 3000, P50Ms: 100, P99Ms: 10, AllocsPerOp: 100}}}
	b := &metrics.Report{Cases: []metrics.Case{{Suite: "editor", Case: "typing", Size: 3000, P50Ms: 104, P99Ms: 8, AllocsPerOp: 200}}}

	out := compare(a, b, true)
	if !strings.Contains(out, colorGreen) || !strings.Contains(out, "-20.0%") {
		t.Fatalf("faster p99 should be green: %q", out)
	}
	if !strings.Contains(out, colorRed) || !strings.Contains(out, "+100.0%") {
		t.Fatalf("more allocs should be red: %q", out)
	}
	if strings.Contains(out, colorRed+"+4.0%") || strings.Contains(out, colorGreen+"+4.0%") {
		t.Fatalf("change within 5%% must not be colored: %q", out)
	}
}

func TestResolveReportFindsDefaultDirs(t *testing.T) {
	perf := t.TempDir()
	ui := t.TempDir()
	if err := os.WriteFile(filepath.Join(perf, "old.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ui, "win.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirs := []string{perf, ui}

	got, err := resolveReport("old.json", dirs)
	if err != nil || got != filepath.Join(perf, "old.json") {
		t.Fatalf("perf dir: got %q, err %v", got, err)
	}
	got, err = resolveReport("win.json", dirs)
	if err != nil || got != filepath.Join(ui, "win.json") {
		t.Fatalf("perf-ui dir: got %q, err %v", got, err)
	}
}

func TestResolveReportMissingListsCandidates(t *testing.T) {
	dirs := []string{t.TempDir(), t.TempDir()}
	_, err := resolveReport("nope.json", dirs)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(dirs[0], "nope.json")) ||
		!strings.Contains(err.Error(), filepath.Join(dirs[1], "nope.json")) {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveReportKeepsExistingPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "explicit.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := resolveReport(path, nil)
	if err != nil || got != path {
		t.Fatalf("got %q, err %v", got, err)
	}
}
