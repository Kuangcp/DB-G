package app

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	maxInstructionFile  = 16 << 10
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
