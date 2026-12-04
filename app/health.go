package app

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

// HealthState 是一项健康检查的结果级别。
type HealthState uint8

const (
	HealthOK HealthState = iota
	HealthWarn
	HealthFail
)

// 健康检查项的稳定 key（UI 据此取本地化标签）。
const (
	HealthConfigDir    = "config_dir"
	HealthLogFile      = "log_file"
	HealthStore        = "store"
	HealthSecretKey    = "secret_key"
	HealthExternalSQL  = "external_sql"
	HealthResultPrefs  = "result_prefs"
	HealthResultBudget = "result_budget"
)

// HealthItem 是一项健康检查的结果；Detail 是技术细节（路径/错误/计数），UI 原样展示。
type HealthItem struct {
	Key    string
	State  HealthState
	Detail string
}

// HealthReport 是一次健康检查的完整结果。
type HealthReport struct {
	CheckedAt time.Time
	Items     []HealthItem
}

// OK 报告是否没有 Fail 项。
func (r HealthReport) OK() bool {
	for _, it := range r.Items {
		if it.State == HealthFail {
			return false
		}
	}
	return true
}

// Text 生成可复制的多行报告。
func (r HealthReport) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s | %s | %s/%s | %s\n",
		DisplayName, Version(), r.CheckedAt.Format(time.RFC3339),
		runtime.GOOS, runtime.GOARCH, runtime.Version())
	for _, it := range r.Items {
		state := "ok"
		switch it.State {
		case HealthWarn:
			state = "warn"
		case HealthFail:
			state = "fail"
		}
		fmt.Fprintf(&b, "[%s] %s: %s\n", state, it.Key, it.Detail)
	}
	return strings.TrimRight(b.String(), "\n")
}

// RunHealthChecks 做纯本地检查（文件系统 + 配置解析），不联网、不建会话。
func RunHealthChecks(storePath, logPath string) HealthReport {
	rep := HealthReport{CheckedAt: time.Now()}
	add := func(key string, state HealthState, detail string) {
		rep.Items = append(rep.Items, HealthItem{Key: key, State: state, Detail: detail})
	}
	cfg := ConfigPathsForStore(storePath)

	// 配置目录可写。
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		add(HealthConfigDir, HealthFail, "create dir: "+err.Error())
	} else if f, err := os.CreateTemp(cfg.Dir, "health-*"); err != nil {
		add(HealthConfigDir, HealthFail, "not writable: "+err.Error())
	} else {
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
		add(HealthConfigDir, HealthOK, cfg.Dir)
	}

	// 当前日志文件可追加。
	if strings.TrimSpace(logPath) == "" {
		add(HealthLogFile, HealthFail, "log not initialized")
	} else if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0); err != nil {
		add(HealthLogFile, HealthFail, "not writable: "+err.Error())
	} else {
		_ = f.Close()
		add(HealthLogFile, HealthOK, logPath)
	}

	// 密钥文件：不存在 = 没有加密档案（正常）；大小/权限不对才是问题。
	keyPath := SecretKeyPath(storePath)
	if fi, err := os.Stat(keyPath); err != nil {
		if os.IsNotExist(err) {
			add(HealthSecretKey, HealthOK, "absent (no encrypted secrets)")
		} else {
			add(HealthSecretKey, HealthFail, err.Error())
		}
	} else if fi.Size() != 32 {
		add(HealthSecretKey, HealthFail, fmt.Sprintf("size %d (expected 32)", fi.Size()))
	} else if fi.Mode().Perm()&0o077 != 0 {
		add(HealthSecretKey, HealthWarn, fmt.Sprintf("permissions %04o (expected 0600)", fi.Mode().Perm()))
	} else {
		add(HealthSecretKey, HealthOK, keyPath)
	}

	// 连接库：加载警告只降级为 Warn（应用仍可用）。
	store := LoadStore(storePath)
	detail := fmt.Sprintf("datasources=%d consoles=%d", len(store.List()), len(store.AllConsoles()))
	if warn := store.Warning(); warn != "" {
		add(HealthStore, HealthWarn, warn)
	} else {
		add(HealthStore, HealthOK, detail)
	}

	// 外部 SQL 文件：已绑定但磁盘不存在时提示。
	missing, total := 0, 0
	for _, rec := range store.AllConsoles() {
		if !rec.External {
			continue
		}
		total++
		if _, err := os.Stat(rec.FilePath); err != nil {
			missing++
		}
	}
	if missing > 0 {
		add(HealthExternalSQL, HealthWarn, fmt.Sprintf("missing=%d of %d", missing, total))
	} else {
		add(HealthExternalSQL, HealthOK, fmt.Sprintf("bound=%d", total))
	}

	// 结果设置：损坏时回退默认值并提示；预算项始终显示生效值。
	prefs, warn := LoadResultPrefs(cfg.Results())
	if warn != "" {
		add(HealthResultPrefs, HealthWarn, warn)
	} else {
		add(HealthResultPrefs, HealthOK, cfg.Results())
	}
	add(HealthResultBudget, HealthOK, fmt.Sprintf("%d MB / %d rows per page", prefs.BudgetMB, prefs.PageSize))
	return rep
}
