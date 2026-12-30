package ui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

const resourceChildPageSize = 50

// resourceTab 是资源类插件（CapResources）的内存浏览标签：
// 左侧懒加载资源树，右侧记录页与详情，不落盘。
type resourceTab struct {
	id     string
	connID string

	roots      []engine.Resource
	loaded     bool
	loading    bool
	err        string
	children   map[engine.ResourceID]*engine.ResourcePage
	known      map[engine.ResourceID]engine.Resource
	expanded   map[engine.ResourceID]bool
	childErr   map[engine.ResourceID]string
	childSeq   map[engine.ResourceID]uint64
	filterSeq  uint64
	filterSeen string

	views      map[engine.ResourceID]*resourceView
	viewOrder  []engine.ResourceID
	activeView engine.ResourceID

	health *engine.Health
	filter *ui.Signal[string]
}

// resourceView 是一个已打开资源（ES 的一个索引/别名）的页内标签状态。
type resourceView struct {
	id   engine.ResourceID
	name string

	detail   *engine.ResourceDetail
	detailEr string

	pages    *engine.RecordPage
	pageErr  string
	pageLoad bool
	pageSeq  uint64

	record      *engine.RecordDetail
	recordErr   string
	recordLoad  bool
	recordModal bool
	recordSeq   uint64

	actionLoad  bool
	actionErr   string
	actionTitle string
	actionProps []engine.Property
	actionBody  []byte
	actionTrunc bool

	grid *resourceTableState
}

func (v *resourceView) viewName() string {
	if v.name != "" {
		return v.name
	}
	return string(v.id)
}

func (a *root) resourceViewOf(t *resourceTab, id engine.ResourceID) *resourceView {
	if t == nil || t.views == nil {
		return nil
	}
	return t.views[id]
}

func (a *root) activeResourceView(t *resourceTab) *resourceView {
	if t == nil {
		return nil
	}
	return a.resourceViewOf(t, t.activeView)
}

func (a *root) ensureResourceView(t *resourceTab, r engine.Resource) *resourceView {
	if t.views == nil {
		t.views = map[engine.ResourceID]*resourceView{}
	}
	if v := t.views[r.ID]; v != nil {
		if v.name == "" {
			v.name = r.DisplayName()
		}
		return v
	}
	v := &resourceView{id: r.ID, name: r.DisplayName()}
	t.views[r.ID] = v
	t.viewOrder = append(t.viewOrder, r.ID)
	a.startResourceViewLoads(t, v)
	return v
}

func (a *root) startResourceViewLoads(t *resourceTab, v *resourceView) {
	a.loadResourceViewDetail(t, v)
	a.loadResourceRecords(t, v, "")
}

func (a *root) activateResourceView(t *resourceTab, id engine.ResourceID) {
	if a.resourceViewOf(t, id) == nil || t.activeView == id {
		return
	}
	t.activeView = id
	a.tempChanged()
}

func (a *root) closeResourceView(t *resourceTab, id engine.ResourceID) {
	idx := -1
	for i, viewID := range t.viewOrder {
		if viewID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	if v := t.views[id]; v != nil {
		v.recordModal = false
		v.recordSeq++
		v.pageSeq++
	}
	delete(t.views, id)
	t.viewOrder = append(t.viewOrder[:idx], t.viewOrder[idx+1:]...)
	if t.activeView == id {
		switch {
		case len(t.viewOrder) == 0:
			t.activeView = ""
		case idx >= len(t.viewOrder):
			t.activeView = t.viewOrder[len(t.viewOrder)-1]
		default:
			t.activeView = t.viewOrder[idx]
		}
	}
	a.tempChanged()
}

// resourceTableState 是资源记录表的选择与横向滚动状态。
type resourceTableState struct {
	chosen  *ui.Set[int]
	cells   *ui.Signal[ui.ColumnRange]
	layout  *ui.Signal[ui.TableLayout]
	hscroll *ui.ScrollState
}

func newResourceTableState() *resourceTableState {
	return &resourceTableState{
		chosen:  ui.NewSet[int](),
		cells:   ui.NewSignal(ui.ColumnRange{}),
		layout:  ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal),
		hscroll: ui.NewScrollState(),
	}
}

func (a *root) resourceGridEnsure(v *resourceView) *resourceTableState {
	if v.grid == nil {
		v.grid = newResourceTableState()
	}
	return v.grid
}

func (a *root) resetResourceGrid(v *resourceView) {
	v.grid = newResourceTableState()
}

func (t *resourceTab) tempID() string     { return t.id }
func (t *resourceTab) tempConnID() string { return t.connID }

func resourceTabID(connID string) string { return "rs|" + connID }

func (a *root) resourceByID(id string) *resourceTab {
	t, _ := a.tabs.tempTabOf(id).(*resourceTab)
	return t
}

func (a *root) activeResourceTab() *resourceTab {
	return a.resourceByID(a.tabs.ActiveTemp)
}

func (a *root) resourceActive() bool { return a.activeResourceTab() != nil }

// openResourceTab 打开/激活某数据源的资源标签。
func (a *root) openResourceTab(p app.ConnProfile) {
	defer a.tabsChanged()
	id := resourceTabID(p.ID)
	if a.tabs.TempTabs == nil {
		a.tabs.TempTabs = map[string]tempTab{}
	}
	t := a.resourceByID(id)
	if t == nil {
		t = &resourceTab{
			id: id, connID: p.ID,
			children: map[engine.ResourceID]*engine.ResourcePage{},
			known:    map[engine.ResourceID]engine.Resource{},
			expanded: map[engine.ResourceID]bool{},
			childErr: map[engine.ResourceID]string{},
			childSeq: map[engine.ResourceID]uint64{},
			views:    map[engine.ResourceID]*resourceView{},
			filter:   ui.NewSignal(""),
		}
		a.tabs.TempTabs[id] = t
		a.tabs.TempOrder = append(a.tabs.TempOrder, id)
		app.LogInfo("catalog", "resource tab open", "conn", p.Name)
	}
	a.activateResourceTab(id)
	a.maybeLoadResourceRoots(t)
}

// activateResourceTab 切到资源标签；离开控制台时保存网格指针。
func (a *root) activateResourceTab(id string) {
	defer a.tabsChanged()
	t := a.resourceByID(id)
	if t == nil || a.tabs.ActiveTemp == id {
		return
	}
	if a.tabs.ActiveTemp == "" {
		a.tabs.ConsoleGrid = a.grid
	}
	a.tabs.ActiveTemp = id
	a.tempChanged()
	a.resultChanged()
	a.maybeLoadResourceRoots(t)
}

func (a *root) closeResourceTab(id string) {
	defer a.tabsChanged()
	t := a.resourceByID(id)
	if t == nil {
		return
	}
	a.saveResourcePanePrefs()
	delete(a.tabs.TempTabs, id)
	for i, v := range a.tabs.TempOrder {
		if v == id {
			a.tabs.TempOrder = append(a.tabs.TempOrder[:i], a.tabs.TempOrder[i+1:]...)
			break
		}
	}
	if a.tabs.ActiveTemp == id {
		a.tabs.ActiveTemp = ""
		if a.tabs.ConsoleGrid == nil {
			a.tabs.ConsoleGrid = newGridState()
		}
		a.grid = a.tabs.ConsoleGrid
	}
	a.tempChanged()
}

func (a *root) closeResourcesOf(connID string) {
	for _, id := range append([]string(nil), a.tabs.TempOrder...) {
		if t := a.resourceByID(id); t != nil && t.connID == connID {
			a.closeResourceTab(id)
		}
	}
}

// resourceConnReady 在建连完成后装载资源根；资源标签可能早已打开在 loading 态。
func (a *root) resourceConnReady(connID string) {
	for _, id := range a.tabs.TempOrder {
		if t := a.resourceByID(id); t != nil && t.connID == connID {
			a.maybeLoadResourceRoots(t)
		}
	}
}

func (a *root) maybeLoadResourceRoots(t *resourceTab) {
	if t.loaded || t.loading || a.sessionFor(t.connID) == nil {
		return
	}
	sess := a.sessionFor(t.connID)
	browser, ok := sess.(engine.ResourceBrowser)
	if !ok {
		t.err = locales.ResourceUnsupported()
		a.tempChanged()
		return
	}
	t.loading = true
	t.err = ""
	a.tempChanged()
	var roots []engine.Resource
	var loadErr string
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		got, err := browser.ResourceRoots(ctx)
		roots = got
		if err != nil {
			loadErr = app.ErrorText(err)
		}
	}, func() {
		t.loading = false
		t.roots, t.err = roots, loadErr
		t.loaded = loadErr == ""
		if t.known == nil {
			t.known = map[engine.ResourceID]engine.Resource{}
		}
		for _, r := range roots {
			t.known[r.ID] = r
		}
		if t.err == "" {
			// 单根分组（如 ES 的 Indices 容器）自动展开，直接展示第一页索引。
			// 延迟一帧再加载，避免在渲染 effect 里同步更新信号形成循环。
			if len(t.roots) == 1 && t.roots[0].HasChildren && t.roots[0].Kind == "group" {
				id := t.roots[0].ID
				a.deferUI(func() {
					if a.resourceByID(t.id) != t || t.expanded[id] {
						return
					}
					t.expanded[id] = true
					a.loadResourceChildren(t, id, "")
				})
			}
			a.loadResourceHealth(t)
		}
		a.tempChanged()
	})
}

func (a *root) loadResourceHealth(t *resourceTab) {
	sess := a.sessionFor(t.connID)
	health, ok := sess.(engine.HealthReporter)
	if !ok {
		return
	}
	var got engine.Health
	var healthOK bool
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		h, err := health.Health(ctx)
		got, healthOK = h, err == nil
	}, func() {
		if healthOK {
			t.health = &got
		}
		a.tempChanged()
	})
}

func resourceOpenable(r engine.Resource) bool {
	switch r.Kind {
	case "group", "prefix", "folder":
		return false
	}
	return true
}

func (a *root) toggleResourceNode(t *resourceTab, r engine.Resource) {
	if t.expanded[r.ID] {
		t.expanded[r.ID] = false
		a.tempChanged()
		return
	}
	t.expanded[r.ID] = true
	if resourceOpenable(r) {
		a.selectResource(t, r)
	}
	if !r.HasChildren || t.children[r.ID] != nil {
		a.tempChanged()
		return
	}
	a.loadResourceChildren(t, r.ID, "")
}

func (a *root) loadResourceChildren(t *resourceTab, id engine.ResourceID, cursor string) {
	sess := a.sessionFor(t.connID)
	browser, ok := sess.(engine.ResourceBrowser)
	if !ok {
		t.childErr[id] = locales.ResourceUnsupported()
		a.tempChanged()
		return
	}
	if t.childErr == nil {
		t.childErr = map[engine.ResourceID]string{}
	}
	if t.childSeq == nil {
		t.childSeq = map[engine.ResourceID]uint64{}
	}
	t.childSeq[id]++
	seq := t.childSeq[id]
	filter := strings.TrimSpace(t.filter.Peek())
	delete(t.childErr, id)
	a.tempChanged()
	var page *engine.ResourcePage
	var childErr string
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		got, err := browser.ResourceChildren(ctx, id, cursor, filter, resourceChildPageSize)
		if err != nil {
			childErr = app.ErrorText(err)
			return
		}
		page = got
	}, func() {
		if t.childSeq[id] != seq {
			return
		}
		if childErr != "" {
			t.childErr[id] = childErr
		} else if page != nil {
			if t.known == nil {
				t.known = map[engine.ResourceID]engine.Resource{}
			}
			for _, r := range page.Resources {
				t.known[r.ID] = r
			}
			if cursor == "" || t.children[id] == nil {
				t.children[id] = page
			} else {
				t.children[id].Resources = append(t.children[id].Resources, page.Resources...)
				t.children[id].Cursor, t.children[id].Done = page.Cursor, page.Done
			}
		}
		a.tempChanged()
	})
}

// refreshResourceChildren 在当前筛选条件下重新拉取所有展开节点的第一页。
func (a *root) refreshResourceChildren(t *resourceTab) {
	for id := range t.expanded {
		r, ok := t.known[id]
		if !ok || !r.HasChildren {
			continue
		}
		delete(t.children, id)
		a.loadResourceChildren(t, id, "")
	}
	a.tempChanged()
}

func (a *root) applyResourceFilter(t *resourceTab, seq uint64) {
	if a.resourceByID(t.id) != t || t.filterSeq != seq {
		return
	}
	a.refreshResourceChildren(t)
}

// scheduleResourceSearch 输入筛选时防抖后按服务器端 filter 重载展开节点；
// 本地仍即时过滤已加载节点，避免输入卡顿。
func (a *root) scheduleResourceSearch(t *resourceTab) {
	t.filterSeq++
	seq := t.filterSeq
	if a.headless() {
		a.deferUI(func() { a.applyResourceFilter(t, seq) })
		return
	}
	win := a.win
	go func() {
		timer := time.NewTimer(250 * time.Millisecond)
		<-timer.C
		a.safeUpdateOnly(win, func() { a.applyResourceFilter(t, seq) })
	}()
}

func (a *root) runResourceAction(t *resourceTab, r engine.Resource, act engine.ResourceAction) {
	v := a.ensureResourceView(t, r)
	v.recordModal = false
	v.recordSeq++
	if t.activeView != r.ID {
		t.activeView = r.ID
	}
	sess := a.sessionFor(t.connID)
	actor, ok := sess.(engine.ResourceActioner)
	if !ok {
		v.actionErr = locales.ResourceUnsupported()
		a.tempChanged()
		return
	}
	v.actionLoad, v.actionErr = true, ""
	v.actionTitle, v.actionProps, v.actionBody, v.actionTrunc = "", nil, nil, false
	a.tempChanged()
	var result *engine.ResourceActionResult
	var actionErr string
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := actor.RunResourceAction(ctx, r.ID, act.ID)
		if err != nil {
			actionErr = app.ErrorText(err)
			return
		}
		result = res
	}, func() {
		if a.resourceByID(t.id) != t || a.resourceViewOf(t, r.ID) != v {
			return
		}
		v.actionLoad = false
		if actionErr != "" {
			v.actionErr = locales.ResourceActionFailed(actionErr)
		} else if result != nil {
			v.actionTitle = result.Title
			if v.actionTitle == "" {
				v.actionTitle = act.LabelFor(ui.Current().Locale())
			}
			v.actionProps = result.Properties
			v.actionBody = result.Body
			v.actionTrunc = result.Truncated
			if result.Refresh {
				v.detail, v.detailEr = nil, ""
				v.pages, v.pageErr, v.record, v.recordErr = nil, "", nil, ""
				v.recordSeq++
				a.resetResourceGrid(v)
				a.loadResourceViewDetail(t, v)
				a.loadResourceRecords(t, v, "")
				a.refreshResourceChildren(t)
			}
		}
		a.tempChanged()
	})
}

func (a *root) selectResource(t *resourceTab, r engine.Resource) {
	a.ensureResourceView(t, r)
	if t.activeView != r.ID {
		t.activeView = r.ID
	}
	a.tempChanged()
}

func (a *root) loadResourceViewDetail(t *resourceTab, v *resourceView) {
	sess := a.sessionFor(t.connID)
	browser, ok := sess.(engine.ResourceBrowser)
	if !ok {
		return
	}
	v.detailEr = ""
	var detail *engine.ResourceDetail
	var detailErr string
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		d, err := browser.ResourceDetail(ctx, v.id)
		if err != nil {
			detailErr = app.ErrorText(err)
			return
		}
		detail = d
	}, func() {
		if a.resourceByID(t.id) != t || a.resourceViewOf(t, v.id) != v {
			return
		}
		v.detail, v.detailEr = detail, detailErr
		a.tempChanged()
	})
}

func (a *root) loadResourceRecords(t *resourceTab, v *resourceView, cursor string) {
	sess := a.sessionFor(t.connID)
	reader, ok := sess.(engine.RecordReader)
	if !ok {
		return
	}
	v.pageSeq++
	seq := v.pageSeq
	v.pageLoad = true
	v.pageErr = ""
	a.tempChanged()
	var page *engine.RecordPage
	var pageErr string
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		got, err := reader.RecordPage(ctx, v.id, cursor, 200)
		if err != nil {
			pageErr = app.ErrorText(err)
			return
		}
		page = got
	}, func() {
		if a.resourceByID(t.id) != t || a.resourceViewOf(t, v.id) != v || v.pageSeq != seq {
			return
		}
		v.pageLoad = false
		if pageErr != "" {
			v.pageErr = pageErr
		} else if cursor == "" || v.pages == nil {
			v.pages = page
			a.resetResourceGrid(v)
		} else {
			v.pages.Rows = append(v.pages.Rows, page.Rows...)
			v.pages.IDs = append(v.pages.IDs, page.IDs...)
			v.pages.Cursor, v.pages.Done, v.pages.Total = page.Cursor, page.Done, page.Total
		}
		a.tempChanged()
	})
}

func (a *root) loadResourceRecord(t *resourceTab, v *resourceView, recordID string) {
	sess := a.sessionFor(t.connID)
	reader, ok := sess.(engine.RecordReader)
	if !ok {
		v.recordModal = false
		return
	}
	v.recordSeq++
	seq := v.recordSeq
	viewID := v.id
	v.recordLoad, v.recordErr = true, ""
	a.tempChanged()
	var detail *engine.RecordDetail
	var detailErr string
	a.runBackgroundLight(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		d, err := reader.RecordDetail(ctx, viewID, recordID)
		if err != nil {
			detailErr = app.ErrorText(err)
			return
		}
		detail = d
	}, func() {
		if a.resourceByID(t.id) != t || a.resourceViewOf(t, viewID) != v || v.recordSeq != seq {
			return
		}
		v.recordLoad = false
		v.record, v.recordErr = detail, detailErr
		if v.recordModal {
			v.recordModal = false
			if t.activeView == viewID {
				if detailErr != "" {
					a.toastError(detailErr)
				} else if detail != nil {
					a.showResourceRecordModal(detail)
				}
			}
		}
		a.tempChanged()
	})
}

// openResourceRecordModal 双击记录行（或右键查看详情）时异步取完整记录并弹窗。
func (a *root) openResourceRecordModal(t *resourceTab, v *resourceView, row int) {
	page := v.pages
	if page == nil || row < 0 || row >= len(page.Rows) {
		return
	}
	id := strconv.Itoa(row)
	if row < len(page.IDs) && page.IDs[row] != "" {
		id = page.IDs[row]
	}
	v.recordModal = true
	v.recordErr = ""
	a.loadResourceRecord(t, v, id)
}
