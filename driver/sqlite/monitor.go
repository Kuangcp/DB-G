package sqlite

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"db-g/engine"
)

// MonitorSnapshot 展示本地 SQLite 的文件与页面统计；本地库没有服务端进程可监控。
func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error) {
	if s.Session == nil || s.Session.DB == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	snap := &engine.MonitorSnapshot{CapturedAt: time.Now()}

	if err := s.DB.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&snap.Version); err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("version: %v", err))
	}

	if s.path != ":memory:" {
		if info, err := os.Stat(s.path); err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("file size: %v", err))
		} else {
			snap.Extra = append(snap.Extra, engine.Metric{
				Key: "file_size", Label: "Database file size", Value: float64(info.Size()), Unit: "bytes",
			})
			snap.Raw = append(snap.Raw, engine.RawValue{Name: "file_size", Value: strconv.FormatInt(info.Size(), 10)})
		}
	}

	pragmas := []struct {
		key, label, query, unit string
	}{
		{"page_count", "Pages", "PRAGMA page_count", "count"},
		{"page_size", "Page size", "PRAGMA page_size", "bytes"},
		{"freelist_count", "Free pages", "PRAGMA freelist_count", "count"},
	}
	for _, p := range pragmas {
		var value int64
		if err := s.DB.QueryRowContext(ctx, p.query).Scan(&value); err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: %v", p.key, err))
			continue
		}
		snap.Extra = append(snap.Extra, engine.Metric{
			Key: p.key, Label: p.label, Value: float64(value), Unit: p.unit,
		})
		snap.Raw = append(snap.Raw, engine.RawValue{Name: p.key, Value: strconv.FormatInt(value, 10)})
	}

	var journalMode string
	if err := s.DB.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("journal_mode: %v", err))
	} else {
		snap.Extra = append(snap.Extra, engine.Metric{
			Key: "journal_mode", Label: "Journal mode", Text: journalMode, Unit: "text",
		})
		snap.Raw = append(snap.Raw, engine.RawValue{Name: "journal_mode", Value: journalMode})
	}
	return snap, nil
}
