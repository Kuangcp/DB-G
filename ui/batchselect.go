package ui

import (
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// 批量删除弹窗固定尺寸：选中的连接可能很多，列表滚动，面板不跟着长短变化。
const (
	batchDeleteWidth      = 560
	batchDeleteHeight     = 420
	batchDeleteListHeight = 210
)

// enterSelectionMode 进入批量选择：清空上一次的选择，行点击改为勾选。
func (a *root) enterSelectionMode() {
	a.tree.Selecting = true
	a.tree.SelectedConns = map[string]bool{}
}

// exitSelectionMode 退出批量选择并丢弃全部选择态（包括未确认的删除列表）。
func (a *root) exitSelectionMode() {
	a.tree.Selecting = false
	a.tree.SelectedConns = nil
	a.tree.BatchDeleteOpen = false
	a.tree.BatchDeleteIDs = nil
}

func (a *root) connSelected(id string) bool {
	return a.tree.SelectedConns[id]
}

func (a *root) setConnSelected(id string, on bool) {
	if !on {
		delete(a.tree.SelectedConns, id)
		return
	}
	if a.tree.SelectedConns == nil {
		a.tree.SelectedConns = map[string]bool{}
	}
	a.tree.SelectedConns[id] = true
}

func (a *root) toggleConnSelected(id string) {
	a.setConnSelected(id, !a.connSelected(id))
}

// pruneSelection 丢掉已经不存在于连接库的 ID（别处删除/同步刷新后）。
func (a *root) pruneSelection() {
	if len(a.tree.SelectedConns) == 0 || a.store == nil {
		return
	}
	known := make(map[string]bool, len(a.store.List()))
	for _, p := range a.store.List() {
		known[p.ID] = true
	}
	for id := range a.tree.SelectedConns {
		if !known[id] {
			delete(a.tree.SelectedConns, id)
		}
	}
}

// selectedIDs 按连接库顺序返回选中项，确认弹窗与删除顺序都稳定。
func (a *root) selectedIDs() []string {
	if a.store == nil || len(a.tree.SelectedConns) == 0 {
		return nil
	}
	out := make([]string, 0, len(a.tree.SelectedConns))
	for _, p := range a.store.List() {
		if a.tree.SelectedConns[p.ID] {
			out = append(out, p.ID)
		}
	}
	return out
}

// connsInBranch 返回某文件夹（空串 = 根）及其全部后代里的连接；
// 搜索生效时只算命中的连接，与树里可见的内容一致。
func (a *root) connsInBranch(idx *connTreeIndex, parent string) []app.ConnProfile {
	var out []app.ConnProfile
	seen := map[string]bool{}
	var walk func(string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		for _, f := range idx.foldersByParent[id] {
			walk(f.ID)
		}
		for _, p := range idx.connsByFolder[id] {
			if !a.objSearchActive() || a.connMatches(p) {
				out = append(out, p)
			}
		}
	}
	walk(parent)
	return out
}

// folderCheckState 是文件夹三态框：后代全选 / 全不选 / 部分选中。
func (a *root) folderCheckState(idx *connTreeIndex, folderID string) ui.CheckState {
	conns := a.connsInBranch(idx, folderID)
	if len(conns) == 0 {
		return ui.CheckOff
	}
	on := 0
	for _, p := range conns {
		if a.connSelected(p.ID) {
			on++
		}
	}
	switch {
	case on == 0:
		return ui.CheckOff
	case on == len(conns):
		return ui.CheckOn
	default:
		return ui.CheckMixed
	}
}

func (a *root) folderAllSelected(idx *connTreeIndex, folderID string) bool {
	return a.folderCheckState(idx, folderID) == ui.CheckOn
}

func (a *root) setFolderSelected(idx *connTreeIndex, folderID string, on bool) {
	for _, p := range a.connsInBranch(idx, folderID) {
		a.setConnSelected(p.ID, on)
	}
}

// selectAllVisible 选中当前搜索结果（没有搜索时就是全部连接）。
func (a *root) selectAllVisible() {
	for _, p := range a.connsInBranch(a.treeIndex(), "") {
		a.setConnSelected(p.ID, true)
	}
}

// selectionToolbar 是选择模式下替换侧栏工具条的一排动作。
func (a *root) selectionToolbar(c *ui.Context) {
	t := c.Theme()
	n := len(a.tree.SelectedConns)
	ui.Text(c, locales.SidebarSelectedCount(n)).FontSize(12).Bold()
	ui.Spacer(c)
	if iconButtonPlain(c, iconCheck, locales.SidebarSelectAll(), t.Text).Clicked() {
		a.selectAllVisible()
	}
	if iconButtonPlain(c, iconMinus, locales.SidebarClearSelection(), t.Text).Clicked() {
		a.tree.SelectedConns = map[string]bool{}
	}
	del := iconButtonPlain(c, iconTrash, locales.SidebarBatchDelete(), t.Danger).Disabled(n == 0)
	if del.Clicked() {
		a.openBatchDelete()
	}
	if iconButtonPlain(c, iconClose, locales.SidebarExitSelection(), t.Text).Clicked() {
		a.exitSelectionMode()
	}
}

func (a *root) openBatchDelete() {
	ids := a.selectedIDs()
	if len(ids) == 0 {
		return
	}
	a.tree.BatchDeleteIDs = ids
	a.tree.BatchDeleteOpen = true
}

// batchDeleteModal 是批量删除的二次确认：逐个列出名称与上次使用时间，
// 并把会一并删掉的控制台数量标红。
func (a *root) batchDeleteModal(c *ui.Context) {
	if !a.tree.BatchDeleteOpen || a.store == nil {
		return
	}
	t := c.Theme()
	ids := a.tree.BatchDeleteIDs
	consoles := 0
	if m := a.consoleMgr(); m != nil {
		for _, id := range ids {
			consoles += len(m.ConsolesOf(id))
		}
	}
	ui.Modal(c, &a.tree.BatchDeleteOpen, func() {
		ui.Text(c, locales.ConnBatchDeleteTitle(len(ids))).Bold()
		ui.Text(c, locales.ConnBatchDeleteHint()).TextColor(t.TextMuted)
		ui.Scroll(c).Height(batchDeleteListHeight).Children(func() {
			ui.Column(c).Gap(t.Space(0.5)).Children(func() {
				for _, id := range ids {
					p, ok := a.store.Get(id)
					if !ok {
						continue
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
						ui.Text(c, p.Name).SingleLine()
						ui.Spacer(c)
						ui.Text(c, connLastUsedLabel(p.LastUsedAt)).FontSize(11).TextColor(t.TextMuted)
					})
				}
			})
		})
		if consoles > 0 {
			ui.Text(c, locales.ConnBatchDeleteConsoles(consoles)).TextColor(t.Danger)
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, locales.CommonCancel()).Clicked() {
				a.tree.BatchDeleteOpen = false
			}
			if ui.Button(c, locales.ConnBatchDeleteButton(len(ids))).Clicked() {
				a.tree.BatchDeleteOpen = false
				if a.removeConns(ids) {
					a.exitSelectionMode()
				}
			}
		})
	}).Width(batchDeleteWidth).Height(batchDeleteHeight)
}

// connLastUsedLabel 是确认框里的「上次使用」；从未连过的显示专用文案。
func connLastUsedLabel(at int64) string {
	if at <= 0 {
		return locales.ConnBatchNeverUsed()
	}
	return locales.ConnBatchLastUsed(time.UnixMilli(at).Format("2006-01-02"))
}
