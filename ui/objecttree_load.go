package ui

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func (a *root) reloadTree() {
	a.tree.Gen++
	a.ai.DDL = nil
	a.ai.Relations = nil
	a.tree.update(func(st *treeState) {
		st.Data = nil
		st.Counts = nil
	})
	a.tree.TableDetails = nil
	a.tree.IndexMeta = nil
	a.tree.IndexLoading = nil
	a.tree.Loading = nil
	a.tree.PageStarted = nil
	a.tree.GroupStale = nil
	a.tree.Schemas = map[string][]string{}
	a.tree.Keyspace = map[string]*keyspaceState{}
	a.tree.KeyspaceStats = map[string]engine.KeyspaceStat{}
	a.tree.KeyspaceStatsLoading = map[string]bool{}
	a.tree.KeyspaceStatsTried = map[string]bool{}
	a.tree.SchemaLoading = map[string]bool{}
	a.tree.MetaCacheTried = nil
	a.tree.MetaCacheLoading = nil
	a.tree.MetaCacheStale = nil
	a.tree.GroupDone = nil
	a.tree.MetaRetries = nil
	a.tree.TableDetailStale = nil
	a.tree.Err = nil
	// 顶部刷新只重建内存视图；磁盘缓存只有右键「刷新元数据」才废弃。
	// 重载后树里已展开的连接/分组要重新装载；视图不再在构建期补加载。
	if a.store != nil {
		for _, p := range a.store.List() {
			if a.shouldEnsureConnTree(p) {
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
	meta := kindMeta(p.Kind)
	if meta.Caps.Has(engine.CapResources) && meta.Console == engine.SyntaxNone {
		a.tree.setConnExpanded(p.ID, false)
		a.openResourceTab(p)
		a.connectAsync(p, func(err error) {
			if err == nil {
				a.resourceConnReady(p.ID)
			}
		})
		a.connChanged()
		return
	}
	a.tree.setConnExpanded(p.ID, true)
	if a.tree.Err != nil {
		delete(a.tree.Err, p.ID) // 重连后旧的报错不再作数
	}
	a.expandConn(p)
	// 建连是异步的：已经连着就立即装载；否则 finishConnect 会再触发一次。
	// 资源类插件不使用对象树，展开只显示控制台与资源浏览入口。
	if !meta.Caps.Has(engine.CapResources) {
		a.ensureConnTree(p)
	}
	a.connChanged()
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
	meta := kindMeta(p.Kind)
	if meta.Caps.Has(engine.CapResources) && meta.Console == engine.SyntaxNone {
		a.openResourceTab(p)
		a.connectAsync(p, func(err error) {
			if err == nil {
				a.resourceConnReady(p.ID)
			}
		})
		return
	}
	open := !a.tree.connExpanded(p.ID)
	a.tree.setConnExpanded(p.ID, open)
	if open {
		if a.tree.Err != nil {
			delete(a.tree.Err, p.ID)
		}
		a.expandConn(p)
		if !meta.Caps.Has(engine.CapResources) {
			a.ensureConnTree(p)
		}
	}
	a.connChanged()
}

// shouldEnsureConnTree 报告建连完成后是否要装载对象树：资源类插件展示的是
// 控制台与资源标签，不走对象树加载。
func (a *root) shouldEnsureConnTree(p app.ConnProfile) bool {
	return a.tree.connExpanded(p.ID) && !kindMeta(p.Kind).Caps.Has(engine.CapResources)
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
	ctx, cancel := context.WithTimeout(context.Background(), metaQueryTimeout)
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
	if _, ok := a.tree.data()[base]; ok {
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
		counts := map[engine.ObjectKind]int{}
		for kind, objs := range data {
			counts[kind] = len(objs)
			if a.tree.GroupDone == nil {
				a.tree.GroupDone = map[string]bool{}
			}
			a.tree.GroupDone[objectGroupKey(base, kind)] = true
			if a.tree.Err != nil {
				delete(a.tree.Err, objectGroupKey(base, kind))
			}
		}
		a.tree.update(func(st *treeState) {
			st.Data[base] = data
			st.Counts[base] = counts
		})
		if a.tree.Err != nil {
			delete(a.tree.Err, base)
			delete(a.tree.Err, base+"|counts")
		}
		if a.tree.isOpen(objectGroupKey(base, engine.ObjectIndex), false) {
			a.ensureIndexMetas(p, schema)
		}
		a.saveMetaCache(p)
		a.connChanged()
	}
	var (
		data map[engine.ObjectKind][]engine.DBObject
		err  error
	)
	a.runBackgroundLight(func() {
		data, err = a.loadAllObjectKinds(p, sess, schema)
	}, func() {
		done(data, err)
	})
}

// ensureObjectCounts 只取各类型数量；有 ObjectCounter 用 count 查询，
// 否则退化为全量加载（内置驱动都已实现计数）。
func (a *root) ensureObjectCounts(p app.ConnProfile, schema string) {
	base := objectTreeKey(p.ID, schema)
	countKey := base + "|counts"
	if _, ok := a.tree.counts()[base]; ok {
		if a.tree.Err[countKey] == "" {
			return
		}
	}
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
		ctx, cancel := context.WithTimeout(context.Background(), metaQueryTimeout)
		defer cancel()
		return engine.ObjectCountsOf(ctx, sess, schema)
	}
	done := func(counts map[engine.ObjectKind]int, err error) {
		delete(a.tree.Loading, countKey)
		if gen != a.tree.Gen {
			return
		}
		if err != nil {
			if metaErrorRetryable(err) && a.metaRetryAllowed(countKey) {
				// 大库/繁忙服务端首次计数超时：后台再试一次，不把错误丢给用户。
				a.deferUI(func() { a.ensureObjectCounts(p, schema) })
				a.connChanged()
				return
			}
			a.setTreeErr(countKey, app.ErrorText(err))
			a.connChanged()
			return
		}
		delete(a.tree.MetaRetries, countKey)
		a.tree.update(func(st *treeState) { st.Counts[base] = counts })
		if a.tree.Err != nil {
			delete(a.tree.Err, countKey)
			delete(a.tree.Err, base)
		}
		a.saveMetaCache(p)
		a.connChanged()
	}
	var (
		counts map[engine.ObjectKind]int
		err    error
	)
	a.runBackgroundLight(func() {
		counts, err = load()
	}, func() {
		done(counts, err)
	})
}

// ensureObjectPage 只在分组第一次展开时加载第一页；之后由视口接近尾部自动续拉
// （最多到 objectAutoLoadCap）或用户点「继续加载」手动追加。
func (a *root) ensureObjectPage(p app.ConnProfile, schema string, kind engine.ObjectKind) {
	groupKey := objectGroupKey(objectTreeKey(p.ID, schema), kind)
	if a.tree.PageStarted == nil {
		a.tree.PageStarted = map[string]bool{}
	}
	if a.tree.GroupDone == nil {
		a.tree.GroupDone = map[string]bool{}
	}
	if a.tree.GroupStale[groupKey] {
		if a.sessionFor(p.ID) == nil {
			return // 还没连上：保留 stale 标记，连上后再刷新
		}
		delete(a.tree.GroupStale, groupKey)
		delete(a.tree.GroupDone, groupKey)
		if a.tree.Err != nil {
			delete(a.tree.Err, groupKey)
		}
		a.loadObjectPage(p, schema, kind, true, false)
		return
	}
	if a.tree.GroupDone[groupKey] {
		return
	}
	// 上次页加载失败：重新展开分组时自动重试，不再需要重连。
	if a.tree.Err[groupKey] != "" {
		delete(a.tree.Err, groupKey)
		delete(a.tree.MetaRetries, groupKey)
		a.loadObjectPage(p, schema, kind, false, false)
		return
	}
	if a.tree.PageStarted[groupKey] {
		return
	}
	if a.sessionFor(p.ID) == nil {
		return // 不留下 started 标记，连上后下一帧再加载
	}
	a.tree.PageStarted[groupKey] = true
	a.loadObjectPage(p, schema, kind, false, false)
}

// loadObjectPage 加载某类型分组的下一页；replace=true 时用第一页替换过期缓存。
// manual=true 表示用户点了「继续加载」：步长 1000，可越过自动上限，直到硬上限。
func (a *root) loadObjectPage(p app.ConnProfile, schema string, kind engine.ObjectKind, replace, manual bool) {
	base := objectTreeKey(p.ID, schema)
	groupKey := objectGroupKey(base, kind)
	if a.tree.Loading == nil {
		a.tree.Loading = map[string]bool{}
	}
	if a.tree.GroupDone == nil {
		a.tree.GroupDone = map[string]bool{}
	}
	if a.tree.Loading[groupKey] {
		return
	}
	if a.tree.GroupDone[groupKey] && !replace && !manual {
		return
	}
	loaded := 0
	if m := a.tree.data()[base]; m != nil && !replace {
		loaded = len(m[kind])
	}
	total, hasTotal := a.treeCountOf(base, kind)
	autoCap := objectAutoLoadCap
	if manual {
		autoCap = objectMaxLoaded
	}
	if !replace && hasTotal && total >= 0 && loaded >= total {
		a.tree.GroupDone[groupKey] = true
		return
	}
	if !replace && loaded >= autoCap {
		a.tree.GroupDone[groupKey] = true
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
	if manual {
		limit = objectManualPage
	}
	if hasTotal && total > 0 && total-loaded < limit {
		limit = total - loaded
	}
	if !replace && loaded+limit > autoCap {
		limit = autoCap - loaded
	}
	if limit <= 0 {
		a.tree.GroupDone[groupKey] = true
		return
	}
	a.tree.Loading[groupKey] = true
	gen := a.tree.Gen
	load := func() ([]engine.DBObject, error) {
		ctx, cancel := context.WithTimeout(context.Background(), metaQueryTimeout)
		defer cancel()
		return engine.ObjectsPageOf(ctx, sess, schema, kind, loaded, limit)
	}
	done := func(objs []engine.DBObject, err error) {
		delete(a.tree.Loading, groupKey)
		if gen != a.tree.Gen {
			return
		}
		if err != nil {
			if metaErrorRetryable(err) && a.metaRetryAllowed(groupKey) {
				a.deferUI(func() { a.loadObjectPage(p, schema, kind, replace, manual) })
				a.connChanged()
				return
			}
			a.setTreeErr(groupKey, app.ErrorText(err))
			a.connChanged()
			return
		}
		delete(a.tree.MetaRetries, groupKey)
		if a.tree.Err != nil {
			delete(a.tree.Err, groupKey)
		}
		a.tree.update(func(st *treeState) {
			if st.Data[base] == nil {
				st.Data[base] = map[engine.ObjectKind][]engine.DBObject{}
			}
			if replace {
				st.Data[base][kind] = objs
			} else {
				st.Data[base][kind] = append(st.Data[base][kind], objs...)
			}
		})
		loadedNow := len(a.tree.data()[base][kind])
		// 短页、到达服务端计数、或到自动上限都视为这一轮加载结束。
		doneNow := len(objs) < limit
		if hasTotal && total >= 0 && loadedNow >= total {
			doneNow = true
		}
		if loadedNow >= autoCap {
			doneNow = true
		}
		if doneNow {
			a.tree.GroupDone[groupKey] = true
		} else {
			delete(a.tree.GroupDone, groupKey)
		}
		if kind == engine.ObjectIndex && a.tree.isOpen(objectGroupKey(base, kind), false) {
			a.ensureIndexMetas(p, schema)
		}
		a.saveMetaCache(p)
		a.connChanged()
		// 搜索要覆盖整组对象名：这一页满了就继续拉下一页，直到硬上限。
		if !a.tree.GroupDone[groupKey] && a.objSearchActive() && len(objs) == limit {
			a.loadObjectPage(p, schema, kind, false, true)
		}
	}
	var (
		objs []engine.DBObject
		err  error
	)
	a.runBackgroundLight(func() {
		objs, err = load()
	}, func() {
		done(objs, err)
	})
}

// metaRetryAllowed 给一次自动重试机会；同一键只重试 objectAutoRetries 次。
func (a *root) metaRetryAllowed(key string) bool {
	if a.tree.MetaRetries == nil {
		a.tree.MetaRetries = map[string]int{}
	}
	if a.tree.MetaRetries[key] >= objectAutoRetries {
		return false
	}
	a.tree.MetaRetries[key]++
	return true
}

// metaErrorRetryable 报告元数据错误是否值得自动重试：只重试超时与典型网络瞬时错误，
// 权限/语法/不支持这类错误重试没有意义。
func metaErrorRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, frag := range []string{
		"timeout", "deadline exceeded", "i/o timeout",
		"connection reset", "broken pipe", "connection refused",
	} {
		if strings.Contains(msg, frag) {
			return true
		}
	}
	return false
}

// retryTreeBase 重试连接/默认 schema 层：没连上先重连；schema 列表失败重取列表，
// 否则重取计数与已展开分组。已加载对象保留在树上。
func (a *root) retryTreeBase(p app.ConnProfile, schema string) {
	base := objectTreeKey(p.ID, schema)
	schemaErr := a.tree.Err[p.ID] != ""
	delete(a.tree.Err, base)
	delete(a.tree.Err, base+"|counts")
	delete(a.tree.Err, p.ID)
	delete(a.tree.MetaRetries, base+"|counts")
	if a.sessionFor(p.ID) == nil {
		a.expandConnAndTree(p)
		return
	}
	_, schemaLister := a.schemaLister(p)
	if schemaErr && schemaLister {
		delete(a.tree.Schemas, p.ID)
		delete(a.tree.MetaCacheTried, p.ID)
		a.ensureSchemas(p)
		a.ensureOpenSchemas(p)
		a.connChanged()
		return
	}
	a.tree.update(func(st *treeState) { delete(st.Counts, base) })
	a.ensureObjectCounts(p, schema)
	a.ensureOpenKindGroups(p, schema)
	a.connChanged()
}

// retryTreeCounts 只重取某 schema 的对象计数；分组正文与缓存保留。
func (a *root) retryTreeCounts(p app.ConnProfile, schema string) {
	base := objectTreeKey(p.ID, schema)
	countKey := base + "|counts"
	delete(a.tree.Err, countKey)
	delete(a.tree.MetaRetries, countKey)
	a.tree.update(func(st *treeState) { delete(st.Counts, base) })
	a.ensureObjectCounts(p, schema)
	a.connChanged()
}

// retryObjectGroup 从当前 offset 重试某类型分组：已加载的行不丢。
func (a *root) retryObjectGroup(p app.ConnProfile, schema string, kind engine.ObjectKind) {
	groupKey := objectGroupKey(objectTreeKey(p.ID, schema), kind)
	delete(a.tree.Err, groupKey)
	delete(a.tree.Loading, groupKey)
	delete(a.tree.MetaRetries, groupKey)
	delete(a.tree.GroupDone, groupKey)
	a.loadObjectPage(p, schema, kind, false, false)
	a.connChanged()
}

// ensureConnTree 在数据源展开（或连接完成）时装载这一层：schema 列表、
// 计数，以及已经展开的 schema/类型分组。视图构建不再触发加载，只读模型。
func (a *root) ensureConnTree(p app.ConnProfile) {
	// 缓存先铺：连接失败/超时也必须看到上次的树，而不是一行错误。
	a.loadMetaCache(p)
	if a.sessionFor(p.ID) == nil {
		return
	}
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
		a.loadObjectPage(p, schema, ot.Kind, false, true)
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
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), metaQueryTimeout)
		defer cancel()
		list, err := engine.IndexesOf(ctx, sess, metadataSchema(schema, o), o.Owner)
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
			a.connChanged()
			return
		}
		a.tree.IndexMeta[key] = idx
		a.connChanged()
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

// objectDetailRows 返回一个对象行之后、展开的表/视图详情占用的行数。
// 必须与 tableGroups 实际构建的行数严格一致，窗口化才能算准占位高度。
func (a *root) objectDetailRows(p app.ConnProfile, base string, o engine.DBObject) int {
	if !objectIsRelation(o.Kind) {
		return 0
	}
	detailKey := tableDetailKey(base, o)
	if !a.tree.isOpen(detailKey, false) {
		return 0
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return 0
	}
	d := a.tree.detailOf(detailKey)
	if d == nil {
		return 1 // 「加载中」一行
	}
	n := 0
	for _, g := range a.tableGroupSpecs(p, o, sess.Caps()) {
		n++ // 子分组标题
		if !a.tree.isOpen(detailKey+"|"+strconv.Itoa(int(g.group)), false) {
			continue
		}
		if d.loading || d.errs[g.group] != "" {
			n++ // 「加载中」或错误行
			continue
		}
		n += tableGroupCount(d, g.group)
	}
	return n
}

// retryTableDetail 丢弃失败的表详情缓存并重取字段/索引/外键/触发器。
func (a *root) retryTableDetail(p app.ConnProfile, schema string, o engine.DBObject) {
	base := objectTreeKey(p.ID, schema)
	key := tableDetailKey(base, o)
	delete(a.tree.TableDetails, key)
	delete(a.tree.TableDetailStale, key)
	a.ensureTableDetail(p, schema, o)
	a.connChanged()
}

// ensureTableDetail 在表/视图第一次展开时取回字段/索引/外键/触发器；之后走缓存。
// 过期缓存先显示，展开时后台刷新。
func (a *root) ensureTableDetail(p app.ConnProfile, schema string, o engine.DBObject) *tableDetail {
	base := objectTreeKey(p.ID, schema)
	key := tableDetailKey(base, o)
	if d, ok := a.tree.TableDetails[key]; ok {
		if !d.refreshing && (a.tree.TableDetailStale[key] || len(d.errs) > 0) {
			delete(a.tree.TableDetailStale, key)
			d.refreshing = true
			a.fetchTableDetail(p, schema, o, d, true)
		}
		return d
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return nil
	}
	if a.tree.TableDetails == nil {
		a.tree.TableDetails = map[string]*tableDetail{}
	}
	delete(a.tree.TableDetailStale, key)
	d := &tableDetail{loading: true, errs: map[tableDetailGroup]string{}}
	a.tree.TableDetails[key] = d
	a.fetchTableDetail(p, schema, o, d, false)
	return d
}

// fetchTableDetail 在后台取字段/索引/外键/触发器。refresh 为真时为过期缓存刷新：
// 旧内容继续显示，失败的分组保留旧数据。
func (a *root) fetchTableDetail(p app.ConnProfile, schema string, o engine.DBObject, d *tableDetail, refresh bool) {
	sess := a.sessionFor(p.ID)
	if sess == nil {
		d.refreshing = false
		return
	}
	gen := a.tree.Gen
	caps := sess.Caps()
	detailSchema := metadataSchema(schema, o)
	if a.requestTreeAsync(&treeAsyncReq{Kind: "detail", ConnID: p.ID, ConnKind: p.Kind, Schema: schema, Object: o, Session: sess, Gen: gen, Refresh: refresh}) {
		return
	}
	triggers := (o.Kind == engine.ObjectTable || o.Kind == engine.ObjectView) && tableTriggersSupported(p.Kind)
	var (
		cols  []engine.Column
		idx   []engine.Index
		fks   []engine.ForeignKey
		trigs []engine.DBObject
		errs  = map[tableDetailGroup]string{}
	)
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), metaQueryTimeout)
		defer cancel()
		if caps.Has(engine.CapColumns) {
			got, err := engine.ColumnsOf(ctx, sess, detailSchema, o.Name)
			if err != nil && !errors.Is(err, engine.ErrUnsupported) {
				errs[tableGroupColumns] = app.ErrorText(err)
			}
			cols = got
		}
		if o.Kind != engine.ObjectView && caps.Has(engine.CapIndexes) {
			got, err := engine.IndexesOf(ctx, sess, detailSchema, o.Name)
			if err != nil && !errors.Is(err, engine.ErrUnsupported) {
				errs[tableGroupIndexes] = app.ErrorText(err)
			}
			idx = got
		}
		if o.Kind == engine.ObjectTable && caps.Has(engine.CapForeignKeys) {
			got, err := engine.ForeignKeysOf(ctx, sess, detailSchema, o.Name)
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
		if refresh {
			// 刷新失败时保留旧内容，只记录错误供重试。
			if errs[tableGroupColumns] == "" && caps.Has(engine.CapColumns) {
				d.cols = cols
			}
			if errs[tableGroupIndexes] == "" && o.Kind != engine.ObjectView && caps.Has(engine.CapIndexes) {
				d.idx = idx
			}
			if errs[tableGroupForeignKeys] == "" && o.Kind == engine.ObjectTable && caps.Has(engine.CapForeignKeys) {
				d.fks = fks
			}
			if errs[tableGroupTriggers] == "" && triggers {
				d.trigs = trigs
			}
			d.refreshing = false
		} else {
			d.loading = false
			d.cols, d.idx, d.fks, d.trigs = cols, idx, fks, trigs
		}
		d.errs = errs
		// 详情加载完成必须重绘，否则「字段 (…)」会一直停在加载中。
		a.connChanged()
		if len(errs) == 0 {
			a.saveMetaCache(p)
		}
	})
}

// metadataSchema 在对象自带 schema 时优先使用它（例如 SQL Server 同一数据库下的
// dbo/sales schema），否则沿用树当前 schema。
func metadataSchema(active string, o engine.DBObject) string {
	if o.Schema != "" {
		return o.Schema
	}
	return active
}
