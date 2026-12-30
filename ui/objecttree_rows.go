package ui

import (
	"fmt"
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

func (a *root) objectGroups(p app.ConnProfile, depth int) {
	base := objectTreeKey(p.ID, "")
	if a.tree.MetaCacheLoading[p.ID] && !a.hasCachedTree(p.ID) {
		a.treeInfoRow(locales.TreeLoadingMeta(), depth, s.Palette.TextMuted)
		return
	}
	if a.connOpeningNow(p.ID) && !a.connected(p.ID) {
		a.treeInfoRow(locales.SessionConnecting(), depth, s.Palette.TextMuted)
	}
	// 多 schema 数据源：先列 schema，再在 schema 下列对象分组；
	// 有磁盘缓存时即使还没连上也先把 schema 节点画出来。
	if lister, ok := a.schemaLister(p); ok || len(a.tree.Schemas[p.ID]) > 0 {
		a.schemaTree(p, lister, depth)
		return
	}
	a.kindGroups(p, "", depth)
	if err := a.tree.Err[base]; err != "" {
		a.treeErrorRow(err, depth, func() { a.retryTreeBase(p, "") })
		return
	}
	if err := a.tree.Err[base+"|counts"]; err != "" {
		a.treeErrorRow(err, depth, func() { a.retryTreeCounts(p, "") })
	}
}

// hasCachedTree 报告连接下是否已有可渲染的对象树（内存或磁盘缓存）。
func (a *root) hasCachedTree(connID string) bool {
	if len(a.tree.Schemas[connID]) > 0 {
		return true
	}
	for base := range a.tree.data() {
		if connBaseMatch(connID, base) {
			return true
		}
	}
	for base := range a.tree.counts() {
		if connBaseMatch(connID, base) {
			return true
		}
	}
	return false
}

// schemaLister 返回该连接当前会话的 SchemaLister（未连接/不支持时为 false）。
func (a *root) schemaLister(p app.ConnProfile) (engine.SchemaLister, bool) {
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return nil, false
	}
	lister, ok := sess.(engine.SchemaLister)
	return lister, ok
}

// schemaTree 渲染 schema 列表（懒加载）。
func (a *root) schemaTree(p app.ConnProfile, lister engine.SchemaLister, depth int) {
	if a.tree.Schemas == nil {
		a.tree.Schemas = map[string][]string{}
	}
	if _, ok := a.tree.Schemas[p.ID]; !ok {
		if err := a.tree.Err[p.ID]; err != "" {
			a.treeErrorRow(err, depth, func() { a.retryTreeBase(p, "") })
			return
		}
		if a.tree.SchemaLoading[p.ID] {
			a.treeInfoRow(locales.TreeLoadingSchemas(), depth, s.Palette.TextMuted)
		}
		return
	}
	for _, schema := range a.tree.Schemas[p.ID] {
		if a.searchFiltersObjects(p) && !a.schemaHasMatch(p.ID, schema) {
			continue
		}
		nodeKey := schemaNodeKey(p.ID, schema)
		open := a.groupOpen(nodeKey, false)
		row := a.treeGroupRow(nodeKey, schema, false, depth, iconDatabase, s.Palette.TextMuted, nil, func(bool) {
			a.ensureSchemaTree(p, schema)
		})
		row.OnClick(func() {
			a.setActiveSchema(p, schema)
		})
		sess := a.sessionFor(p.ID)
		keyspace := sess != nil && sess.Caps().Has(engine.CapKeys)
		if keyspace {
			// 提示放悬浮提示里，避免每个 DB 行下面多一行文案；mygo 的
			// Tooltip 本身有 600ms 停留延迟，扫过多行不会连带弹出。
			row.Tooltip(locales.DbOpenTabHint())
			row.OnPointer(func(ev ui.PointerEvent) {
				// 用原始输入的双击状态：第一次点击会切 schema 并重建树，
				// 第二次按下的目标节点已变，mygo 会把 Clicks 降为 1。
				if ev.Kind == ui.PointerPress && a.pointerDouble {
					a.openDBTab(p, schema)
				}
			})
		}
		if !open {
			continue
		}
		if keyspace {
			a.keyspaceStatRow(p, schema, depth+1)
			continue
		}
		base := objectTreeKey(p.ID, schema)
		a.kindGroups(p, schema, depth+1)
		if err := a.tree.Err[base]; err != "" {
			a.treeErrorRow(err, depth+1, func() { a.retryTreeBase(p, schema) })
			continue
		}
		if err := a.tree.Err[base+"|counts"]; err != "" {
			a.treeErrorRow(err, depth+1, func() { a.retryTreeCounts(p, schema) })
		}
	}
}

// indexRowChildren 渲染一条索引的详细信息：名称 + 字段 + 唯一/主键 + 类型。
func indexRowChildren(name string, ix engine.Index, loaded bool) {
	ui.Icon(iconIndex).Style(s.FontSize(13), s.TextColor(objectKindColor(engine.ObjectIndex)))
	ui.Text(name).Style(s.SingleLine(true))
	ui.Spacer()
	if !loaded {
		return
	}
	if cols := strings.Join(ix.Columns, ", "); cols != "" {
		ui.Text(cols).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	}
	if ix.Unique {
		ui.Text("UNIQUE").Style(s.FontSize(10.5), s.TextColor(s.Palette.Success))
	}
	if ix.Primary {
		ui.Text("PK").Style(s.FontSize(10.5), s.TextColor(s.Palette.Warning))
	}
	if ix.Type != "" {
		ui.Text(ix.Type).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
	}
}

// tableGroups 渲染表/视图下的字段/索引/外键/触发器四个子分组。
func (a *root) tableGroups(p app.ConnProfile, schema, base string, o engine.DBObject, depth int) {
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return
	}
	d := a.tree.detailOf(tableDetailKey(base, o))
	if d == nil {
		a.treeInfoRow(locales.ViewerLoading(), depth+1, s.Palette.TextMuted)
		return
	}
	for _, g := range a.tableGroupSpecs(p, o, sess.Caps()) {
		key := tableDetailKey(base, o) + "|" + strconv.Itoa(int(g.group))
		open := a.groupOpen(key, false)
		label := g.label()
		if d.loading {
			label += " (…)"
		} else {
			label += fmt.Sprintf(" (%d)", tableGroupCount(d, g.group))
		}
		a.treeGroupRow(key, label, false, depth, g.icon, g.color, nil, nil)
		if !open {
			continue
		}
		switch {
		case d.loading:
			a.treeInfoRow(locales.ViewerLoading(), depth+1, s.Palette.TextMuted)
		case d.errs[g.group] != "":
			a.treeErrorRow(d.errs[g.group], depth+1, func() { a.retryTableDetail(p, schema, o) })
		default:
			a.tableGroupLeaves(p, schema, o, g.group, d, depth+1)
		}
	}
}

// tableGroupLeaves 渲染子分组正文；索引/触发器双击或 Ctrl+点击打开 DDL。
func (a *root) tableGroupLeaves(p app.ConnProfile, schema string, o engine.DBObject, group tableDetailGroup, d *tableDetail, depth int) {
	pad := float32(4 + depth*folderIndent)
	ddlRow := func(row ui.Element, obj engine.DBObject, ddl bool) {
		if !ddl {
			return
		}
		row.OnClick(func() {
			if ui.Current().Modifiers()&ui.Ctrl != 0 {
				a.showDDL(p, obj)
			}
		})
		row.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerRelease && ev.Button == 0 && ev.Clicks >= 2 {
				a.showDDL(p, obj)
			}
		})
		row.ContextMenu(func(m *ui.Menu) {
			m.Item(locales.TreeViewDDL()).OnClick(func() {
				a.showDDL(p, obj)
			})
			m.Item(locales.TreeInsertName()).OnClick(func() {
				a.code.Insert(obj.Name)
			})
		})
	}
	switch group {
	case tableGroupColumns:
		for _, col := range d.cols {
			row := a.treeRowBase(col.Name).Style(s.PaddingStart(pad))
			row.Children(func() {
				ui.Icon(iconHash).Style(s.FontSize(13), s.TextColor(s.Palette.Accent))
				ui.Text(col.Name).Style(s.SingleLine(true))
				ui.Spacer()
				if col.Type != "" {
					ui.Text(col.Type).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
				if col.PrimaryKey {
					ui.Text("PK").Style(s.FontSize(10.5), s.TextColor(s.Palette.Warning))
				}
				if !col.Nullable {
					ui.Text("NOT NULL").Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
			})
			if col.Comment != "" {
				row.Tooltip(commentTip(col.Comment))
			}
		}
	case tableGroupIndexes:
		ddl := objectKindSupportsDDL(p.Kind, engine.ObjectIndex)
		for _, ix := range d.idx {
			ix := ix
			row := a.treeRowBase(ix.Name).Style(s.PaddingStart(pad))
			row.Children(func() {
				ui.Icon(iconIndex).Style(s.FontSize(13), s.TextColor(objectKindColor(engine.ObjectIndex)))
				ui.Text(ix.Name).Style(s.SingleLine(true))
				ui.Spacer()
				if cols := strings.Join(ix.Columns, ", "); cols != "" {
					ui.Text(cols).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
				if ix.Unique {
					ui.Text("UNIQUE").Style(s.FontSize(10.5), s.TextColor(s.Palette.Success))
				}
				if ix.Primary {
					ui.Text("PK").Style(s.FontSize(10.5), s.TextColor(s.Palette.Warning))
				}
				if ix.Type != "" {
					ui.Text(ix.Type).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
			})
			if ix.Predicate != "" {
				row.Tooltip(commentTip(ix.Predicate))
			}
			ddlRow(row, engine.DBObject{Kind: engine.ObjectIndex, Name: ix.Name, Schema: schema, Owner: o.Name}, ddl)
		}
	case tableGroupForeignKeys:
		for _, fk := range d.fks {
			ref := fk.RefTable + "." + fk.RefColumn
			if fk.RefSchema != "" {
				ref = fk.RefSchema + "." + ref
			}
			row := a.treeRowBase(fk.Column).Style(s.PaddingStart(pad))
			row.Children(func() {
				ui.Icon(iconPlan).Style(s.FontSize(13), s.TextColor(s.Palette.Warning))
				ui.Text(fk.Column).Style(s.SingleLine(true))
				ui.Spacer()
				ui.Text("→ "+ref).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
		}
	case tableGroupTriggers:
		ddl := objectKindSupportsDDL(p.Kind, engine.ObjectTrigger)
		for _, tr := range d.trigs {
			tr := tr
			row := a.treeRowBase(tr.Name).Style(s.PaddingStart(pad))
			row.Children(func() {
				ui.Icon(iconTrigger).Style(s.FontSize(13), s.TextColor(objectKindColor(engine.ObjectTrigger)))
				ui.Text(tr.Name).Style(s.SingleLine(true))
				ui.Spacer()
			})
			ddlRow(row, engine.DBObject{Kind: engine.ObjectTrigger, Name: tr.Name, Schema: schema, Owner: o.Name}, ddl)
		}
	}
}

// kindGroups 渲染某个 schema（或默认 schema，schema=""）下的对象分组。
// 标题只显示计数，不拉正文；正文在组展开时按页加载。
func (a *root) kindGroups(p app.ConnProfile, schema string, depth int) {
	base := objectTreeKey(p.ID, schema)
	searching := a.searchFiltersObjects(p)
	meta, ok := engine.Meta(p.Kind)
	if !ok {
		return
	}
	for _, ot := range meta.ObjectTypes {
		g, ok := objectKindDefOf(ot.Kind)
		if !ok {
			continue
		}
		// 索引统一在表下按表展示；同级索引组会和表下的索引重复。
		if ot.Kind == engine.ObjectIndex {
			continue
		}
		g.ddl = ot.DDL
		label := g.label()
		if searching {
			n := len(a.searchObjects(base, g.kind))
			if n == 0 {
				continue
			}
			label = fmt.Sprintf("%s (%d)", g.label(), n)
		} else if total, ok := a.treeCountOf(base, g.kind); ok {
			if a.settings.TreePrefs.HideEmpty && total == 0 {
				continue
			}
			label = fmt.Sprintf("%s (%d)", g.label(), total)
		}
		groupKey := base + "|" + kindKey(g.kind)
		open := a.groupOpen(groupKey, false)
		kind := g.kind
		a.treeGroupRow(groupKey, label, false, depth, g.icon, objectKindColor(g.kind), nil, func(bool) {
			a.ensureKindGroup(p, schema, kind)
		})
		if !open {
			continue
		}
		a.objectLeaves(p, schema, base, kind, depth+1)
	}
}

// hasOpenTableDetail 报告 base/kind 下是否有展开的表/视图详情。
// 表详情的展开键是 <base>|table|<kind>|<name>（以及其子分组键），
// 没有时对象组的行数扫描可以跳过逐对象的 objectDetailRows。
func (a *root) hasOpenTableDetail(base string, kind engine.ObjectKind) bool {
	if a.tree.Expanded == nil || a.tree.Expanded.PeekLen() == 0 {
		return false
	}
	prefix := base + "|table|" + kindKey(kind) + "|"
	for _, k := range a.tree.Expanded.PeekKeys() {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// treeLeafItem 是大对象组里按行复用的列表项：key 稳定标识对象/占位，
// spacer>0 表示占位行，idx 是组内对象下标（占位为 -1）。
type treeLeafItem struct {
	key    string
	spacer int
	idx    int
}

func (x treeLeafItem) Equal(y treeLeafItem) bool {
	return x.key == y.key && x.spacer == y.spacer
}

// treeLeafGroup 保存一个对象组的窗口状态：树结构（数据/展开/搜索）重建时
// 创建；滚动只更新 items 信号，ui.For 按 key 复用重叠的行节点，避免每次
// 跨块重建把整个窗口的行都换掉（辅助技术树会为每个新行付出高昂代价）。
type treeLeafGroup struct {
	p         app.ConnProfile
	schema    string
	base      string
	kind      engine.ObjectKind
	depth     int
	searching bool
	groupKey  string
	objs      []engine.DBObject
	starts    []int // 每个对象行的起始行；nil 表示每对象 1 行
	totalRows int
	startRow  int
	virtual   bool
}

func (g *treeLeafGroup) objStart(i int) int {
	if g.starts == nil {
		return i
	}
	return g.starts[i]
}

func (g *treeLeafGroup) objEnd(i int) int {
	if g.starts == nil {
		return i + 1
	}
	if i+1 < len(g.starts) {
		return g.starts[i+1]
	}
	return g.totalRows
}

func (g *treeLeafGroup) keyFor(i int) string {
	o := g.objs[i]
	k := g.base + "|" + kindKey(g.kind) + "|" + o.Name
	if o.Owner != "" {
		k += "|" + o.Owner
	}
	if o.Signature != "" {
		k += "|" + o.Signature
	}
	return k
}

func (a *root) updateTreeLeafWindows(w treeWindowState) {
	for _, g := range a.treeLeafGroups {
		a.maybeAutoLoadObjectGroup(g, w.first-g.startRow, w.last-g.startRow)
	}
}

// leafItemsForWindow 计算大对象组在当前窗口里的行列表；纯函数，由
// ui.For 的 items 绑定读取 treeWindowKey 时调用，不写信号。
func (a *root) leafItemsForWindow(g *treeLeafGroup, w treeWindowState) []treeLeafItem {
	n := len(g.objs)
	if n == 0 {
		return nil
	}
	lo, hi := 0, n-1
	topRows, bottomRows := 0, 0
	if w.on && (w.last-g.startRow < 0 || w.first-g.startRow >= g.totalRows) {
		topRows = min(max(w.first-g.startRow, 0), g.totalRows)
		bottomRows = g.totalRows - topRows
		lo, hi = 0, -1
	} else if w.on {
		firstRel, lastRel := w.first-g.startRow, w.last-g.startRow
		lo = sort.Search(n, func(i int) bool { return g.objEnd(i) > firstRel })
		hi = sort.Search(n, func(i int) bool { return g.objStart(i) > lastRel }) - 1
		if lo > hi {
			lo, hi = 0, -1
			topRows = min(max(firstRel, 0), g.totalRows)
			bottomRows = g.totalRows - topRows
		} else {
			topRows = g.objStart(lo)
			bottomRows = g.totalRows - g.objEnd(hi)
		}
	}
	items := make([]treeLeafItem, 0, max(0, hi-lo+1)+2)
	if topRows > 0 {
		items = append(items, treeLeafItem{key: "\x00top", spacer: topRows, idx: -1})
	}
	for i := lo; i <= hi; i++ {
		items = append(items, treeLeafItem{key: g.keyFor(i), idx: i})
	}
	if bottomRows > 0 {
		items = append(items, treeLeafItem{key: "\x00bottom", spacer: bottomRows, idx: -1})
	}
	return items
}

// maybeAutoLoadObjectGroup 在视口接近已加载尾部时自动再取一块。
func (a *root) maybeAutoLoadObjectGroup(g *treeLeafGroup, firstRel, lastRel int) {
	if g.searching || len(g.objs) == 0 || a.tree.GroupDone[g.groupKey] || a.tree.Loading[g.groupKey] || a.tree.Err[g.groupKey] != "" {
		return
	}
	if firstRel < g.totalRows && lastRel >= 0 && lastRel >= g.totalRows-treeWindowOver {
		p, schema, kind := g.p, g.schema, g.kind
		a.deferUI(func() { a.loadObjectPage(p, schema, kind, false, false) })
	}
}

// objectLeaves 渲染某组已加载的对象，以及加载中/失败/继续加载行。
func (a *root) objectLeaves(p app.ConnProfile, schema, base string, kind engine.ObjectKind, depth int) {
	groupKey := objectGroupKey(base, kind)
	searching := a.searchFiltersObjects(p)
	var objs []engine.DBObject
	if searching {
		objs = a.searchObjects(base, kind)
	} else if m := a.tree.data()[base]; m != nil {
		objs = m[kind]
	}
	if !searching && !a.objSearchActive() && len(objs) == 0 && (a.tree.Loading[groupKey] || a.tree.Loading[base+"|all"] || a.tree.Loading[base+"|counts"]) {
		a.treeInfoRow(locales.TreeLoading(), depth, s.Palette.TextMuted)
	}
	startRow := a.treeWindow.next
	totalRows := len(objs)
	var starts []int
	if a.treeWindow.on {
		if a.treeProbe.on {
			a.treeProbe.objs += len(objs)
		}
		var t0 time.Time
		if a.treeProbe.on {
			t0 = time.Now()
		}
		// 没有展开的表详情时每对象 1 行；有详情才逐对象算起始行。
		if objectIsRelation(kind) && a.hasOpenTableDetail(base, kind) {
			starts = make([]int, len(objs))
			row := 0
			for i, o := range objs {
				starts[i] = row
				row += 1 + a.objectDetailRows(p, base, o)
			}
			totalRows = row
		}
		if a.treeProbe.on {
			a.treeProbe.scan += time.Since(t0)
		}
	}
	if a.treeWindow.on && len(objs) > 0 {
		g := &treeLeafGroup{
			p: p, schema: schema, base: base, kind: kind, depth: depth,
			searching: searching, groupKey: groupKey, objs: objs,
			starts: starts, totalRows: totalRows, startRow: startRow,
			virtual: totalRows > treeWindowMinRows,
		}
		if a.treeLeafGroups == nil {
			a.treeLeafGroups = map[string]*treeLeafGroup{}
		}
		a.treeLeafGroups[groupKey] = g
		key := func(it treeLeafItem) string { return it.key }
		row := func(it treeLeafItem) {
			saved := a.treeWindow.next
			defer func() { a.treeWindow.next = saved }()
			if it.spacer > 0 {
				treeSpacer(it.spacer)
				return
			}
			if it.idx >= 0 && it.idx < len(g.objs) {
				a.objectLeafRow(g.p, g.schema, g.base, g.kind, g.depth, g.objs[it.idx])
			}
		}
		if g.virtual {
			ui.For(func() []treeLeafItem { return a.leafItemsForWindow(g, a.treeWindowKey()) }, key, row)
		} else {
			items := make([]treeLeafItem, len(objs))
			for i := range objs {
				items[i] = treeLeafItem{key: g.keyFor(i), idx: i}
			}
			ui.For(items, key, row)
		}
		a.treeWindow.next += totalRows
		a.maybeAutoLoadObjectGroup(g, a.treeWindow.first-startRow, a.treeWindow.last-startRow)
	} else {
		for _, o := range objs {
			a.objectLeafRow(p, schema, base, kind, depth, o)
		}
	}
	if err := a.tree.Err[groupKey]; err != "" {
		if !searching {
			a.treeErrorRow(err, depth, func() { a.retryObjectGroup(p, schema, kind) })
		}
		return
	}
	if searching {
		return
	}
	if total, ok := a.treeCountOf(base, kind); ok && len(objs) < total {
		if len(objs) >= objectMaxLoaded {
			a.treeInfoRow(locales.TreeShownFirst(len(objs), total), depth, s.Palette.TextMuted)
			return
		}
		label := locales.TreeLoadMore(len(objs), total)
		if len(objs) >= objectAutoLoadCap {
			label = locales.TreeShownFirst(len(objs), total)
		}
		row := a.treeRowBase(label).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
		row.Children(func() {
			ui.Text(label).Style(s.SingleLine(true))
			ui.Spacer()
		})
		row.OnClick(func() {
			a.loadObjectPage(p, schema, kind, false, true)
		})
	}
}

// objectLeafRow 渲染一个对象行及其展开的表详情；供直接构建与 ui.For 复用。
func (a *root) objectLeafRow(p app.ConnProfile, schema, base string, kind engine.ObjectKind, depth int, obj engine.DBObject) {
	ddl := objectKindSupportsDDL(p.Kind, kind)
	var rt time.Time
	if a.treeProbe.on {
		rt = time.Now()
	}
	selKey := base + "|" + kindKey(kind) + "|" + obj.Name
	if obj.Owner != "" {
		selKey += "|" + obj.Owner
	}
	if obj.Signature != "" {
		selKey += "|" + obj.Signature
	}
	relation := objectIsRelation(obj.Kind)
	detailKey := ""
	open := false
	if relation {
		detailKey = tableDetailKey(base, obj)
		open = a.groupOpen(detailKey, false)
	}
	var (
		ix       engine.Index
		ixLoaded bool
	)
	if obj.Kind == engine.ObjectIndex {
		ix, ixLoaded = a.tree.indexMetaOf(indexMetaKey(base, obj.Owner, obj.Name))
	}
	leaf := a.treeRowBase(obj.Name).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	if tip := objectTooltip(obj); tip != "" {
		leaf.Tooltip(tip)
	} else if ixLoaded && ix.Predicate != "" {
		leaf.Tooltip(commentTip(ix.Predicate))
	}
	if a.tree.Selected == selKey {
		leaf.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
	}
	leaf.Children(func() {
		if relation {
			arrow := locales.FolderExpand(obj.Name)
			if open {
				arrow = locales.FolderCollapse(obj.Name)
			}
			treeArrow(arrow, open).OnClick(func() {
				now := a.tree.toggleGroup(detailKey, false)
				if now && obj.Kind != engine.ObjectIndex {
					a.ensureTableDetail(p, schema, obj)
				}
				a.connChanged()
			})
		}
		if obj.Kind == engine.ObjectIndex {
			indexRowChildren(obj.Name, ix, ixLoaded)
			return
		}
		if icon := objectKindIcon(obj.Kind); icon != nil {
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(objectKindColor(obj.Kind)))
		}
		ui.Text(obj.Name).Style(s.SingleLine(true))
		ui.Spacer()
		if detail := objectDetail(obj); detail != "" {
			ui.Text(detail).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		}
	})
	leaf.OnClick(func() {
		a.tree.Selected = selKey
		a.selConn, a.selObj, a.hasSelObj = p, obj, true
	})
	leaf.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind != ui.PointerPress {
			return
		}
		if ev.Mods&ui.Ctrl != 0 && ev.Clicks <= 1 && ddl {
			a.showDDL(p, obj)
			return
		}
		if ev.Clicks >= 2 {
			if objectIsRelation(obj.Kind) {
				a.openViewerTab(p, obj)
			} else if ddl {
				a.showDDL(p, obj)
			}
		}
	})
	leaf.ContextMenu(func(m *ui.Menu) {
		if objectIsRelation(obj.Kind) {
			m.Item(locales.TreePreviewData()).OnClick(func() {
				a.openViewerTab(p, obj)
			})
			m.Item(locales.TreeInsertPreviewSQL()).OnClick(func() {
				a.previewObject(p, obj)
			})
		}
		if ddl {
			m.Item(locales.TreeViewDDL()).OnClick(func() { a.showDDL(p, obj) })
		}
		if obj.Kind == engine.ObjectTable {
			m.Item(locales.TreeViewStats()).OnClick(func() { a.showStats(p, obj) })
		}
		if call := objectCallTemplate(p.Kind, obj); call != "" {
			m.Item(locales.TreeInsertCallTemplate()).OnClick(func() {
				a.insertSQLForConn(p, call, locales.TreePreviewConsole(obj.Name))
			})
		}
		if obj.Kind == engine.ObjectSequence {
			m.Item(locales.TreeInsertNextval()).OnClick(func() {
				a.insertSQLForConn(p, objectSequenceNextvalSQL(p.Kind, obj), locales.TreePreviewConsole(obj.Name))
			})
			m.Item(locales.TreeInsertSequenceValue()).OnClick(func() {
				a.insertSQLForConn(p, objectSequenceValueSQL(p.Kind, obj), locales.TreePreviewConsole(obj.Name))
			})
		}
		m.Item(locales.TreeInsertName()).OnClick(func() {
			a.code.Insert(obj.Name)
		})
	})
	if relation && open {
		var dt time.Time
		if a.treeProbe.on {
			dt = time.Now()
		}
		a.tableGroups(p, schema, base, obj, depth+1)
		if a.treeProbe.on {
			a.treeProbe.detail += time.Since(dt)
		}
	}
	if a.treeProbe.on {
		d := time.Since(rt)
		a.treeProbe.rows++
		a.treeProbe.leaves += d
		if d > a.treeProbe.slowRow {
			a.treeProbe.slowRow, a.treeProbe.slowName, a.treeProbe.slowLen = d, obj.Name, len(obj.Comment)
		}
	}
}
