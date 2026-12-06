package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// LogLevel 是日志级别；数值越大越严重。
type LogLevel int

const (
	LevelDebug LogLevel = iota
	LevelInfo
	LevelWarn
	LevelError
)

func (l LogLevel) String() string {
	switch l {
	case LevelDebug:
		return "debug"
	case LevelInfo:
		return "info"
	case LevelWarn:
		return "warn"
	case LevelError:
		return "error"
	}
	return "unknown"
}

// DefaultMaxDebugLogBytes 是单次启动允许写入的 DEBUG 日志字节上限；超过后
// 停写 DEBUG 并补一条 WARN，INFO/WARN/ERROR 照常记录。
const DefaultMaxDebugLogBytes int64 = 64 << 20

// Logger 是纯文本日志：一次启动一个文件，文件名按启动时刻的日期 + 当天下一个序号。
// 写入失败不影响调用方（日志不能把应用搞崩）。
type Logger struct {
	mu         sync.Mutex
	dir        string
	now        func() time.Time
	level      LogLevel
	alsoStderr bool

	debugCap       int64 // DEBUG 行累计上限
	debugBytes     int64 // 本次启动已写 DEBUG 字节
	debugCapWarned bool

	f    *os.File
	path string
}

// DefaultLogDir 返回日志目录（与 connections.json 同级）。
func DefaultLogDir() string {
	return filepath.Join(filepath.Dir(DefaultStorePath()), "logs")
}

// NewLogger 按当前日期创建本次启动专属的日志文件：
// <dir>/<YYYY-MM>/<YYYY-MM-DD>_<N>.log。同一天再次启动时 N 递增，旧文件不覆盖。
func NewLogger(dir string) (*Logger, error) {
	l := &Logger{
		dir:      dir,
		now:      time.Now,
		level:    LevelInfo,
		debugCap: DefaultMaxDebugLogBytes,
		// stderr 同步便于 go run 排查；测试里用 DBG_LOG_STDERR=0 关掉噪音。
		alsoStderr: os.Getenv("DBG_LOG_STDERR") != "0",
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.openStartupLocked(l.now()); err != nil {
		return nil, err
	}
	return l, nil
}

// SetLevel 设置最低记录级别。
func (l *Logger) SetLevel(level LogLevel) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.level = level
}

// Dir 返回日志根目录。
func (l *Logger) Dir() string { return l.dir }

// Path 返回本次启动的日志文件路径。
func (l *Logger) Path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path
}

// Log 写一行日志；kv 为交替的 key/value（奇数长度时忽略最后一个 key）。
// DEBUG 行累计超过 debugCap 后停写，并补一条 WARN 说明。
func (l *Logger) Log(level LogLevel, tag, msg string, kv ...any) {
	l.mu.Lock()
	enabled := level >= l.level
	capped := enabled && level == LevelDebug && l.debugBytes >= l.debugCap
	warnCap := capped && !l.debugCapWarned
	bytes, capBytes := l.debugBytes, l.debugCap
	if warnCap {
		l.debugCapWarned = true
	}
	l.mu.Unlock()
	if capped {
		if warnCap {
			l.Log(LevelWarn, "log", "debug log cap reached", "bytes", bytes, "cap", capBytes)
		}
		return
	}
	if !enabled {
		return
	}
	line := formatLogLine(l.now(), level, tag, msg, kv...)

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return
	}
	if level == LevelDebug {
		if l.debugBytes >= l.debugCap {
			return
		}
		l.debugBytes += int64(len(line))
	}
	if _, err := l.f.WriteString(line); err != nil {
		// 写失败：放弃本行，不打扰调用方。
		return
	}
	if l.alsoStderr {
		_, _ = os.Stderr.WriteString(line)
	}
}

// Close 关闭当前文件。
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// openStartupLocked 在当天的文件里挑下一个未使用的序号，用 O_EXCL 创建。
func (l *Logger) openStartupLocked(t time.Time) error {
	month := t.Format("2006-01")
	day := t.Format("2006-01-02")
	monthDir := filepath.Join(l.dir, month)
	if err := os.MkdirAll(monthDir, 0o700); err != nil {
		return err
	}
	prefix := day + "_"
	next := 0
	if entries, err := os.ReadDir(monthDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) || !strings.HasSuffix(e.Name(), ".log") {
				continue
			}
			n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(e.Name(), prefix), ".log"))
			if err == nil && n >= next {
				next = n + 1
			}
		}
	}
	for part := next; part < next+100000; part++ {
		path := filepath.Join(monthDir, fmt.Sprintf("%s%d.log", prefix, part))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		l.f, l.path = f, path
		return nil
	}
	return fmt.Errorf("log: too many startup files for %s", day)
}

// formatLogLine 输出便于人读的纯文本：
// 2026-11-06 18:00:54.849 INFO  [conn] open name=prd_57 dsn=...
func formatLogLine(t time.Time, level LogLevel, tag, msg string, kv ...any) string {
	var b strings.Builder
	b.Grow(128)
	b.WriteString(t.Format("2006-01-02 15:04:05.000"))
	b.WriteByte(' ')
	lv := strings.ToUpper(level.String())
	b.WriteString(lv)
	for i := len(lv); i < 5; i++ {
		b.WriteByte(' ')
	}
	b.WriteString(" [")
	if tag == "" {
		tag = "-"
	}
	b.WriteString(tag)
	b.WriteString("] ")
	b.WriteString(msg)
	for i := 0; i+1 < len(kv); i += 2 {
		b.WriteByte(' ')
		b.WriteString(fmt.Sprint(kv[i]))
		b.WriteByte('=')
		b.WriteString(logValue(kv[i+1]))
	}
	b.WriteByte('\n')
	return b.String()
}

// logValue 让带空格/引号/换行的值保持单行可读。
func logValue(v any) string {
	s := fmt.Sprint(v)
	if s == "" || strings.ContainsAny(s, " \t\r\n\"'=") {
		return strconv.Quote(s)
	}
	return s
}

var (
	defaultMu     sync.RWMutex
	defaultLogger *Logger
)

// InitLogs 初始化包级默认日志（供 ui 直接调用）。
func InitLogs(dir string) error {
	l, err := NewLogger(dir)
	if err != nil {
		return err
	}
	if debugOn.Load() {
		l.SetLevel(LevelDebug)
	}
	defaultMu.Lock()
	old := defaultLogger
	defaultLogger = l
	defaultMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// CloseLogs 关闭包级默认日志；之后再记日志是 no-op。
func CloseLogs() {
	defaultMu.Lock()
	l := defaultLogger
	defaultLogger = nil
	defaultMu.Unlock()
	if l != nil {
		_ = l.Close()
	}
}

// LogDir 返回当前生效的日志目录：已初始化时用实际目录，否则用默认目录。
func LogDir() string {
	defaultMu.RLock()
	l := defaultLogger
	defaultMu.RUnlock()
	if l != nil {
		return l.Dir()
	}
	return DefaultLogDir()
}

func logAt(level LogLevel, tag, msg string, kv ...any) {
	defaultMu.RLock()
	l := defaultLogger
	defaultMu.RUnlock()
	if l != nil {
		l.Log(level, tag, msg, kv...)
	}
}

// debugOn 记录调试日志开关，LogDebug 在关闭时只做一次原子读，
// 供每帧/每次按键都会走到的路径安全调用。
var debugOn atomic.Bool

// DebugEnabled 报告调试日志是否开启；构造昂贵日志参数前先判断它。
func DebugEnabled() bool { return debugOn.Load() }

// SetDebugLogs 立即切换调试日志：关闭后只剩 INFO 及以上，开启后包含 DEBUG。
// 同时更新包级默认 logger；尚未初始化时留给 InitLogs 应用。
func SetDebugLogs(on bool) {
	debugOn.Store(on)
	defaultMu.RLock()
	l := defaultLogger
	defaultMu.RUnlock()
	if l == nil {
		return
	}
	if on {
		l.SetLevel(LevelDebug)
	} else {
		l.SetLevel(LevelInfo)
	}
}

// LogInfo/LogWarn/LogError 在未初始化时安全降级为 no-op。
func LogInfo(tag, msg string, kv ...any)  { logAt(LevelInfo, tag, msg, kv...) }
func LogWarn(tag, msg string, kv ...any)  { logAt(LevelWarn, tag, msg, kv...) }
func LogError(tag, msg string, kv ...any) { logAt(LevelError, tag, msg, kv...) }

// LogDebug 只在调试日志开启时写；关闭时不取锁、不格式化。
func LogDebug(tag, msg string, kv ...any) {
	if !debugOn.Load() {
		return
	}
	logAt(LevelDebug, tag, msg, kv...)
}

var (
	dsnCredRE = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])([A-Za-z0-9_.-]+):[^@/\s]*@`)
	dsnPassRE = regexp.MustCompile(`(?i)(password=|pwd=)([^ ]+)`)
)

// RedactDSN 脱敏连接串：保留用户名，抹掉密码。
func RedactDSN(s string) string {
	out := dsnCredRE.ReplaceAllString(s, "$1$2:***@")
	return dsnPassRE.ReplaceAllString(out, "$1***")
}

// LogEntry 是从日志文件里解析出的一行结构化记录。
type LogEntry struct {
	Time    time.Time
	Level   LogLevel
	Tag     string
	Message string
	Raw     string
}

// LogPath 返回当前启动的日志文件；未初始化时为空。
func LogPath() string {
	defaultMu.RLock()
	l := defaultLogger
	defaultMu.RUnlock()
	if l == nil {
		return ""
	}
	return l.Path()
}

var logLineRE = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3}) +([A-Z]+) +\[([^\]]*)\] (.*)$`)

// RecentLogErrors 从日志文件尾部倒读，返回最近的 WARN/ERROR 行（最新在前）。
// 最多回溯 1 MiB；文件不存在返回空。解析失败的行（第三方输出、块首半行）跳过。
func RecentLogErrors(path string, limit int) ([]LogEntry, error) {
	if strings.TrimSpace(path) == "" || limit <= 0 {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const maxTail = 1 << 20
	start := fi.Size() - maxTail
	if start < 0 {
		start = 0
	}
	buf := make([]byte, fi.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	lines := strings.Split(string(buf), "\n")
	out := make([]LogEntry, 0, limit)
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		entry, ok := parseLogLine(lines[i])
		if !ok || (entry.Level != LevelWarn && entry.Level != LevelError) {
			continue
		}
		out = append(out, entry)
	}
	return out, nil
}

func parseLogLine(line string) (LogEntry, bool) {
	m := logLineRE.FindStringSubmatch(strings.TrimRight(line, "\r"))
	if m == nil {
		return LogEntry{}, false
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05.000", m[1], time.Local)
	if err != nil {
		return LogEntry{}, false
	}
	var level LogLevel
	switch m[2] {
	case "DEBUG":
		level = LevelDebug
	case "INFO":
		level = LevelInfo
	case "WARN":
		level = LevelWarn
	case "ERROR":
		level = LevelError
	default:
		return LogEntry{}, false
	}
	return LogEntry{Time: t, Level: level, Tag: m[3], Message: m[4], Raw: line}, true
}
