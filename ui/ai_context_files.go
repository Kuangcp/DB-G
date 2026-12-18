package ui

import (
	"path/filepath"
	"strings"

	"db-g/ai"
	"db-g/app"
)

// aiConfigRoot 返回 ai.json 所在目录；测试未配置路径时为空。
func (a *root) aiConfigRoot() string {
	if a.ai.PrefsPath == "" {
		return ""
	}
	return filepath.Dir(a.ai.PrefsPath)
}

func (a *root) aiWorkspaceID() string {
	m := a.consoleMgr()
	if m == nil {
		return ""
	}
	ws, ok := m.ActiveWorkspace()
	if !ok {
		return ""
	}
	return ws.ID
}

// aiSkillDirs 是全局与当前工作区的技能目录。
func (a *root) aiSkillDirs() []string {
	root := a.aiConfigRoot()
	if root == "" {
		return nil
	}
	dirs := []string{filepath.Join(root, "skills")}
	if ws := a.aiWorkspaceID(); ws != "" {
		dirs = append(dirs, filepath.Join(root, "ai", "skills", ws))
	}
	if project := strings.TrimSpace(a.ai.Prefs.ProjectRoot); project != "" {
		dirs = append(dirs, filepath.Join(project, ".agents", "skills"))
	}
	return dirs
}

func (a *root) aiSkillSet() *app.SkillSet {
	return app.LoadSkills(a.aiSkillDirs())
}

// aiInstructionContexts 读取全局、工作区与显式项目根目录的 AGENTS.md。
func (a *root) aiInstructionContexts() []ai.InstructionContext {
	if !a.ai.Prefs.AllowInstructions {
		return nil
	}
	root := a.aiConfigRoot()
	global := ""
	workspace := ""
	if root != "" {
		global = filepath.Join(root, "AGENTS.md")
		if ws := a.aiWorkspaceID(); ws != "" {
			workspace = filepath.Join(root, "ai", "instructions", ws+".md")
		}
	}
	files := app.LoadInstructions(global, workspace, a.ai.Prefs.ProjectRoot)
	if len(files) == 0 {
		return nil
	}
	out := make([]ai.InstructionContext, 0, len(files))
	for _, f := range files {
		out = append(out, ai.InstructionContext{Path: f.Path, Text: f.Text, Truncated: f.Truncated})
	}
	return out
}
