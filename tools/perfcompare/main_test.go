package main

import (
	"strings"
	"testing"

	"db-g/metrics"
)

func TestCompareMarksDeltasAndEnvMismatch(t *testing.T) {
	a := &metrics.Report{Kind: "headless", Env: metrics.Env{Host: "h1", GoVersion: "go1.27.3", CPUModel: "cpu-a"},
		Cases: []metrics.Case{{Suite: "editor", Case: "typing", Size: 3000, Samples: 30, P50Ms: 5, P99Ms: 8, AllocsPerOp: 100}}}
	b := &metrics.Report{Kind: "headless", Env: metrics.Env{Host: "h1", GoVersion: "go1.27.3", CPUModel: "cpu-b"},
		Cases: []metrics.Case{{Suite: "editor", Case: "typing", Size: 3000, Samples: 30, P50Ms: 6, P99Ms: 10, AllocsPerOp: 150}}}

	out := compare(a, b)
	if !strings.Contains(out, "editor/typing") || !strings.Contains(out, "+25%") {
		t.Fatalf("out = %s", out)
	}
	if !strings.Contains(out, "CPU") {
		t.Fatalf("env mismatch not flagged: %s", out)
	}
}

func TestCompareHandlesMissingCase(t *testing.T) {
	a := &metrics.Report{Cases: []metrics.Case{{Suite: "sql", Case: "split", Size: 10, P99Ms: 1}}}
	b := &metrics.Report{Cases: []metrics.Case{{Suite: "sql", Case: "format", Size: 10, P99Ms: 2}}}
	out := compare(a, b)
	if !strings.Contains(out, "sql/split") || !strings.Contains(out, "sql/format") {
		t.Fatalf("out = %s", out)
	}
}
