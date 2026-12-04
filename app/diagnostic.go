package app

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
)

// ErrorClass 是面向用户的错误归类；字符串值稳定，可进日志/剪贴板。
type ErrorClass string

const (
	ErrorClassTimeout    ErrorClass = "timeout"
	ErrorClassAuth       ErrorClass = "auth"
	ErrorClassNetwork    ErrorClass = "network"
	ErrorClassSyntax     ErrorClass = "syntax"
	ErrorClassPermission ErrorClass = "permission"
	ErrorClassUnknown    ErrorClass = "unknown"
)

// ClassifyError 按「先结构化后文本」的顺序归类错误。
func ClassifyError(err error) ErrorClass {
	if err == nil {
		return ErrorClassUnknown
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return ErrorClassTimeout
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ErrorClassTimeout
	}
	msg := strings.ToLower(err.Error())
	switch {
	case containsAny(msg, "i/o timeout", "deadline exceeded", "timeout"):
		return ErrorClassTimeout
	case containsAny(msg, "access denied", "authentication", "28000", "28p01"):
		return ErrorClassAuth
	case containsAny(msg, "connection refused", "no such host", "network is unreachable",
		"broken pipe", "connection reset", "no route to host", "eof"):
		return ErrorClassNetwork
	case containsAny(msg, "syntax error", "sqlstate 42", "parse error", "syntax"):
		return ErrorClassSyntax
	case containsAny(msg, "permission denied", "not authorized", "42501", "insufficient privilege"):
		return ErrorClassPermission
	}
	return ErrorClassUnknown
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// DiagnosticLine 生成一行可复制的脱敏诊断信息：
// DB-G 1.0.2 | class=timeout | kind=postgres | target=db:5432 | db=app | err=...
func DiagnosticLine(p ConnProfile, err error) string {
	var b strings.Builder
	b.WriteString(DisplayName)
	b.WriteByte(' ')
	b.WriteString(Version())
	b.WriteString(" | class=")
	b.WriteString(string(ClassifyError(err)))
	b.WriteString(" | kind=")
	if p.Kind == "" {
		b.WriteString("unknown")
	} else {
		b.WriteString(p.Kind)
	}
	b.WriteString(" | target=")
	if p.Kind == "sqlite" {
		b.WriteString(oneLine(RedactDSN(p.Path)))
	} else {
		port := p.Port
		if port > 0 {
			b.WriteString(p.Host)
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(port))
		} else {
			b.WriteString(oneLine(RedactDSN(p.Host)))
		}
	}
	if p.Database != "" {
		b.WriteString(" | db=")
		b.WriteString(oneLine(p.Database))
	}
	b.WriteString(" | err=")
	if err != nil {
		b.WriteString(oneLine(RedactDSN(err.Error())))
	}
	return b.String()
}
