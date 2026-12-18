package ui

import (
	"testing"
	"time"

	"db-g/metrics"
)

func TestFrameLogCollectorParsesMygoLine(t *testing.T) {
	line := `2026/11/28 01:02:03.123456 mygo: frame 12 took 2.5 ms: build 0.4, layout 0.5, paint 1.0, present 0.3 (x11), other 0.3; meanwhile the process made about 120 allocations, 3.5 KB, 0 text layouts; no GC`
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
	if f.allocs != 3080 {
		t.Fatalf("allocs = %d", f.allocs)
	}
	if f.at.Format(windowLogLayout) != "2026/12/08 21:15:36.047059" {
		t.Fatalf("time = %v", f.at)
	}
}

func TestWindowPerfReportHasFrameAndIntervalCases(t *testing.T) {
	start := time.Now()
	frames := make([]windowFrame, 0, 20)
	for i := 0; i < 20; i++ {
		frames = append(frames, windowFrame{
			at:    start.Add(time.Duration(i) * 16 * time.Millisecond),
			total: 2 * time.Millisecond, build: 1 * time.Millisecond,
			layout: 500 * time.Microsecond, paint: 400 * time.Microsecond,
			present: 100 * time.Microsecond, allocs: 10, bytes: 1024,
		})
	}
	rep := windowPerfReport(metrics.Env{Host: "test"}, frames)
	if rep.Kind != "window" || len(rep.Cases) != 6 {
		t.Fatalf("report = %+v", rep)
	}
	for _, c := range rep.Cases {
		if c.Suite != "frame" || c.Samples == 0 {
			t.Fatalf("case = %+v", c)
		}
	}
}
