package ui

import (
	"fmt"
	"time"

	"db-g/engine"
)

const monitorSampleLimit = 300

// monitorSample 是趋势图与速率计算的紧凑样本；不保存查询正文。
type monitorSample struct {
	At          time.Time
	Values      map[string]float64
	ConnTotal   int
	ConnActive  int
	MemoryBytes int64
	CPUPercent  float64
	HasCPU      bool
}

func monitorSampleFromSnapshot(s *engine.MonitorSnapshot) monitorSample {
	at := time.Now()
	sample := monitorSample{At: at, Values: map[string]float64{}}
	if s == nil {
		return sample
	}
	if !s.CapturedAt.IsZero() {
		sample.At = s.CapturedAt
	}
	if s.Connections != nil {
		sample.ConnTotal = s.Connections.Total
		sample.ConnActive = s.Connections.Active
		sample.Values["connections_total"] = float64(s.Connections.Total)
		sample.Values["connections_active"] = float64(s.Connections.Active)
	}
	if s.Memory != nil {
		sample.MemoryBytes = s.Memory.Used
	}
	if s.CPU != nil {
		sample.CPUPercent = s.CPU.Percent
		sample.HasCPU = s.CPU.Percent > 0
	}
	for _, m := range s.Extra {
		sample.Values[m.Key] = m.Value
	}
	return sample
}

// monitorRate 用相邻样本计算累计计数器的每秒速率；计数器回退或时间倒退返回 0。
func monitorRate(prev, curr monitorSample, key string) float64 {
	dt := curr.At.Sub(prev.At).Seconds()
	if dt <= 0 {
		return 0
	}
	pv, ok := prev.Values[key]
	if !ok {
		return 0
	}
	cv, ok := curr.Values[key]
	if !ok {
		return 0
	}
	delta := cv - pv
	if delta < 0 {
		return 0
	}
	return delta / dt
}

// monitorBackoff 返回连续失败后的等待时间：3s、6s、12s、30s 封顶。
func monitorBackoff(failures int, interval time.Duration) time.Duration {
	if failures <= 0 {
		return interval
	}
	switch failures {
	case 1:
		return 3 * time.Second
	case 2:
		return 6 * time.Second
	case 3:
		return 12 * time.Second
	default:
		return 30 * time.Second
	}
}

// monitorClampInterval 只接受关闭 / 1 / 2 / 5 / 10 秒，其他值回默认 5 秒。
func monitorClampInterval(d time.Duration) time.Duration {
	switch d {
	case 0, time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second:
		return d
	}
	return 5 * time.Second
}

func formatMonitorDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

func formatMonitorRate(v float64) string {
	if v < 0 {
		v = 0
	}
	return fmt.Sprintf("%.1f/s", v)
}
