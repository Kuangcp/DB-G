package rqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"db-g/engine"
)

type rqliteStatus struct {
	Build struct {
		Version string `json:"version"`
		Branch  string `json:"branch"`
		Commit  string `json:"commit"`
	} `json:"build"`
	Node struct {
		StartTime string `json:"start_time"`
		Uptime    string `json:"uptime"`
	} `json:"node"`
	Runtime struct {
		NumGoroutine int    `json:"num_goroutine"`
		Version      string `json:"version"`
	} `json:"runtime"`
}

// MonitorSnapshot 读取 rqlite 的 /status；rqlite 没有进程列表，也不提供 Kill。
func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error) {
	if s.Session == nil || s.Session.DB == nil || s.remote == nil || s.remote.client == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	raw, err := s.remote.client.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("rqlite: status: %w", err)
	}
	return parseRqliteStatus(raw)
}

func parseRqliteStatus(raw []byte) (*engine.MonitorSnapshot, error) {
	var status rqliteStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		return nil, fmt.Errorf("rqlite: status: %w", err)
	}
	snap := &engine.MonitorSnapshot{CapturedAt: time.Now(), Version: status.Build.Version}
	if status.Node.Uptime != "" {
		if uptime, err := time.ParseDuration(status.Node.Uptime); err == nil {
			snap.Uptime = &uptime
		}
	}
	if status.Runtime.NumGoroutine > 0 {
		snap.Extra = append(snap.Extra, engine.Metric{
			Key: "goroutines", Label: "Goroutines",
			Value: float64(status.Runtime.NumGoroutine), Unit: "count",
		})
	}

	addRaw := func(name, value string) {
		if value != "" {
			snap.Raw = append(snap.Raw, engine.RawValue{Name: name, Value: value})
		}
	}
	addRaw("build.version", status.Build.Version)
	addRaw("build.branch", status.Build.Branch)
	addRaw("build.commit", status.Build.Commit)
	addRaw("node.start_time", status.Node.StartTime)
	addRaw("node.uptime", status.Node.Uptime)
	if status.Runtime.NumGoroutine > 0 {
		addRaw("runtime.num_goroutine", strconv.Itoa(status.Runtime.NumGoroutine))
	}
	addRaw("runtime.version", status.Runtime.Version)
	return snap, nil
}
