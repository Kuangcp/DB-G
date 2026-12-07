package ui

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func (a *root) sidebar() {
	c := ui.Current()
	if a.tree.Selecting {
		a.pruneSelection()
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(6)).Children(func() {
		ui.Toolbar(func() {
			if a.tree.Selecting {
				a.selectionToolbar()
				return
			}
			iconButton(iconPlug, locales.SidebarNewConn(), s.Transparent).OnClick(func() {
				a.openNewConnForm("")
			})
			iconButton(iconFolderPlus, locales.SidebarNewFolder(), s.Transparent).OnClick(func() {
				a.openFolderModal("new", "", "")
			})
			iconButton(iconRefresh, locales.SidebarReloadTree(), s.Transparent).OnClick(func() {
				a.reloadTree()
			})
			ui.Spacer()
			if a.store != nil && len(a.store.List()) > 0 {
				iconButtonPlain(iconListChecks, locales.SidebarBatchSelect(), s.Transparent).OnClick(func() {
					a.enterSelectionMode()
				})
			}
			// TODO(mygo 1.0): this handler changes a.sidebarHidden, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButtonPlain(iconSidebar, locales.SidebarHide(), s.Transparent).OnClick(func() {
				a.sidebarHidden = true
			})
		}).Style(s.Padding(0, 4)).Label(locales.SidebarDatasourceActions()).DragWindow()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.store == nil {
			ui.Text(locales.SidebarStartHint()).Style(s.TextColor(s.Palette.TextMuted))
			a.connModal()
			a.folderModal()
			return
		}
		// 侧栏整体不再留内边距；搜索行单独保留 4px 顶距，和控制台标签行垂直居中。
		// TODO(mygo 1.0): .Height(a.tabRowHeight()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Height(a.tabRowHeight()), s.Gap(4), s.Align(s.Center), s.Margin(4, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.tree.ObjSearch in a *ui.Signal and pass it
			// TODO(mygo 1.0): .Padding(c.Theme().Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.TextInput(ptrSignal(&a.tree.ObjSearch)).Placeholder(locales.SidebarSearchPlaceholder()).Label(locales.SidebarSearchObjects()).Style(s.Padding(c.Theme().Space(1), c.Theme().Space(2.5)), s.Width(s.Fill), s.Height(s.Fill))
			if a.tree.ObjSearch != "" {
				// TODO(mygo 1.0): this handler changes a.tree.ObjSearch, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				iconButtonPlain(iconClose, locales.SidebarClearSearch(), s.Transparent).OnClick(func() {
					a.tree.ObjSearch = ""
				})
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.objSearchActive() {
			ui.Text(locales.SidebarSearchLoadedOnly()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if w := a.store.Warning(); w != "" {
			ui.Text(w).Style(s.TextColor(s.Palette.Danger))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(a.store.List()) == 0 && len(a.store.Folders()) == 0 {
			ui.Text(locales.SidebarStartHint()).Style(s.TextColor(s.Palette.TextMuted))
		}
		ui.ScrollView().Style(s.Grow(1)).ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: sidebarScrollbarWidth, ThumbWidth: sidebarScrollbarWidth}).Children(func() {
			a.connTree()
		})
	})
	a.connModal()
	a.folderModal()
	a.batchDeleteModal()
}

// connTreeIndex 是一帧内的连接树索引：父级 → 子项、ID → 记录。
// 数据量是几十个量级，每帧重建足够快，也避免缓存失效。
type connTreeIndex struct {
	foldersByParent map[string][]app.ConnFolder
	connsByFolder   map[string][]app.ConnProfile
	folders         map[string]app.ConnFolder
	conns           map[string]app.ConnProfile
}

func (a *root) treeIndex() *connTreeIndex {
	idx := &connTreeIndex{
		foldersByParent: map[string][]app.ConnFolder{},
		connsByFolder:   map[string][]app.ConnProfile{},
		folders:         map[string]app.ConnFolder{},
		conns:           map[string]app.ConnProfile{},
	}
	for _, f := range a.store.Folders() {
		idx.foldersByParent[f.ParentID] = append(idx.foldersByParent[f.ParentID], f)
		idx.folders[f.ID] = f
	}
	for _, p := range a.store.List() {
		idx.connsByFolder[p.FolderID] = append(idx.connsByFolder[p.FolderID], p)
		idx.conns[p.ID] = p
	}
	return idx
}

func (idx *connTreeIndex) folderWithin(rootID, id string) bool {
	seen := map[string]bool{}
	for id != "" && !seen[id] {
		if id == rootID {
			return true
		}
		seen[id] = true
		f, ok := idx.folders[id]
		if !ok {
			return false
		}
		id = f.ParentID
	}
	return false
}

// connTree 渲染连接列表：同层先文件夹、后连接；文件夹可递归嵌套。
func (a *root) connTree() {
	if a.store == nil {
		return
	}
	a.connBranch("", 0, a.treeIndex())
}

func (a *root) connBranch(parent string, depth int, idx *connTreeIndex) {
	searching := a.objSearchActive()
	for _, f := range idx.foldersByParent[parent] {
		if searching && !a.folderMatches(idx, f.ID) {
			continue
		}
		a.folderRow(f, depth, idx)
	}
	for _, p := range idx.connsByFolder[parent] {
		if searching && !a.connMatches(p) {
			continue
		}
		a.connRow(p, depth, idx)
	}
}

// objSearchActive 报告对象树搜索是否生效。
func (a *root) objSearchActive() bool { return strings.TrimSpace(a.tree.ObjSearch) != "" }

// objMatch 报告名字是否命中当前搜索词（大小写不敏感）。
func (a *root) objMatch(name string) bool {
	q := strings.ToLower(strings.TrimSpace(a.tree.ObjSearch))
	return q != "" && strings.Contains(strings.ToLower(name), q)
}

// connObjectMatches 报告连接已加载的对象里是否有命中搜索词的对象。
func (a *root) connObjectMatches(connID string) bool {
	for base, m := range a.tree.Data {
		if base != connID && !strings.HasPrefix(base, connID+"|") {
			continue
		}
		for _, objs := range m {
			for _, o := range objs {
				if a.objMatch(o.Name) {
					return true
				}
			}
		}
	}
	return false
}

// searchFiltersObjects 报告搜索时是否要过滤该数据源的对象：数据源名本身命中时
// 展示完整子树，只有对象命中时才按对象名过滤。
func (a *root) searchFiltersObjects(p app.ConnProfile) bool {
	return a.objSearchActive() && !a.objMatch(p.Name)
}

// connMatches 报告数据源是否应在搜索结果里显示（名称命中或已加载对象命中）。
func (a *root) connMatches(p app.ConnProfile) bool {
	return a.objMatch(p.Name) || a.connObjectMatches(p.ID)
}

// folderMatches 报告文件夹或其子孙里是否有命中（文件夹名本身也算）。
func (a *root) folderMatches(idx *connTreeIndex, folderID string) bool {
	if f, ok := idx.folders[folderID]; ok && a.objMatch(f.Name) {
		return true
	}
	for _, f := range idx.foldersByParent[folderID] {
		if a.folderMatches(idx, f.ID) {
			return true
		}
	}
	for _, p := range idx.connsByFolder[folderID] {
		if a.connMatches(p) {
			return true
		}
	}
	return false
}

// schemaHasMatch 报告某 schema 下已加载对象是否有命中。
func (a *root) schemaHasMatch(connID, schema string) bool {
	base := objectTreeKey(connID, schema)
	for _, objs := range a.tree.Data[base] {
		for _, o := range objs {
			if a.objMatch(o.Name) {
				return true
			}
		}
	}
	if st := a.tree.Keyspace[keyspaceKey(connID, schema)]; st != nil {
		for key := range st.keys {
			if a.objMatch(key) {
				return true
			}
		}
	}
	return false
}

// folderIndent 是每层文件夹/连接的缩进宽度（DIP）。
const folderIndent = 14

// sidebarScrollbarWidth 让侧栏滚动条贴住右边框，不占默认轨道的内缩。
const sidebarScrollbarWidth float32 = 6

// treeRowBase 是侧栏树/控制台的一行：没有按钮外观，悬停浅底，整行可点。
// 有 Spacer 的行会铺满可用宽度。
func treeRowBase(label string) ui.Element {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Padding(t.Space(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	row := ui.ButtonBase().Label(label).Style(s.Gap(6), s.Align(s.Center), s.Padding(t.Space(0.75), t.Space(1)), s.Radius(t.Space(1)), s.Width(s.Fill))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if legacyHovered(row) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Background(s.Palette.SurfaceHover))
	}
	return row
}

// treeArrow 是树行的展开箭头：统一 Lucide 描线，标签带名称，读屏和测试都能定位。
func treeArrow(label string, open bool) ui.Element {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Padding(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Padding(t.Space(0.5)), s.Radius(t.Space(1)))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if legacyHovered(b) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Style(s.Background(s.Palette.SurfaceHover))
	}
	b.Children(func() {
		ic := ui.Icon(iconChevronDown).Style(s.FontSize(14))
		if !open {
			// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
			ic.Style(s.Rotate(-90))
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		ic.Style(s.TextColor(s.Palette.TextMuted))
	})
	return b
}

// treeGroupRow 是对象树里的可折叠分组行：箭头 + 图标 + 文案 + 可选尾部控件。
// 整行可点，箭头也能单独展开/收起。
func treeGroupRow(label string, open *bool, depth int, icon *ui.SVG, iconColor s.Color, trailing func()) ui.Element {
	row := treeRowBase(label).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	row.Children(func() {
		arrow := locales.FolderExpand(label)
		if *open {
			arrow = locales.FolderCollapse(label)
		}
		treeArrow(arrow, *open).OnClick(func() {
			*open = !*open
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if icon != nil {
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(iconColor))
		}
		ui.Text(label).Style(s.SingleLine(true))
		ui.Spacer()
		if trailing != nil {
			trailing()
		}
	})
	// TODO(mygo 1.0): this handler changes *open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	row.OnClick(func() {
		*open = !*open
	})
	return row
}

// treeInfoRow 是树里的提示行（加载中/错误/已显示上限），不可折叠。
func treeInfoRow(text string, depth int, color s.Color) {
	ui.Text(text).Style(s.SingleLine(true), s.FontSize(12), s.TextColor(color), s.PaddingStart(float32(4+depth*folderIndent)))
}

// treeDrag 是侧栏拖拽的值：kind 区分数据源和文件夹。
type treeDrag struct{ kind, id string }

const (
	treeDragConn   = "conn"
	treeDragFolder = "folder"
)

// attachTreeDrag 只在按住 Ctrl 时把行接成拖拽源，避免普通点击误拖；
// 已经开始拖的行即使松开 Ctrl 也继续保留拖拽源，直到放手。
func attachTreeDrag(row ui.Element, v treeDrag) {
	c := ui.Current()
	held := c.Modifiers()&ui.Ctrl != 0
	// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
	if !held && !legacyDragging(row) {
		return
	}
	row.Drag(v)
	if held {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Cursor(s.CursorGrab)).Tooltip(locales.SidebarTreeDragTip())
	}
	// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
	if legacyDragging(row) {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		row.Style(ui.LiveOpacity(0.45))
	}
}

type dropSpot uint8

const (
	dropNone dropSpot = iota
	dropBefore
	dropAfter
	dropInto
)

// treeDropSpot 根据指针在行内的位置决定插入到前面/后面，还是移入文件夹。
func treeDropSpot(row ui.Element, targetKind, targetID string, drag treeDrag, idx *connTreeIndex) dropSpot {
	switch drag.kind {
	case treeDragFolder:
		if targetKind != "folder" || idx.folderWithin(drag.id, targetID) {
			return dropNone
		}
	case treeDragConn:
		if targetKind == "conn" && drag.id == targetID {
			return dropNone
		}
	default:
		return dropNone
	}
	// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
	_, y, ok := legacyPointerPosition(row)
	if !ok {
		return dropNone
	}
	h := row.Bounds().H
	if h <= 0 {
		return dropNone
	}
	if targetKind == "folder" {
		if drag.kind == treeDragConn {
			return dropInto
		}
		switch {
		case y < h*0.28:
			return dropBefore
		case y > h*0.72:
			return dropAfter
		default:
			return dropInto
		}
	}
	if y < h/2 {
		return dropBefore
	}
	return dropAfter
}

func styleTreeDrop(row ui.Element, spot dropSpot, t *ui.Theme) {
	switch spot {
	case dropInto:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Background(t.Accent.Alpha(0.12)))
	case dropBefore:
		row.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, t.Accent, 1)
		})
	case dropAfter:
		row.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 2, W: r.W, H: 2}, t.Accent, 1)
		})
	}
}

func nextFolderSibling(idx *connTreeIndex, f app.ConnFolder) string {
	sib := idx.foldersByParent[f.ParentID]
	for i := range sib {
		if sib[i].ID == f.ID && i+1 < len(sib) {
			return sib[i+1].ID
		}
	}
	return ""
}

func nextConnSibling(idx *connTreeIndex, p app.ConnProfile) string {
	sib := idx.connsByFolder[p.FolderID]
	for i := range sib {
		if sib[i].ID == p.ID && i+1 < len(sib) {
			return sib[i+1].ID
		}
	}
	return ""
}

func (a *root) applyTreeDrop(drag treeDrag, targetKind, targetID string, spot dropSpot, idx *connTreeIndex) {
	if a.store == nil {
		return
	}
	var parent, before string
	switch targetKind {
	case "folder":
		f, ok := idx.folders[targetID]
		if !ok {
			return
		}
		switch spot {
		case dropInto:
			parent, before = targetID, ""
		case dropBefore:
			parent, before = f.ParentID, targetID
		case dropAfter:
			parent, before = f.ParentID, nextFolderSibling(idx, f)
		default:
			return
		}
	case "conn":
		p, ok := idx.conns[targetID]
		if !ok {
			return
		}
		switch spot {
		case dropBefore:
			parent, before = p.FolderID, targetID
		case dropAfter:
			parent, before = p.FolderID, nextConnSibling(idx, p)
		default:
			return
		}
	default:
		return
	}
	var err error
	switch drag.kind {
	case treeDragConn:
		err = a.store.MoveConnectionTo(drag.id, parent, before)
	case treeDragFolder:
		err = a.store.MoveFolderTo(drag.id, parent, before)
	default:
		return
	}
	if err != nil {
		app.LogWarn("conn", "tree move failed", "kind", drag.kind, "id", drag.id,
			"parent", parent, "before", before, "err", err.Error())
		return
	}
	if spot == dropInto && targetKind == "folder" {
		a.setFolderCollapsed(targetID, false) // 移入后展开，结果立即可见
	}
	app.LogInfo("conn", "tree moved", "kind", drag.kind, "id", drag.id, "parent", parent, "before", before)
}

// attachTreeDrop 把行接成拖拽目标：上下插入线，文件夹中间高亮表示移入。
func (a *root) attachTreeDrop(row ui.Element, targetKind, targetID string, idx *connTreeIndex) {
	// TODO(mygo 1.0-migration): drop targets move to el.OnDragOver/OnDrop with the slice.
}

func (a *root) folderRow(f app.ConnFolder, depth int, idx *connTreeIndex) {
	collapsed := a.tree.FolderCollapsed[f.ID] && !a.objSearchActive()
	selecting := a.tree.Selecting
	row := treeRowBase(locales.FolderRow(f.Name)).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	row.Children(func() {
		var label string
		if collapsed {
			label = locales.FolderExpand(f.Name)
		} else {
			label = locales.FolderCollapse(f.Name)
		}
		treeArrow(label, !collapsed).OnClick(func() {
			a.toggleFolder(f.ID)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if selecting {
			// 三态框只画方框；点框和点行都作用于整个后代连接集合。
			state := a.folderCheckState(idx, f.ID)
			// TODO(mygo 1.0): ui.CheckboxStateBase takes a signal in 1.0, not a pointer: keep state in a *ui.Signal and pass it
			cb := ui.CheckboxStateBase(ptrSignal(&state)).Label(locales.FolderSelectAll(f.Name)).Style(s.NoShrink(true))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if legacyChanged(cb) {
				a.setFolderSelected(idx, f.ID, state == ui.CheckOn)
			}
		} else {
			folderIcon := iconFolder
			if !collapsed {
				folderIcon = iconFolderOpen
			}
			ui.Icon(folderIcon).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		}
		ui.Text(f.Name).Style(s.SingleLine(true))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if n := len(idx.foldersByParent[f.ID]) + len(idx.connsByFolder[f.ID]); n > 0 && collapsed {
			ui.Text(strconv.Itoa(n)).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
		}
		ui.Spacer()
	})
	row.OnClick(func() {
		if selecting {
			a.setFolderSelected(idx, f.ID, !a.folderAllSelected(idx, f.ID))
		} else {
			a.toggleFolder(f.ID)
		}
	})
	row.ContextMenu(func(menu *ui.Menu) {
		menu.Item(locales.FolderMenuNew()).OnClick(func() {
			a.openFolderModal("new", f.ID, "")
		})
		menu.Item(locales.FolderMenuNewConn()).OnClick(func() {
			a.openNewConnForm(f.ID)
		})
		menu.Item(locales.TabMenuRename()).OnClick(func() {
			a.openFolderModal("rename", f.ID, f.Name)
		})
		menu.Item(locales.TabMenuDelete()).OnClick(func() {
			a.openFolderModal("delete", f.ID, f.Name)
		})
	})
	if !selecting {
		attachTreeDrag(row, treeDrag{kind: treeDragFolder, id: f.ID})
		a.attachTreeDrop(row, "folder", f.ID, idx)
	}
	if !collapsed {
		a.connBranch(f.ID, depth+1, idx)
	}
}

func (a *root) toggleFolder(id string) {
	// 对象搜索时所有文件夹强制展开，点击不应改动持久化的折叠状态。
	if a.objSearchActive() {
		return
	}
	a.setFolderCollapsed(id, !a.tree.FolderCollapsed[id])
}

// setFolderCollapsed 同步内存折叠状态并落盘；文件夹可能刚被删，存储层会忽略未知 ID。
func (a *root) setFolderCollapsed(id string, collapsed bool) {
	if a.tree.FolderCollapsed == nil {
		a.tree.FolderCollapsed = map[string]bool{}
	}
	if collapsed {
		a.tree.FolderCollapsed[id] = true
	} else {
		delete(a.tree.FolderCollapsed, id)
	}
	if a.store != nil {
		if err := a.store.SetFolderCollapsed(id, collapsed); err != nil {
			app.LogWarn("conn", "save folder collapse failed", "id", id, "collapsed", collapsed, "err", err.Error())
		}
	}
}

func (a *root) connRow(p app.ConnProfile, depth int, idx *connTreeIndex) {
	c := ui.Current()
	live := a.connected(p.ID)
	selecting := a.tree.Selecting
	expanded := a.tree.Expand[p.ID] || a.objSearchActive()
	row := treeRowBase(locales.ConnRow(p.Name)).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	row.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if selecting {
			on := a.connSelected(p.ID)
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
			cb := ui.Checkbox(ptrSignal(&on), "").Label(locales.ConnSelect(p.Name)).Style(s.NoShrink(true))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if legacyChanged(cb) {
				a.setConnSelected(p.ID, on)
			}
		} else {
			var label string
			if expanded {
				label = locales.ConnCollapse(p.Name)
			} else {
				label = locales.ConnExpand(p.Name)
			}
			treeArrow(label, expanded).OnClick(func() {
				a.toggleExpandConn(p)
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if icon := connKindIcon(p.Kind); icon != nil {
			// TODO(mygo 1.0): .TextColor(connKindColor(p.Kind)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(connKindColor(p.Kind)))
		}
		name := ui.Text(p.Name).Style(s.SingleLine(true))
		if live {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			name.Style(s.FontWeight(s.Bold))
		}
		ui.Spacer()
		a.connDot(p.ID)
		// 滚动条贴右边框（6 DIP），这里只留 1 DIP 间隙，状态点不再被压住。
		// TODO(mygo 1.0): .Width(c.Theme().Space(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(c.Theme().Space(0.75)))
	})
	// 编辑 / 刷新元数据 / 复制 / 删除都是低频且易误触的操作：放右键菜单，不占行内位置。
	row.ContextMenu(func(menu *ui.Menu) {
		if meta, ok := engine.Meta(p.Kind); ok && meta.Monitor {
			menu.Item(locales.MonitorMenuOpen()).OnClick(func() {
				a.openMonitorTab(p)
			})
			menu.Separator()
		}
		if meta, ok := engine.Meta(p.Kind); ok && meta.Dump {
			busy := a.sqlDump.Busy || a.sqlImport.Busy
			menu.Item(locales.ConnMenuDump()).Disabled(busy).OnClick(func() {
				a.openSQLDump(p)
			})
			menu.Item(locales.ConnMenuImport()).Disabled(busy).OnClick(func() {
				a.openSQLImport(p)
			})
			menu.Separator()
		}
		menu.Item(locales.ConnRefreshMeta()).OnClick(func() {
			a.refreshConnMeta(p.ID)
		})
		menu.Item(locales.ConnEdit()).OnClick(func() {
			a.openConnEdit(p)
		})
		menu.Separator()
		menu.Item(locales.ConnMenuDuplicate()).OnClick(func() {
			a.duplicateConn(p)
		})
		// TODO(mygo 1.0): this handler changes a.connForm.Deleting, a.connForm.DeleteOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		menu.Item(locales.ConnMenuDelete()).Danger().OnClick(func() {
			a.connForm.Deleting, a.connForm.DeleteOpen = p.ID, true
		})
	})
	if selecting {
		// 选择模式下点行只切换勾选：不建连、不展开、不参与拖拽。
		row.OnClick(func() {
			a.toggleConnSelected(p.ID)
		})
		return
	}
	// 点数据源名/行就是「连上它并展开」：启动时不预连，连接时机只有这一处。
	row.OnClick(func() {
		a.expandConnAndTree(p)
	})
	attachTreeDrag(row, treeDrag{kind: treeDragConn, id: p.ID})
	a.attachTreeDrop(row, "conn", p.ID, idx)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if expanded {
		ui.Column().Style(s.PaddingStart(float32((depth + 1) * folderIndent))).Children(func() {
			a.consoleSection(p)
			a.objectGroups(p, 0)
		})
	}
}

// fillConnForm 用档案覆盖弹窗的连接字段（不动 ID、文件夹、打开状态与测试状态）。
// 编辑已有连接和「导入」分享配置都走这里。
func (a *root) fillConnForm(p app.ConnProfile) {
	a.connForm.Name, a.connForm.Path, a.connForm.Err = p.Name, p.Path, ""
	a.connForm.Kind = p.Kind
	a.connForm.Host, a.connForm.User, a.connForm.Pass, a.connForm.DB = p.Host, p.User, p.Password, p.Database
	a.connForm.ShowPass = false
	a.connForm.Port = ""
	if p.Port > 0 {
		a.connForm.Port = strconv.Itoa(p.Port)
	}
	a.connForm.Params = p.Params
	a.connForm.KeySep = p.KeySep
	a.connForm.TLSOpen = false
	a.connForm.TLS, a.connForm.TLSCA, a.connForm.TLSInsecure = p.TLS, p.TLSCA, p.TLSInsecure
	a.connForm.Timeout = ""
	if p.QueryTimeout > 0 {
		a.connForm.Timeout = strconv.Itoa(p.QueryTimeout)
	}
	a.connForm.Guard = p.GuardBlock
	a.connForm.AIStrict = p.AIContextStrict
	a.connProto = connProtoIndexFor(p.Kind, p.Protocol)
	a.setConnTagForm(p.Tags)
}

// openConnEdit 用已有档案填好编辑弹窗，并清掉上次测试连接的状态。
func (a *root) openConnEdit(p app.ConnProfile) {
	a.connForm.Open, a.connForm.ID = true, p.ID
	a.connForm.URL, a.connForm.URLErr = "", ""
	a.fillConnForm(p)
	a.connForm.Folder = p.FolderID
	a.resetConnTest()
}

// duplicateConn 在同文件夹下复制一份数据源：名称自动取未被占用的「副本：X」，
// 只落盘一次（Add 内部生成新 ID）。
func (a *root) duplicateConn(p app.ConnProfile) {
	if a.store == nil {
		a.toastError(locales.ConnDupStoreUnavailable())
		return
	}
	taken := make(map[string]bool)
	for _, q := range a.store.List() {
		taken[q.Name] = true
	}
	name := locales.ConnDupName(p.Name)
	for i := 1; taken[name]; i++ {
		name = locales.ConnDupNameN(p.Name, i)
	}
	cloned := app.ConnProfile{
		Name:            name,
		Kind:            p.Kind,
		Path:            p.Path,
		Host:            p.Host,
		Port:            p.Port,
		User:            p.User,
		Password:        p.Password,
		Database:        p.Database,
		Protocol:        p.Protocol,
		Params:          p.Params,
		TLS:             p.TLS,
		TLSCA:           p.TLSCA,
		TLSInsecure:     p.TLSInsecure,
		FolderID:        p.FolderID,
		QueryTimeout:    p.QueryTimeout,
		AIContextStrict: p.AIContextStrict,
		Tags:            p.Tags,
	}
	if err := a.store.Add(cloned); err != nil {
		a.toastError(locales.ConnDupFailed(err.Error()))
		return
	}
	app.LogInfo("conn", "duplicate", "from", p.Name, "to", name, "folder", p.FolderID)
}

// consoleSection 是数据源下的控制台汇总：展开后列出该数据源的全部控制台（打开与否两种状态）。
func (a *root) consoleSection(p app.ConnProfile) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	recs := m.ConsolesOf(p.ID)
	open := a.groupOpen(p.ID+"|consoles", true)
	treeGroupRow(locales.ConsoleSection(), open, 0, iconTerminal, s.Palette.TextMuted, func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !*open && len(recs) > 0 {
			ui.Text(strconv.Itoa(len(recs))).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		if legacyClicked(iconButtonPlain(iconPlus, locales.ConsoleNew(), s.Transparent)) {
			rec, err := m.Create(p.ID, "")
			if err != nil {
				a.reportBackgroundError(locales.ConsoleCreateFailed(err.Error()))
				return
			}
			a.deferActivateConsole(rec.ID, "")
		}
	})
	if !*open {
		return
	}
	for _, rec := range recs {
		a.consoleRow(rec, m.IsOpen(rec.ID), 1)
	}
}

// consoleRow 渲染一个控制台：已打开加粗，点击打开或激活，右键关闭/重命名/删除。
func (a *root) consoleRow(rec app.ConsoleRecord, isOpen bool, depth int) {
	row := treeRowBase(locales.ConsoleRow(rec.Name)).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	row.Children(func() {
		dot := ui.Text("●")
		if isOpen {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			dot.Style(s.TextColor(s.Palette.Success))
		} else {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			dot.Style(s.TextColor(s.Palette.TextMuted))
		}
		name := ui.Text(rec.Name).Style(s.SingleLine(true))
		if isOpen {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			name.Style(s.FontWeight(s.Bold))
		} else {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			name.Style(s.TextColor(s.Palette.TextMuted))
		}
		ui.Spacer()
	})
	row.OnClick(func() {
		a.deferActivateConsole(rec.ID, "")
	})
	row.ContextMenu(func(menu *ui.Menu) {
		menu.Item(locales.TabMenuClose()).Disabled(!isOpen).OnClick(func() {
			a.deferCloseConsole(rec.ID)
		})
		menu.Item(locales.TabMenuRename()).OnClick(func() {
			a.openModal("rename", rec.ID, rec.Name)
		})
		menu.Item(locales.TabMenuDelete()).OnClick(func() {
			a.openModal("delete", rec.ID, rec.Name)
		})
	})
}

// 连接弹窗的固定尺寸：切换数据源时表单行数不同，面板却不变，窗口不会一弹一弹。
const (
	connFormWidth  = 840
	connFormHeight = 680
)

func (a *root) connModal() {
	c := ui.Current()
	if a.connForm.DeleteOpen {
		a.deleteModal()
		return
	}
	// DialogBase 而不是 Modal：面板内边距要从默认 20 收到 10，
	// 且点弹窗外/按 Escape 不能关掉——填了一半的表单不能白丢。
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep a.connForm.Open in a *ui.Signal and pass it
	dialog := legacyDialogBase(&a.connForm.Open, func(backdrop, panel ui.Element) {
		t := c.Theme()
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		sz := ui.Untrack(func() ui.Size { return c.Size().Get() })
		winW, winH := sz.Width, sz.Height
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.4)))
		// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .MaxHeight is an attribute now: put s.MaxHeight(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MaxWidth is an attribute now: put s.MaxWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		panel.Style(s.Padding(t.Space(2.5)), s.Gap(t.Space(3)), s.Radius(t.Space(2.5)),
			s.Background(s.Palette.Background), s.MaxWidth(winW-t.Space(10)), s.MaxHeight(winH-t.Space(10)),
			s.Shadow(s.BoxShadow{Y: 10, Blur: 30, Color: s.RGBA(0, 0, 0, 0.3)}),
			s.Width(connFormWidth), s.Height(connFormHeight))
		radius := controlRadius()
		// 左右布局：左侧数据源列表（无按钮外观、行间分隔线、选中高亮），右侧表单。
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
			ui.Column().Style(s.Width(168), s.Height(s.Fill)).Children(func() {
				for _, m := range connKindMetas() {
					a.connKindRow(m)
				}
				ui.Spacer()
			})
			ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(s.Palette.Border))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 6, 0, 8), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					ui.Text(locales.ConnFormTitle(kindLabel(a.connForm.Kind))).Style(s.FontWeight(s.Bold))
				})
				nameInput := func() ui.Element {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.Name in a *ui.Signal and pass it
					return ui.TextInput(ptrSignal(&a.connForm.Name)).Placeholder(locales.ConnFormName()).
						Label(locales.ConnFormName()).Style(s.Radius(radius)).AutoFocus()
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.store != nil && len(a.store.Folders()) > 0 {
					// 位置选择器紧挨名称、不加「位置」文字标签：内容（根目录/文件夹名）
					// 已经说明它是什么，文字只会占地方。
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						a.folderSelect()
						nameInput().Style(s.Width(s.Fill), s.Height(s.Fill))
					})
				} else {
					nameInput()
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.connForm.Kind != "sqlite" {
					meta := kindMeta(a.connForm.Kind)
					showDB := !meta.NoDatabase
					if meta.DatabaseIndex && strings.EqualFold(connProtoNameFor(a.connForm.Kind, a.connProto), "cluster") {
						showDB = false
					}
					if showDB {
						ph := locales.ConnFormDatabase()
						if meta.DatabaseIndex {
							ph = locales.ConnFormDatabaseIndex()
						}
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.DB in a *ui.Signal and pass it
						ui.TextInput(ptrSignal(&a.connForm.DB)).Placeholder(ph).Style(s.Radius(radius))
					}
					ui.Row().Style(s.Gap(6)).Children(func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.Host in a *ui.Signal and pass it
						ui.TextInput(ptrSignal(&a.connForm.Host)).Placeholder(locales.ConnFormHost()).Style(s.Radius(radius), s.Width(s.Fill), s.Height(s.Fill))
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.Port in a *ui.Signal and pass it
						ui.TextInput(ptrSignal(&a.connForm.Port)).Placeholder(locales.ConnFormPort()).Style(s.Radius(radius))
					})
					ui.Row().Style(s.Gap(6)).Children(func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.User in a *ui.Signal and pass it
						ui.TextInput(ptrSignal(&a.connForm.User)).Placeholder(locales.ConnFormUser()).Style(s.Radius(radius), s.Width(s.Fill), s.Height(s.Fill))
						a.connPasswordInput(radius)
					})
					if len(meta.Protocols) > 0 {
						// 协议决定连接方式与默认端口：ClickHouse 是 native/http/https，
						// Redis 是 standalone/cluster/sentinel。端口跟随协议默认值。
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(locales.ConnFormProtocol()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
							// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep a.connProto in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
							if legacyChanged(ui.Segmented(ptrSignal(&a.connProto), protocolLabels(meta.Protocols)...).Style(s.Radius(radius))) {
								a.applyConnProto()
							}
							ui.Spacer()
						})
					}
					if a.connForm.Kind == "redis" {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.KeySep in a *ui.Signal and pass it
						ui.TextInput(ptrSignal(&a.connForm.KeySep)).Placeholder(locales.ConnFormKeySep()).
							Tooltip(locales.ConnFormKeySepTip()).Style(s.Radius(radius))
					}
					// TLS 是通用的：MySQL/PostgreSQL/rqlite/Redis 用开关；ClickHouse 的 https
					// 协议本身就隐含 TLS，所以只保留 CA / 跳过校验。
					a.connTLSSection(radius, a.connForm.Kind != "clickhouse")
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.Params in a *ui.Signal and pass it
					ui.TextInput(ptrSignal(&a.connForm.Params)).Placeholder(paramsPlaceholder(a.connForm.Kind)).Style(s.Radius(radius))
				} else {
					ui.Row().Style(s.Gap(6)).Children(func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.Path in a *ui.Signal and pass it
						ui.TextInput(ptrSignal(&a.connForm.Path)).Placeholder(locales.ConnFormSqlitePath()).Style(s.Radius(radius), s.Width(s.Fill), s.Height(s.Fill))
						ui.Button(locales.ConnFormBrowse()).Style(s.Radius(radius)).OnClick(func() {
							a.browsePath()
						})
					})
				}
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.Timeout in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&a.connForm.Timeout)).
					Placeholder(locales.ConnFormTimeout()).Style(s.Radius(radius))
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					full := len(a.connForm.Tags) >= app.MaxConnTags
					// 色点+输入框自解释，不再画「标签」文字。
					// TODO(mygo 1.0): .TextColor(tagColor(c.Theme(), a.connForm.TagColor)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					swatch := ui.Button("●").Style(s.FontSize(13), s.TextColor(tagColor(c.Theme(), a.connForm.TagColor)), s.Radius(radius), s.Padding(2, 8)).Disabled(full)
					swatch.Label(locales.ConnFormTagColor(tagColorLabel(a.connForm.TagColor)))
					swatch.Tooltip(locales.ConnFormTagColor(tagColorLabel(a.connForm.TagColor)))
					// TODO(mygo 1.0): this handler changes a.connForm.TagColor, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					swatch.OnClick(func() {
						a.connForm.TagColor = nextTagColor(a.connForm.TagColor)
					})
					placeholder := locales.ConnFormTagPlaceholder()
					if full {
						placeholder = locales.ConnFormTagsFullPlaceholder()
					}
					// TODO(mygo 1.0): ui.ComboboxBase takes a signal in 1.0, not a pointer: keep a.connForm.TagInput in a *ui.Signal and pass it
					cb := ui.ComboboxBase(ptrSignal(&a.connForm.TagInput))
					// TODO(mygo 1.0): .Fill is an attribute now: put s.Width(s.Fill), s.Height(s.Fill) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
					cb.Input.Placeholder(placeholder).Style(s.Radius(radius)).Style(s.Width(s.Fill), s.Height(s.Fill)).
						Label(locales.ConnFormAddTag()).Tooltip(locales.ConnFormTagsMax()).Disabled(full)
					cb.Popup(func(panel ui.Element) {
						theme := c.Theme()
						// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
						panel.Style(s.Padding(4)).Style(s.Radius(radius)).Style(s.Background(s.Palette.Background)).Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border))
						suggestions := a.tagSuggestions()
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(suggestions) == 0 {
							ui.Text(locales.ConnFormNoTags()).Style(s.FontSize(11.5), s.TextColor(s.Palette.
								TextMuted), s.Padding(4, 8))
							return
						}
						// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						for _, tag := range suggestions {
							// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
							// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
							item := cb.Item(tag.Label).Style(s.Padding(3, 8)).Style(s.Radius(radius))
							if legacyHighlighted(item) {
								item.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
							}
							item.Children(func() {
								// TODO(mygo 1.0): .TextColor(tagColor(theme, tag.Color)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("●").Style(s.FontSize(8), s.TextColor(tagColor(theme, tag.Color)))
								ui.Text(tag.Label).Style(s.FontSize(12), s.SingleLine(true))
								ui.Spacer()
							})
						}
					})
					// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					switch chosen, ok := legacyChosenText(cb); {
					case ok:
						a.addConnFormTag(chosen, a.tagColorByLabel(chosen))
					case legacySubmitted(cb.Input) && !full:
						a.addConnFormTag(a.connForm.TagInput, a.connForm.TagColor)
					}
					// 删除要等标签都画完再改切片，否则 range 期间缩短会越界。
					removed := ""
					for _, tag := range a.connForm.Tags {
						tag := tag
						editTagChip(tag, func() { removed = tag.label })
					}
					if removed != "" {
						a.removeConnFormTag(removed)
					}
				})
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep a.connForm.Guard in a *ui.Signal and pass it
				ui.Checkbox(ptrSignal(&a.connForm.Guard), locales.ConnFormBlockGuard())
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep a.connForm.AIStrict in a *ui.Signal and pass it
				ui.Checkbox(ptrSignal(&a.connForm.AIStrict), locales.ConnFormAIStrict()).Tooltip(locales.ConnFormAIStrictTip())

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.connForm.Err != "" {
					ui.Text(a.connForm.Err).Style(s.TextColor(s.Palette.Danger))
				}
				// 留白：按钮沉到面板底部，上方空着。
				ui.Spacer()
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.connForm.TestMsg != "" {
					col := s.Palette.Success
					if a.connForm.TestErr {
						col = s.Palette.Danger
					}
					ui.Text(a.connForm.TestMsg).Style(s.FontSize(12), s.TextColor(col), s.SingleLine(true)).Tooltip(a.connForm.TestMsg)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.connForm.URLErr != "" {
					ui.Text(a.connForm.URLErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(a.connForm.URLErr)
				}
				// 底栏左侧「解析URL」+「更多操作」，右侧紧挨的「测试/保存」；关闭是面板右上角的 X。
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): this handler changes a.connForm.URL, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.ConnFormURLParseClipboard()).Style(s.Radius(radius)).OnClick(func() {
						// TODO(mygo 1.0): c.ReadClipboard is gone: c.Clipboard().Text() (Data for other formats)
						a.connForm.URL = c.Clipboard().Text()
						a.applyConnURL()
					})
					// 导出/导入是低频辅助动作，收进「更多操作」下拉菜单。
					ui.MenuButton(locales.ConnFormMore(), func(menu *ui.Menu) {
						menu.Item(locales.ConnFormExport()).Tooltip(locales.ConnFormExportTip()).OnClick(func() {
							a.exportConnForm()
						})
						menu.Separator()
						menu.Item(locales.ConnFormImport()).Tooltip(locales.ConnFormImportTip()).OnClick(func() {
							a.importConnForm()
						})
					}).Style(s.FontSize(12))
					ui.Spacer()
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if a.connForm.TestBusy {
						ui.Button(locales.ConnFormCancelTest()).Style(s.Radius(radius)).OnClick(func() {
							a.cancelConnTest()
						})
					} else if legacyClicked(ui.Button(locales.ConnFormTest()).Style(s.Radius(radius))) {
						a.testConnForm()
					}
					ui.PrimaryButton(locales.CommonSave()).Style(s.Radius(radius)).OnClick(func() {
						a.saveConnForm()
					})
				})
			})
		})
		// 关闭 × 脱离表单列的 flex 流，绝对定位在面板右上角（画在内容之后，盖在标题行留白上）。
		// TODO(mygo 1.0): this handler changes a.connForm.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// TODO(mygo 1.0): .Top(t.Space(2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Right(t.Space(2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Right(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		iconButtonPlain(iconClose, locales.CommonClose(), s.Palette.TextMuted).
			Style(s.Position(s.Absolute), s.Top(t.Space(2)), s.Right(t.Space(2))).OnClick(func() {
			a.connForm.Open = false
		})
	})
	if legacyDismissed(dialog) {
		// 点弹窗外/按 Escape 只算误触：保持打开，表单原样留着。
		a.connForm.Open = true
	}
}

// connTLSSection 是默认折叠的 TLS 配置区：折叠时只占一行，展开后才显示开关与 CA。
func (a *root) connTLSSection(radius float32, showTLS bool) {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Padding(t.Space(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	header := ui.ButtonBase().Label(locales.ConnFormSSLSection()).Style(s.Gap(6), s.Align(s.Center), s.Padding(t.Space(0.75), t.Space(1)), s.Radius(t.Space(1)), s.Width(s.Fill))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if legacyHovered(header) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		header.Style(s.Background(s.Palette.SurfaceHover))
	}
	header.Children(func() {
		ic := ui.Icon(iconChevronDown).Style(s.FontSize(14))
		if !a.connForm.TLSOpen {
			// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
			ic.Style(s.Rotate(-90))
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		ic.Style(s.TextColor(s.Palette.TextMuted))
		ui.Text(locales.ConnFormSSLSection())
		ui.Spacer()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !a.connForm.TLSOpen {
			if summary := a.connTLSSummary(); summary != "" {
				ui.Text(summary).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
		}
	})
	// TODO(mygo 1.0): this handler changes a.connForm.TLSOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	header.OnClick(func() {
		a.connForm.TLSOpen = !a.connForm.TLSOpen
	})
	if !a.connForm.TLSOpen {
		return
	}
	// 展开的内容整体右缩进，与标题（箭头+文字）对齐成一组：一眼能看出这些
	// 控件属于 TLS 设置，而不是表单的其他字段。
	// TODO(mygo 1.0): .PaddingLeft(t.Space(4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(0, 0, 0, t.Space(4))).Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			if showTLS {
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep a.connForm.TLS in a *ui.Signal and pass it
				ui.Checkbox(ptrSignal(&a.connForm.TLS), locales.ConnFormSSL()).Tooltip(locales.ConnFormSSLTip())
			}
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep a.connForm.TLSInsecure in a *ui.Signal and pass it
			ui.Checkbox(ptrSignal(&a.connForm.TLSInsecure), locales.ConnFormSSLInsecure()).
				Tooltip(locales.ConnFormSSLInsecureTip())
			ui.Spacer()
		})
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.connForm.TLSCA in a *ui.Signal and pass it
		ui.TextInput(ptrSignal(&a.connForm.TLSCA)).
			Placeholder(locales.ConnFormSSLCAPlaceholder()).Style(s.Radius(radius))
	})
}

// connTLSSummary 是折叠后的简短状态，避免展开才能看出是否配置过 TLS。
func (a *root) connTLSSummary() string {
	switch {
	case a.connForm.TLS:
		return locales.ConnFormSSLEnabled()
	case a.connForm.TLSCA != "" || a.connForm.TLSInsecure:
		return locales.ConnFormSSLConfigured()
	}
	return ""
}

// connPasswordInput 是连接密码框：眼睛按钮叠在输入框内部右侧，
// 点击在隐藏与明文之间切换（Password 只在隐藏时调用）。
func (a *root) connPasswordInput(radius float32) {
	passwordField(&a.connForm.Pass, &a.connForm.ShowPass, radius,
		locales.ConnFormPassword(), locales.ConnFormPassword())
}

// connKindRow 是左侧数据源类型的一行：走通用的侧边导航样式（无按钮外观、
// 行底分隔线、选中高亮）。
func (a *root) connKindRow(m engine.DriverMeta) {
	selected := a.connForm.Kind == m.Kind
	row := sideNavRow(m.Label, connKindIcon(m.Kind), connKindColor(m.Kind), selected)
	row.OnClick(func() {
		a.switchConnKind(m.Kind)
	})
}

// connKindOf 返回某个连接的数据源类型（未知为空）。
func (a *root) connKindOf(connID string) string {
	if a.store == nil || connID == "" {
		return ""
	}
	if p, ok := a.store.Get(connID); ok {
		return p.Kind
	}
	return ""
}

// connKindDefaults 是未链接驱动（如纯 ui 测试）时的元数据兜底；
// 生产构建始终用 engine.DriverMetas()。
var connKindDefaults = []engine.DriverMeta{
	{Kind: "sqlite", Order: 10, Label: "SQLite"},
	{Kind: "mysql", Order: 20, Label: "MySQL", DefaultPort: 3306},
	{Kind: "mariadb", Order: 21, Label: "MariaDB", DefaultPort: 3306},
	{Kind: "tidb", Order: 22, Label: "TiDB", DefaultPort: 4000},
	{Kind: "postgres", Order: 30, Label: "PostgreSQL", DefaultPort: 5432},
	{Kind: "timescaledb", Order: 31, Label: "TimescaleDB", DefaultPort: 5432},
	{Kind: "neon", Order: 32, Label: "Neon", DefaultPort: 5432},
	{Kind: "supabase", Order: 33, Label: "Supabase", DefaultPort: 5432},
	{Kind: "clickhouse", Order: 40, Label: "ClickHouse", DefaultPort: 9000,
		DefaultProtocol: "native", Protocols: []string{"native", "http", "https"},
		ProtocolPorts: map[string]int{"native": 9000, "http": 8123, "https": 8443},
		CountExpr:     "count()"},
	{Kind: "rqlite", Order: 15, Label: "rqlite", DefaultPort: 4001, NoDatabase: true},
	{Kind: "redis", Order: 50, Label: "Redis", DefaultPort: 6379,
		DefaultProtocol: "standalone", Protocols: []string{"standalone", "cluster", "sentinel"},
		ProtocolPorts: map[string]int{"standalone": 6379, "cluster": 6379, "sentinel": 26379},
		Console:       engine.SyntaxCommands, DatabaseIndex: true},
}

func connKindMetas() []engine.DriverMeta {
	ms := engine.DriverMetas()
	if len(ms) == 0 {
		return connKindDefaults
	}
	seen := make(map[string]bool, len(ms))
	for i := range ms {
		ms[i] = mergeKindMeta(ms[i])
		seen[ms[i].Kind] = true
	}
	for _, d := range connKindDefaults {
		if !seen[d.Kind] {
			ms = append(ms, d)
		}
	}
	sort.SliceStable(ms, func(i, j int) bool {
		if ms[i].Order != ms[j].Order {
			return ms[i].Order < ms[j].Order
		}
		return ms[i].Label < ms[j].Label
	})
	return ms
}

func defaultKindMeta(kind string) (engine.DriverMeta, bool) {
	for _, d := range connKindDefaults {
		if d.Kind == kind {
			return d, true
		}
	}
	return engine.DriverMeta{}, false
}

// mergeKindMeta 用内置兜底补齐测试桩/旧注册缺失的字段。
func mergeKindMeta(m engine.DriverMeta) engine.DriverMeta {
	def, ok := defaultKindMeta(m.Kind)
	if !ok {
		return m
	}
	if m.Order == 0 {
		m.Order = def.Order
	}
	if m.Label == "" {
		m.Label = def.Label
	}
	if m.DefaultPort == 0 {
		m.DefaultPort = def.DefaultPort
	}
	if m.DefaultProtocol == "" {
		m.DefaultProtocol = def.DefaultProtocol
	}
	if len(m.Protocols) == 0 {
		m.Protocols = def.Protocols
	}
	if len(m.ProtocolPorts) == 0 {
		m.ProtocolPorts = def.ProtocolPorts
	}
	if m.CountExpr == "" {
		m.CountExpr = def.CountExpr
	}
	return m
}

func kindMeta(kind string) engine.DriverMeta {
	if m, ok := engine.Meta(kind); ok {
		return mergeKindMeta(m)
	}
	if d, ok := defaultKindMeta(kind); ok {
		return d
	}
	return engine.DriverMeta{Kind: kind, CountExpr: "COUNT(*)"}
}

func kindLabel(kind string) string {
	return kindMeta(kind).Label
}

// switchConnKind 切换数据源类型；端口还是旧默认值（或空）时跟随新类型的默认端口。
func (a *root) switchConnKind(kind string) {
	old := a.connForm.Kind
	a.connForm.Kind = kind
	a.connProto = 0
	port := strings.TrimSpace(a.connForm.Port)
	if port == "" || port == strconv.Itoa(defaultPort(old)) {
		var p int
		if meta := kindMeta(kind); len(meta.Protocols) > 0 {
			p = connProtoPortFor(kind, 0)
		} else {
			p = defaultPort(kind)
		}
		if p > 0 {
			a.connForm.Port = strconv.Itoa(p)
		} else {
			a.connForm.Port = ""
		}
	}
	a.connForm.Err = ""
	a.connForm.URLErr = ""
	a.resetConnTest()
}

func (a *root) deleteModal() {
	name := ""
	for _, p := range a.store.List() {
		if p.ID == a.connForm.Deleting {
			name = p.Name
		}
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.connForm.DeleteOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.connForm.DeleteOpen, func() {
		ui.Text(locales.ConnDeleteTitle(name)).Style(s.FontWeight(s.Bold))
		ui.Text(locales.ConnDeleteHint()).Style(s.TextColor(s.Palette.TextMuted))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m := a.consoleMgr(); m != nil {
			if n := len(m.ConsolesOf(a.connForm.Deleting)); n > 0 {
				ui.Text(locales.ConnDeleteConsoles(n)).
					Style(s.TextColor(s.Palette.Danger))
			}
		}
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.connForm.DeleteOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.connForm.DeleteOpen = false
			})
			// TODO(mygo 1.0): this handler changes a.connForm.Deleting, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.ConnDeleteButton()).OnClick(func() {
				a.removeConn(a.connForm.Deleting)
				a.connForm.Deleting, a.connForm.DeleteOpen = "", false
			})
		})
	})
}

// applyConnURL 解析连接弹窗顶部的 JDBC/URL 并填入表单；失败只提示，
// 不改动用户已经填好的字段。成功后会清空 URL 输入（通常含密码）。
func (a *root) applyConnURL() {
	raw := strings.TrimSpace(a.connForm.URL)
	if raw == "" {
		a.connForm.URLErr = ""
		return
	}
	p, err := app.ParseConnURL(raw)
	if err != nil {
		if errors.Is(err, app.ErrConnURLUnsupported) {
			a.connForm.URLErr = locales.ConnFormURLUnsupported()
		} else {
			a.connForm.URLErr = locales.ConnFormURLInvalid()
		}
		return
	}
	a.connForm.URLErr = ""
	a.connForm.Err = ""
	a.connForm.Kind = p.Kind
	a.connForm.Host, a.connForm.User, a.connForm.Pass, a.connForm.DB = p.Host, p.User, p.Password, p.Database
	a.connForm.Path = p.Path
	a.connForm.Params = p.Params
	a.connForm.KeySep = ""
	a.connForm.TLS = p.TLS
	a.connProto = 0
	if meta := kindMeta(p.Kind); len(meta.Protocols) > 0 {
		a.connProto = connProtoIndexFor(p.Kind, p.Protocol)
	}
	a.connForm.Port = ""
	switch {
	case p.Port > 0:
		a.connForm.Port = strconv.Itoa(p.Port)
	case len(kindMeta(p.Kind).Protocols) > 0:
		a.connForm.Port = strconv.Itoa(connProtoPortFor(p.Kind, a.connProto))
	case p.Kind != "sqlite":
		if port := defaultPort(p.Kind); port > 0 {
			a.connForm.Port = strconv.Itoa(port)
		}
	}
	if p.Kind == "sqlite" {
		a.connForm.Host, a.connForm.User, a.connForm.Pass, a.connForm.DB = "", "", "", ""
		a.connForm.Params = ""
	}
	if strings.TrimSpace(a.connForm.Name) == "" && p.Name != "" {
		a.connForm.Name = p.Name
	}
	a.connForm.ShowPass = false
	a.resetConnTest()
	a.connForm.URL = ""
}

// connFormProfile 把表单当前内容读成一份连接档案（只读，不落盘）：保存、测试连接
// 和复制连接信息都用它，免得三处各读一遍表单。
func (a *root) connFormProfile() (app.ConnProfile, error) {
	p := app.ConnProfile{ID: a.connForm.ID, Name: a.connForm.Name, Kind: a.connForm.Kind, Path: a.connForm.Path, FolderID: a.connForm.Folder}
	sec := 0
	if t := strings.TrimSpace(a.connForm.Timeout); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil {
			return p, errQueryTimeout()
		}
		if n < 0 || n > 86400 {
			return p, errors.New(locales.ConnTimeoutRange())
		}
		sec = n
	}
	p.QueryTimeout = sec
	p.GuardBlock = a.connForm.Guard
	p.AIContextStrict = a.connForm.AIStrict
	p.Tags = a.connTagFormList()
	if a.connForm.Kind == "sqlite" {
		return p, nil
	}
	portText := a.connForm.Port
	if portText == "" {
		portText = strconv.Itoa(defaultPort(a.connForm.Kind))
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return p, errPort()
	}
	p.Host = a.connForm.Host
	p.Port = port
	p.User = a.connForm.User
	p.Password = a.connForm.Pass
	p.Database = a.connForm.DB
	if kindMeta(a.connForm.Kind).NoDatabase {
		p.Database = ""
	}
	p.Params = strings.TrimSpace(a.connForm.Params)
	if a.connForm.Kind == "redis" {
		p.KeySep = strings.TrimSpace(a.connForm.KeySep)
	}
	p.TLS = a.connForm.TLS
	p.TLSCA = strings.TrimSpace(a.connForm.TLSCA)
	p.TLSInsecure = a.connForm.TLSInsecure
	if meta := kindMeta(a.connForm.Kind); len(meta.Protocols) > 0 {
		p.Protocol = connProtoNameFor(a.connForm.Kind, a.connProto)
		if a.connForm.Kind == "clickhouse" && p.Protocol == "https" {
			p.TLS = true
		}
		if meta.DatabaseIndex && strings.EqualFold(p.Protocol, "cluster") {
			p.Database = ""
		}
	}
	return p, nil
}

// connProtoNameFor 把协议下拉的下标换成档案里的协议名。
func connProtoNameFor(kind string, idx int) string {
	meta := kindMeta(kind)
	if idx >= 0 && idx < len(meta.Protocols) {
		return meta.Protocols[idx]
	}
	return meta.DefaultProtocol
}

// connProtoIndexFor 是 connProtoNameFor 的反向：编辑连接时把档案读回下拉。
func connProtoIndexFor(kind, name string) int {
	meta := kindMeta(kind)
	name = strings.ToLower(name)
	for i, p := range meta.Protocols {
		if strings.ToLower(p) == name {
			return i
		}
	}
	return 0
}

// connProtoIndex 保留给 ClickHouse 旧调用点（测试与默认协议回填）。
func connProtoIndex(name string) int {
	return connProtoIndexFor("clickhouse", name)
}

// connProtoPortFor 返回某数据源某协议的默认端口；没有协议映射时退回默认端口。
func connProtoPortFor(kind string, idx int) int {
	meta := kindMeta(kind)
	if idx >= 0 && idx < len(meta.Protocols) {
		if p, ok := meta.ProtocolPorts[meta.Protocols[idx]]; ok {
			return p
		}
	}
	return meta.DefaultPort
}

// clickhouseProtoPort 保留给 ClickHouse 旧调用点。
func clickhouseProtoPort(idx int) int {
	return connProtoPortFor("clickhouse", idx)
}

// protocolLabels 把协议名转成下拉标签；HTTP/HTTPS 保持大写。
func protocolLabels(protocols []string) []string {
	out := make([]string, len(protocols))
	for i, p := range protocols {
		out[i] = protocolLabel(p)
	}
	return out
}

func protocolLabel(p string) string {
	switch strings.ToLower(p) {
	case "http", "https":
		return strings.ToUpper(p)
	case "":
		return p
	}
	return strings.ToUpper(p[:1]) + p[1:]
}

// applyConnProto 换协议后把端口跟着换成该协议的默认端口；用户自己填的端口不动。
func (a *root) applyConnProto() {
	kind := a.connForm.Kind
	meta := kindMeta(kind)
	if len(meta.Protocols) == 0 {
		return
	}
	port := strings.TrimSpace(a.connForm.Port)
	old := false
	ports := []int{meta.DefaultPort}
	for _, p := range meta.ProtocolPorts {
		ports = append(ports, p)
	}
	for _, p := range ports {
		if port == "" || port == strconv.Itoa(p) {
			old = true
			break
		}
	}
	if old {
		a.connForm.Port = strconv.Itoa(connProtoPortFor(kind, a.connProto))
	}
	a.connForm.Err = ""
	a.resetConnTest()
}

// paramsPlaceholder 返回各数据源常用的连接参数示例。
func paramsPlaceholder(kind string) string {
	switch engine.Family(kind) {
	case "mysql":
		return locales.ParamsMySQL()
	case "postgres":
		return locales.ParamsPostgres()
	}
	switch kind {
	case "clickhouse":
		return locales.ParamsClickHouse()
	case "rqlite":
		return locales.ParamsRqlite()
	case "redis":
		return locales.ParamsRedis()
	}
	return locales.ParamsDefault()
}

func (a *root) saveConnForm() {
	if a.store == nil {
		a.connForm.Err = locales.ConnStoreUnavailable()
		return
	}
	p, err := a.connFormProfile()
	if err != nil {
		a.connForm.Err = err.Error()
		return
	}
	var added app.ConnProfile
	if a.connForm.ID == "" {
		added, err = a.store.AddProfile(p)
	} else {
		old, had := a.store.Get(a.connForm.ID)
		err = a.store.Update(p)
		if err == nil && had && old.KeySep != p.KeySep {
			a.forgetKeyspace(p.ID)
		}
		if err == nil && had && app.MetaFingerprint(old) != app.MetaFingerprint(p) {
			// 目标库变了：关掉旧会话，旧元数据缓存与内存树都不再适用。
			a.closeMonitorsOf(p.ID)
			a.closeSession(p.ID, "connection changed")
			if a.session.Catalog != nil {
				a.session.Catalog.invalidate(p.ID)
			}
			if a.session.Err != nil {
				delete(a.session.Err, p.ID)
			}
			a.forgetConnMeta(p.ID)
		}
	}
	if err != nil {
		a.connForm.Err = err.Error()
		return
	}
	a.connForm.Open = false
	a.resetConnTest()
	if added.ID != "" {
		a.connectAsync(added, nil)
		a.openDefaultConsole(added.ID)
	}
}

// openDefaultConsole 给刚新建的数据源建一个控制台并激活，省去用户手动新建；
// 该数据源已有控制台时不再重复创建。复制/导入走各自的落盘路径，不经过这里。
func (a *root) openDefaultConsole(connID string) {
	m := a.consoleMgr()
	if m == nil || len(m.ConsolesOf(connID)) > 0 {
		return
	}
	rec, err := m.Create(connID, "")
	if err != nil {
		a.reportBackgroundError(locales.ConsoleCreateFailed(err.Error()))
		return
	}
	a.deferActivateConsole(rec.ID, "")
}

func (a *root) browsePath() {
	if a.headless() {
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win,
			Title:  locales.ChooseSQLiteDatabase(),
			Filters: []mygo.FileFilter{
				{Name: "SQLite", Extensions: []string{"db", "sqlite", "sqlite3"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.safeUpdate(win, func() { a.connForm.Path = paths[0] })
	}()
}

// defaultPort 返回各数据源的默认端口。
func defaultPort(kind string) int {
	return kindMeta(kind).DefaultPort
}

// openNewConnForm 重置新建连接表单；folderID 为空表示根级。
func (a *root) openNewConnForm(folderID string) {
	a.connForm.Open, a.connForm.ID, a.connForm.Name, a.connForm.Path, a.connForm.Err = true, "", "", "", ""
	a.connForm.URL, a.connForm.URLErr = "", ""
	a.connForm.Kind, a.connForm.Host, a.connForm.Port = "sqlite", "", ""
	a.connForm.User, a.connForm.Pass, a.connForm.DB = "", "", ""
	a.connForm.ShowPass = false
	a.connForm.Params, a.connForm.Timeout, a.connProto = "", "", 0
	a.connForm.TLSOpen = false
	a.connForm.TLS, a.connForm.TLSCA, a.connForm.TLSInsecure = false, "", false
	a.connForm.Guard = false
	a.connForm.AIStrict = false
	a.connForm.Folder = folderID
	a.resetConnTagForm()
	a.resetConnTest()
}

// openFolderModal 打开文件夹弹窗；new 用 target 作父文件夹，rename/delete 用 target 作文件夹 ID。
func (a *root) openFolderModal(kind, target, text string) {
	a.modal.FolderKind, a.modal.FolderTarget, a.modal.FolderText, a.modal.FolderErr = kind, target, text, ""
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
	open := true
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&open, func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch a.modal.FolderKind {
		case "new":
			title := locales.FolderModalNew()
			if a.modal.FolderTarget != "" {
				title = locales.FolderModalNewSub()
			}
			ui.Text(title).Style(s.FontWeight(s.Bold))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.modal.FolderText in a *ui.Signal and pass it
			ui.TextInput(ptrSignal(&a.modal.FolderText)).Placeholder(locales.FolderNamePlaceholder()).
				OnTextKey(func(k ui.TextKey) bool { return a.folderModalEnter(k) }).AutoFocus()

		case "rename":
			ui.Text(locales.FolderRename()).Style(s.FontWeight(s.Bold))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.modal.FolderText in a *ui.Signal and pass it
			ui.TextInput(ptrSignal(&a.modal.FolderText)).Placeholder(locales.FolderNamePlaceholder()).
				OnTextKey(func(k ui.TextKey) bool { return a.folderModalEnter(k) }).AutoFocus()

		case "delete":
			conns, folders := a.folderContentCounts(a.modal.FolderTarget)
			ui.Text(locales.FolderDeleteTitle(a.modal.FolderText)).Style(s.FontWeight(s.Bold))
			ui.Text(locales.FolderDeleteHint(conns, folders)).
				Style(s.TextColor(s.Palette.TextMuted))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.modal.FolderErr != "" {
			ui.Text(a.modal.FolderErr).Style(s.TextColor(s.Palette.Danger))
		}
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.modal.FolderKind, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.modal.FolderKind = ""
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.modal.FolderKind == "delete" {
				btn := ui.Button(locales.ConnDeleteButton()).Style(s.TextColor(s.Palette.Danger))
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
				if legacyClicked(btn) {
					if err := a.store.DeleteFolder(a.modal.FolderTarget); err != nil {
						a.modal.FolderErr = locales.ModalDeleteFailed(err.Error())
						return
					}
					delete(a.tree.FolderCollapsed, a.modal.FolderTarget)
					app.LogInfo("conn", "folder deleted", "id", a.modal.FolderTarget)
					a.modal.FolderKind = ""
				}
				return
			}
			ui.PrimaryButton(locales.CommonSave()).OnClick(func() {
				a.saveFolderModal()
			})
		})
	})
	if !open {
		a.modal.FolderKind = ""
	}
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
}

// folderChoice 是连接弹窗「位置」下拉的一项：ID + 全路径标签。
type folderChoice struct{ id, label string }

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
	t := c.Theme()
	// TODO(mygo 1.0): ui.SelectBase takes a signal in 1.0, not a pointer: keep a.connForm.Folder in a *ui.Signal and pass it
	sel := ui.SelectBase(ptrSignal(&a.connForm.Folder))
	// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	sel.Trigger.Label(locales.ConnFormLocation()).Style(s.Gap(6), s.Padding(6, 10),
		s.Radius(t.Space(2)), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
		Children(func() {
			ui.Text(a.folderLabel(a.connForm.Folder)).Style(s.SingleLine(true))
			ui.Icon(iconChevronDown).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		})
	sel.Popup(func(panel ui.Element) {
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		panel.Style(s.Padding(4)).Style(s.Radius(t.Space(1))).Style(s.Background(s.Palette.Background)).Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Width(260))
		item := func(id, label string) {
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			it := sel.Item(id).Style(s.Padding(6, 10)).Style(s.Radius(t.Space(0.5)))
			if legacyHighlighted(it) {
				it.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
			}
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
