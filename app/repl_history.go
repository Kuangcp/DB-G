package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// ReplHistoryKeep 是每个连接+DB 保留的命令条数。
const ReplHistoryKeep = 200

// ReplHistory 是 Redis 命令 REPL 的历史：<config>/history/repl.json，
// 按 connectionID → database 分桶，连续重复命令只记一次。
type ReplHistory struct {
	mu   sync.Mutex
	path string
}

// OpenReplHistory 打开（或准备创建）REPL 历史文件。
func OpenReplHistory(path string) *ReplHistory {
	return &ReplHistory{path: path}
}

// Load 返回某个连接+DB 的历史（旧→新）。文件缺失/损坏时返回空。
func (h *ReplHistory) Load(connID, database string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	all := h.readLocked()
	list := all[connID][database]
	if len(list) > ReplHistoryKeep {
		list = list[len(list)-ReplHistoryKeep:]
	}
	return append([]string(nil), list...)
}

// Add 追加一条命令并落盘；连续重复命令不重复记录。
func (h *ReplHistory) Add(connID, database, cmd string) error {
	if cmd == "" {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	all := h.readLocked()
	if all[connID] == nil {
		all[connID] = map[string][]string{}
	}
	list := all[connID][database]
	if n := len(list); n > 0 && list[n-1] == cmd {
		return nil
	}
	list = append(list, cmd)
	if len(list) > ReplHistoryKeep {
		list = append([]string(nil), list[len(list)-ReplHistoryKeep:]...)
	}
	all[connID][database] = list
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(h.path, data, 0o600)
}

func (h *ReplHistory) readLocked() map[string]map[string][]string {
	all := map[string]map[string][]string{}
	data, err := os.ReadFile(h.path)
	if err != nil || len(data) == 0 {
		return all
	}
	if err := json.Unmarshal(data, &all); err != nil || all == nil {
		return map[string]map[string][]string{}
	}
	return all
}
