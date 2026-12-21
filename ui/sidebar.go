package ui

import (
	"sort"
	"strconv"
	"strings"
	"time"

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
		ui.DynamicOn(func() int { return a.session.ConnVersion.Get() }, func(int) {
			ui.Toolbar(func() {
				if a.tree.Selecting {
					a.selectionToolbar()
					return
				}
				if appIconBitmap != nil {
					icon := ui.Image(appIconBitmap).Fit(ui.Contain).Style(s.Width(20), s.Height(20), s.NoShrink(true))
					icon.Label(app.DisplayName).Tooltip(app.DisplayName)
				}
				// 侧栏顶部这排图标按钮左右收窄（工具条默认左右各 10），
				// 让图标本身更贴近按钮边缘。
				padX := themeOf(c).Space(1)
				iconButton(iconPlug, locales.SidebarNewConn(), s.Transparent).Style(s.PaddingX(padX)).OnClick(func() {
					a.openNewConnForm("")
				})
				iconButton(iconFolderPlus, locales.SidebarNewFolder(), s.Transparent).Style(s.PaddingX(padX)).OnClick(func() {
					a.openFolderModal("new", "", "")
				})
				iconButton(iconRefresh, locales.SidebarReloadTree(), s.Transparent).Style(s.PaddingX(padX)).OnClick(func() {
					a.reloadTree()
				})
				ui.Spacer()
				if a.store != nil && len(a.store.List()) > 0 {
					iconButtonPlain(iconListChecks, locales.SidebarBatchSelect(), s.Transparent).OnClick(func() {
						a.enterSelectionMode()
					})
				}
				iconButtonPlain(iconSidebar, locales.SidebarHide(), s.Transparent).OnClick(func() {
					a.sidebarHidden = true
					a.bumpLayout()
				})
			}).Style(s.Padding(0, 4)).Label(locales.SidebarDatasourceActions()).DragWindow()
		})
		if a.store == nil {
			ui.Text(locales.SidebarStartHint()).Style(s.TextColor(s.Palette.TextMuted))
			a.connModal()
			a.folderModal()
			return
		}
		// 侧栏整体不再留内边距；搜索行单独保留 4px 顶距，和控制台标签行垂直居中。
		ui.Row().Style(s.Height(a.tabRowHeight()), s.Gap(4), s.Align(s.Center), s.Margin(4, 0, 0, 0)).Children(func() {
			search := ui.TextInput(a.tree.ObjSearch).Placeholder(locales.SidebarSearchPlaceholder()).Label(locales.SidebarSearchObjects()).Style(s.Padding(themeOf(c).Space(1), themeOf(c).Space(2.5)), s.Width(s.Fill), s.Height(s.Fill))
			search.OnChange(func() {
				a.connChanged()
				a.ensureSearchObjects()
			})
			if a.tree.ObjSearch.Peek() != "" {
				iconButtonPlain(iconClose, locales.SidebarClearSearch(), s.Transparent).OnClick(func() {
					a.tree.ObjSearch.Set("")
				})
			}
		})
		if a.objSearchActive() {
			ui.Text(locales.SidebarSearchLoadedOnly()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		}
		if w := a.store.Warning(); w != "" {
			ui.Text(w).Style(s.TextColor(s.Palette.Danger))
		}
		if len(a.store.List()) == 0 && len(a.store.Folders()) == 0 {
			ui.Text(locales.SidebarStartHint()).Style(s.TextColor(s.Palette.TextMuted))
		}
		ui.ScrollView().TrackScroll(a.treeScroll).Style(s.Grow(1)).ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: sidebarScrollbarWidth, ThumbWidth: sidebarScrollbarWidth}).Children(func() {
			// 可见行模型由 NewMemoFunc 计算：数据/展开/搜索/连接状态变化才重建，
			// 块内滚动仍只由 treeWindowKey 平移已有行。
			rowsKey := ui.NewMemoFunc(a.treeRowsKey, func(x, y string) bool { return x == y })
			ui.DynamicOn(a.treeWindowKey, func(w treeWindowState) {
				a.treeWindow = w
				ui.DynamicOn(rowsKey.Get, func(string) {
					a.connTree("state")
				})
			})
		})
	})
	ui.Dynamic(func() {
		a.session.ConnVersion.Get()
		a.overlayVersion.Get()
		a.connModal()
		a.folderModal()
		a.batchDeleteModal()
	})
}

// connTreeIndex 是一帧内的连接树索引：父级 → 子项、ID → 记录。
// 数据量是几十个量级，每帧重建足够快，也避免缓存失效。
type connTreeIndex struct {
	foldersByParent map[string][]app.ConnFolder
	connsByFolder   map[string][]app.ConnProfile
	folders         map[string]app.ConnFolder
	conns           map[string]app.ConnProfile
}

// treeRowsKey 是树可见行模型的键：数据版本 + 展开集合 + 搜索词 +
// 连接/会话状态 + 控制台列表/打开状态（TreeVersion，只在树相关模型变化时
// 递增，普通标签切换不重建整棵树）。视图用它建 NewMemoFunc，只有这些
// 输入变化时才重建；块内滚动仍由 treeWindowKey 处理。
func (a *root) treeRowsKey() string {
	var b strings.Builder
	b.WriteString(strconv.FormatUint(a.tree.rev(), 10))
	b.WriteByte('|')
	if a.session.ConnVersion != nil {
		b.WriteString(strconv.Itoa(a.session.ConnVersion.Get()))
	}
	b.WriteByte('|')
	if a.tabs.TreeVersion != nil {
		b.WriteString(strconv.Itoa(a.tabs.TreeVersion.Get()))
	}
	b.WriteByte('|')
	b.WriteString(a.tree.ObjSearch.Get())
	b.WriteByte('|')
	for _, set := range []*ui.Set[string]{a.tree.Expanded, a.tree.Closed, a.tree.ConnExpanded} {
		if set == nil {
			continue
		}
		keys := set.Keys()
		sort.Strings(keys)
		b.WriteString(strings.Join(keys, "\x00"))
		b.WriteByte('\x01')
	}
	return b.String()
}

// treeConsoleKey 汇总对象树行里依赖标签模型的部分：各数据源的控制台
// 列表与名称、当前工作区的成员（决定控制台「已打开」状态）、资源标签是否打开。
// 该键不变时 tabsChanged 不重建树；只切临时标签/视图标签时树节点保持。
func (a *root) treeConsoleKey() string {
	var b strings.Builder
	if a.store != nil {
		for _, p := range a.store.List() {
			for _, rec := range a.store.ListConsoles(p.ID) {
				b.WriteString(p.ID)
				b.WriteByte('\x00')
				b.WriteString(rec.ID)
				b.WriteByte('\x00')
				b.WriteString(rec.Name)
				b.WriteByte('\n')
			}
		}
	}
	if m := a.consoleMgr(); m != nil {
		if ws, ok := m.ActiveWorkspace(); ok {
			b.WriteString("ws\x00")
			b.WriteString(ws.ID)
			for _, id := range ws.Members {
				b.WriteByte('\x00')
				b.WriteString(id)
			}
			b.WriteByte('\n')
		} else {
			b.WriteString("ws\x00none\n")
		}
	}
	for _, id := range a.tabs.TempOrder {
		if strings.HasPrefix(id, "rs|") {
			b.WriteString(id)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (a *root) syncTreeConsoleVersion() {
	if a.tabs.TreeVersion == nil {
		return
	}
	key := a.treeConsoleKey()
	if key == a.tabs.TreeKey {
		return
	}
	a.tabs.TreeKey = key
	a.tabs.TreeVersion.Update(func(n int) int { return n + 1 })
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

// connTree 渲染整棵数据源树；行窗口已由 treeWindowKey 建立。
// cause 只用于调试日志：window = 滚动跨块，state = 数据/展开状态变化。
func (a *root) connTree(cause string) {
	if a.store == nil {
		return
	}
	start := time.Now()
	a.treeProbe = treeProbeState{on: app.DebugEnabled()}
	idx := a.treeIndex()
	if a.treeProbe.on {
		a.treeProbe.index = time.Since(start)
	}
	a.treeWindow.next = 0
	a.connBranch("", 0, idx)
	if a.treeProbe.on {
		a.treeProbe.on = false
		a.recordTreeBuild(time.Since(start), cause)
	}
}

// treeWindowKey 返回本帧要构建的行窗口，并把首行量化到 treeWindowBlock 行
// 的整数倍，窗口行数按视口高度固定：块内滚动时窗口键不变，树不重建
// （节点不重新分配），视口由 ScrollView 平移已构建的行。
func (a *root) treeWindowKey() treeWindowState {
	c := ui.Current()
	rowH := treeRowHeight()
	h := c.Size().Get().Height
	w := treeWindowState{on: h > 0 && rowH > 0}
	if !w.on {
		return w
	}
	y := a.treeScroll.Y()
	w.first = max(0, int(y/rowH)-treeWindowOver)
	w.first = w.first / treeWindowBlock * treeWindowBlock
	// 视口行数 + 上下 overscan + 一块余量：first 每跨一块才变一次，
	// last 随之整体平移，保证块内滚动时视口始终落在已构建行内。
	w.last = w.first + int(h/rowH) + 1 + 2*treeWindowOver + treeWindowBlock
	return w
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
func (a *root) objSearchActive() bool { return a.searchNeedle() != "" }

// searchNeedle 返回归一化后的搜索词；只有原始信号变化时才重新去空白/小写，
// 避免每个对象都重复 TrimSpace + ToLower。
func (a *root) searchNeedle() string {
	raw := a.tree.ObjSearch.Peek()
	if raw != a.tree.searchRaw {
		a.tree.searchRaw = raw
		a.tree.searchNeedle = strings.ToLower(strings.TrimSpace(raw))
		if a.tree.searchNeedle == "" {
			a.tree.search = treeSearchIndex{}
		}
	}
	return a.tree.searchNeedle
}

// nameMatches 报告 name 是否包含已归一化的搜索词 q（大小写不敏感）。
func nameMatches(name, q string) bool {
	return strings.Contains(strings.ToLower(name), q)
}

// objMatch 报告名字是否命中当前搜索词（大小写不敏感）。
func (a *root) objMatch(name string) bool {
	q := a.searchNeedle()
	return q != "" && nameMatches(name, q)
}

// searchMatches 返回当前搜索词在当前数据版本上的匹配缓存；没有搜索词时为 nil。
// 索引只建一次：对象按 base/kind 过滤，连接命中状态同时记下，后续连接判定、
// 分组计数和叶子过滤都复用这份结果。
func (a *root) searchMatches() *treeSearchIndex {
	q := a.searchNeedle()
	if q == "" {
		return nil
	}
	var rev uint64
	if a.tree.Rev != nil {
		rev = a.tree.Rev.Peek()
	}
	idx := &a.tree.search
	if idx.Query == q && idx.Rev == rev && idx.Objects != nil {
		return idx
	}
	*idx = treeSearchIndex{
		Query:   q,
		Rev:     rev,
		Objects: map[string]map[engine.ObjectKind][]engine.DBObject{},
		Conns:   map[string]bool{},
	}
	for base, kinds := range a.tree.data() {
		for kind, objs := range kinds {
			var kept []engine.DBObject
			for _, o := range objs {
				if nameMatches(o.Name, q) {
					kept = append(kept, o)
				}
			}
			if len(kept) == 0 {
				continue
			}
			byKind := idx.Objects[base]
			if byKind == nil {
				byKind = map[engine.ObjectKind][]engine.DBObject{}
				idx.Objects[base] = byKind
			}
			byKind[kind] = kept
			connID, _, _ := strings.Cut(base, "|")
			idx.Conns[connID] = true
		}
	}
	return idx
}

// searchObjects 返回某 base 下某类型命中搜索词的对象；无搜索词时为空。
func (a *root) searchObjects(base string, kind engine.ObjectKind) []engine.DBObject {
	idx := a.searchMatches()
	if idx == nil {
		return nil
	}
	return idx.Objects[base][kind]
}

// searchBaseHasMatch 报告某 base（schema/库）下是否有命中搜索词的对象。
func (a *root) searchBaseHasMatch(base string) bool {
	idx := a.searchMatches()
	return idx != nil && idx.Objects[base] != nil
}

// connObjectMatches 报告连接已加载的对象里是否有命中搜索词的对象。
func (a *root) connObjectMatches(connID string) bool {
	idx := a.searchMatches()
	return idx != nil && idx.Conns[connID]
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
	if a.searchBaseHasMatch(objectTreeKey(connID, schema)) {
		return true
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

// treeWindowState 是本帧数据源树的行窗口：滚动时只构建视口内的行，
// 其余行用等高占位撑住滚动范围。first/last 由 treeWindowKey 量化到块，
// 块内滚动不改变窗口，也就不重建树。
type treeWindowState struct {
	next  int  // 已排到的行号
	first int  // 视口首行（含 overscan，已按块向下取整）
	last  int  // 视口末行（含 overscan，已按块向上取整）
	on    bool // treeWindowKey 是否建立了窗口
}

const (
	treeRowSpan       = 6   // 树行高度 = 主题间距 × 6（默认 24 DIP）
	treeWindowMinRows = 200 // 小列表直接全建，窗口化不值得
	treeWindowOver    = 8   // 视口上下各多建几行，滚动时不留白
	treeWindowBlock   = 24  // 行窗口按块对齐：块内滚动不重建树
)

// treeDrag 是侧栏拖拽的值：kind 区分数据源和文件夹。
type treeDrag struct{ kind, id string }

const (
	treeDragConn   = "conn"
	treeDragFolder = "folder"
)

type dropSpot uint8

const (
	dropNone dropSpot = iota
	dropBefore
	dropAfter
	dropInto
)

func (a *root) folderRow(f app.ConnFolder, depth int, idx *connTreeIndex) {
	collapsed := a.tree.FolderCollapsed[f.ID] && !a.objSearchActive()
	selecting := a.tree.Selecting
	row := a.treeRowBase(locales.FolderRow(f.Name)).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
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
		if selecting {
			// 三态框只画方框；点框和点行都作用于整个后代连接集合。
			state := ui.NewSignal(a.folderCheckState(idx, f.ID))
			bindChange(state, func(v ui.CheckState) {
				a.setFolderSelected(idx, f.ID, v == ui.CheckOn)
				a.connChanged()
			})
			ui.CheckboxStateBase(state).Label(locales.FolderSelectAll(f.Name)).Style(s.NoShrink(true))
		} else {
			folderIcon := iconFolder
			if !collapsed {
				folderIcon = iconFolderOpen
			}
			ui.Icon(folderIcon).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		}
		ui.Text(f.Name).Style(s.SingleLine(true))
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
	a.connChanged()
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
	expanded := a.tree.connExpanded(p.ID) || a.objSearchActive()
	row := a.treeRowBase(locales.ConnRow(p.Name)).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	row.Children(func() {
		if selecting {
			on := ui.NewSignal(a.connSelected(p.ID))
			bindChange(on, func(v bool) {
				a.setConnSelected(p.ID, v)
				a.connChanged()
			})
			ui.Checkbox(on, "").Label(locales.ConnSelect(p.Name)).Style(s.NoShrink(true))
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
		if icon := connKindIcon(p.Kind); icon != nil {
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(connKindColor(p.Kind)))
		}
		name := ui.Text(p.Name).Style(s.SingleLine(true))
		if live {
			name.Style(s.FontWeight(s.Bold))
		}
		ui.Spacer()
		a.connDot(p.ID)
		// 滚动条贴右边框（6 DIP），这里只留 1 DIP 间隙，状态点不再被压住。
		ui.Box().Style(s.Width(themeOf(c).Space(0.75)))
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
		if meta, ok := engine.Meta(p.Kind); ok && meta.ResourceExport {
			menu.Item(locales.ConnMenuResourceExport()).Disabled(a.resourceExport.Busy).OnClick(func() {
				a.openResourceExport(p)
			})
			menu.Separator()
		}
		menu.Item(locales.ConnRefreshMeta()).OnClick(func() {
			a.refreshConnMeta(p.ID)
			a.connChanged()
		})
		menu.Item(locales.ConnEdit()).OnClick(func() {
			a.openConnEdit(p)
		})
		menu.Separator()
		menu.Item(locales.ConnMenuDuplicate()).OnClick(func() {
			a.duplicateConn(p)
		})
		menu.Item(locales.ConnMenuDelete()).Danger().OnClick(func() {
			a.connForm.Deleting = p.ID
			a.setDialogFlag(&a.connForm.DeleteOpen, true)
			a.connChanged()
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
	if expanded {
		meta := kindMeta(p.Kind)
		ui.Column().Style(s.PaddingStart(float32((depth + 1) * folderIndent))).Children(func() {
			if meta.Caps.Has(engine.CapResources) {
				if meta.Console != engine.SyntaxNone {
					a.consoleSection(p)
				}
				a.resourceSection(p)
				return
			}
			a.consoleSection(p)
			a.objectGroups(p, 0)
		})
	}
}

// fillConnForm 用档案覆盖弹窗的连接字段（不动 ID、文件夹、打开状态与测试状态）。
// 编辑已有连接和「导入」分享配置都走这里。
func (a *root) fillConnForm(p app.ConnProfile) {
	a.connForm.Name.Set(p.Name)
	a.connForm.Path.Set(p.Path)
	a.connForm.Err = ""
	a.connForm.Kind = p.Kind
	a.connForm.Host.Set(p.Host)
	a.connForm.User.Set(p.User)
	a.connForm.Pass.Set(p.Password)
	a.connForm.DB.Set(p.Database)
	a.connForm.ShowPass = false
	a.connForm.Port.Set("")
	if p.Port > 0 {
		a.connForm.Port.Set(strconv.Itoa(p.Port))
	}
	a.connForm.Params.Set(p.Params)
	a.connForm.KeySep.Set(p.KeySep)
	a.connForm.TLSOpen = false
	a.connForm.TLS.Set(p.TLS)
	a.connForm.TLSCA.Set(p.TLSCA)
	a.connForm.TLSInsecure.Set(p.TLSInsecure)
	a.connForm.Timeout.Set("")
	if p.QueryTimeout > 0 {
		a.connForm.Timeout.Set(strconv.Itoa(p.QueryTimeout))
	}
	a.connForm.Guard.Set(p.GuardBlock)
	a.connForm.AIStrict.Set(p.AIContextStrict)
	a.connForm.MaskColumns.Set(strings.Join(p.AIMaskColumns, ", "))
	a.connProto = connProtoIndexFor(p.Kind, p.Protocol)
	a.initConnFields(p.Kind, p.Options, p.Secrets)
	a.setConnTagForm(p.Tags)
	// 插件字段用重建后的信号渲染，必须 bump 才会重建控件；否则只看到 Name 等旧信号。
	a.bumpConnForm()
}

// openConnEdit 用已有档案填好编辑弹窗，并清掉上次测试连接的状态。
func (a *root) openConnEdit(p app.ConnProfile) {
	a.connForm.Open, a.connForm.ID = true, p.ID
	a.connForm.URL, a.connForm.URLErr = "", ""
	a.fillConnForm(p)
	a.connForm.Folder.Set(p.FolderID)
	a.resetConnTest()
	a.connForm.OpenSig.Set(true)
	a.bumpConnForm()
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
	// 整份复制：密码等字段手动列举容易漏（KeySep/GuardBlock 就漏过），
	// 内存里明文可用，落盘时 Add 会照常加密。只重置身份与使用时间。
	cloned := p
	cloned.ID = ""
	cloned.Name = name
	cloned.LastUsedAt = 0
	cloned.Secrets = nil
	if err := a.store.Add(cloned); err != nil {
		a.toastError(locales.ConnDupFailed(err.Error()))
		return
	}
	a.connChanged()
	app.LogInfo("conn", "duplicate", "from", p.Name, "to", name, "folder", p.FolderID)
}

// consoleSection 是数据源下的控制台汇总：展开后列出该数据源的全部控制台（打开与否两种状态）。
func (a *root) consoleSection(p app.ConnProfile) {
	if kindMeta(p.Kind).Console == engine.SyntaxNone {
		return
	}
	m := a.consoleMgr()
	if m == nil {
		return
	}
	recs := m.ConsolesOf(p.ID)
	key := p.ID + "|consoles"
	open := a.groupOpen(key, true)
	a.treeGroupRow(key, locales.ConsoleSection(), true, 0, iconTerminal, s.Palette.TextMuted, func() {
		if !open && len(recs) > 0 {
			ui.Text(strconv.Itoa(len(recs))).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
		}
		add := iconButtonPlain(iconPlus, locales.ConsoleNew(), s.Transparent)
		add.OnClick(func() {
			rec, err := m.Create(p.ID, "")
			if err != nil {
				a.reportBackgroundError(locales.ConsoleCreateFailed(err.Error()))
				return
			}
			a.deferActivateConsole(rec.ID, "")
		})
	}, nil)
	if !open {
		return
	}
	for _, rec := range recs {
		a.consoleRow(rec, m.IsOpen(rec.ID), 1)
	}
}

// resourceSection 是资源类插件的资源浏览入口：点击打开/激活该数据源的资源标签。
// 控制台插件（如 ES）把它放在「控制台」分组旁，替代普通数据源的对象树分组。
func (a *root) resourceSection(p app.ConnProfile) {
	open := a.resourceByID(resourceTabID(p.ID)) != nil
	row := a.treeRowBase(locales.ResourceSection()).Style(s.PaddingStart(4))
	row.Children(func() {
		dot := ui.Text("●")
		if open {
			dot.Style(s.TextColor(s.Palette.Success))
		} else {
			dot.Style(s.TextColor(s.Palette.TextMuted))
		}
		ui.Icon(iconTable).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		name := ui.Text(locales.ResourceSection()).Style(s.SingleLine(true))
		if open {
			name.Style(s.FontWeight(s.Bold))
		} else {
			name.Style(s.TextColor(s.Palette.TextMuted))
		}
		ui.Spacer()
	})
	row.OnClick(func() {
		a.openResourceTab(p)
	})
}

// consoleRow 渲染一个控制台：已打开加粗，点击打开或激活，右键关闭/重命名/删除。
func (a *root) consoleRow(rec app.ConsoleRecord, isOpen bool, depth int) {
	row := a.treeRowBase(locales.ConsoleRow(rec.Name)).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	row.Children(func() {
		dot := ui.Text("●")
		if isOpen {
			dot.Style(s.TextColor(s.Palette.Success))
		} else {
			dot.Style(s.TextColor(s.Palette.TextMuted))
		}
		name := ui.Text(rec.Name).Style(s.SingleLine(true))
		if isOpen {
			name.Style(s.FontWeight(s.Bold))
		} else {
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
	connFormHeight = 760
)

// connKindDefaults 是未链接驱动（如纯 ui 测试）时的元数据兜底；
// 生产构建始终用 engine.DriverMetas()。
var connKindDefaults = []engine.DriverMeta{
	{Kind: "sqlite", Order: 10, Label: "SQLite", LocalFile: true, NoSchema: true},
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
	{Kind: "rqlite", Order: 15, Label: "rqlite", DefaultPort: 4001, NoDatabase: true, NoSchema: true},
	{Kind: "redis", Order: 50, Label: "Redis", DefaultPort: 6379,
		DefaultProtocol: "standalone", Protocols: []string{"standalone", "cluster", "sentinel"},
		ProtocolPorts: map[string]int{"standalone": 6379, "cluster": 6379, "sentinel": 26379},
		Console:       engine.SyntaxCommands, DatabaseIndex: true},
}

// openDefaultConsole 给刚新建的数据源建一个控制台并激活，省去用户手动新建；
// 该数据源已有控制台时不再重复创建。复制/导入走各自的落盘路径，不经过这里。
func (a *root) openDefaultConsole(connID string) {
	m := a.consoleMgr()
	if m == nil || len(m.ConsolesOf(connID)) > 0 {
		return
	}
	meta := kindMeta(a.connKindOf(connID))
	if meta.Console == engine.SyntaxNone {
		return
	}
	rec, err := m.Create(connID, "")
	if err != nil {
		a.reportBackgroundError(locales.ConsoleCreateFailed(err.Error()))
		return
	}
	a.deferActivateConsole(rec.ID, "")
}

// folderChoice 是连接弹窗「位置」下拉的一项：ID + 全路径标签。
type folderChoice struct{ id, label string }
