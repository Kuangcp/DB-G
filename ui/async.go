package ui

import (
	"context"
	"errors"
	"fmt"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	"github.com/egoist/mygo/ui"
)

// nextAsyncSeq 为同一 key 的异步请求分配递增轮次；旧轮次的结果由调用方丢弃。
func (a *root) nextAsyncSeq(key string) uint64 {
	if a.session.AsyncSeq == nil {
		a.session.AsyncSeq = map[string]uint64{}
	}
	a.session.AsyncSeq[key]++
	return a.session.AsyncSeq[key]
}

// runAsync 是统一的异步执行入口：
//   - headless（无窗口、无注入）同步执行，测试可立即断言；
//   - 有窗口时后台执行，safeUpdate 回投 UI 线程；
//   - key 非空时按轮次丢弃过期结果；
//   - work panic 转成 error 交给 apply，不让进程退出。
func runAsync[T any](a *root, key string, work func() (T, error), apply func(T, error)) {
	var seq uint64
	if key != "" {
		seq = a.nextAsyncSeq(key)
	}
	var (
		val T
		err error
	)
	a.runBackground(func() {
		val, err = safeAsyncWork(work)
	}, func() {
		if key != "" && a.session.AsyncSeq[key] != seq {
			return
		}
		apply(val, err)
	})
}

func safeAsyncWork[T any](work func() (T, error)) (val T, err error) {
	defer func() {
		if r := recover(); r != nil {
			app.LogError("panic", "async work", "err", fmt.Sprint(r))
			err = fmt.Errorf("async work panic: %v", r)
		}
	}()
	return work()
}

// headless 报告当前 root 是否没有真实窗口（测试/无界面路径）。
// 所有需要区分「有没有窗口」的代码统一走这里，避免散落 a.win == nil。
func (a *root) headless() bool { return a.win == nil }

// hasWindow 是 headless 的反面；窗口相关逻辑统一走这两个助手。
func (a *root) hasWindow() bool { return a.win != nil }

type asyncState struct {
	schemas *ui.Signal[*treeAsyncReq]
	detail  *ui.Signal[*treeAsyncReq]
	ddl     *ui.Signal[*treeAsyncReq]
}

// treeAsyncReq 是一次对象树异步请求：schema 列表、表详情或对象 DDL。
// 键里携带会话快照，fetch 在后台线程只读它，不碰 root。
type treeAsyncReq struct {
	Kind     string // "schemas" | "detail" | "ddl"
	ConnID   string
	ConnKind string
	Schema   string
	Object   engine.DBObject
	Session  engine.Session
	Gen      uint64
	Refresh  bool
}

// treeAsyncResult 是 treeAsyncReq 的返回值；错误放在字段里，不让 Async
// 进入失败态（失败态会暂停 apply，树上的错误行反而刷不出来）。
type treeAsyncResult struct {
	req       *treeAsyncReq
	schemas   []string
	detail    tableAsyncData
	ddl       string
	supported bool
	err       error
}

type tableAsyncData struct {
	cols  []engine.Column
	idx   []engine.Index
	fks   []engine.ForeignKey
	trigs []engine.DBObject
	errs  map[tableDetailGroup]string
}

// asyncBridge 建立对象树的三类异步请求（schema/表详情/DDL）。它在主视图
// 构建时创建一次；key 变化时 ui.Async 取消旧请求并丢弃过期结果。
func (a *root) asyncBridge() {
	if !a.hasWindow() {
		return
	}
	if a.async.schemas == nil {
		a.async.schemas = ui.NewSignal[*treeAsyncReq](nil)
		a.async.detail = ui.NewSignal[*treeAsyncReq](nil)
		a.async.ddl = ui.NewSignal[*treeAsyncReq](nil)
	}
	for _, sig := range []*ui.Signal[*treeAsyncReq]{a.async.schemas, a.async.detail, a.async.ddl} {
		res := ui.NewAsync(sig.Get, func(ctx context.Context, req *treeAsyncReq) (treeAsyncResult, error) {
			return fetchTreeAsync(ctx, req)
		})
		ui.WatchFunc(res.Get, func(v treeAsyncResult, _ treeAsyncResult) {
			a.applyTreeAsync(v)
		}, nil)
	}
}

// asyncSignal 返回某类请求的信号；三类请求各走一条 Async，互不取消。
func (a *root) asyncSignal(kind string) *ui.Signal[*treeAsyncReq] {
	switch kind {
	case "schemas":
		return a.async.schemas
	case "detail":
		return a.async.detail
	case "ddl":
		return a.async.ddl
	}
	return nil
}

// requestTreeAsync 把请求交给视图里的 Async；窗口路径才走。
func (a *root) requestTreeAsync(req *treeAsyncReq) bool {
	if !a.hasWindow() {
		return false
	}
	sig := a.asyncSignal(req.Kind)
	if sig == nil {
		return false
	}
	if prev := sig.Peek(); prev != nil {
		a.abortTreeAsync(prev)
	}
	sig.Set(req)
	return true
}

// abortTreeAsync 在同类新请求取消旧请求时清掉加载态，避免分组一直转圈。
func (a *root) abortTreeAsync(req *treeAsyncReq) {
	switch req.Kind {
	case "schemas":
		delete(a.tree.SchemaLoading, req.ConnID)
	case "detail":
		base := objectTreeKey(req.ConnID, req.Schema)
		if d := a.tree.TableDetails[tableDetailKey(base, req.Object)]; d != nil {
			d.loading = false
			d.refreshing = false
			a.connChanged()
		}
	}
}

func fetchTreeAsync(ctx context.Context, req *treeAsyncReq) (treeAsyncResult, error) {
	res := treeAsyncResult{req: req}
	if req == nil || req.Session == nil {
		return res, nil
	}
	switch req.Kind {
	case "schemas":
		lister, ok := req.Session.(engine.SchemaLister)
		if !ok {
			return res, nil
		}
		schemas, err := lister.Schemas(ctx)
		res.schemas, res.err = schemas, err
	case "detail":
		res.detail = fetchTableAsync(ctx, req)
	case "ddl":
		res.ddl, res.supported, res.err = fetchObjectDDL(ctx, req.Session, req.Object)
	}
	return res, nil
}

func fetchTableAsync(ctx context.Context, req *treeAsyncReq) tableAsyncData {
	out := tableAsyncData{errs: map[tableDetailGroup]string{}}
	sess, o, schema := req.Session, req.Object, req.Schema
	detailSchema := metadataSchema(schema, o)
	caps := sess.Caps()
	if caps.Has(engine.CapColumns) {
		got, err := engine.ColumnsOf(ctx, sess, detailSchema, o.Name)
		if err != nil && !errors.Is(err, engine.ErrUnsupported) {
			out.errs[tableGroupColumns] = app.ErrorText(err)
		}
		out.cols = got
	}
	if o.Kind != engine.ObjectView && caps.Has(engine.CapIndexes) {
		got, err := engine.IndexesOf(ctx, sess, detailSchema, o.Name)
		if err != nil && !errors.Is(err, engine.ErrUnsupported) {
			out.errs[tableGroupIndexes] = app.ErrorText(err)
		}
		out.idx = got
	}
	if o.Kind == engine.ObjectTable && caps.Has(engine.CapForeignKeys) {
		got, err := engine.ForeignKeysOf(ctx, sess, detailSchema, o.Name)
		if err != nil && !errors.Is(err, engine.ErrUnsupported) {
			out.errs[tableGroupForeignKeys] = app.ErrorText(err)
		}
		out.fks = got
	}
	triggers := (o.Kind == engine.ObjectTable || o.Kind == engine.ObjectView) && tableTriggersSupported(req.ConnKind)
	if triggers {
		all, err := engine.ObjectsOf(ctx, sess, schema, engine.ObjectTrigger)
		if err != nil && !errors.Is(err, engine.ErrUnsupported) {
			out.errs[tableGroupTriggers] = app.ErrorText(err)
		}
		for _, tr := range all {
			if tr.Owner == o.Name {
				out.trigs = append(out.trigs, tr)
			}
		}
	}
	return out
}

// applyTreeAsync 把 Async 的结果写回树或弹窗；在 UI 线程执行。
func (a *root) applyTreeAsync(v treeAsyncResult) {
	req := v.req
	if req == nil || req.Gen != a.tree.Gen {
		return
	}
	switch req.Kind {
	case "schemas":
		delete(a.tree.SchemaLoading, req.ConnID)
		if v.err != nil {
			a.setTreeErr(req.ConnID, app.ErrorText(v.err))
			a.connChanged()
			return
		}
		if len(v.schemas) == 0 {
			a.connChanged()
			return
		}
		if a.tree.Schemas == nil {
			a.tree.Schemas = map[string][]string{}
		}
		a.tree.Schemas[req.ConnID] = v.schemas
		if a.store != nil {
			if a.tree.ConnSchema[req.ConnID] == "" {
				if p, ok := a.store.Get(req.ConnID); ok {
					a.setActiveSchema(p, defaultSchemaFor(p, v.schemas))
				}
			}
			if p, ok := a.store.Get(req.ConnID); ok {
				a.ensureOpenSchemas(p)
				a.saveMetaCache(p)
			}
		}
		a.ensureSearchObjects()
		a.connChanged()
	case "detail":
		base := objectTreeKey(req.ConnID, req.Schema)
		key := tableDetailKey(base, req.Object)
		d := a.tree.TableDetails[key]
		if d == nil {
			d = &tableDetail{}
			a.tree.TableDetails[key] = d
		}
		if req.Refresh {
			if v.detail.errs[tableGroupColumns] == "" {
				d.cols = v.detail.cols
			}
			if v.detail.errs[tableGroupIndexes] == "" {
				d.idx = v.detail.idx
			}
			if v.detail.errs[tableGroupForeignKeys] == "" {
				d.fks = v.detail.fks
			}
			if v.detail.errs[tableGroupTriggers] == "" {
				d.trigs = v.detail.trigs
			}
			d.refreshing = false
		} else {
			d.loading = false
			d.cols, d.idx, d.fks, d.trigs = v.detail.cols, v.detail.idx, v.detail.fks, v.detail.trigs
		}
		d.errs = v.detail.errs
		a.connChanged()
		if len(v.detail.errs) == 0 && a.store != nil {
			if p, ok := a.store.Get(req.ConnID); ok {
				a.saveMetaCache(p)
			}
		}
	case "ddl":
		if !v.supported {
			a.setDDLNote(req.Object.Name, locales.TreeDDLUnsupported())
			return
		}
		if v.err != nil {
			a.setDDLNote(req.Object.Name, locales.TreeDDLFailed(app.ErrorText(v.err)))
			app.LogWarn("ddl", "load failed", "object", req.Object.Name, "err", v.err.Error())
			return
		}
		a.setDDL(req.ConnKind, req.Object.Name, v.ddl)
	}
}

// postUI 把后台完成回调送回UI线程：有窗口走 win.Update，headless 用视图
// 上下文 Post（测试的 Frame 会排空队列），都没有时同步执行。
func (a *root) postUI(fn func()) {
	if a.hasWindow() {
		a.safeUpdate(a.win, fn)
		return
	}
	a.enqueueHeadlessUI(fn)
}

// postUIOnly 把回调接回 UI 线程但不做 blanket 结果区/编辑器失效；
// 适用于自己已更新对应信号的异步完成回调（如后台过滤）。
func (a *root) postUIOnly(fn func()) {
	if a.hasWindow() {
		a.safeUpdateOnly(a.win, fn)
		return
	}
	a.enqueueHeadlessUI(fn)
}

func (a *root) enqueueHeadlessUI(fn func()) {
	// headless 没有 UI 线程：先排队，等测试的 Frame 在测试 goroutine 上执行。
	// 不能在后台 goroutine 直接执行，否则会与测试线程同时读写 root/mygo signal。
	a.uiPending.Add(1)
	a.postMu.Lock()
	a.postQueue = append(a.postQueue, fn)
	a.postMu.Unlock()
}

// drainPostQueue 在测试 goroutine 上依次执行 headless 排队的回调。
func (a *root) drainPostQueue() {
	for {
		a.postMu.Lock()
		if len(a.postQueue) == 0 {
			a.postMu.Unlock()
			return
		}
		fn := a.postQueue[0]
		a.postQueue = a.postQueue[1:]
		a.postMu.Unlock()
		a.uiPending.Add(-1)
		fn()
	}
}
