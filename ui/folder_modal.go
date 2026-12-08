package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// openFolderModal 打开文件夹弹窗；new 用 target 作父文件夹，rename/delete 用 target 作文件夹 ID。
func (a *root) openFolderModal(kind, target, text string) {
	a.modal.FolderKind, a.modal.FolderTarget, a.modal.FolderText, a.modal.FolderErr = kind, target, text, ""
	a.bumpConnState()
}

func (a *root) folderContentCounts(id string) (conns, folders int) {
	if a.store == nil {
		return 0, 0
	}
	for _, p := range a.store.List() {
		if p.FolderID == id {
			conns++
		}
	}
	for _, f := range a.store.Folders() {
		if f.ParentID == id {
			folders++
		}
	}
	return conns, folders
}

// folderModal 渲染新建/重命名/删除文件夹；数据层负责校验与落盘。
func (a *root) folderModal() {
	if a.modal.FolderKind == "" {
		return
	}
	if a.store == nil {
		a.modal.FolderKind = ""
		return
	}
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(v, _ bool) {
		if !v {
			a.modal.FolderKind = ""
			a.bumpConnState()
		}
	})
	ui.Dialog(open, func(panel ui.Element) {
		switch a.modal.FolderKind {
		case "new":
			title := locales.FolderModalNew()
			if a.modal.FolderTarget != "" {
				title = locales.FolderModalNewSub()
			}
			ui.Text(title).Style(s.FontWeight(s.Bold))
			ui.TextInput(ptrSignal(&a.modal.FolderText)).Placeholder(locales.FolderNamePlaceholder()).
				OnTextKey(func(k ui.TextKey) bool { return a.folderModalEnter(k) }).AutoFocus()

		case "rename":
			ui.Text(locales.FolderRename()).Style(s.FontWeight(s.Bold))
			ui.TextInput(ptrSignal(&a.modal.FolderText)).Placeholder(locales.FolderNamePlaceholder()).
				OnTextKey(func(k ui.TextKey) bool { return a.folderModalEnter(k) }).AutoFocus()

		case "delete":
			conns, folders := a.folderContentCounts(a.modal.FolderTarget)
			ui.Text(locales.FolderDeleteTitle(a.modal.FolderText)).Style(s.FontWeight(s.Bold))
			ui.Text(locales.FolderDeleteHint(conns, folders)).
				Style(s.TextColor(s.Palette.TextMuted))
		}
		if a.modal.FolderErr != "" {
			ui.Text(a.modal.FolderErr).Style(s.TextColor(s.Palette.Danger))
		}
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.modal.FolderKind = ""
				a.bumpConnState()
			})
			if a.modal.FolderKind == "delete" {
				ui.Button(locales.ConnDeleteButton()).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
					if err := a.store.DeleteFolder(a.modal.FolderTarget); err != nil {
						a.modal.FolderErr = locales.ModalDeleteFailed(err.Error())
						a.bumpConnState()
						return
					}
					delete(a.tree.FolderCollapsed, a.modal.FolderTarget)
					app.LogInfo("conn", "folder deleted", "id", a.modal.FolderTarget)
					a.modal.FolderKind = ""
					a.bumpConnState()
				})
				return
			}
			ui.PrimaryButton(locales.CommonSave()).OnClick(func() {
				a.saveFolderModal()
			})
		})
	})
}

// folderModalEnter 让新建/重命名文件夹的输入框按 Enter 直接保存。
func (a *root) folderModalEnter(k ui.TextKey) bool {
	if k.Key != ui.KeyEnter || k.Mods != 0 {
		return false
	}
	a.saveFolderModal()
	return true
}

// saveFolderModal 校验名称并新建/重命名文件夹；空名或存储错误只留在弹窗里。
func (a *root) saveFolderModal() {
	defer a.bumpConnState()
	name := strings.TrimSpace(a.modal.FolderText)
	if name == "" {
		a.modal.FolderErr = locales.ModalNameEmpty()
		return
	}
	switch a.modal.FolderKind {
	case "new":
		f, err := a.store.AddFolder(name, a.modal.FolderTarget)
		if err != nil {
			a.modal.FolderErr = locales.FolderCreateFailed(err.Error())
			return
		}
		a.setFolderCollapsed(a.modal.FolderTarget, false) // 父级展开，新文件夹可见
		app.LogInfo("conn", "folder added", "id", f.ID, "name", f.Name, "parent", f.ParentID)
	case "rename":
		if err := a.store.RenameFolder(a.modal.FolderTarget, name); err != nil {
			a.modal.FolderErr = locales.ModalRenameFailed(err.Error())
			return
		}
		app.LogInfo("conn", "folder renamed", "id", a.modal.FolderTarget, "name", name)
	default:
		return
	}
	a.modal.FolderKind = ""
	a.bumpConnState()
}

func folderOptions(folders []app.ConnFolder) []folderChoice {
	byParent := map[string][]app.ConnFolder{}
	for _, f := range folders {
		byParent[f.ParentID] = append(byParent[f.ParentID], f)
	}
	var out []folderChoice
	seen := map[string]bool{}
	var walk func(parent string)
	walk = func(parent string) {
		for _, f := range byParent[parent] {
			if seen[f.ID] {
				continue
			}
			seen[f.ID] = true
			label := app.FolderPath(folders, f.ID)
			if label == "" {
				label = f.Name
			}
			out = append(out, folderChoice{id: f.ID, label: label})
			walk(f.ID)
		}
	}
	walk("")
	return out
}

func (a *root) folderLabel(id string) string {
	if id == "" || a.store == nil {
		return locales.FolderRoot()
	}
	if path := app.FolderPath(a.store.Folders(), id); path != "" {
		return path
	}
	return locales.FolderRoot()
}

// folderSelect 是连接弹窗里的文件夹选择器：直接绑定 folder ID，避免标签映射。
func (a *root) folderSelect() {
	c := ui.Current()
	t := themeOf(c)
	folderSig := ptrSignal(&a.connForm.Folder)
	sel := ui.SelectBase(folderSig)
	sel.Trigger.Label(locales.ConnFormLocation()).Style(s.Gap(6), s.Padding(6, 10),
		s.Radius(t.Space(2)), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
		Children(func() {
			ui.Text(func() string { return a.folderLabel(folderSig.Get()) }).Style(s.SingleLine(true))
			ui.Icon(iconChevronDown).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		})
	sel.Popup(func(panel ui.Element) {
		panel.Style(s.Padding(4)).Style(s.Radius(t.Space(1))).Style(s.Background(s.Palette.Background)).Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Width(260))
		item := func(id, label string) {
			it := sel.Item(id).Style(s.Padding(6, 10)).Style(s.Radius(t.Space(0.5)))
			it.Style(s.Hover(s.Background(s.Palette.Accent.Alpha(0.12))))
			it.Children(func() { ui.Text(label).Style(s.SingleLine(true)) })
		}
		item("", locales.FolderRoot())
		if a.store != nil {
			for _, o := range folderOptions(a.store.Folders()) {
				item(o.id, o.label)
			}
		}
	})
}
