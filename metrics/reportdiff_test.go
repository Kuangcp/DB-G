package metrics

import (
	"math"
	"testing"
)

func TestCompareReportsKeepsMissingP95(t *testing.T) {
	a := &Report{Cases: []Case{{Suite: "editor", Case: "typing", Size: 1, P50Ms: 5, P99Ms: 10}}}
	b := &Report{Cases: []Case{{Suite: "editor", Case: "typing", Size: 1, P50Ms: 6, P95Ms: 7, P99Ms: 12}}}

	rows := CompareReports(a, b)
	if len(rows) != 1 || len(rows[0].Metrics) != 4 {
		t.Fatalf("rows = %+v", rows)
	}
	p95 := rows[0].Metrics[1]
	if p95.AOK || !math.IsNaN(p95.Pct) {
		t.Fatalf("p95 should be missing on A: %+v", p95)
	}
	if got := rows[0].Metrics[2].Pct; got < 19.9 || got > 20.1 {
		t.Fatalf("p99 change = %v, want +20%%", got)
	}
}
