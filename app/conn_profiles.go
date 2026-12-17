package app

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"db-g/engine"
	"db-g/locales"
)

// NormalizeAIMaskColumns 去空白、去重（大小写不敏感），保留首次出现的写法。
func NormalizeAIMaskColumns(cols []string) []string {
	if len(cols) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(cols))
	out := make([]string, 0, len(cols))
	for _, col := range cols {
		col = strings.TrimSpace(col)
		if col == "" {
			continue
		}
		key := strings.ToLower(col)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, col)
		if len(out) >= 64 {
			break
		}
	}
	return out
}

func validateProfile(p ConnProfile) error {
	if p.Name == "" {
		return errors.New(locales.AppConnNameEmpty())
	}
	switch p.Kind {
	case "sqlite":
		if err := validateLocalPath(p.Path, false); err != nil {
			return err
		}
	case "mysql", "mariadb", "tidb", "postgres", "timescaledb", "neon", "supabase", "clickhouse", "rqlite", "redis":
		if err := validateNetworkProfile(p); err != nil {
			return err
		}
	default:
		// 插件在运行时注册；没有注册的 kind 仍然拒绝，避免把拼写错误存进档案。
		meta, ok := engine.Meta(p.Kind)
		if !ok {
			return errors.New(locales.AppConnUnsupportedKind(p.Kind))
		}
		if meta.LocalFile {
			if err := validateLocalPath(p.Path, meta.AllowMissingFile); err != nil {
				return err
			}
		} else if len(meta.Fields) > 0 {
			if err := validateConnFields(p, meta.Fields); err != nil {
				return err
			}
		} else if err := validateNetworkProfile(p); err != nil {
			return err
		}
		if len(meta.ExtraFields) > 0 {
			if err := validateConnFields(p, meta.ExtraFields); err != nil {
				return err
			}
		}
	}
	if p.Kind == "redis" {
		db := strings.TrimSpace(p.Database)
		if db != "" {
			n, err := strconv.Atoi(db)
			if err != nil || n < 0 || n > 15 {
				return errors.New(locales.AppConnRedisDBRange())
			}
		}
		if strings.EqualFold(p.Protocol, "cluster") && db != "" && db != "0" {
			return errors.New(locales.AppConnRedisClusterDB())
		}
	}
	if p.QueryTimeout < 0 || p.QueryTimeout > 86400 {
		return errors.New(locales.AppConnTimeoutRange())
	}
	return nil
}

func validateNetworkProfile(p ConnProfile) error {
	if p.Host == "" {
		return errors.New(locales.AppConnHostEmpty())
	}
	if p.Port < 1 || p.Port > 65535 {
		return errors.New(locales.AppConnPortRange())
	}
	return nil
}

// validateLocalPath 校验路径型数据源。allowMissing 为 true 时只要求父目录存在，
// 由驱动创建文件；:memory: 永远允许。
func validateLocalPath(path string, allowMissing bool) error {
	path = strings.TrimSpace(path)
	if path == ":memory:" {
		return nil
	}
	fi, err := os.Stat(path)
	if err == nil {
		if fi.IsDir() {
			return errors.New(locales.AppConnPathIsDir())
		}
		return nil
	}
	if !allowMissing || !errors.Is(err, os.ErrNotExist) {
		return errors.New(locales.AppConnPathUnavailable(err.Error()))
	}
	parent := filepath.Dir(path)
	if parent == "" || parent == "." {
		return nil
	}
	if fi, err := os.Stat(parent); err != nil || !fi.IsDir() {
		if err == nil {
			err = errors.New("parent is not a directory")
		}
		return errors.New(locales.AppConnPathUnavailable(err.Error()))
	}
	return nil
}

// folderIndexLocked 返回文件夹下标；不存在为 -1。调用方需持有锁。
func (s *ConnStore) Add(p ConnProfile) error {
	_, err := s.AddProfile(p)
	return err
}

// AddProfile 与 Add 相同，并返回写入后的档案（含自动生成的 ID），
// 供需要立刻引用新连接的调用方使用。
func (s *ConnStore) AddProfile(p ConnProfile) (ConnProfile, error) {
	p.Tags = NormalizeTags(p.Tags)
	p.AIMaskColumns = NormalizeAIMaskColumns(p.AIMaskColumns)
	if err := validateProfile(p); err != nil {
		return ConnProfile{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.FolderID != "" && s.folderIndexLocked(p.FolderID) < 0 {
		return ConnProfile{}, errors.New(locales.AppConnFolderMissing(p.FolderID))
	}
	if p.ID == "" {
		id, err := genID()
		if err != nil {
			return ConnProfile{}, err
		}
		p.ID = id
	}
	for _, e := range s.conns {
		if e.ID == p.ID {
			return ConnProfile{}, errors.New(locales.AppConnIDExists(p.ID))
		}
	}
	prev := s.snapshot()
	s.conns = append(s.conns, p)
	if err := s.save(); err != nil {
		s.restore(prev)
		return ConnProfile{}, err
	}
	return p, nil
}

// Update 按 ID 更新连接（校验同 Add）；换了文件夹时移到该文件夹末尾。
func (s *ConnStore) Update(p ConnProfile) error {
	p.Tags = NormalizeTags(p.Tags)
	p.AIMaskColumns = NormalizeAIMaskColumns(p.AIMaskColumns)
	if err := validateProfile(p); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.FolderID != "" && s.folderIndexLocked(p.FolderID) < 0 {
		return errors.New(locales.AppConnFolderMissing(p.FolderID))
	}
	for i, e := range s.conns {
		if e.ID == p.ID {
			// 使用时间只由连接流程记；编辑弹窗保存的档案是零值，不能把它冲掉。
			p.LastUsedAt = e.LastUsedAt
			prev := s.snapshot()
			if e.FolderID != p.FolderID {
				s.conns = append(s.conns[:i], s.conns[i+1:]...)
				s.conns = append(s.conns, p)
			} else {
				s.conns[i] = p
			}
			if err := s.save(); err != nil {
				s.restore(prev)
				return err
			}
			return nil
		}
	}
	return errors.New(locales.AppConnMissing(p.ID))
}

// Remove 按 ID 删除连接，并级联删除它的控制台（含工作区成员与末次激活指针）；
// 删除活动连接时清空活动指针。
func (s *ConnStore) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, e := range s.conns {
		if e.ID != id {
			continue
		}
		prev := s.snapshot()
		s.conns = append(s.conns[:i], s.conns[i+1:]...)
		if s.activeID == id {
			s.activeID = ""
		}
		removed := map[string]bool{}
		kept := s.consoles[:0]
		for _, c := range s.consoles {
			if c.ConnectionID == id {
				removed[c.ID] = true
				continue
			}
			kept = append(kept, c)
		}
		s.consoles = kept
		s.stripConsoleRefs(removed)
		if err := s.save(); err != nil {
			s.restore(prev)
			return err
		}
		return nil
	}
	return errors.New(locales.AppConnMissing(id))
}

// RemoveMany 一次删除多个连接：单次加锁、单次落盘，失败整批回滚。
// 未知 ID 忽略；控制台与工作区成员的级联规则与 Remove 相同。
func (s *ConnStore) RemoveMany(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	gone := make(map[string]bool, len(ids))
	for _, id := range ids {
		gone[id] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.snapshot()
	matched := false
	conns := make([]ConnProfile, 0, len(s.conns))
	for _, p := range s.conns {
		if gone[p.ID] {
			matched = true
			continue
		}
		conns = append(conns, p)
	}
	if !matched {
		return nil
	}
	removed := map[string]bool{}
	consoles := make([]ConsoleRecord, 0, len(s.consoles))
	for _, c := range s.consoles {
		if gone[c.ConnectionID] {
			removed[c.ID] = true
			continue
		}
		consoles = append(consoles, c)
	}
	s.conns, s.consoles = conns, consoles
	if gone[s.activeID] {
		s.activeID = ""
	}
	s.stripConsoleRefs(removed)
	if err := s.save(); err != nil {
		s.restore(prev)
		return err
	}
	return nil
}

// MarkUsed 记录一个数据源最近一次成功建立连接的时间；未知 ID 忽略。
// 落盘失败只返回错误，调用方记日志即可，不影响已经建立的会话。
func (s *ConnStore) MarkUsed(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.conns {
		if s.conns[i].ID != id {
			continue
		}
		prev := s.conns[i].LastUsedAt
		s.conns[i].LastUsedAt = time.Now().UnixMilli()
		if err := s.save(); err != nil {
			s.conns[i].LastUsedAt = prev
			return err
		}
		return nil
	}
	return nil
}

// AddFolder 新建文件夹；parentID 为空表示根级，同层级不允许重名。
func (s *ConnStore) Active() (ConnProfile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.conns {
		if p.ID == s.activeID {
			return p, true
		}
	}
	return ConnProfile{}, false
}

// SetActive 设置活动连接；空串清空；落盘失败时回滚活动指针并记警告。
func (s *ConnStore) SetActive(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.activeID
	s.activeID = id
	if err := s.save(); err != nil {
		s.activeID = prev
		s.warning = locales.AppConnSaveActiveFailed(err.Error())
	}
}

// ConsolesDir 返回控制台正文文件目录（与配置文件同级，测试天然隔离）。

// validateConnFields 校验插件声明的必填连接字段；VisibleWhen 不满足的字段跳过。
func validateConnFields(p ConnProfile, fields []engine.ConnField) error {
	values := MergeConnOptions(p)
	valueOf := func(key string) string {
		if v, ok := values[key]; ok {
			return v
		}
		for i := range fields {
			if fields[i].Key == key {
				return fields[i].Default
			}
		}
		return ""
	}
	for i := range fields {
		f := &fields[i]
		if f.VisibleWhen != nil && valueOf(f.VisibleWhen.Key) != f.VisibleWhen.Equals {
			continue
		}
		if f.Required && strings.TrimSpace(valueOf(f.Key)) == "" {
			return errors.New(locales.AppConnFieldRequired(f.LabelFor("en")))
		}
	}
	return nil
}
