package ui

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func (a *root) objectGroups(p app.ConnProfile, depth int) {
	base := objectTreeKey(p.ID, "")
	if err := a.tree.Err[base]; err != "" {
		a.treeInfoRow(err, depth, s.Palette.Danger)
		return
	}
	if a.tree.MetaCacheLoading[p.ID] {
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
	if err := a.tree.Err[base]; err != "" {
		a.treeInfoRow(err, depth, s.Palette.Danger)
		return
	}
	a.kindGroups(p, "", depth)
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
		row := a.treeGroupRow(schema, open, depth, iconDatabase, s.Palette.TextMuted, nil, func() {
			if *open {
				a.ensureSchemaTree(p, schema)
			}
			a.bumpConnState()
		})
		row.OnClick(func() {
			a.setActiveSchema(p, schema)
		})
		sess := a.sessionFor(p.ID)
		keyspace := sess != nil && sess.Caps().Has(engine.CapKeys)
		if keyspace {
			row.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Clicks >= 2 {
					a.openDBTab(p, schema)
				}
			})
		}
		if !*open {
			continue
		}
		if keyspace {
			a.treeInfoRow(locales.DbOpenTabHint(), depth+1, s.Palette.TextMuted)
			continue
		}
		base := objectTreeKey(p.ID, schema)
		if err := a.tree.Err[base]; err != "" {
			a.treeInfoRow(err, depth+1, s.Palette.Danger)
			continue
		}
		a.kindGroups(p, schema, depth+1)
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
		open := a.groupOpenPtr(key, false)
		label := g.label()
		if d.loading {
			label += " (…)"
		} else {
			label += fmt.Sprintf(" (%d)", tableGroupCount(d, g.group))
		}
		a.treeGroupRow(label, open, depth, g.icon, g.color, nil, a.bumpConnState)
		if !*open {
			continue
		}
		switch {
		case d.loading:
			a.treeInfoRow(locales.ViewerLoading(), depth+1, s.Palette.TextMuted)
		case d.errs[g.group] != "":
			a.treeInfoRow(d.errs[g.group], depth+1, s.Palette.Danger)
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
				row.Tooltip(col.Comment)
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
				row.Tooltip(ix.Predicate)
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
			n := 0
			for _, o := range a.tree.Data[base][g.kind] {
				if a.objMatch(o.Name) {
					n++
				}
			}
			if n == 0 {
				continue
			}
			label = fmt.Sprintf("%s (%d)", g.label(), n)
		} else if total, ok := a.treeCountOf(base, g.kind); ok {
			label = fmt.Sprintf("%s (%d)", g.label(), total)
		}
		open := a.groupOpen(base+"|"+kindKey(g.kind), false)
		kind := g.kind
		a.treeGroupRow(label, open, depth, g.icon, objectKindColor(g.kind), nil, func() {
			if *open {
				a.ensureKindGroup(p, schema, kind)
			}
			a.bumpConnState()
		})
		if !*open {
			continue
		}
		a.objectLeaves(p, schema, base, kind, depth+1)
	}
}

// objectLeaves 渲染某组已加载的对象，以及加载中/失败/继续加载行。
func (a *root) objectLeaves(p app.ConnProfile, schema, base string, kind engine.ObjectKind, depth int) {
	groupKey := objectGroupKey(base, kind)
	if err := a.tree.Err[groupKey]; err != "" {
		a.treeInfoRow(err, depth, s.Palette.Danger)
		return
	}
	var objs []engine.DBObject
	if m := a.tree.Data[base]; m != nil {
		objs = m[kind]
	}
	searching := a.searchFiltersObjects(p)
	if searching {
		kept := objs[:0:0]
		for _, o := range objs {
			if a.objMatch(o.Name) {
				kept = append(kept, o)
			}
		}
		objs = kept
	}
	if !searching && !a.objSearchActive() && len(objs) == 0 && (a.tree.Loading[groupKey] || a.tree.Loading[base+"|all"] || a.tree.Loading[base+"|counts"]) {
		a.treeInfoRow(locales.TreeLoading(), depth, s.Palette.TextMuted)
	}
	ddl := objectKindSupportsDDL(p.Kind, kind)
	virtual := a.treeWindow.on && len(objs) > treeWindowMinRows && !a.tree.anyDetailOpen(base)
	lo, hi := 0, len(objs)
	if virtual {
		start := a.treeWindow.next
		lo = min(max(a.treeWindow.first-start, 0), len(objs))
		hi = min(max(a.treeWindow.last+1-start, 0), len(objs))
		treeSpacer(lo)
	}
	for i, o := range objs {
		if virtual && (i < lo || i >= hi) {
			continue
		}
		obj := o
		selKey := base + "|" + kindKey(kind) + "|" + obj.Name
		if obj.Owner != "" {
			selKey += "|" + obj.Owner
		}
		if obj.Signature != "" {
			selKey += "|" + obj.Signature
		}
		relation := objectIsRelation(obj.Kind)
		var open *bool
		if relation {
			open = a.groupOpenPtr(tableDetailKey(base, obj), false)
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
			leaf.Tooltip(ix.Predicate)
		}
		if a.tree.Selected == selKey {
			leaf.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
		}
		leaf.Children(func() {
			if open != nil {
				arrow := locales.FolderExpand(obj.Name)
				if *open {
					arrow = locales.FolderCollapse(obj.Name)
				}
				treeArrow(arrow, *open).OnClick(func() {
					*open = !*open
					if *open && obj.Kind != engine.ObjectIndex {
						a.ensureTableDetail(p, schema, obj)
					}
					a.bumpConnState()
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
		if open != nil && *open {
			a.tableGroups(p, schema, base, obj, depth+1)
		}
	}
	if virtual {
		treeSpacer(len(objs) - hi)
		a.treeWindow.next += len(objs) - (hi - lo)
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
		row := a.treeRowBase(label).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
		row.Children(func() {
			ui.Text(label).Style(s.SingleLine(true))
			ui.Spacer()
		})
		row.OnClick(func() {
			a.loadObjectPage(p, schema, kind, false)
		})
	}
}
