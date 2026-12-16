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

	selected engine.ResourceID
	detail   *engine.ResourceDetail
	detailEr string

	pages      *engine.RecordPage
	pageErr    string
	pageLoad   bool
	record     *engine.RecordDetail
	recordErr  string
	recordLoad bool

	actionLoad  bool
	actionErr   string
	actionTitle string
	actionProps []engine.Property
	actionBody  []byte
	actionTrunc bool

	health *engine.Health
	filter *ui.Signal[string]
	grid   *resourceTableState

	recordModal bool
	recordSeq   uint64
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

func (a *root) resourceGridEnsure(t *resourceTab) *resourceTableState {
	if t.grid == nil {
		t.grid = newResourceTableState()
	}
	return t.grid
}

func (a *root) resetResourceGrid(t *resourceTab) {
	t.grid = newResourceTableState()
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
	a.runBackground(func() {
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
	a.runBackground(func() {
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

func (a *root) toggleResourceNode(t *resourceTab, r engine.Resource) {
	if t.expanded[r.ID] {
		t.expanded[r.ID] = false
		a.tempChanged()
		return
	}
	t.expanded[r.ID] = true
	a.selectResource(t, r)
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
	a.runBackground(func() {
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
		a.safeUpdate(win, func() { a.applyResourceFilter(t, seq) })
	}()
}

func (a *root) runResourceAction(t *resourceTab, r engine.Resource, act engine.ResourceAction) {
	sess := a.sessionFor(t.connID)
	actor, ok := sess.(engine.ResourceActioner)
	if !ok {
		t.actionErr = locales.ResourceUnsupported()
		a.tempChanged()
		return
	}
	t.selected = r.ID
	t.actionLoad, t.actionErr = true, ""
	t.actionTitle, t.actionProps, t.actionBody, t.actionTrunc = "", nil, nil, false
	a.tempChanged()
	var result *engine.ResourceActionResult
	var actionErr string
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := actor.RunResourceAction(ctx, r.ID, act.ID)
		if err != nil {
			actionErr = app.ErrorText(err)
			return
		}
		result = res
	}, func() {
		t.actionLoad = false
		if actionErr != "" {
			t.actionErr = locales.ResourceActionFailed(actionErr)
		} else if result != nil {
			t.actionTitle = result.Title
			if t.actionTitle == "" {
				t.actionTitle = act.LabelFor(ui.Current().Locale())
			}
			t.actionProps = result.Properties
			t.actionBody = result.Body
			t.actionTrunc = result.Truncated
			if result.Refresh {
				t.detail, t.detailEr = nil, ""
				t.pages, t.pageErr, t.record, t.recordErr = nil, "", nil, ""
				a.refreshResourceChildren(t)
			}
		}
		a.tempChanged()
	})
}

func (a *root) selectResource(t *resourceTab, r engine.Resource) {
	t.selected = r.ID
	t.detail, t.detailEr = nil, ""
	t.pages, t.pageErr, t.record, t.recordErr = nil, "", nil, ""
	t.recordModal = false
	t.recordSeq++
	a.resetResourceGrid(t)
	t.actionTitle, t.actionProps, t.actionBody, t.actionTrunc, t.actionErr = "", nil, nil, false, ""
	sess := a.sessionFor(t.connID)
	if browser, ok := sess.(engine.ResourceBrowser); ok {
		var detail *engine.ResourceDetail
		var detailErr string
		a.runBackground(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			d, err := browser.ResourceDetail(ctx, r.ID)
			if err != nil {
				detailErr = app.ErrorText(err)
				return
			}
			detail = d
		}, func() {
			t.detail, t.detailEr = detail, detailErr
			a.tempChanged()
		})
	}
	a.loadResourceRecords(t, r.ID, "")
}

func (a *root) loadResourceRecords(t *resourceTab, id engine.ResourceID, cursor string) {
	sess := a.sessionFor(t.connID)
	reader, ok := sess.(engine.RecordReader)
	if !ok {
		return
	}
	t.pageLoad = true
	t.pageErr = ""
	a.tempChanged()
	var page *engine.RecordPage
	var pageErr string
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		got, err := reader.RecordPage(ctx, id, cursor, 200)
		if err != nil {
			pageErr = app.ErrorText(err)
			return
		}
		page = got
	}, func() {
		t.pageLoad = false
		if pageErr != "" {
			t.pageErr = pageErr
		} else if cursor == "" || t.pages == nil {
			t.pages = page
			a.resetResourceGrid(t)
		} else {
			t.pages.Rows = append(t.pages.Rows, page.Rows...)
			t.pages.IDs = append(t.pages.IDs, page.IDs...)
			t.pages.Cursor, t.pages.Done, t.pages.Total = page.Cursor, page.Done, page.Total
		}
		a.tempChanged()
	})
}

func (a *root) loadResourceRecord(t *resourceTab, recordID string) {
	sess := a.sessionFor(t.connID)
	reader, ok := sess.(engine.RecordReader)
	if !ok {
		t.recordModal = false
		return
	}
	t.recordSeq++
	seq := t.recordSeq
	selected := t.selected
	t.recordLoad, t.recordErr = true, ""
	a.tempChanged()
	var detail *engine.RecordDetail
	var detailErr string
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		d, err := reader.RecordDetail(ctx, selected, recordID)
		if err != nil {
			detailErr = app.ErrorText(err)
			return
		}
		detail = d
	}, func() {
		if a.resourceByID(t.id) != t || t.recordSeq != seq {
			return
		}
		t.recordLoad = false
		t.record, t.recordErr = detail, detailErr
		if t.recordModal {
			t.recordModal = false
			if detailErr != "" {
				a.toastError(detailErr)
			} else if detail != nil {
				a.showResourceRecordModal(detail)
			}
		}
		a.tempChanged()
	})
}

// openResourceRecordModal 双击记录行（或右键查看详情）时异步取完整记录并弹窗。
func (a *root) openResourceRecordModal(t *resourceTab, row int) {
	page := t.pages
	if page == nil || row < 0 || row >= len(page.Rows) {
		return
	}
	id := strconv.Itoa(row)
	if row < len(page.IDs) && page.IDs[row] != "" {
		id = page.IDs[row]
	}
	t.recordModal = true
	t.recordErr = ""
	a.loadResourceRecord(t, id)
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
		active := r.ID == t.selected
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
				if t.actionLoad {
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

func (a *root) resourceRecordsPane(t *resourceTab) {
	th := themeOf(ui.Current())
	if t.selected == "" {
		ui.Text(locales.ResourceSelectHint()).Style(s.TextColor(th.TextMuted))
		return
	}
	a.resourceInfoPane(t)
	a.resourceActionPane(t)
	a.resourceRecordSection(t)
}

// resourceInfoPane 是所选资源的基础信息：固定高度，内容在内部滚动，避免把记录区挤下去。
func (a *root) resourceInfoPane(t *resourceTab) {
	th := themeOf(ui.Current())
	title := string(t.selected)
	if r, ok := t.known[t.selected]; ok && r.DisplayName() != "" {
		title = r.DisplayName()
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(resourceInfoPaneHeight), s.Gap(2),
		s.Padding(0, 0, 4, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(func() {
		ui.Text(title).Style(s.FontWeight(s.Bold), s.SingleLine(true))
		if t.detailEr != "" {
			ui.Text(t.detailEr).Style(s.FontSize(11), s.TextColor(th.Danger))
			return
		}
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(2)).Children(func() {
			if t.detail == nil {
				return
			}
			for _, p := range t.detail.Properties {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(p.Label).Style(s.FontSize(11), s.TextColor(th.TextMuted), s.Width(120), s.SingleLine(true)).Tooltip(p.Label)
					ui.Text(p.Value).Style(s.FontSize(11), s.SingleLine(true), s.Grow(1)).Tooltip(p.Value)
				})
			}
		})
	})
}

func resourceActionCopyText(t *resourceTab) string {
	var b strings.Builder
	if t.actionTitle != "" {
		b.WriteString(t.actionTitle)
		b.WriteString("\n")
	}
	for _, p := range t.actionProps {
		b.WriteString(p.Label)
		b.WriteString(": ")
		b.WriteString(p.Value)
		b.WriteString("\n")
	}
	if len(t.actionBody) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.Write(t.actionBody)
		if !strings.HasSuffix(string(t.actionBody), "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// resourceActionPane 展示索引统计/元信息/定义等右键查询结果：正文可选、整块可一键复制。
func (a *root) resourceActionPane(t *resourceTab) {
	th := themeOf(ui.Current())
	hasContent := t.actionTitle != "" || len(t.actionProps) > 0 || len(t.actionBody) > 0
	if !t.actionLoad && t.actionErr == "" && !hasContent {
		return
	}
	if t.actionLoad && !hasContent {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Spinner()
			ui.Text(locales.ResourceActionRunning()).Style(s.FontSize(11), s.TextColor(th.TextMuted))
		})
		return
	}
	if t.actionErr != "" && !hasContent {
		ui.Text(t.actionErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(resourceActionPaneHeight), s.Gap(4),
		s.Padding(0, 0, 4, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			if t.actionTitle != "" {
				ui.Text(t.actionTitle).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1)).Selectable()
			} else {
				ui.Spacer()
			}
			if t.actionTrunc {
				ui.Text(locales.ResourceTruncated()).Style(s.FontSize(10), s.TextColor(th.Warning))
			}
			if hasContent {
				all := resourceActionCopyText(t)
				iconButtonPlain(iconCopy, locales.ResourceCopyAll(), s.Palette.TextMuted).OnClick(func() {
					ui.Current().WriteClipboard(all)
				})
			}
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(2)).Children(func() {
			if t.actionErr != "" {
				ui.Text(t.actionErr).Style(s.FontSize(11), s.TextColor(th.Danger)).Selectable()
			}
			for _, p := range t.actionProps {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(p.Label).Style(s.FontSize(11), s.TextColor(th.TextMuted), s.Width(120)).Selectable()
					ui.Text(p.Value).Style(s.FontSize(11), s.Grow(1)).Selectable()
				})
			}
			if len(t.actionBody) > 0 {
				ui.Text(string(t.actionBody)).Style(s.Font("monospace"), s.FontSize(11),
					s.TextColor(th.Text), s.Width(s.Fill), s.SingleLine(false)).Selectable()
			}
		})
	})
}

func (a *root) resourceRecordSection(t *resourceTab) {
	th := themeOf(ui.Current())
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(locales.ResourceRecords()).Style(s.FontWeight(s.Bold))
			if t.pages != nil && t.pages.Total >= 0 {
				ui.Text(strconv.FormatInt(t.pages.Total, 10)).Style(s.FontSize(11), s.TextColor(th.TextMuted))
			}
			ui.Spacer()
			if t.pageLoad || t.recordLoad {
				ui.Spinner()
			}
		})
		if t.pageErr != "" {
			ui.Text(t.pageErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		}
		if t.recordErr != "" {
			ui.Text(t.recordErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		}
		if t.pages == nil {
			if !t.pageLoad {
				ui.Text(locales.ResourceNoRecords()).Style(s.FontSize(11), s.TextColor(th.TextMuted))
			}
			return
		}
		a.resourceRecordTable(t)
		if !t.pages.Done {
			ui.Button(locales.ResourceLoadMore()).Style(s.FontSize(11)).OnClick(func() {
				a.loadResourceRecords(t, t.selected, t.pages.Cursor)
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

func (a *root) resourceRecordTable(t *resourceTab) {
	th := themeOf(ui.Current())
	page := t.pages
	if page == nil {
		return
	}
	g := a.resourceGridEnsure(t)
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
		a.openResourceRecordModal(t, row)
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
			a.openResourceRecordModal(t, row)
		})
	})
	tbl.Element.TrackScroll(g.hscroll)
	tbl.Key("resource-records:"+t.id).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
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
