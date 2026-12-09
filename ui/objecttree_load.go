package ui

import (
	"context"
	"errors"
	"time"

	s "github.com/egoist/mygo/style"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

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
	// 重载后树里已展开的连接/分组要重新装载；视图不再在构建期补加载。
	if a.store != nil {
		for _, p := range a.store.List() {
			if a.tree.Expand[p.ID] {
				a.ensureConnTree(p)
			}
		}
		a.ensureSearchObjects()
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
	return a.tree.countOf(base, kind)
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
	a.expandConn(p)
	// 建连是异步的：已经连着就立即装载；否则 finishConnect 会再触发一次。
	a.ensureConnTree(p)
	a.bumpConnState()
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
		a.expandConn(p)
		a.ensureConnTree(p)
	}
	a.bumpConnState()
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
		if a.tree.isOpen(objectGroupKey(base, engine.ObjectIndex), false) {
			a.ensureIndexMetas(p, schema)
		}
		a.saveMetaCache(p)
		a.bumpConnState()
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
		a.bumpConnState()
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
		if kind == engine.ObjectIndex && a.tree.isOpen(objectGroupKey(base, kind), false) {
			a.ensureIndexMetas(p, schema)
		}
		a.saveMetaCache(p)
		a.bumpConnState()
		// 搜索要覆盖整组对象名：这一页满了就继续拉下一页，直到上限。
		if a.objSearchActive() && len(objs) == limit {
			a.loadObjectPage(p, schema, kind, false)
		}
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

// ensureConnTree 在数据源展开（或连接完成）时装载这一层：schema 列表、
// 计数，以及已经展开的 schema/类型分组。视图构建不再触发加载，只读模型。
func (a *root) ensureConnTree(p app.ConnProfile) {
	if a.sessionFor(p.ID) == nil {
		return
	}
	a.loadMetaCache(p)
	if a.tree.MetaCacheStale[p.ID] {
		a.refreshStaleMeta(p)
	}
	if _, ok := a.schemaLister(p); ok {
		a.ensureSchemas(p)
		a.ensureOpenSchemas(p)
	} else {
		a.ensureObjectCounts(p, "")
		a.ensureOpenKindGroups(p, "")
	}
	// 搜索期间连上/重连的数据源也要补齐对象名，否则搜不到未展开的分组。
	a.ensureSearchObjects()
}

// ensureSearchObjects 在对象搜索时加载已连接数据源的对象名：搜索不应依赖
// 用户先手动展开连接和表分组。未连接的数据源不在这里建连。
func (a *root) ensureSearchObjects() {
	if a.store == nil || !a.objSearchActive() {
		return
	}
	for _, p := range a.store.List() {
		if a.sessionFor(p.ID) == nil {
			continue
		}
		if _, ok := a.schemaLister(p); ok {
			a.ensureSchemas(p)
			for _, schema := range a.tree.Schemas[p.ID] {
				a.ensureSearchSchema(p, schema)
			}
			continue
		}
		a.ensureSearchSchema(p, "")
	}
}

// ensureSearchSchema 为某 schema 下的每个对象分组装载搜索所需的数据
// （计数 + 分页；分组已加载完时是空操作）。
func (a *root) ensureSearchSchema(p app.ConnProfile, schema string) {
	meta, ok := engine.Meta(p.Kind)
	if !ok {
		return
	}
	a.ensureObjectCounts(p, schema)
	for _, ot := range meta.ObjectTypes {
		if ot.Kind == engine.ObjectIndex {
			continue
		}
		a.loadObjectPage(p, schema, ot.Kind, false)
	}
}

// ensureOpenSchemas 刷新所有已展开 schema 节点的计数与展开的类型分组。
func (a *root) ensureOpenSchemas(p app.ConnProfile) {
	for _, schema := range a.tree.Schemas[p.ID] {
		if a.tree.isOpen(schemaNodeKey(p.ID, schema), false) {
			a.ensureSchemaTree(p, schema)
		}
	}
}

// ensureSchemaTree 在 schema 节点展开时装载该 schema 的计数与已展开分组。
func (a *root) ensureSchemaTree(p app.ConnProfile, schema string) {
	a.ensureObjectCounts(p, schema)
	a.ensureOpenKindGroups(p, schema)
}

// ensureOpenKindGroups 只刷新已经展开的对象类型分组，避免遍历整棵树。
func (a *root) ensureOpenKindGroups(p app.ConnProfile, schema string) {
	meta, ok := engine.Meta(p.Kind)
	if !ok {
		return
	}
	base := objectTreeKey(p.ID, schema)
	for _, ot := range meta.ObjectTypes {
		if ot.Kind == engine.ObjectIndex {
			continue
		}
		if a.tree.isOpen(objectGroupKey(base, ot.Kind), false) {
			a.ensureKindGroup(p, schema, ot.Kind)
		}
	}
}

// ensureKindGroup 在对象类型分组展开时拉第一页；索引组额外补每条索引的元数据。
func (a *root) ensureKindGroup(p app.ConnProfile, schema string, kind engine.ObjectKind) {
	a.ensureObjectPage(p, schema, kind)
	if kind == engine.ObjectIndex {
		a.ensureIndexMetas(p, schema)
	}
}

// ensureIndexMetas 给已加载的同级索引补字段/唯一性等元数据（只在索引组展开时做）。
func (a *root) ensureIndexMetas(p app.ConnProfile, schema string) {
	for _, o := range a.tree.objects(objectTreeKey(p.ID, schema), engine.ObjectIndex) {
		a.ensureIndexMeta(p, schema, o)
	}
}

// loadGroupsIn 保留为同步入口（测试/兼容）：取计数并把每个类型的第一页装好。
func (a *root) loadGroupsIn(p app.ConnProfile, schema string) {
	a.ensureObjectCounts(p, schema)
	for _, g := range objectKindsFor(p.Kind) {
		a.ensureObjectPage(p, schema, g.kind)
	}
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
