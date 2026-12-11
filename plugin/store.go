package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// activeFile 是 <root>/<pluginID>/active.json 的内容。
type activeFile struct {
	Version string `json:"version"`
}

// Store 读取按 <root>/<id>/<version>/manifest.json 布局安装的插件。
type Store struct {
	root string
}

// NewStore 返回一个插件目录读取器；目录不存在时视为没有插件。
func NewStore(root string) *Store { return &Store{root: root} }

// Root 返回插件根目录。
func (s *Store) Root() string { return s.root }

// Load 扫描所有已安装插件，每个插件选一个激活版本。
// 单个插件损坏只产生 warning，不影响其它插件；根目录不存在返回空。
func (s *Store) Load() ([]Manifest, []error) {
	var out []Manifest
	var warnings []error
	if s.root == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, []error{fmt.Errorf("read plugin root: %w", err)}
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		pluginDir := filepath.Join(s.root, entry.Name())
		manifest, warn := loadActiveManifest(pluginDir, entry.Name())
		if warn != nil {
			warnings = append(warnings, warn)
			continue
		}
		if manifest == nil {
			continue
		}
		out = append(out, *manifest)
	}
	sortManifests(out)
	return out, warnings
}

func loadActiveManifest(pluginDir, dirID string) (*Manifest, error) {
	versions, err := os.ReadDir(pluginDir)
	if err != nil {
		return nil, fmt.Errorf("read plugin %q: %w", dirID, err)
	}
	available := map[string]bool{}
	for _, entry := range versions {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			available[entry.Name()] = true
		}
	}
	if len(available) == 0 {
		return nil, nil
	}
	active := ""
	if data, err := os.ReadFile(filepath.Join(pluginDir, "active.json")); err == nil {
		var a activeFile
		if json.Unmarshal(data, &a) == nil {
			active = strings.TrimSpace(a.Version)
		}
	}
	if active == "" || !available[active] {
		active = highestVersion(available)
	}
	if active == "" {
		return nil, nil
	}
	dir := filepath.Join(pluginDir, active)
	path := filepath.Join(dir, "manifest.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	m.Dir = dir
	if err := m.Validate(dir); err != nil {
		return nil, fmt.Errorf("plugin %s@%s: %w", dirID, active, err)
	}
	if m.ID != dirID {
		return nil, fmt.Errorf("plugin directory %q contains manifest id %q", dirID, m.ID)
	}
	if m.Version != active {
		return nil, fmt.Errorf("plugin %s: directory version %q != manifest version %q", dirID, active, m.Version)
	}
	return &m, nil
}

func highestVersion(available map[string]bool) string {
	list := make([]string, 0, len(available))
	for v := range available {
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool { return compareVersion(list[i], list[j]) < 0 })
	if len(list) == 0 {
		return ""
	}
	return list[len(list)-1]
}
