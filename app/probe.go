package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"db-g/engine"
)

// ProbeResult 是一次连接可用性探测的结果：只做 TCP 可达 / 本地文件存在性检查，
// 不建立数据库会话、不做认证。
type ProbeResult struct {
	OK      bool
	Latency time.Duration
	Err     string // 已脱敏的单行错误
	At      time.Time
}

// ProbeConn 探测一个连接的目标端点是否可达。ctx 控制超时（调用方通常给 2 秒）。
func ProbeConn(ctx context.Context, p ConnProfile) ProbeResult {
	start := time.Now()
	res := ProbeResult{At: start}
	fail := func(err error) ProbeResult {
		res.Latency = time.Since(start)
		res.Err = oneLine(RedactDSN(err.Error()))
		return res
	}
	if meta, ok := engine.Meta(p.Kind); ok && meta.LocalFile {
		ok, msg := probeLocalFile(p.Path, meta.AllowMissingFile)
		if !ok {
			return fail(errors.New(msg))
		}
		res.OK = true
		res.Latency = time.Since(start)
		return res
	}
	switch p.Kind {
	case "sqlite":
		path := strings.TrimSpace(p.Path)
		if path == "" {
			return fail(fmt.Errorf("sqlite path is empty"))
		}
		fi, err := os.Stat(path)
		if err != nil {
			return fail(err)
		}
		if fi.IsDir() {
			return fail(fmt.Errorf("%s is a directory", path))
		}
		res.OK = true
		res.Latency = time.Since(start)
		return res
	}
	host := strings.TrimSpace(p.Host)
	if host == "" {
		return fail(fmt.Errorf("host is empty"))
	}
	port := p.Port
	if port <= 0 {
		if meta, ok := engine.Meta(p.Kind); ok {
			port = meta.DefaultPort
		}
	}
	if port <= 0 {
		return fail(fmt.Errorf("port is unknown for kind %s", p.Kind))
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	d := net.Dialer{}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fail(err)
	}
	_ = conn.Close()
	res.OK = true
	res.Latency = time.Since(start)
	return res
}

// oneLine 把多行错误折叠成一行，便于 Tooltip/剪贴板展示。
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// probeLocalFile 检查路径型数据源：:memory: 直接可用；allowMissing 时只要求
// 父目录存在，不在这里创建文件。
func probeLocalFile(path string, allowMissing bool) (bool, string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return false, "database path is empty"
	}
	if path == ":memory:" {
		return true, ""
	}
	fi, err := os.Stat(path)
	if err == nil {
		if fi.IsDir() {
			return false, path + " is a directory"
		}
		return true, ""
	}
	if !allowMissing || !errors.Is(err, os.ErrNotExist) {
		return false, err.Error()
	}
	parent := filepath.Dir(path)
	if parent == "" || parent == "." {
		return true, ""
	}
	if fi, err := os.Stat(parent); err != nil || !fi.IsDir() {
		if err == nil {
			err = errors.New("parent is not a directory")
		}
		return false, err.Error()
	}
	return true, ""
}
