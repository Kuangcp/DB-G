package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/app"
	"db-g/locales"
)

// aiContextState 是设置页 Skills / AGENTS.md 管理器的瞬态状态。
type aiContextState struct {
	loaded        bool
	configRoot    string
	workspaceID   string
	globalPath    string
	workspacePath string
	global        *ui.Signal[string]
	workspace     *ui.Signal[string]
	skills        *app.SkillSet
	notice        string
	noticeErr     bool
	previewOpen   bool
	previewTitle  string
	previewBody   *ui.Signal[string]
}

func (a *root) ensureAIContextState() {
	st := &a.ai.Context
	if st.global == nil {
		st.global = ui.NewSignal("")
	}
	if st.workspace == nil {
		st.workspace = ui.NewSignal("")
	}
	if st.previewBody == nil {
		st.previewBody = ui.NewSignal("")
	}
}

// loadAIContextFiles 在设置页打开/切换工作区时读取一次文件；保存后由按钮显式刷新。
func (a *root) loadAIContextFiles(force bool) {
	a.ensureAIContextState()
	st := &a.ai.Context
	root := a.aiConfigRoot()
	ws := a.aiWorkspaceID()
	if st.loaded && !force && st.configRoot == root && st.workspaceID == ws {
		return
	}
	st.configRoot, st.workspaceID = root, ws
	st.notice, st.noticeErr = "", false
	st.globalPath, st.workspacePath = "", ""
	if root != "" {
		st.globalPath = filepath.Join(root, "AGENTS.md")
		if ws != "" {
			st.workspacePath = filepath.Join(root, "ai", "instructions", ws+".md")
		}
	}
	text, err := readAIContextText(st.globalPath)
	if err != nil {
		st.notice, st.noticeErr = locales.AiAgentsReadFailed(err.Error()), true
	}
	st.global.Set(text)
	text, err = readAIContextText(st.workspacePath)
	if err != nil {
		st.notice, st.noticeErr = locales.AiAgentsReadFailed(err.Error()), true
	}
	st.workspace.Set(text)
	st.skills = a.aiSkillSet()
	st.loaded = true
}

func readAIContextText(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}

func (a *root) saveAIContextFile(global bool) {
	a.ensureAIContextState()
	st := &a.ai.Context
	path := st.workspacePath
	text := st.workspace.Peek()
	label := locales.AiWorkspaceAgents()
	if global {
		path = st.globalPath
		text = st.global.Peek()
		label = locales.AiGlobalAgents()
	}
	if strings.TrimSpace(path) == "" {
		st.notice, st.noticeErr = locales.AiAgentsSaveFailed("no path"), true
		a.settingsChanged()
		return
	}
	if err := app.SaveInstructionFile(path, text); err != nil {
		st.notice, st.noticeErr = locales.AiAgentsSaveFailed(err.Error()), true
	} else if len(text) > app.MaxInstructionFileBytes {
		st.notice, st.noticeErr = locales.AiAgentsTooLarge(), false
	} else {
		st.notice, st.noticeErr = locales.AiAgentsSaved()+" · "+label, false
	}
	a.settingsChanged()
}

func (a *root) reloadAIContextFiles() {
	a.loadAIContextFiles(true)
	a.settingsChanged()
}

func (a *root) aiContextSection() {
	st := &a.ai.Context
	ui.Divider()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiContextManageTitle()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Button(locales.AiSkillsReload()).Style(s.FontSize(11)).OnClick(func() {
			a.reloadAIContextFiles()
		})
	})
	ui.Text(locales.AiAgentsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	edit := func(title, path string, sig *ui.Signal[string], global bool) {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(s.FontWeight(s.Bold), s.FontSize(12))
			ui.Spacer()
			sizeColor := s.Palette.TextMuted
			if len(sig.Peek()) > app.MaxInstructionFileBytes {
				sizeColor = s.Palette.Danger
			}
			ui.Text(locales.AiAgentsSize(len(sig.Peek()), app.MaxInstructionFileBytes)).
				Style(s.FontSize(10.5), s.TextColor(sizeColor))
			ui.Button(locales.CommonSave()).Style(s.FontSize(11)).Disabled(strings.TrimSpace(path) == "").OnClick(func() {
				a.saveAIContextFile(global)
			})
		})
		if strings.TrimSpace(path) == "" {
			ui.Text(locales.AiAgentsPathUnavailable()).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
		} else {
			ui.Text(path).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(path)
		}
		ui.TextArea(sig).Lines(4, 8).Style(s.Width(s.Fill))
	}
	edit(locales.AiGlobalAgents(), st.globalPath, st.global, true)
	edit(locales.AiWorkspaceAgents(), st.workspacePath, st.workspace, false)

	if st.notice != "" {
		color := s.Palette.TextMuted
		if st.noticeErr {
			color = s.Palette.Danger
		}
		ui.Text(st.notice).Style(s.FontSize(11), s.TextColor(color), s.SingleLine(true)).Tooltip(st.notice)
	}

	ui.Divider()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiSkillsTitle()).Style(s.FontWeight(s.Bold))
		ui.Text(locales.AiSkillsFound(st.skills.Count())).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Spacer()
		if warnings := len(st.skills.Warnings()); warnings > 0 {
			ui.Text(locales.AiSkillsWarnings(warnings)).Style(s.FontSize(10.5), s.TextColor(s.Palette.Warning)).Tooltip(strings.Join(st.skills.Warnings(), "\n"))
		}
	})
	skills := st.skills.List()
	if len(skills) == 0 {
		ui.Text(locales.AiSkillsEmpty()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	}
	for _, sk := range skills {
		sk := sk
		ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Padding(4, 0)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(sk.Name).Style(s.FontSize(12), s.FontWeight(s.Bold))
				if sk.Disabled {
					ui.Text(locales.AiSkillDisabled()).Style(s.FontSize(10.5), s.TextColor(s.Palette.Warning))
				}
				ui.Spacer()
				ui.Button(locales.AiSkillPreview()).Style(s.FontSize(11)).OnClick(func() {
					a.openAIContextPreviewText(sk.Name, sk.Body+"\n\n"+locales.AiSkillPath(sk.Path))
				})
				ui.Button(locales.AiSkillOpenFolder()).Style(s.FontSize(11)).OnClick(func() {
					reveal := a.revealPath
					if reveal == nil {
						reveal = app.RevealPath
					}
					_ = reveal(filepath.Dir(sk.Path))
				})
			})
			ui.Text(sk.Description).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(sk.Description)
			ui.Text(sk.Path).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(sk.Path)
		})
	}

	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.AiContextPreviewHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Spacer()
		ui.Button(locales.AiContextPreview()).Style(s.FontSize(11)).OnClick(func() {
			a.openAIContextPreview()
		})
	})
}

func (a *root) openAIContextPreview() {
	a.ensureAIContextState()
	a.openAIContextPreviewText(locales.AiContextPreviewTitle(), a.formatAIContextPreview())
}

func (a *root) openAIContextPreviewText(title, body string) {
	a.ensureAIContextState()
	a.ai.Context.previewTitle = title
	a.ai.Context.previewBody.Set(body)
	a.setDialogFlag(&a.ai.Context.previewOpen, true)
	a.settingsChanged()
}

func (a *root) formatAIContextPreview() string {
	var b strings.Builder
	policy := a.aiEgressPolicy()
	skillsOn := policy.skills && a.ai.Prefs.EnableTools
	if !policy.instructions && !skillsOn {
		return locales.AiContextPreviewDisabled()
	}
	b.WriteString(locales.AiGlobalAgents())
	b.WriteString(" / ")
	b.WriteString(locales.AiWorkspaceAgents())
	b.WriteString("\n")
	var instructions []ai.InstructionContext
	if policy.instructions {
		instructions = a.aiInstructionContexts()
	}
	if len(instructions) == 0 {
		if !policy.instructions {
			b.WriteString(locales.AiContextDisabled() + "\n")
		} else {
			b.WriteString(locales.AiContextNone() + "\n")
		}
	}
	for _, item := range instructions {
		fmt.Fprintf(&b, "\n## %s\n", locales.AiInstructionFileHeading(item.Path, len(item.Text)))
		b.WriteString(item.Text)
		if item.Truncated {
			b.WriteString("\n… " + locales.AiContextTruncated())
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n# ")
	b.WriteString(locales.AiSkillsTitle())
	b.WriteByte('\n')
	if !skillsOn {
		b.WriteString(locales.AiContextDisabled() + "\n")
		return b.String()
	}
	set := a.aiSkillSet()
	skills := set.Contexts()
	if len(skills) == 0 {
		b.WriteString(locales.AiContextNone() + "\n")
	}
	for _, sk := range skills {
		fmt.Fprintf(&b, "- %s — %s (%s)\n", sk.Name, sk.Description, sk.Path)
	}
	if skipped := set.Count() - len(skills); skipped > 0 {
		fmt.Fprintf(&b, "… %s\n", locales.AiContextPreviewSkipped(skipped))
	}
	return b.String()
}

func (a *root) aiContextPreviewModal() {
	c := ui.Current()
	st := &a.ai.Context
	if st.previewBody == nil {
		return
	}
	ui.Dialog(a.dialogFlag(&st.previewOpen), func(panel ui.Element) {
		panel.Style(s.Width(680), s.MaxWidth(680), s.Height(460))
		ui.Text(st.previewTitle).Style(s.FontWeight(s.Bold))
		ui.TextArea(st.previewBody).Lines(18, 26).ReadOnly(true).Style(s.Grow(1), s.Width(s.Fill))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(locales.CommonCopy()).OnClick(func() {
				c.WriteClipboard(st.previewBody.Peek())
			})
			ui.Button(locales.CommonClose()).OnClick(func() {
				a.setDialogFlag(&st.previewOpen, false)
				a.settingsChanged()
			})
		})
	})
}
