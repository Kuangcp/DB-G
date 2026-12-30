package ui

import (
	"testing"
	"time"

	"db-g/metrics"
)

func TestFrameLogCollectorParsesMygoLine(t *testing.T) {
	line := `2026/11/28 01:02:03.123456 mygo: frame 12 took 2.5 ms: build 0.4, layout 0.5, paint 1.0, present 0.3 (x11), other 0.3; meanwhile the process made about 120 allocations, 3.5 KB, 0 text layouts; GC: 2 cycles ended`
	c := &frameLogCollector{}
	if _, err := c.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
	if len(c.frames) != 1 {
		t.Fatalf("frames = %d", len(c.frames))
	}
	f := c.frames[0]
	if f.total != 2500*time.Microsecond || f.build != 400*time.Microsecond ||
		f.layout != 500*time.Microsecond || f.paint != time.Millisecond || f.present != 300*time.Microsecond {
		t.Fatalf("phases = %+v", f)
	}
	if f.allocs != 120 || f.bytes != 3584 {
		t.Fatalf("allocs = %d/%d", f.allocs, f.bytes)
	}
	if f.gc != 2 {
		t.Fatalf("gc = %d", f.gc)
	}
	if f.at.IsZero() || f.at.Format(windowLogLayout) != "2026/11/28 01:02:03.123456" {
		t.Fatalf("time = %v", f.at)
	}
}

// 1.0 的帧日志以 animation 开头、没有 build 阶段，也要能解析。
func TestFrameLogCollectorParsesAnimationFrameLine(t *testing.T) {
	line := `2026/12/08 21:15:36.047059 mygo: frame 928 took 4.0 ms: animation 0.0, layout 2.9 (148 measured, 125 arranged, 8 shaped), paint 1.0 (133 painted, 1 reused, 0 moved), present 0.0 (drawn on the GPU: unchanged, DMA-BUFs AR24 modifier 0x3000000004fe014, 1), other 0.0; 0 bindings ran since the frame before; meanwhile the process made 3080 allocations, 372.3 KB, 46 text layouts; no GC`
	c := &frameLogCollector{}
	if _, err := c.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
	if len(c.frames) != 1 {
		t.Fatalf("frames = %d", len(c.frames))
	}
	f := c.frames[0]
	if f.total != 4*time.Millisecond || f.layout != 2900*time.Microsecond ||
		f.paint != time.Millisecond || f.present != 0 || f.build != 0 || f.anim != 0 {
		t.Fatalf("phases = %+v", f)
	}
	if f.allocs != 3080 || f.gc != 0 {
		t.Fatalf("allocs = %d gc=%d", f.allocs, f.gc)
	}
	if f.at.Format(windowLogLayout) != "2026/12/08 21:15:36.047059" {
		t.Fatalf("time = %v", f.at)
	}
}

func TestPairInputLatencyMatchesNextFrameStart(t *testing.T) {
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	frames := []windowFrame{
		{at: base.Add(10 * time.Millisecond), total: 5 * time.Millisecond}, // starts +5ms
		{at: base.Add(26 * time.Millisecond), total: 5 * time.Millisecond}, // starts +21ms
		{at: base.Add(42 * time.Millisecond), total: 5 * time.Millisecond}, // starts +37ms
	}
	actions := []time.Time{
		base.Add(1 * time.Millisecond),  // → first frame, 9ms
		base.Add(15 * time.Millisecond), // → second frame, 11ms
		base.Add(22 * time.Millisecond), // → second frame? starts +21 < +22, so third, 20ms
	}
	got := pairInputLatency(frames, actions)
	want := []time.Duration{9 * time.Millisecond, 11 * time.Millisecond, 20 * time.Millisecond}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("latency[%d] = %v, want %v (all %v)", i, got[i], want[i], got)
		}
	}
}

func TestPairInputLatencySharesFrameWhenActionsQueue(t *testing.T) {
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	frames := []windowFrame{
		{at: base.Add(30 * time.Millisecond), total: 10 * time.Millisecond}, // starts +20ms
	}
	actions := []time.Time{base.Add(5 * time.Millisecond), base.Add(15 * time.Millisecond)}
	got := pairInputLatency(frames, actions)
	if len(got) != 2 || got[0] != 25*time.Millisecond || got[1] != 15*time.Millisecond {
		t.Fatalf("got %v", got)
	}
}

func TestProcStartAgeParsesProcStat(t *testing.T) {
	// field 22 (starttime) is the 20th token after the comm field.
	fields := []string{"S", "1", "1", "0", "0", "0", "4194304"}
	for len(fields) < 19 {
		fields = append(fields, "0")
	}
	fields = append(fields, "12345") // field 22: 123.45s since boot
	fields = append(fields, "0", "0")
	stat := "1234 (db-g) " + joinFields(fields)
	age, ok := procStartAge(stat, "200.50 100.00\n")
	if !ok {
		t.Fatal("parse failed")
	}
	want := time.Duration((200.50 - 123.45) * float64(time.Second))
	if age < want-2*time.Millisecond || age > want+2*time.Millisecond {
		t.Fatalf("age = %v, want %v", age, want)
	}
	if _, ok := procStartAge("garbage", "1.0 1.0"); ok {
		t.Fatal("garbage stat should fail")
	}
}

func joinFields(fields []string) string {
	out := ""
	for i, f := range fields {
		if i > 0 {
			out += " "
		}
		out += f
	}
	return out
}

func TestWindowPerfReportBuildsScenarioCases(t *testing.T) {
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	frames := make([]windowFrame, 20)
	for i := range frames {
		frames[i] = windowFrame{
			at:      base.Add(time.Duration(i) * 16 * time.Millisecond),
			total:   2 * time.Millisecond,
			build:   time.Millisecond,
			layout:  500 * time.Microsecond,
			paint:   400 * time.Microsecond,
			present: 100 * time.Microsecond,
			allocs:  10,
			bytes:   1024,
			gc:      i % 2,
		}
	}
	actions := []time.Time{base.Add(1 * time.Millisecond), base.Add(20 * time.Millisecond)}
	rep := windowPerfReport(
		metrics.Env{Host: "test"},
		[]windowScenarioResult{{
			name:       "grid-scroll",
			size:       100_000,
			duration:   10 * time.Second,
			frames:     frames,
			pairFrames: frames,
			actions:    actions,
			notes:      "synthetic",
		}},
		[]windowStartupResult{{name: "cold-start", dur: 120 * time.Millisecond, notes: "test"}},
	)
	if rep.Kind != "window" {
		t.Fatalf("kind = %q", rep.Kind)
	}
	byKey := map[string]metrics.Case{}
	for _, c := range rep.Cases {
		byKey[c.Suite+"/"+c.Case] = c
	}
	frame, ok := byKey["window/grid-scroll"]
	if !ok {
		t.Fatalf("missing frame case: %+v", rep.Cases)
	}
	if frame.Unit != "frame" || frame.Samples != 20 || frame.AllocsPerOp != 10 || frame.BytesPerOp != 1024 {
		t.Fatalf("frame case = %+v", frame)
	}
	if frame.JankPct != 0 || frame.JankThresholdMs <= 0 {
		t.Fatalf("jank fields = %+v", frame)
	}
	if _, ok := byKey["window/grid-scroll.paint"]; !ok {
		t.Fatalf("missing paint case: %+v", rep.Cases)
	}
	if _, ok := byKey["window/grid-scroll.interval"]; !ok {
		t.Fatalf("missing interval case: %+v", rep.Cases)
	}
	input, ok := byKey["window-input/grid-scroll"]
	if !ok {
		t.Fatalf("missing input case: %+v", rep.Cases)
	}
	if input.Unit != "op" || input.Samples != 2 || input.P99Ms <= 0 {
		t.Fatalf("input case = %+v", input)
	}
	startup, ok := byKey["startup/cold-start"]
	if !ok || startup.P50Ms != 120 || startup.Unit != "op" {
		t.Fatalf("startup case = %+v", startup)
	}
}

func TestWindowPerfReportCountsJank(t *testing.T) {
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	frames := []windowFrame{
		{at: base.Add(16 * time.Millisecond), total: 5 * time.Millisecond},
		{at: base.Add(32 * time.Millisecond), total: 20 * time.Millisecond},
		{at: base.Add(48 * time.Millisecond), total: 5 * time.Millisecond},
		{at: base.Add(64 * time.Millisecond), total: 5 * time.Millisecond},
	}
	rep := windowPerfReport(metrics.Env{}, []windowScenarioResult{{
		name: "x", size: 1, duration: time.Second, frames: frames,
	}}, nil)
	if got := rep.Cases[0].JankPct; got != 25 {
		t.Fatalf("jank = %v, want 25", got)
	}
}
