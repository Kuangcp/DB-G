package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// objectKindDef 是 UI 侧的对象类型定义：文案、图标，以及该连接是否支持 DDL。
type objectKindDef struct {
	kind  engine.ObjectKind
	label func() string
	icon  *ui.SVG
	ddl   bool
}

// objectKindDefs 只描述类型长什么样；某个数据源支持哪些类型由 DriverMeta.ObjectTypes 决定。
var objectKindDefs = []objectKindDef{
	{kind: engine.ObjectTable, label: locales.ObjectKindTable, icon: iconTable},
	{kind: engine.ObjectView, label: locales.ObjectKindView, icon: iconView},
	{kind: engine.ObjectIndex, label: locales.ObjectKindIndex, icon: iconIndex},
	{kind: engine.ObjectTrigger, label: locales.ObjectKindTrigger, icon: iconTrigger},
	{kind: engine.ObjectFunction, label: locales.ObjectKindFunction, icon: iconFunction},
	{kind: engine.ObjectProcedure, label: locales.ObjectKindProcedure, icon: iconProcedure},
	{kind: engine.ObjectSequence, label: locales.ObjectKindSequence, icon: iconSequence},
	{kind: engine.ObjectMaterializedView, label: locales.ObjectKindMaterializedView, icon: iconMaterializedView},
	{kind: engine.ObjectEvent, label: locales.ObjectKindEvent, icon: iconEvent},
	{kind: engine.ObjectDictionary, label: locales.ObjectKindDictionary, icon: iconDictionary},
}

func objectKindDefOf(kind engine.ObjectKind) (objectKindDef, bool) {
	for _, d := range objectKindDefs {
		if d.kind == kind {
			return d, true
		}
	}
	return objectKindDef{}, false
}

// objectKindsFor 返回某数据源声明支持的对象类型（含 DDL 能力），顺序沿用驱动顺序。
func objectKindsFor(connKind string) []objectKindDef {
	meta, ok := engine.Meta(connKind)
	if !ok {
		return nil
	}
	out := make([]objectKindDef, 0, len(meta.ObjectTypes))
	for _, ot := range meta.ObjectTypes {
		d, ok := objectKindDefOf(ot.Kind)
		if !ok {
			continue
		}
		d.ddl = ot.DDL
		out = append(out, d)
	}
	return out
}

func objectKindSupportsDDL(connKind string, kind engine.ObjectKind) bool {
	meta, ok := engine.Meta(connKind)
	if !ok {
		return false
	}
	for _, ot := range meta.ObjectTypes {
		if ot.Kind == kind {
			return ot.DDL
		}
	}
	return false
}

const (
	// objectPageSize 是展开一个对象分组时一次拉取的条数。mygo 的 Tree 不做虚拟化，
	// 页大小压小，保证大库展开时也能流畅渲染；更多内容靠「继续加载」。
	objectPageSize = 1000
	// objectMaxLoaded 是单个分组最多加载的条数（对齐 db-k 的 AUTO_LOAD_CAP），
	// 避免把 6 万张表全塞进内存和非虚拟化的树里。
	objectMaxLoaded = 5000
)

func kindKey(k engine.ObjectKind) string {
	return k.String()
}

// objectTreeKey 是对象缓存/计数/加载状态的键：连接 + schema（空 = 默认 schema）。
func objectTreeKey(connID, schema string) string {
	if schema == "" {
		return connID
	}
	return connID + "|" + schema
}

func objectGroupKey(base string, kind engine.ObjectKind) string {
	return base + "|" + kindKey(kind)
}

// groupOpen 是搜索期间强制展开的分组开关：搜索时返回新的 true 指针，
// 不污染用户平时折叠/展开的状态；搜索清空后恢复原来的 treeOpen。
func (a *root) groupOpen(key string, v bool) *bool {
	if a.objSearchActive() {
		open := true
		return &open
	}
	return a.groupOpenPtr(key, v)
}

func (a *root) groupOpenPtr(key string, v bool) *bool {
	if a.tree.Open == nil {
		a.tree.Open = map[string]*bool{}
	}
	if p, ok := a.tree.Open[key]; ok {
		return p
	}
	p := new(bool)
	*p = v
	a.tree.Open[key] = p
	return p
}

func (a *root) reloadTree() {
	a.tree.Gen++
	a.ai.DDL = nil
	a.ai.Relations = nil
	a.tree.Data = nil
	a.tree.TableDetails = nil
	a.tree.IndexMeta = nil
	a.tree.IndexLoading = nil
	a.tree.Counts = nil
	a.tree.Loading = nil
	a.tree.PageStarted = nil
	a.tree.GroupStale = nil
	a.tree.Schemas = map[string][]string{}
	a.tree.Keyspace = map[string]*keyspaceState{}
	a.tree.SchemaLoading = map[string]bool{}
	a.tree.MetaCacheTried = nil
	a.tree.MetaCacheLoading = nil
	a.tree.MetaCacheStale = nil
	a.tree.Err = nil
	if a.tree.MetaCache != nil {
		a.tree.MetaCache.DeleteAll()
	}
}

func (a *root) setTreeErr(key, msg string) {
	if a.tree.Err == nil {
		a.tree.Err = map[string]string{}
	}
	a.tree.Err[key] = msg
}

// treeCountOf 返回某组的总数；nil 计数视为未知（仍在加载或驱动不支持计数）。
func (a *root) treeCountOf(base string, kind engine.ObjectKind) (int, bool) {
	m, ok := a.tree.Counts[base]
	if !ok {
		return 0, false
	}
	return m[kind], true
}

// expandConnAndTree 连上数据源（没连的话）并展开它的树：点数据源名走这里。
func (a *root) expandConnAndTree(p app.ConnProfile) {
	if a.tree.Expand == nil {
		a.tree.Expand = map[string]bool{}
	}
	a.tree.Expand[p.ID] = true
	if a.tree.Err != nil {
		delete(a.tree.Err, p.ID) // 重连后旧的报错不再作数
	}
	a.loadMetaCache(p)
	a.expandConn(p)
}

// expandConn 保证数据源连着：已经连着只 touch，不重连；没连就后台连，不阻塞这一帧。
func (a *root) expandConn(p app.ConnProfile) {
	if a.connected(p.ID) {
		a.touchSession(p.ID)
		return
	}
	a.connectAsync(p, nil)
}

func (a *root) toggleExpandConn(p app.ConnProfile) {
	if a.tree.Expand == nil {
		a.tree.Expand = map[string]bool{}
	}
	a.tree.Expand[p.ID] = !a.tree.Expand[p.ID]
	if a.tree.Expand[p.ID] {
		if a.tree.Err != nil {
			delete(a.tree.Err, p.ID)
		}
		a.loadMetaCache(p)
		a.expandConn(p)
	}
}

// loadAllObjectKinds 是驱动不支持计数/分页时的兜底：一次拉全量。
// 只有未知驱动或测试假会话会走这里；内置驱动都实现了 ObjectCounter/PagedObjectLister。
func (a *root) loadAllObjectKinds(p app.ConnProfile, sess engine.Session, schema string) (map[engine.ObjectKind][]engine.DBObject, error) {
	if sess == nil {
		return nil, nil
	}
	if !sess.Caps().Has(engine.CapObjects) {
		return nil, errors.New(locales.TreeUnsupported())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data := map[engine.ObjectKind][]engine.DBObject{}
	for _, g := range objectKindsFor(p.Kind) {
		objs, err := engine.ObjectsOf(ctx, sess, schema, g.kind)
		if err != nil {
			return nil, err
		}
		data[g.kind] = objs
	}
	return data, nil
}

// loadAllObjects 异步/同步装载全量对象（兜底路径）并写进缓存。
func (a *root) loadAllObjects(p app.ConnProfile, schema string, base string) {
	if _, ok := a.tree.Data[base]; ok {
		return
	}
	key := base + "|all"
	if a.tree.Loading == nil {
		a.tree.Loading = map[string]bool{}
	}
	if a.tree.Loading[key] {
		return
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return
	}
	a.tree.Loading[key] = true
	gen := a.tree.Gen
	done := func(data map[engine.ObjectKind][]engine.DBObject, err error) {
		delete(a.tree.Loading, key)
		if gen != a.tree.Gen {
			return
		}
		if err != nil {
			a.setTreeErr(base, app.ErrorText(err))
			return
		}
		if data == nil {
			return
		}
		if a.tree.Data == nil {
			a.tree.Data = map[string]map[engine.ObjectKind][]engine.DBObject{}
		}
		if a.tree.Counts == nil {
			a.tree.Counts = map[string]map[engine.ObjectKind]int{}
		}
		a.tree.Data[base] = data
		counts := map[engine.ObjectKind]int{}
		for kind, objs := range data {
			counts[kind] = len(objs)
		}
		a.tree.Counts[base] = counts
		a.saveMetaCache(p)
	}
	var (
		data map[engine.ObjectKind][]engine.DBObject
		err  error
	)
	a.runBackground(func() {
		data, err = a.loadAllObjectKinds(p, sess, schema)
	}, func() {
		done(data, err)
	})
}

// ensureObjectCounts 只取各类型数量；有 ObjectCounter 用 count 查询，
// 否则退化为全量加载（内置驱动都已实现计数）。
func (a *root) ensureObjectCounts(p app.ConnProfile, schema string) {
	base := objectTreeKey(p.ID, schema)
	if _, ok := a.tree.Counts[base]; ok {
		return
	}
	countKey := base + "|counts"
	if a.tree.Loading == nil {
		a.tree.Loading = map[string]bool{}
	}
	if a.tree.Loading[countKey] {
		return
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return // 没连上就不画树（侧栏的圆点已经说明状态），不写「未连接」
	}
	if !sess.Caps().Has(engine.CapObjects) {
		a.setTreeErr(base, locales.TreeUnsupported())
		return
	}
	if _, ok := sess.(engine.ObjectCounter); !ok {
		a.loadAllObjects(p, schema, base)
		return
	}
	a.tree.Loading[countKey] = true
	gen := a.tree.Gen
	load := func() (map[engine.ObjectKind]int, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return engine.ObjectCountsOf(ctx, sess, schema)
	}
	done := func(counts map[engine.ObjectKind]int, err error) {
		delete(a.tree.Loading, countKey)
		if gen != a.tree.Gen {
			return
		}
		if err != nil {
			a.setTreeErr(base, app.ErrorText(err))
			return
		}
		if a.tree.Counts == nil {
			a.tree.Counts = map[string]map[engine.ObjectKind]int{}
		}
		a.tree.Counts[base] = counts
		a.saveMetaCache(p)
	}
	var (
		counts map[engine.ObjectKind]int
		err    error
	)
	a.runBackground(func() {
		counts, err = load()
	}, func() {
		done(counts, err)
	})
}

// ensureObjectPage 只在分组第一次展开时加载第一页，之后由「继续加载」显式追加；
// 避免开着的分组每一帧都自动拉下一页。
func (a *root) ensureObjectPage(p app.ConnProfile, schema string, kind engine.ObjectKind) {
	groupKey := objectGroupKey(objectTreeKey(p.ID, schema), kind)
	if a.tree.PageStarted == nil {
		a.tree.PageStarted = map[string]bool{}
	}
	if a.tree.GroupStale[groupKey] {
		if a.sessionFor(p.ID) == nil {
			return // 还没连上：保留 stale 标记，连上后再刷新
		}
		delete(a.tree.GroupStale, groupKey)
		a.loadObjectPage(p, schema, kind, true)
		return
	}
	if a.tree.PageStarted[groupKey] {
		return
	}
	if a.sessionFor(p.ID) == nil {
		return // 不留下 started 标记，连上后下一帧再加载
	}
	a.tree.PageStarted[groupKey] = true
	a.loadObjectPage(p, schema, kind, false)
}

// loadObjectPage 加载某类型分组的下一页；replace=true 时用第一页替换过期缓存。
func (a *root) loadObjectPage(p app.ConnProfile, schema string, kind engine.ObjectKind, replace bool) {
	base := objectTreeKey(p.ID, schema)
	groupKey := objectGroupKey(base, kind)
	if a.tree.Loading == nil {
		a.tree.Loading = map[string]bool{}
	}
	if a.tree.Loading[groupKey] {
		return
	}
	loaded := 0
	if m := a.tree.Data[base]; m != nil && !replace {
		loaded = len(m[kind])
	}
	total, hasTotal := a.treeCountOf(base, kind)
	if !replace && hasTotal && loaded >= total {
		return
	}
	if loaded >= objectMaxLoaded {
		return
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return
	}
	if _, ok := sess.(engine.PagedObjectLister); !ok {
		a.loadAllObjects(p, schema, base)
		return
	}
	limit := objectPageSize
	if hasTotal && total > 0 && total < limit {
		limit = total
	}
	if !replace && hasTotal && total-loaded < limit {
		limit = total - loaded
	}
	if loaded+limit > objectMaxLoaded {
		limit = objectMaxLoaded - loaded
	}
	if limit <= 0 {
		return
	}
	a.tree.Loading[groupKey] = true
	gen := a.tree.Gen
	load := func() ([]engine.DBObject, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return engine.ObjectsPageOf(ctx, sess, schema, kind, loaded, limit)
	}
	done := func(objs []engine.DBObject, err error) {
		delete(a.tree.Loading, groupKey)
		if gen != a.tree.Gen {
			return
		}
		if err != nil {
			a.setTreeErr(groupKey, app.ErrorText(err))
			return
		}
		if a.tree.Data == nil {
			a.tree.Data = map[string]map[engine.ObjectKind][]engine.DBObject{}
		}
		if a.tree.Data[base] == nil {
			a.tree.Data[base] = map[engine.ObjectKind][]engine.DBObject{}
		}
		if replace {
			a.tree.Data[base][kind] = objs
		} else {
			a.tree.Data[base][kind] = append(a.tree.Data[base][kind], objs...)
		}
		a.saveMetaCache(p)
	}
	var (
		objs []engine.DBObject
		err  error
	)
	a.runBackground(func() {
		objs, err = load()
	}, func() {
		done(objs, err)
	})
}

// loadGroupsIn 保留为同步入口（测试/兼容）：取计数并把每个类型的第一页装好。
func (a *root) loadGroupsIn(p app.ConnProfile, schema string) {
	a.ensureObjectCounts(p, schema)
	for _, g := range objectKindsFor(p.Kind) {
		a.ensureObjectPage(p, schema, g.kind)
	}
}

func (a *root) objectGroups(p app.ConnProfile, depth int) {
	base := objectTreeKey(p.ID, "")
	if err := a.tree.Err[base]; err != "" {
		treeInfoRow(err, depth, s.Palette.Danger)
		return
	}
	if a.tree.MetaCacheLoading[p.ID] {
		treeInfoRow(locales.TreeLoadingMeta(), depth, s.Palette.TextMuted)
		return
	}
	if a.connOpeningNow(p.ID) && !a.connected(p.ID) {
		treeInfoRow(locales.SessionConnecting(), depth, s.Palette.TextMuted)
	}
	if a.tree.MetaCacheStale[p.ID] && a.connected(p.ID) {
		a.refreshStaleMeta(p)
	}
	// 多 schema 数据源：先列 schema，再在 schema 下列对象分组；
	// 有磁盘缓存时即使还没连上也先把 schema 节点画出来。
	if lister, ok := a.schemaLister(p); ok || len(a.tree.Schemas[p.ID]) > 0 {
		a.schemaTree(p, lister, depth)
		return
	}
	a.ensureObjectCounts(p, "")
	if err := a.tree.Err[base]; err != "" {
		treeInfoRow(err, depth, s.Palette.Danger)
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
		a.ensureSchemas(p)
		if a.tree.SchemaLoading[p.ID] {
			treeInfoRow(locales.TreeLoadingSchemas(), depth, s.Palette.TextMuted)
			return
		}
		if lister == nil {
			return
		}
	}
	for _, schema := range a.tree.Schemas[p.ID] {
		if a.searchFiltersObjects(p) && !a.schemaHasMatch(p.ID, schema) {
			continue
		}
		key := p.ID + "|" + schema
		open := a.groupOpen(key+"|schema", false)
		row := treeGroupRow(schema, open, depth, iconDatabase, s.Palette.TextMuted, nil)
		row.OnClick(func() {
			a.setActiveSchema(p, schema)
		})
		sess := a.sessionFor(p.ID)
		keyspace := sess != nil && sess.Caps().Has(engine.CapKeys)
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if keyspace && legacyDoubleClicked(row) {
			a.openDBTab(p, schema)
		}
		if !*open {
			continue
		}
		if keyspace {
			treeInfoRow(locales.DbOpenTabHint(), depth+1, s.Palette.TextMuted)
			continue
		}
		base := objectTreeKey(p.ID, schema)
		a.ensureObjectCounts(p, schema)
		if err := a.tree.Err[base]; err != "" {
			treeInfoRow(err, depth+1, s.Palette.Danger)
			continue
		}
		a.kindGroups(p, schema, depth+1)
	}
}

// objectKindIcon 返回对象类型的图标；未知类型返回 nil。
func objectKindIcon(k engine.ObjectKind) *ui.SVG {
	if d, ok := objectKindDefOf(k); ok {
		return d.icon
	}
	return nil
}

// objectKindColor 是对象树分组的图标颜色：不同类型用不同色相，靠主题色混合
// 得到，亮色/深色主题下都能看清。
func objectKindColor(k engine.ObjectKind) s.Color {
	c := ui.Current()
	t := c.Theme()
	switch k {
	case engine.ObjectTable:
		return s.Palette.Accent
	case engine.ObjectView:
		return s.Palette.Success
	case engine.ObjectMaterializedView:
		return t.Success.Mix(t.Accent, 0.4)
	case engine.ObjectFunction:
		return s.Palette.Warning
	case engine.ObjectProcedure:
		return t.Warning.Mix(t.Danger, 0.45)
	case engine.ObjectSequence:
		return t.Accent.Mix(t.Success, 0.5)
	case engine.ObjectIndex:
		return t.Accent.Mix(t.TextMuted, 0.55)
	case engine.ObjectTrigger:
		return s.Palette.Danger
	case engine.ObjectEvent:
		return t.Danger.Mix(t.Warning, 0.5)
	case engine.ObjectDictionary:
		return t.Warning.Mix(t.Accent, 0.5)
	}
	return s.Palette.TextMuted
}

// objectTooltip 是对象行的悬浮提示：只显示对象注释，没有注释就不提示。
func objectTooltip(o engine.DBObject) string {
	return o.Comment
}

// tableDetailGroup 是表/视图展开后的四个子分组。
type tableDetailGroup uint8

const (
	tableGroupColumns tableDetailGroup = iota
	tableGroupIndexes
	tableGroupForeignKeys
	tableGroupTriggers
)

// tableDetail 是表/视图展开后的元数据缓存；四个分组一次取回。
type tableDetail struct {
	loading bool
	errs    map[tableDetailGroup]string
	cols    []engine.Column
	idx     []engine.Index
	fks     []engine.ForeignKey
	trigs   []engine.DBObject
}

func tableDetailKey(base string, o engine.DBObject) string {
	return base + "|table|" + kindKey(o.Kind) + "|" + o.Name
}

// indexMetaKey 是同级索引组里一条索引的元数据缓存键（索引名只在表内唯一）。
func indexMetaKey(base, owner, name string) string {
	return base + "|index|" + owner + "|" + name
}

// ensureIndexMeta 取索引所在的表并缓存该表的索引清单；返回 false 表示还在加载。
// 同级索引组只枚举了名字，展示字段/唯一性/类型需要回表查一次。
func (a *root) ensureIndexMeta(p app.ConnProfile, schema string, o engine.DBObject) (engine.Index, bool) {
	if o.Owner == "" {
		return engine.Index{}, false
	}
	key := indexMetaKey(objectTreeKey(p.ID, schema), o.Owner, o.Name)
	if ix, ok := a.tree.IndexMeta[key]; ok {
		return ix, true
	}
	if a.tree.IndexLoading[key] {
		return engine.Index{}, false
	}
	sess := a.sessionFor(p.ID)
	if sess == nil || !sess.Caps().Has(engine.CapIndexes) {
		return engine.Index{}, false
	}
	if a.tree.IndexMeta == nil {
		a.tree.IndexMeta = map[string]engine.Index{}
	}
	if a.tree.IndexLoading == nil {
		a.tree.IndexLoading = map[string]bool{}
	}
	a.tree.IndexLoading[key] = true
	gen := a.tree.Gen
	var (
		idx engine.Index
		ok  bool
	)
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		list, err := engine.IndexesOf(ctx, sess, schema, o.Owner)
		if err != nil {
			return
		}
		for _, item := range list {
			if item.Name == o.Name {
				idx, ok = item, true
				return
			}
		}
	}, func() {
		delete(a.tree.IndexLoading, key)
		if gen != a.tree.Gen || !ok {
			return
		}
		a.tree.IndexMeta[key] = idx
	})
	return engine.Index{}, false
}

// indexRowChildren 渲染一条索引的详细信息：名称 + 字段 + 唯一/主键 + 类型。
func indexRowChildren(name string, ix engine.Index, loaded bool) {
	// TODO(mygo 1.0): .TextColor(objectKindColor(engine.ObjectIndex)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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

// tableTriggersSupported 报告数据源是否声明了触发器对象类型。
func tableTriggersSupported(kind string) bool {
	meta, ok := engine.Meta(kind)
	if !ok {
		return false
	}
	for _, ot := range meta.ObjectTypes {
		if ot.Kind == engine.ObjectTrigger {
			return true
		}
	}
	return false
}

// tableGroupSpec 描述表下的一个子分组：标题、图标与颜色。
type tableGroupSpec struct {
	group tableDetailGroup
	label func() string
	icon  *ui.SVG
	color s.Color
}

func (a *root) tableGroupSpecs(p app.ConnProfile, o engine.DBObject, caps engine.Capabilities) []tableGroupSpec {
	out := make([]tableGroupSpec, 0, 4)
	if caps.Has(engine.CapColumns) {
		out = append(out, tableGroupSpec{tableGroupColumns, locales.ViewerFieldsTitle, iconHash, s.Palette.Accent})
	}
	if o.Kind != engine.ObjectView {
		if caps.Has(engine.CapIndexes) {
			out = append(out, tableGroupSpec{tableGroupIndexes, locales.ViewerIndexesTitle, iconIndex, objectKindColor(engine.ObjectIndex)})
		}
		if o.Kind == engine.ObjectTable && caps.Has(engine.CapForeignKeys) {
			out = append(out, tableGroupSpec{tableGroupForeignKeys, locales.ViewerForeignKeysTitle, iconPlan, s.Palette.Warning})
		}
	}
	if (o.Kind == engine.ObjectTable || o.Kind == engine.ObjectView) && tableTriggersSupported(p.Kind) {
		out = append(out, tableGroupSpec{tableGroupTriggers, locales.ViewerTriggersTitle, iconTrigger, s.Palette.Danger})
	}
	return out
}

func tableGroupCount(d *tableDetail, group tableDetailGroup) int {
	switch group {
	case tableGroupColumns:
		return len(d.cols)
	case tableGroupIndexes:
		return len(d.idx)
	case tableGroupForeignKeys:
		return len(d.fks)
	case tableGroupTriggers:
		return len(d.trigs)
	}
	return 0
}

// ensureTableDetail 在表/视图第一次展开时取回字段/索引/外键/触发器；之后走缓存。
func (a *root) ensureTableDetail(p app.ConnProfile, schema string, o engine.DBObject) *tableDetail {
	base := objectTreeKey(p.ID, schema)
	key := tableDetailKey(base, o)
	if d, ok := a.tree.TableDetails[key]; ok {
		return d
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return nil
	}
	if a.tree.TableDetails == nil {
		a.tree.TableDetails = map[string]*tableDetail{}
	}
	d := &tableDetail{loading: true, errs: map[tableDetailGroup]string{}}
	a.tree.TableDetails[key] = d
	gen := a.tree.Gen
	caps := sess.Caps()
	triggers := (o.Kind == engine.ObjectTable || o.Kind == engine.ObjectView) && tableTriggersSupported(p.Kind)
	var (
		cols  []engine.Column
		idx   []engine.Index
		fks   []engine.ForeignKey
		trigs []engine.DBObject
		errs  = map[tableDetailGroup]string{}
	)
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if caps.Has(engine.CapColumns) {
			got, err := engine.ColumnsOf(ctx, sess, schema, o.Name)
			if err != nil && !errors.Is(err, engine.ErrUnsupported) {
				errs[tableGroupColumns] = app.ErrorText(err)
			}
			cols = got
		}
		if o.Kind != engine.ObjectView && caps.Has(engine.CapIndexes) {
			got, err := engine.IndexesOf(ctx, sess, schema, o.Name)
			if err != nil && !errors.Is(err, engine.ErrUnsupported) {
				errs[tableGroupIndexes] = app.ErrorText(err)
			}
			idx = got
		}
		if o.Kind == engine.ObjectTable && caps.Has(engine.CapForeignKeys) {
			got, err := engine.ForeignKeysOf(ctx, sess, schema, o.Name)
			if err != nil && !errors.Is(err, engine.ErrUnsupported) {
				errs[tableGroupForeignKeys] = app.ErrorText(err)
			}
			fks = got
		}
		if triggers {
			all, err := engine.ObjectsOf(ctx, sess, schema, engine.ObjectTrigger)
			if err != nil && !errors.Is(err, engine.ErrUnsupported) {
				errs[tableGroupTriggers] = app.ErrorText(err)
			}
			for _, tr := range all {
				if tr.Owner == o.Name {
					trigs = append(trigs, tr)
				}
			}
		}
	}, func() {
		if gen != a.tree.Gen {
			return
		}
		d.loading, d.errs = false, errs
		d.cols, d.idx, d.fks, d.trigs = cols, idx, fks, trigs
	})
	return d
}

// tableGroups 渲染表/视图下的字段/索引/外键/触发器四个子分组。
func (a *root) tableGroups(p app.ConnProfile, schema, base string, o engine.DBObject, depth int) {
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return
	}
	d := a.ensureTableDetail(p, schema, o)
	if d == nil {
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
		treeGroupRow(label, open, depth, g.icon, g.color, nil)
		if !*open {
			continue
		}
		switch {
		case d.loading:
			treeInfoRow(locales.ViewerLoading(), depth+1, s.Palette.TextMuted)
		case d.errs[g.group] != "":
			treeInfoRow(d.errs[g.group], depth+1, s.Palette.Danger)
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
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): ClickModifiers is gone: in the element's .OnClick, ui.Current().Modifiers() returns the keys its click was made with
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if legacyClicked(row) && legacyClickModifiers(row)&ui.Ctrl != 0 && !legacyDoubleClicked(row) {
			a.showDDL(p, obj)
		}
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if legacyDoubleClicked(row) {
			a.showDDL(p, obj)
		}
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
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, col := range d.cols {
			row := treeRowBase(col.Name).Style(s.PaddingStart(pad))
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
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, ix := range d.idx {
			ix := ix
			row := treeRowBase(ix.Name).Style(s.PaddingStart(pad))
			row.Children(func() {
				// TODO(mygo 1.0): .TextColor(objectKindColor(engine.ObjectIndex)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, fk := range d.fks {
			ref := fk.RefTable + "." + fk.RefColumn
			if fk.RefSchema != "" {
				ref = fk.RefSchema + "." + ref
			}
			row := treeRowBase(fk.Column).Style(s.PaddingStart(pad))
			row.Children(func() {
				ui.Icon(iconPlan).Style(s.FontSize(13), s.TextColor(s.Palette.Warning))
				ui.Text(fk.Column).Style(s.SingleLine(true))
				ui.Spacer()
				ui.Text("→ "+ref).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
		}
	case tableGroupTriggers:
		ddl := objectKindSupportsDDL(p.Kind, engine.ObjectTrigger)
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, tr := range d.trigs {
			tr := tr
			row := treeRowBase(tr.Name).Style(s.PaddingStart(pad))
			row.Children(func() {
				// TODO(mygo 1.0): .TextColor(objectKindColor(engine.ObjectTrigger)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(iconTrigger).Style(s.FontSize(13), s.TextColor(objectKindColor(engine.ObjectTrigger)))
				ui.Text(tr.Name).Style(s.SingleLine(true))
				ui.Spacer()
			})
			ddlRow(row, engine.DBObject{Kind: engine.ObjectTrigger, Name: tr.Name, Schema: schema, Owner: o.Name}, ddl)
		}
	}
}

// objectIsRelation 报告对象是否承载数据、可以打开数据视图标签。
func objectIsRelation(k engine.ObjectKind) bool {
	return k == engine.ObjectTable || k == engine.ObjectView || k == engine.ObjectMaterializedView
}

// objectDetail 是对象行的次要信息：触发器的所属表、例程的参数签名。
func objectDetail(o engine.DBObject) string {
	switch {
	case o.Owner != "":
		return o.Owner
	case o.Signature != "":
		return "(" + o.Signature + ")"
	}
	return ""
}

// objectCallTemplate 为函数/存储过程生成可编辑的调用模板；其他类型返回空。
func objectCallTemplate(connKind string, o engine.DBObject) string {
	name := qualifiedName(connKind, o)
	switch o.Kind {
	case engine.ObjectFunction:
		return "SELECT " + name + "();"
	case engine.ObjectProcedure:
		return "CALL " + name + "();"
	}
	return ""
}

// objectSequenceNextvalSQL 生成取下一个序列值的 SQL；引号引用整体名，兼容混合大小写。
func objectSequenceNextvalSQL(connKind string, o engine.DBObject) string {
	return "SELECT nextval(" + engine.QuoteString(connKind, qualifiedName(connKind, o)) + ");"
}

// objectSequenceValueSQL 生成查看序列当前值/是否已调用的 SQL。
func objectSequenceValueSQL(connKind string, o engine.DBObject) string {
	return "SELECT last_value, is_called FROM " + qualifiedName(connKind, o) + ";"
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
		treeGroupRow(label, open, depth, g.icon, objectKindColor(g.kind), nil)
		if !*open {
			continue
		}
		a.ensureObjectPage(p, schema, kind)
		a.objectLeaves(p, schema, base, kind, depth+1)
	}
}

// objectLeaves 渲染某组已加载的对象，以及加载中/失败/继续加载行。
func (a *root) objectLeaves(p app.ConnProfile, schema, base string, kind engine.ObjectKind, depth int) {
	groupKey := objectGroupKey(base, kind)
	if err := a.tree.Err[groupKey]; err != "" {
		treeInfoRow(err, depth, s.Palette.Danger)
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
		treeInfoRow(locales.TreeLoading(), depth, s.Palette.TextMuted)
	}
	ddl := objectKindSupportsDDL(p.Kind, kind)
	for _, o := range objs {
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
			ix, ixLoaded = a.ensureIndexMeta(p, schema, obj)
		}
		leaf := treeRowBase(obj.Name).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
		if tip := objectTooltip(obj); tip != "" {
			leaf.Tooltip(tip)
		} else if ixLoaded && ix.Predicate != "" {
			leaf.Tooltip(ix.Predicate)
		}
		if a.tree.Selected == selKey {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			leaf.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
		}
		leaf.Children(func() {
			if open != nil {
				arrow := locales.FolderExpand(obj.Name)
				if *open {
					arrow = locales.FolderCollapse(obj.Name)
				}
				// TODO(mygo 1.0): this handler changes *open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				treeArrow(arrow, *open).OnClick(func() {
					*open = !*open
				})
			}
			if obj.Kind == engine.ObjectIndex {
				indexRowChildren(obj.Name, ix, ixLoaded)
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if icon := objectKindIcon(obj.Kind); icon != nil {
				// TODO(mygo 1.0): .TextColor(objectKindColor(obj.Kind)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon).Style(s.FontSize(15), s.TextColor(objectKindColor(obj.Kind)))
			}
			ui.Text(obj.Name).Style(s.SingleLine(true))
			ui.Spacer()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if detail := objectDetail(obj); detail != "" {
				ui.Text(detail).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
		})
		// TODO(mygo 1.0): this handler changes a.tree.Selected, a.selConn, a.selObj, a.hasSelObj, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		leaf.OnClick(func() {
			a.tree.Selected = selKey
			a.selConn, a.selObj, a.hasSelObj = p, obj, true
			// Ctrl+点击直接打开 DDL；双击的第二下跳过，避免一次双击发出两次请求。
			// TODO(mygo 1.0): ClickModifiers is gone: in the element's .OnClick, ui.Current().Modifiers() returns the keys its click was made with
			// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
			if legacyClickModifiers(leaf)&ui.Ctrl != 0 && !legacyDoubleClicked(leaf) && ddl {
				a.showDDL(p, obj)
			}
		})
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if legacyDoubleClicked(leaf) {
			if objectIsRelation(obj.Kind) {
				a.openViewerTab(p, obj)
			} else if ddl {
				a.showDDL(p, obj)
			}
		}
		leaf.ContextMenu(func(m *ui.Menu) {
			if objectIsRelation(obj.Kind) {
				m.Item(locales.TreePreviewData()).OnClick(func() {
					a.openViewerTab(p, obj)
				})
				m.Item(locales.TreeInsertPreviewSQL()).OnClick(func() {
					a.previewObject(p, obj)
				})
			}
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if ddl && legacyChosen(m.Item(locales.TreeViewDDL())) {
				a.showDDL(p, obj)
			}
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if obj.Kind == engine.ObjectTable && legacyChosen(m.Item(locales.TreeViewStats())) {
				a.showStats(p, obj)
			}
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if call := objectCallTemplate(p.Kind, obj); call != "" && legacyChosen(m.Item(locales.TreeInsertCallTemplate())) {
				a.insertSQLForConn(p, call, locales.TreePreviewConsole(obj.Name))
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
	if searching {
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if total, ok := a.treeCountOf(base, kind); ok && len(objs) < total {
		if len(objs) >= objectMaxLoaded {
			treeInfoRow(locales.TreeShownFirst(len(objs), total), depth, s.Palette.TextMuted)
			return
		}
		label := locales.TreeLoadMore(len(objs), total)
		row := treeRowBase(label).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
		row.Children(func() {
			ui.Text(label).Style(s.SingleLine(true))
			ui.Spacer()
		})
		row.OnClick(func() {
			a.loadObjectPage(p, schema, kind, false)
		})
	}
}

// previewObject 双击对象预览数据：优先复用该数据源已有的控制台，
// 没有控制台时才新建，避免堆出大量只有一句 SQL 的标签。
//
//   - 当前激活的就是该数据源的控制台：直接在它的光标处追加；
//   - 该数据源已有控制台：追加到第一个控制台保存的光标处并跳过去；
//   - 一个都没有：新建控制台。
//
// 只插入 SQL，不自动执行。
func (a *root) previewObject(p app.ConnProfile, o engine.DBObject) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	a.connectAsync(p, func(err error) {
		if err != nil {
			return // 建连失败已由 setSessionErr 弹出 toast
		}
		a.previewObjectNow(p, o)
	})
}

// insertSQLForConn 把一段 SQL 追加到该数据源自己的控制台：
// 当前激活的控制台属于它时留在原地，否则用它已有控制台里第一个，
// 一个都没有才新建。找不到连接库时什么也不做。
func (a *root) insertSQLForConn(p app.ConnProfile, sql, consoleName string) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if recs := m.ConsolesOf(p.ID); len(recs) > 0 {
		target := recs[0]
		if cur, ok := a.store.GetConsole(a.tabs.ActiveConsole); ok && cur.ConnectionID == p.ID {
			target = cur
		}
		a.deferActivateConsole(target.ID, sql)
		return
	}
	rec, err := m.Create(p.ID, consoleName)
	if err != nil {
		a.reportBackgroundError(locales.TreePreviewFailed(err.Error()))
		return
	}
	a.deferActivateConsole(rec.ID, sql)
}

// previewObjectNow 是 previewObject 建连之后的部分：只插 SQL，不自动执行。
func (a *root) previewObjectNow(p app.ConnProfile, o engine.DBObject) {
	sql := "SELECT * FROM " + qualifiedName(p.Kind, o) + " LIMIT 200;"
	a.insertSQLForConn(p, sql, locales.TreePreviewConsole(o.Name))
}

// showDDL 取对象的 DDL 并弹窗（headless 同步，有窗口时后台 + Update）。
func (a *root) showDDL(p app.ConnProfile, o engine.DBObject) {
	a.connectAsync(p, func(err error) {
		if err != nil {
			return // 建连失败已由 setSessionErr 弹出 toast
		}
		a.loadObjectDDL(p, o)
	})
}

// fetchObjectDDL 读取对象 DDL：supported=false 表示驱动不支持该能力。
// Ctrl+Q 弹窗与表视图 DDL 页共用，保证两处内容一致。
func fetchObjectDDL(ctx context.Context, sess engine.Session, o engine.DBObject) (string, bool, error) {
	if sess == nil {
		return "", false, nil
	}
	if !sess.Caps().Has(engine.CapObjectDDL) {
		return "", false, nil
	}
	ddl, err := engine.ObjectDDLOf(ctx, sess, o.Schema, o)
	if errors.Is(err, engine.ErrUnsupported) {
		return "", false, nil
	}
	return ddl, true, err
}

// loadObjectDDL 在会话就绪后读 DDL；headless 同步，有窗口时后台 + Update。
func (a *root) loadObjectDDL(p app.ConnProfile, o engine.DBObject) {
	sess := a.sessionFor(p.ID)
	var (
		ddl       string
		supported bool
		err       error
	)
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ddl, supported, err = fetchObjectDDL(ctx, sess, o)
	}, func() {
		if !supported {
			a.setDDLNote(o.Name, locales.TreeDDLUnsupported())
			return
		}
		if err != nil {
			a.setDDLNote(o.Name, locales.TreeDDLFailed(app.ErrorText(err)))
			app.LogWarn("ddl", "load failed", "object", o.Name, "err", err.Error())
			return
		}
		a.setDDL(p.Kind, o.Name, ddl)
	})
}

// DDL 弹窗的固定尺寸：正文是可滚动编辑器，面板不随 DDL 长短跳动。
const (
	ddlPanelWidth  = 760
	ddlPanelHeight = 520
)

// ddlConnForCaret 找出「编辑器光标查 DDL」要用的连接：
// 优先激活控制台所属的连接（用户多半正对着控制台），其次左侧树选中的连接。
func (a *root) ddlConnForCaret() (app.ConnProfile, bool) {
	if id := a.activeConnID(); id != "" && a.store != nil {
		if p, ok := a.store.Get(id); ok {
			return p, true
		}
	}
	if a.selConn.ID != "" {
		return a.selConn, true
	}
	return app.ConnProfile{}, false
}

// viewDDLFromEditor 尝试「按 Ctrl+Q 时查光标处的表」：成功返回 true。
// 失败时不弹任何东西（左侧树选中对象那条路还能走）。
func (a *root) viewDDLFromEditor() bool {
	return a.viewDDLForWord(editorWordAtCaret(a.code))
}

// viewDDLForWord 查一个标识符的 DDL：Ctrl+Q（光标处）与编辑器 Ctrl+点击共用同一条路径，
// 包括「只认已知表/视图」的过滤。空词或不成功时不弹任何东西。
func (a *root) viewDDLForWord(word string) bool {
	if word == "" {
		return false
	}
	p, ok := a.ddlConnForCaret()
	if !ok {
		return false
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return false
	}
	if !sess.Caps().Has(engine.CapObjectDDL) {
		return false
	}
	// 对象树/补全目录已加载时先确认光标处的词确实是个表/视图，
	// 免得把 select / 列名也当表名去查、弹一个「未找到」出来。
	kind := engine.ObjectTable
	if known := a.knownObjects(p.ID); known != nil {
		k, ok := known[strings.ToLower(word)]
		if !ok {
			return false
		}
		kind = k
	}
	a.showDDL(p, engine.DBObject{Kind: kind, Name: word, Schema: a.tree.ConnSchema[p.ID]})
	return true
}

// onEditorDefinition 是编辑器 Ctrl+点击 / F12 的回调：把指针下的标识符当表名查 DDL，
// 行为与光标停在该词上按 Ctrl+Q 一致；不是已知表/视图时什么也不做。
func (a *root) onEditorDefinition(offset int) {
	if a.code == nil {
		return
	}
	a.viewDDLForWord(editorWordAt(a.code, offset))
}

// knownObjects 返回该连接已知的表/视图名（小写）与类型；
// 树和补全目录都没加载时返回 nil。
func (a *root) knownObjects(connID string) map[string]engine.ObjectKind {
	key, _ := a.completionScope(connID)
	out := map[string]engine.ObjectKind{}
	if a.session.Catalog != nil {
		if tables, views, ok := a.session.Catalog.objects(key); ok {
			for _, n := range views {
				out[strings.ToLower(n)] = engine.ObjectView
			}
			for _, n := range tables {
				out[strings.ToLower(n)] = engine.ObjectTable
			}
		}
	}
	if m := a.tree.Data[key]; m != nil {
		for _, kind := range []engine.ObjectKind{engine.ObjectTable, engine.ObjectView, engine.ObjectMaterializedView} {
			for _, o := range m[kind] {
				out[strings.ToLower(o.Name)] = kind
			}
		}
	}
	if len(out) == 0 {
		return nil // 加载过但还空，当作未知
	}
	return out
}

// editorWordAtCaret 从编辑器的光标位置提取标识符（表名/列名）。
func editorWordAtCaret(c *codeEditor) string {
	text := c.Text()
	_, caretRune := c.CaretRunes()
	return editorWordAt(c, runeToByte(text, caretRune))
}

// editorWordAt 从字节偏移提取它所在的标识符；指针可能停在词的任意位置
// （甚至词中间），所以向前后各扫一次完整词边界。偏移越界时夹紧。
func editorWordAt(c *codeEditor, pos int) string {
	text := c.Text()
	if pos < 0 {
		pos = 0
	}
	if pos > len(text) {
		pos = len(text)
	}
	for pos > 0 && pos < len(text) && !utf8.RuneStart(text[pos]) {
		pos-- // 落在多字节字符中间时回到该字符起点
	}

	end := pos
	for end < len(text) {
		r, size := utf8.DecodeRuneInString(text[end:])
		if !isIdentRune(r) {
			break
		}
		end += size
	}
	start := pos
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:start])
		if !isIdentRune(r) {
			break
		}
		start -= size
	}
	if start == end {
		return ""
	}
	return text[start:end]
}

// isIdentRune 判断 rune 是否为 SQL 标识符合法字符（字母数字下划线）。
func isIdentRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
		r >= '0' && r <= '9' || r == '_'
}

// ddlViewState 返回 DDL 只读编辑器状态（首次用时创建）：SQL 高亮、可选中复制。
func (a *root) ddlViewState() *myeditor.State {
	if a.modal.DDLState == nil {
		buf := myeditor.NewBuffer("")
		buf.SetLanguage(sqlLanguageForKind(a.connKind()))
		a.modal.DDLState = &myeditor.State{
			Buffer:       buf,
			ReadOnly:     true,
			LineNumbers:  myeditor.LineNumbersOff,
			NoActiveLine: true,
			NoFolding:    true,
		}
	}
	return a.modal.DDLState
}

// setDDL 把格式化后的 DDL 装进只读高亮视图并打开弹窗。
func (a *root) setDDL(kind, title, ddl string) {
	a.modal.DDLTitle, a.modal.DDLText, a.modal.DDLOpen = title, ddl, true
	text := app.FormatSQL(kind, ddl)
	st := a.ddlViewState()
	st.Buffer.Reset(text)
	// 每次打开都从顶部看：编辑器状态跨弹窗复用，滚动位置不能跟着上一次的表走。
	st.SetScrollY(0)
}

// setDDLNote 在弹窗里显示一行提示（不支持 / 读取失败），不做格式化。
func (a *root) setDDLNote(title, msg string) {
	a.modal.DDLTitle, a.modal.DDLText, a.modal.DDLOpen = title, msg, true
	st := a.ddlViewState()
	st.Buffer.Reset(msg)
	st.SetScrollY(0)
}

// ddlPanel 渲染 DDL 弹窗：只读 SQL 编辑器支持高亮与部分选中复制。
func (a *root) ddlPanel() {
	c := ui.Current()
	if !a.modal.DDLOpen {
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.modal.DDLOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.modal.DDLOpen, func() {
		ui.Text(locales.TreeDDLTitle(a.modal.DDLTitle)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
		myeditor.View(a.ddlViewState()).Style(s.Width(s.Fill), s.Height(ddlPanelHeight-110))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(locales.TreeCopyAll()).Tooltip(locales.TreeCopyAllTip()).
				OnClick(func() {
					c.WriteClipboard(a.modal.DDLState.Buffer.String())
				})
			// TODO(mygo 1.0): this handler changes a.modal.DDLOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				a.modal.DDLOpen = false
			})
		})
	}).Style(s.Width(ddlPanelWidth), s.Height(ddlPanelHeight))
}

// qualifiedName 按对象所在的 schema 生成引用名（跨 schema 预览/DDL 用）。
func qualifiedName(kind string, o engine.DBObject) string {
	if o.Schema != "" {
		return app.QuoteIdent(kind, o.Schema) + "." + app.QuoteIdent(kind, o.Name)
	}
	return app.QuoteIdent(kind, o.Name)
}
