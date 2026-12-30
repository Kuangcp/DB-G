package metrics

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// ReportSchema 是报告 JSON 的结构版本；只有破坏性字段变更才递增。
const ReportSchema = 1

// Report 是一次性能体检的完整快照。耗时字段统一是毫秒（float64），
// 方便人直接读 JSON，也方便跨主机对比时只比数量级。
type Report struct {
	Schema     int    `json:"schema"`
	Kind       string `json:"kind"`
	StartedAt  string `json:"startedAt"`
	DurationMs int64  `json:"durationMs"`
	Env        Env    `json:"env"`
	Cases      []Case `json:"cases"`

	start time.Time
}

// Env 是跑基准的机器与构建指纹；跨主机对比前先看这里。
type Env struct {
	Host         string  `json:"host"`
	OS           string  `json:"os"`
	Arch         string  `json:"arch"`
	NumCPU       int     `json:"numCPU"`
	GOMAXPROCS   int     `json:"gomaxprocs"`
	CPUModel     string  `json:"cpuModel,omitempty"`
	TotalMemMB   int     `json:"totalMemMB,omitempty"`
	GoVersion    string  `json:"goVersion"`
	Revision     string  `json:"revision"`
	Dirty        bool    `json:"dirty"`
	MyGoVersion  string  `json:"mygoVersion,omitempty"`
	ReleaseBuild bool    `json:"releaseBuild"`
	Locale       string  `json:"locale,omitempty"`
	LoadAvg1     float64 `json:"loadAvg1,omitempty"`
	CPUGovernor  string  `json:"cpuGovernor,omitempty"`
}

// Case 是一个场景的一组采样。Unit 是 "frame"（一帧）或 "op"（一次调用）。
type Case struct {
	Suite       string  `json:"suite"`
	Case        string  `json:"case"`
	Size        int     `json:"size,omitempty"`
	Unit        string  `json:"unit"`
	Samples     int     `json:"samples"`
	Rounds      int     `json:"rounds,omitempty"`
	P50Ms       float64 `json:"p50Ms"`
	P90Ms       float64 `json:"p90Ms"`
	P95Ms       float64 `json:"p95Ms,omitempty"`
	P99Ms       float64 `json:"p99Ms"`
	MaxMs       float64 `json:"maxMs"`
	AllocsPerOp int64   `json:"allocsPerOp,omitempty"`
	BytesPerOp  int64   `json:"bytesPerOp,omitempty"`
	// JankPct 是单帧耗时超过 JankThresholdMs 的占比（0–100）；窗口压测填。
	JankPct         float64 `json:"jankPct,omitempty"`
	JankThresholdMs float64 `json:"jankThresholdMs,omitempty"`
	Notes           string  `json:"notes,omitempty"`
}

// NewReport 创建一份带环境指纹的报告。
func NewReport(kind string) *Report {
	now := time.Now()
	return &Report{
		Schema:    ReportSchema,
		Kind:      kind,
		StartedAt: now.UTC().Format(time.RFC3339),
		Env:       CaptureEnv(),
		start:     now,
	}
}

// Add 追加一个场景结果。
func (r *Report) Add(c Case) {
	r.Cases = append(r.Cases, c)
}

// Finish 记录总耗时；重复调用保持第一次的值。
func (r *Report) Finish() {
	if r.DurationMs != 0 || r.start.IsZero() {
		return
	}
	r.DurationMs = time.Since(r.start).Milliseconds()
}

// LoadReport 读取一份报告 JSON。
func LoadReport(path string) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, nil
}

// WriteJSON 把报告写到 path（自动建目录，0644，末尾带换行）。
func (r *Report) WriteJSON(path string) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

// CaptureEnv 采集运行环境指纹；拿不到的字段留空，绝不因此失败。
func CaptureEnv() Env {
	env := Env{
		Host:       "unknown",
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		NumCPU:     runtime.NumCPU(),
		GOMAXPROCS: runtime.GOMAXPROCS(0),
		GoVersion:  runtime.Version(),
		Revision:   "unknown",
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		env.Host = host
	}
	env.CPUModel, env.TotalMemMB = hostInfo()
	env.LoadAvg1, env.CPUGovernor = hostState()
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				env.Revision = shortRevision(s.Value)
			case "vcs.modified":
				env.Dirty = s.Value == "true"
			}
		}
		for _, d := range info.Deps {
			if d.Path == "github.com/egoist/mygo" {
				env.MyGoVersion = d.Version
				break
			}
		}
	}
	return env
}

func shortRevision(rev string) string {
	if rev == "" {
		return "unknown"
	}
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

// hostState 读 1 分钟负载与 CPU governor；其他平台返回零值。
func hostState() (load1 float64, governor string) {
	if data, err := os.ReadFile("/proc/loadavg"); err == nil {
		if fields := strings.Fields(string(data)); len(fields) > 0 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil {
				load1 = v
			}
		}
	}
	if data, err := os.ReadFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor"); err == nil {
		governor = strings.TrimSpace(string(data))
	}
	return load1, governor
}

// hostInfo 在 Linux 上读 CPU 型号与内存；其他平台返回空值。
func hostInfo() (cpuModel string, totalMemMB int) {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "model name") {
				if _, v, ok := strings.Cut(line, ":"); ok {
					cpuModel = strings.TrimSpace(v)
					break
				}
			}
		}
	}
	data, err = os.ReadFile("/proc/meminfo")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, "MemTotal:") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					totalMemMB = int(kb / 1024)
				}
			}
			break
		}
	}
	return cpuModel, totalMemMB
}
