package engine

import (
	"context"
	"time"
)

// Monitorer 是可选能力接口：由监控标签的专用会话实现。
//
// 实现必须只使用本会话自己的连接，不得与控制台会话共享串行锁：控制台正在执行
// 长查询时，监控快照仍要能返回，否则 Kill 也会排在受害者后面。
type Monitorer interface {
	MonitorSnapshot(ctx context.Context) (*MonitorSnapshot, error)
}

// QueryKiller 是可选能力接口：取消一条服务端可见的查询，而不是断开连接。
type QueryKiller interface {
	KillQuery(ctx context.Context, id string) error
}

// ConnStat 是连接数快照；Max 为 0 表示未知或没有上限概念。
type ConnStat struct {
	Total  int
	Active int
	Max    int
}

// CPUStat 是 CPU 使用率；Percent 为 0 且 HasLoad 为 false 表示数据源不提供。
type CPUStat struct {
	Percent float64 // 0–100
	Load1   float64 // 可选的 1 分钟负载
	HasLoad bool
}

// MemStat 是内存快照；Source 解释口径（server/os/process/file）。
type MemStat struct {
	Used   int64
	Total  int64 // 0 = 未知
	Source string
}

// QueryStat 是一条服务端可见的会话/查询。
//
// ID 是驱动内部的 Kill 句柄，不展示给用户；不同驱动含义不同
// （PG 的 pid+query_start、MySQL 的 connection id、ClickHouse 的 query_id）。
type QueryStat struct {
	ID        string
	PID       string
	User      string
	Database  string
	Client    string
	State     string
	Command   string // MySQL：Command；其他驱动可空
	Wait      string // PG：wait_event_type:wait_event；其他驱动可空
	SQL       string
	StartedAt time.Time
	Elapsed   time.Duration
	Running   bool    // 当前是否在执行（UI「仅运行中」筛选用）
	CPUPct    float64 // 0 = 未知
	MemBytes  int64   // 0 = 未知
	Own       bool    // 来自本客户端（best-effort）
	Killable  bool    // 当前账号有权限且驱动支持取消
}

// Metric 是数据源专有的附加指标。
// Key 是稳定键，UI 能识别就本地化，否则原样展示 Label。
type Metric struct {
	Key     string
	Label   string
	Value   float64
	Text    string
	Unit    string // "count" | "bytes" | "seconds" | "percent" | "text"
	Counter bool   // true = 累计计数器，UI 用相邻样本差值算速率
}

// RawValue 是原始状态表的一行，展示服务器返回的键值原文。
// 注意与 Redis 的 KeyValue（单键读取结果）区分。
type RawValue struct {
	Name  string
	Value string
}

// MonitorSnapshot 是一次监控采样；nil 指针字段表示该数据源不提供对应指标。
type MonitorSnapshot struct {
	CapturedAt  time.Time
	Version     string
	Uptime      *time.Duration
	Connections *ConnStat
	CPU         *CPUStat
	Memory      *MemStat
	Queries     []QueryStat
	Extra       []Metric
	Raw         []RawValue
	Warnings    []string // 驱动/服务器的诊断原文，UI 折叠显示
	// QueriesTruncated 表示服务端还有更多会话，只返回了前 N 条。
	QueriesTruncated bool
}

// InfoSection 是 INFO 类命令的一个分节，保持服务端返回顺序。
type InfoSection struct {
	Name   string
	Values []RawValue
}

// KeyspaceStat 是按 key 空间统计的一个数据库。
type KeyspaceStat struct {
	Database string
	Keys     int64
	Expires  int64
	AvgTTL   time.Duration
}

// SlowlogEntry 是一条慢日志。
type SlowlogEntry struct {
	ID       int64
	At       time.Time
	Duration time.Duration
	Args     []string
	Client   string
}

// MonitorDetail 是监控页的补充明细（Redis 的服务信息、键空间、慢日志与 INFO 分节）。
type MonitorDetail struct {
	Info      []InfoSection
	Keyspaces []KeyspaceStat
	Slowlog   []SlowlogEntry
	Warnings  []string
}

// MonitorDetailer 是可选能力接口：监控标签在快照之外再取一份明细。
type MonitorDetailer interface {
	MonitorDetail(ctx context.Context) (*MonitorDetail, error)
}

// KeyspaceStatter 是可选能力接口：读取各逻辑库的键空间统计
// （Redis 的 INFO keyspace：key 数、过期 key 数、平均 TTL）。
type KeyspaceStatter interface {
	KeyspaceStats(ctx context.Context) ([]KeyspaceStat, error)
}
