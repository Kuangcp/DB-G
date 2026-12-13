package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// MaxInstructionFileBytes 是单个 AGENTS.md 参与提示词的上限。
const MaxInstructionFileBytes = 16 << 10

const (
	maxInstructionFile  = MaxInstructionFileBytes
	maxInstructionTotal = 32 << 10
)

// InstructionFile 是一份常驻 AI 说明（AGENTS.md 等）。
type InstructionFile struct {
	Path      string
	Text      string
	Truncated bool
}

// LoadInstructions 按全局 → 工作区 → 项目根目录的顺序读取说明文件。
// 项目根只读显式给出的目录，不向上遍历；同目录有 AGENTS.override.md 时优先，
// 否则 AGENTS.md，再退回 CLAUDE.md。
func LoadInstructions(global, workspace, projectRoot string) []InstructionFile {
	var out []InstructionFile
	remaining := maxInstructionTotal
	read := func(path string) {
		if remaining <= 0 || strings.TrimSpace(path) == "" {
			return
		}
		text, truncated, err := readInstructionFile(path, min(maxInstructionFile, remaining))
		if err != nil || strings.TrimSpace(text) == "" {
			return
		}
		remaining -= len(text)
		out = append(out, InstructionFile{Path: path, Text: text, Truncated: truncated || remaining <= 0})
	}
	read(global)
	read(workspace)
	if root := strings.TrimSpace(projectRoot); root != "" {
		for _, name := range []string{"AGENTS.override.md", "AGENTS.md", "CLAUDE.md"} {
			path := filepath.Join(root, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				read(path)
				break
			}
		}
	}
	return out
}

// SaveInstructionFile 原子写入一份说明文件；目录 0700，文件 0600。
func SaveInstructionFile(path, text string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("empty instruction path")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agents-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func readInstructionFile(path string, limit int) (string, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	if len(text) <= limit {
		return text, false, nil
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], true, nil
}
