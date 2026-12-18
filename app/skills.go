package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"db-g/ai"
	"db-g/locales"
)

const (
	maxSkillFiles    = 200
	maxSkillBytes    = 1 << 20
	skillBodyMax     = 8 << 10
	maxSkillContexts = 50
)

type skill struct {
	name        string
	description string
	path        string
	body        string
	disabled    bool
}

// SkillSet 是一次从若干目录扫描出的技能集合。正文只在 load_skill 时使用。
type SkillSet struct {
	skills   []skill
	byName   map[string]int
	warnings []string
}

// LoadSkills 递归扫描给定目录里的 SKILL.md；后发现的同名技能会被忽略。
func LoadSkills(dirs []string) *SkillSet {
	set := &SkillSet{byName: map[string]int{}}
	for _, root := range dirs {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				set.addWarning(locales.AppSkillsReadFailed(path, walkErr.Error()))
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if path != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() != "SKILL.md" {
				return nil
			}
			if len(set.skills) >= maxSkillFiles {
				set.addWarning(locales.AppSkillsTooMany(maxSkillFiles))
				return fs.SkipAll
			}
			info, err := d.Info()
			if err != nil {
				set.addWarning(locales.AppSkillsReadFailed(path, err.Error()))
				return nil
			}
			if info.Size() > maxSkillBytes {
				set.addWarning(locales.AppSkillsTooLarge(path))
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				set.addWarning(locales.AppSkillsReadFailed(path, err.Error()))
				return nil
			}
			sk, ok := parseSkill(path, data)
			if !ok {
				set.addWarning(locales.AppSkillsNoDescription(path))
				return nil
			}
			if existing, dup := set.byName[sk.name]; dup {
				set.addWarning(locales.AppSkillsDuplicate(sk.name, set.skills[existing].path))
				return nil
			}
			set.byName[sk.name] = len(set.skills)
			set.skills = append(set.skills, sk)
			return nil
		})
		if err != nil {
			set.addWarning(locales.AppSkillsReadFailed(root, err.Error()))
		}
	}
	return set
}

func parseSkill(path string, data []byte) (skill, bool) {
	text := strings.TrimPrefix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\ufeff")
	meta, body := splitSkillFrontmatter(text)
	m := map[string]string{}
	for _, line := range strings.Split(meta, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		m[key] = value
	}
	name := strings.TrimSpace(m["name"])
	if name == "" {
		name = filepath.Base(filepath.Dir(path))
	}
	description := strings.TrimSpace(m["description"])
	if description == "" {
		return skill{}, false
	}
	description = clipSkillBody(description, 1024)
	disabled := false
	switch strings.ToLower(strings.TrimSpace(m["disable-model-invocation"])) {
	case "true", "yes", "1":
		disabled = true
	}
	return skill{
		name: name, description: description, path: path,
		body: strings.TrimSpace(body), disabled: disabled,
	}, true
}

func splitSkillFrontmatter(text string) (meta, body string) {
	if !strings.HasPrefix(text, "---\n") {
		return "", strings.TrimSpace(text)
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", strings.TrimSpace(text)
	}
	meta = rest[:end]
	body = strings.TrimPrefix(rest[end+4:], "\n")
	return meta, strings.TrimSpace(body)
}

func (s *SkillSet) addWarning(msg string) {
	if s == nil || msg == "" || len(s.warnings) >= 50 {
		return
	}
	s.warnings = append(s.warnings, msg)
}

// SkillInfo 是设置页展示/预览用的技能快照。
type SkillInfo struct {
	Name        string
	Description string
	Path        string
	Body        string
	Disabled    bool
}

// List 返回全部技能（含禁止模型加载的），正文截到 64 KiB 供预览。
func (s *SkillSet) List() []SkillInfo {
	if s == nil {
		return nil
	}
	out := make([]SkillInfo, 0, len(s.skills))
	for _, sk := range s.skills {
		out = append(out, SkillInfo{
			Name: sk.name, Description: sk.description, Path: sk.path,
			Body: clipSkillBody(sk.body, 64<<10), Disabled: sk.disabled,
		})
	}
	return out
}

// Contexts 返回给提示词的技能描述（不含正文，也不含禁止模型加载的技能）。
func (s *SkillSet) Contexts() []ai.SkillContext {
	if s == nil {
		return nil
	}
	out := make([]ai.SkillContext, 0, min(len(s.skills), maxSkillContexts))
	for _, sk := range s.skills {
		if sk.disabled {
			continue
		}
		if len(out) >= maxSkillContexts {
			break
		}
		out = append(out, ai.SkillContext{Name: sk.name, Description: sk.description, Path: sk.path})
	}
	return out
}

// Load 返回技能正文；正文最多 8 KiB，避免一次 tool result 撑爆上下文。
func (s *SkillSet) Load(name string) (string, error) {
	name = strings.TrimSpace(name)
	if s == nil || name == "" {
		return "", os.ErrNotExist
	}
	idx, ok := s.byName[name]
	if !ok {
		return "", os.ErrNotExist
	}
	sk := s.skills[idx]
	if sk.disabled {
		return "", os.ErrPermission
	}
	return clipSkillBody(sk.body, skillBodyMax) + "\n\n(path: " + sk.path + ")", nil
}

func clipSkillBody(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n… (truncated)"
}

// Count 返回扫描到的全部技能（含禁止模型加载的）。
func (s *SkillSet) Count() int {
	if s == nil {
		return 0
	}
	return len(s.skills)
}

// ModelCount 返回模型可见的技能数。
func (s *SkillSet) ModelCount() int {
	if s == nil {
		return 0
	}
	n := 0
	for _, sk := range s.skills {
		if !sk.disabled {
			n++
		}
	}
	return n
}

// Warnings 返回扫描时的警告（最多 50 条）。
func (s *SkillSet) Warnings() []string {
	if s == nil {
		return nil
	}
	return append([]string(nil), s.warnings...)
}
