package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

// tabPanelResourceRow 渲染纵向标签面板里的资源标签行。
func (a *root) tabPanelResourceRow(t *resourceTab, collapsed bool) ui.Element {
	active := a.tabs.ActiveTemp == t.id
	label := a.connName(t.connID)
	row := a.tabPanelRowFrame(label, collapsed, active)
	row.Children(func() {
		if kind := a.connKindOf(t.connID); kind != "" {
			if icon := connKindIcon(kind); icon != nil {
				ui.Icon(icon).Style(s.FontSize(15), s.TextColor(connKindColor(kind)))
			}
		}
		if collapsed {
			return
		}
		ui.Text(label).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true), s.FontWeight(s.Bold))
	})
	row.OnClick(func() { a.activateResourceTab(t.id) })
	row.ContextMenu(func(m *ui.Menu) {
		m.Item(locales.CommonClose()).OnClick(func() { a.closeResourceTab(t.id) })
	})
	return row
}

// resourcePane 是资源标签的整页：左树 + 可拖动分隔线 + 右侧记录/详情。
func (a *root) resourcePane() {
	c := ui.Current()
	th := themeOf(c)
	tb := a.activeResourceTab()
	if tb == nil {
		return
	}
	a.maybeLoadResourceRoots(tb)
	ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		left := func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(4), s.Padding(0, th.Space(1)),
				s.BorderWidth(0, 1, 0, 0), s.BorderColor(th.Border)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Text(a.connName(tb.connID)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
					ui.Spacer()
					if tb.health != nil {
						ui.Text("●").Style(s.FontSize(10), s.TextColor(healthColor(th, tb.health.Status))).Tooltip(healthText(tb.health))
					}
					iconButtonPlain(iconRefresh, locales.ResourceRefresh(), s.Palette.TextMuted).OnClick(func() {
						tb.loaded, tb.roots = false, nil
						tb.children = map[engine.ResourceID]*engine.ResourcePage{}
						tb.known = map[engine.ResourceID]engine.Resource{}
						tb.childErr = map[engine.ResourceID]string{}
						tb.filterSeq++
						a.maybeLoadResourceRoots(tb)
						a.tempChanged()
					})
				})
				ui.TextInput(tb.filter).Placeholder(locales.ResourceSearch()).Label(locales.ResourceSearch()).
					Style(s.Radius(controlRadius())).OnChange(func() {
					value := strings.TrimSpace(tb.filter.Peek())
					if value == tb.filterSeen {
						return
					}
					tb.filterSeen = value
					a.tempChanged()
					a.scheduleResourceSearch(tb)
				})
				ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
					if tb.loading {
						ui.Text(locales.ResourceLoading()).Style(s.FontSize(12), s.TextColor(th.TextMuted))
					}
					if !tb.loading && !tb.loaded && tb.err == "" && a.sessionFor(tb.connID) == nil {
						ui.Text(locales.ResourceNeedConnect()).Style(s.FontSize(11), s.TextColor(th.TextMuted))
					}
					if tb.err != "" {
						ui.Text(tb.err).Style(s.FontSize(11), s.TextColor(th.Danger))
					}
					if tb.loaded && len(tb.roots) == 0 {
						ui.Text(locales.ResourceEmpty()).Style(s.FontSize(11), s.TextColor(th.TextMuted))
					}
					a.resourceNodes(tb, "", 0)
				})
			})
		}
		right := func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(6), s.Padding(0, th.Space(1))).Children(func() {
				a.resourceViewTabs(tb)
				a.resourceRecordsPane(tb)
			})
		}
		width := a.resourcePaneWidthSignal()
		split := ui.Split(width, left, right)
		split.OnChange(func() {
			a.clampResourcePaneWidth(width)
			a.rememberResourcePaneWidth(c.Now())
		})
		split.Style(s.Width(s.Fill), s.Height(s.Fill))
		ui.Effect(func() {
			_ = width.Get()
			a.tickResourcePaneWidthAt(c)
		})
		a.tickResourcePaneWidthAt(c)
	})
}

func (a *root) resourceNodes(t *resourceTab, parent engine.ResourceID, depth int) {
	th := themeOf(ui.Current())
	filter := strings.ToLower(strings.TrimSpace(t.filter.Peek()))
	var list []engine.Resource
	if parent == "" {
		list = t.roots
	} else if page := t.children[parent]; page != nil {
		list = page.Resources
	}
	for _, r := range list {
		r := r
		if filter != "" && !r.HasChildren && !strings.Contains(strings.ToLower(r.DisplayName()), filter) {
			continue
		}
		active := r.ID == t.activeView
		row := ui.ButtonBase().Label(r.DisplayName()).Tooltip(r.DisplayName())
		row.Style(s.Width(s.Fill), s.Justify(s.Start), s.Gap(4), s.Padding(3, float32(depth)*10+4))
		if active {
			row.Style(s.Background(th.Accent.Alpha(0.12)))
		} else {
			row.Style(s.Hover(s.Background(th.SurfaceHover)))
		}
		row.Children(func() {
			if r.HasChildren {
				ic := iconChevronRight
				if t.expanded[r.ID] {
					ic = iconChevronDown
				}
				ui.Icon(ic).Style(s.FontSize(11), s.TextColor(th.TextMuted))
			} else {
				ui.Text(" ").Style(s.FontSize(11))
			}
			if icon := connKindIcon(a.connKindOf(t.connID)); icon != nil {
				ui.Icon(icon).Style(s.FontSize(12), s.TextColor(connKindColor(a.connKindOf(t.connID))))
			}
			ui.Text(r.DisplayName()).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1))
			if r.Badge != "" {
				ui.Text(r.Badge).Style(s.FontSize(10), s.TextColor(th.TextMuted))
			}
			if err := t.childErr[r.ID]; err != "" {
				ui.Text("!").Style(s.FontSize(10), s.TextColor(th.Danger)).Tooltip(err)
			}
		})
		row.OnClick(func() { a.toggleResourceNode(t, r) })
		row.ContextMenu(func(m *ui.Menu) {
			for _, act := range r.Actions {
				act := act
				item := m.Item(act.LabelFor(ui.Current().Locale())).OnClick(func() {
					a.runResourceAction(t, r, act)
				})
				if v := a.resourceViewOf(t, r.ID); v != nil && v.actionLoad {
					item.Disabled(true)
				}
			}
			if len(r.Actions) > 0 {
				m.Separator()
			}
			m.Item(locales.ResourceCopyName()).OnClick(func() {
				ui.Current().WriteClipboard(r.DisplayName())
			})
			m.Item(locales.ResourceRefresh()).OnClick(func() {
				if r.HasChildren {
					delete(t.children, r.ID)
					delete(t.childErr, r.ID)
					a.loadResourceChildren(t, r.ID, "")
				} else {
					a.refreshResourceChildren(t)
				}
			})
		})
		if r.HasChildren && t.expanded[r.ID] {
			a.resourceNodes(t, r.ID, depth+1)
			if page := t.children[r.ID]; page != nil && !page.Done {
				ui.Button(locales.ResourceLoadMore()).Style(s.FontSize(11)).OnClick(func() {
					a.loadResourceChildren(t, r.ID, page.Cursor)
				})
			}
		}
	}
}

func healthColor(t *ui.Theme, status engine.HealthStatus) s.Color {
	switch status {
	case engine.HealthOK:
		return t.Success
	case engine.HealthDegraded:
		return t.Warning
	case engine.HealthError:
		return t.Danger
	}
	return t.TextMuted
}

func healthText(h *engine.Health) string {
	if h == nil {
		return ""
	}
	parts := []string{string(h.Status)}
	if h.Version != "" {
		parts = append(parts, h.Version)
	}
	if h.Message != "" {
		parts = append(parts, h.Message)
	}
	return strings.Join(parts, " · ")
}

const (
	resourceInfoPaneHeight     float32 = 120
	resourceActionPaneHeight   float32 = 210
	resourcePaneWidthSaveDelay         = 400 * time.Millisecond
)

func (a *root) resourcePaneWidthSignal() *ui.Signal[float32] {
	p := &a.settings.ConsolePrefs
	if p.ResourcePaneWidth == 0 {
		p.ResourcePaneWidth = app.DefaultResourcePaneWidth
	}
	return ptrSignal(&p.ResourcePaneWidth)
}

func (a *root) clampResourcePaneWidth(width *ui.Signal[float32]) {
	v := width.Peek()
	if v < app.MinResourcePaneWidth {
		width.Set(app.MinResourcePaneWidth)
	} else if v > app.MaxResourcePaneWidth {
		width.Set(app.MaxResourcePaneWidth)
	}
}

func (a *root) rememberResourcePaneWidth(now time.Time) {
	a.tabs.ResourcePaneWidthDirty = true
	a.tabs.ResourcePaneWidthSaveAt = now.Add(resourcePaneWidthSaveDelay)
}

func (a *root) tickResourcePaneWidthAt(c *ui.Context) {
	if !a.tabs.ResourcePaneWidthDirty {
		return
	}
	now := c.Now()
	if now.Before(a.tabs.ResourcePaneWidthSaveAt) {
		c.After(a.tabs.ResourcePaneWidthSaveAt.Sub(now), func() { a.tickResourcePaneWidthAt(c) })
		return
	}
	a.saveResourcePanePrefs()
}

func (a *root) saveResourcePanePrefs() {
	if !a.tabs.ResourcePaneWidthDirty {
		return
	}
	a.tabs.ResourcePaneWidthDirty = false
	a.tabs.ResourcePaneWidthSaveAt = time.Time{}
	p := a.settings.ConsolePrefs
	if p.ResourcePaneWidth < app.MinResourcePaneWidth {
		p.ResourcePaneWidth = app.MinResourcePaneWidth
	}
	if p.ResourcePaneWidth > app.MaxResourcePaneWidth {
		p.ResourcePaneWidth = app.MaxResourcePaneWidth
	}
	a.setConsolePrefs(p)
}

// resourceViewTabs 是右侧的页内资源标签栏：一个已打开的索引/别名一个标签，
// 每个标签保留自己的基础信息、查询结果、记录表与滚动位置。
func (a *root) resourceViewTabs(t *resourceTab) {
	if len(t.viewOrder) == 0 {
		return
	}
	th := themeOf(ui.Current())
	ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Padding(0, 0, 3, 0),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(func() {
			for _, id := range append([]engine.ResourceID(nil), t.viewOrder...) {
				id := id
				v := a.resourceViewOf(t, id)
				if v == nil {
					continue
				}
				active := t.activeView == id
				tab := ui.Row().Style(s.Align(s.Center), s.Gap(1), s.Padding(2, 5), s.Radius(controlRadius()))
				if active {
					tab.Style(s.Background(th.Accent.Alpha(0.12)))
				} else {
					tab.Style(s.Hover(s.Background(th.SurfaceHover)))
				}
				name := v.viewName()
				tab.Children(func() {
					nameBtn := ui.ButtonBase().Label(name).OnClick(func() {
						a.activateResourceView(t, id)
					})
					nameBtn.Style(s.Justify(s.Start), s.Padding(2, 2), s.Gap(4))
					nameBtn.Children(func() {
						weight := s.Regular
						if active {
							weight = s.Bold
						}
						ui.Text(name).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true),
							s.FontWeight(weight), s.TextColor(th.Text))
					})
					closeBtn := iconButtonPlain(iconClose, locales.ResourceTabClose(name), s.Palette.TextMuted)
					closeBtn.OnClick(func() { a.closeResourceView(t, id) })
				})
			}
		})
	})
}

func (a *root) resourceRecordsPane(t *resourceTab) {
	th := themeOf(ui.Current())
	v := a.activeResourceView(t)
	if v == nil {
		ui.Text(locales.ResourceSelectHint()).Style(s.TextColor(th.TextMuted))
		return
	}
	a.resourceInfoPane(t, v)
	a.resourceActionPane(v)
	a.resourceRecordSection(t, v)
}

// resourceInfoPane 是当前资源的基础信息：固定高度，内容在内部滚动，避免把记录区挤下去。
func (a *root) resourceInfoPane(t *resourceTab, v *resourceView) {
	th := themeOf(ui.Current())
	ui.Column().Style(s.Width(s.Fill), s.Height(resourceInfoPaneHeight), s.Gap(2),
		s.Padding(0, 0, 4, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(func() {
		ui.Text(v.viewName()).Style(s.FontWeight(s.Bold), s.SingleLine(true))
		if v.detailEr != "" {
			ui.Text(v.detailEr).Style(s.FontSize(11), s.TextColor(th.Danger))
			return
		}
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(2)).Children(func() {
			if v.detail == nil {
				return
			}
			for _, p := range v.detail.Properties {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(p.Label).Style(s.FontSize(11), s.TextColor(th.TextMuted), s.Width(120), s.SingleLine(true)).Tooltip(p.Label)
					ui.Text(p.Value).Style(s.FontSize(11), s.SingleLine(true), s.Grow(1)).Tooltip(p.Value)
				})
			}
		})
	})
}

func resourceActionCopyText(v *resourceView) string {
	var b strings.Builder
	if v.actionTitle != "" {
		b.WriteString(v.actionTitle)
		b.WriteString("\n")
	}
	for _, p := range v.actionProps {
		b.WriteString(p.Label)
		b.WriteString(": ")
		b.WriteString(p.Value)
		b.WriteString("\n")
	}
	if len(v.actionBody) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.Write(v.actionBody)
		if !strings.HasSuffix(string(v.actionBody), "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// resourceActionPane 展示索引统计/元信息/定义等右键查询结果：正文可选、整块可一键复制。
func (a *root) resourceActionPane(v *resourceView) {
	th := themeOf(ui.Current())
	hasContent := v.actionTitle != "" || len(v.actionProps) > 0 || len(v.actionBody) > 0
	if !v.actionLoad && v.actionErr == "" && !hasContent {
		return
	}
	if v.actionLoad && !hasContent {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Spinner()
			ui.Text(locales.ResourceActionRunning()).Style(s.FontSize(11), s.TextColor(th.TextMuted))
		})
		return
	}
	if v.actionErr != "" && !hasContent {
		ui.Text(v.actionErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(resourceActionPaneHeight), s.Gap(4),
		s.Padding(0, 0, 4, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			if v.actionTitle != "" {
				ui.Text(v.actionTitle).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1)).Selectable()
			} else {
				ui.Spacer()
			}
			if v.actionTrunc {
				ui.Text(locales.ResourceTruncated()).Style(s.FontSize(10), s.TextColor(th.Warning))
			}
			if hasContent {
				all := resourceActionCopyText(v)
				iconButtonPlain(iconCopy, locales.ResourceCopyAll(), s.Palette.TextMuted).OnClick(func() {
					ui.Current().WriteClipboard(all)
				})
			}
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(2)).Children(func() {
			if v.actionErr != "" {
				ui.Text(v.actionErr).Style(s.FontSize(11), s.TextColor(th.Danger)).Selectable()
			}
			for _, p := range v.actionProps {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(p.Label).Style(s.FontSize(11), s.TextColor(th.TextMuted), s.Width(120)).Selectable()
					ui.Text(p.Value).Style(s.FontSize(11), s.Grow(1)).Selectable()
				})
			}
			if len(v.actionBody) > 0 {
				ui.Text(string(v.actionBody)).Style(s.Font("monospace"), s.FontSize(11),
					s.TextColor(th.Text), s.Width(s.Fill), s.SingleLine(false)).Selectable()
			}
		})
	})
}

func (a *root) resourceRecordSection(t *resourceTab, v *resourceView) {
	th := themeOf(ui.Current())
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(locales.ResourceRecords()).Style(s.FontWeight(s.Bold))
			if v.pages != nil && v.pages.Total >= 0 {
				ui.Text(strconv.FormatInt(v.pages.Total, 10)).Style(s.FontSize(11), s.TextColor(th.TextMuted))
			}
			ui.Spacer()
			if v.pageLoad || v.recordLoad {
				ui.Spinner()
			}
		})
		if v.pageErr != "" {
			ui.Text(v.pageErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		}
		if v.recordErr != "" {
			ui.Text(v.recordErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		}
		if v.pages == nil {
			if !v.pageLoad {
				ui.Text(locales.ResourceNoRecords()).Style(s.FontSize(11), s.TextColor(th.TextMuted))
			}
			return
		}
		a.resourceRecordTable(t, v)
		if !v.pages.Done {
			ui.Button(locales.ResourceLoadMore()).Style(s.FontSize(11)).OnClick(func() {
				a.loadResourceRecords(t, v, v.pages.Cursor)
			})
		}
	})
}

func resourceRecordColumnWidth(name string) float32 {
	switch name {
	case "_source":
		return 420
	case "_index":
		return 180
	case "_id":
		return 220
	case "_score", "_version", "_seq_no":
		return 80
	}
	return 160
}

func resourceRecordRowText(page *engine.RecordPage, row int) string {
	if page == nil || row < 0 || row >= len(page.Rows) {
		return ""
	}
	vals := page.Rows[row]
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = tsvField(resourceCellString(v))
	}
	return strings.Join(parts, "\t")
}

func (a *root) resourceRecordTable(t *resourceTab, v *resourceView) {
	th := themeOf(ui.Current())
	page := v.pages
	if page == nil {
		return
	}
	g := a.resourceGridEnsure(v)
	cols := make([]ui.TableColumn, 0, len(page.Columns)+1)
	cols = append(cols, ui.TableColumn{Title: "#", ID: "#", Width: rowHeaderWidth, Fixed: true, Align: s.End})
	for _, name := range page.Columns {
		cols = append(cols, ui.TableColumn{Title: name, ID: name, Width: resourceRecordColumnWidth(name), MinWidth: minColumnWidth})
	}
	rows := make([]int, len(page.Rows))
	for i := range rows {
		rows[i] = i
	}
	tbl := ui.Table(rows, func(row int) int { return row }, cols, func(row, col int) {
		if row < 0 || row >= len(page.Rows) {
			return
		}
		if col == 0 {
			ui.Text(strconv.Itoa(row + 1)).Style(s.TextColor(th.TextMuted))
			return
		}
		dataCol := col - 1
		if dataCol >= len(page.Columns) || dataCol >= len(page.Rows[row]) {
			return
		}
		ui.Text(resourceCellString(page.Rows[row][dataCol])).Style(s.SingleLine(true))
	})
	tbl.CellsStyle(resultCellsStyle()).SelectMany(g.chosen).CellSelect(g.cells).Columns(g.layout)
	tbl.OnActivate(func(row int) {
		a.openResourceRecordModal(t, v, row)
	})
	tbl.CellMenu(func(m *ui.Menu, row, col int) {
		if row < 0 || row >= len(page.Rows) {
			return
		}
		dataCol := col - 1
		if dataCol >= 0 && dataCol < len(page.Rows[row]) {
			val := resourceCellString(page.Rows[row][dataCol])
			m.Item(locales.CopyCell()).OnClick(func() {
				ui.Current().WriteClipboard(val)
			})
		}
		m.Item(locales.CopyRow()).OnClick(func() {
			ui.Current().WriteClipboard(resourceRecordRowText(page, row))
		})
		m.Separator()
		m.Item(locales.ResourceDetail()).OnClick(func() {
			a.openResourceRecordModal(t, v, row)
		})
	})
	tbl.Element.TrackScroll(g.hscroll)
	tbl.Key("resource-records:"+t.id+":"+string(v.id)).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
}

// showResourceRecordModal 把完整记录拼成 JSON（保留元信息并把 _source 内嵌为对象），
// 复用单元格查看器的 JSON 树高亮/折叠/搜索。
func (a *root) showResourceRecordModal(detail *engine.RecordDetail) {
	title := locales.ResourceDetail()
	if detail.Truncated {
		title += " (" + locales.ResourceTruncated() + ")"
	}
	payload := map[string]any{}
	for i, col := range detail.Columns {
		if i >= len(detail.Row) {
			continue
		}
		if col == "_source" && len(detail.Body) > 0 {
			var src any
			if json.Unmarshal(detail.Body, &src) == nil {
				payload[col] = src
			} else {
				payload[col] = string(detail.Body)
			}
			continue
		}
		payload[col] = detail.Row[i]
	}
	if len(payload) > 0 {
		if data, err := json.MarshalIndent(payload, "", "  "); err == nil {
			a.showCellViewer(title, string(data), "")
			return
		}
	}
	if len(detail.Body) > 0 {
		a.showCellViewer(title, string(detail.Body), "")
	}
}

func resourceCellString(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(fmt.Sprint(v)), "\n", " "), "\t", " ")
	}
}
