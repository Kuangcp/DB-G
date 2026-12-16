package ui

import (
	"context"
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

// resourceTab 是资源类插件（CapResources）的内存浏览标签：
// 左侧懒加载资源树，右侧记录页与详情，不落盘。
type resourceTab struct {
	id     string
	connID string

	roots    []engine.Resource
	loaded   bool
	loading  bool
	err      string
	children map[engine.ResourceID]*engine.ResourcePage
	expanded map[engine.ResourceID]bool
	childErr map[engine.ResourceID]string

	selected engine.ResourceID
	detail   *engine.ResourceDetail
	detailEr string

	pages      *engine.RecordPage
	pageErr    string
	pageLoad   bool
	record     *engine.RecordDetail
	recordErr  string
	recordLoad bool

	health *engine.Health
	filter *ui.Signal[string]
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
			expanded: map[engine.ResourceID]bool{},
			childErr: map[engine.ResourceID]string{},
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
		if t.err == "" {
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
	delete(t.childErr, id)
	a.tempChanged()
	var page *engine.ResourcePage
	var childErr string
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		got, err := browser.ResourceChildren(ctx, id, cursor, "", 500)
		if err != nil {
			childErr = app.ErrorText(err)
			return
		}
		page = got
	}, func() {
		if childErr != "" {
			t.childErr[id] = childErr
		} else if cursor == "" || t.children[id] == nil {
			t.children[id] = page
		} else {
			t.children[id].Resources = append(t.children[id].Resources, page.Resources...)
			t.children[id].Cursor, t.children[id].Done = page.Cursor, page.Done
		}
		a.tempChanged()
	})
}

func (a *root) selectResource(t *resourceTab, r engine.Resource) {
	t.selected = r.ID
	t.detail, t.detailEr = nil, ""
	t.pages, t.pageErr, t.record, t.recordErr = nil, "", nil, ""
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
		return
	}
	t.recordLoad, t.recordErr = true, ""
	a.tempChanged()
	var detail *engine.RecordDetail
	var detailErr string
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		d, err := reader.RecordDetail(ctx, t.selected, recordID)
		if err != nil {
			detailErr = app.ErrorText(err)
			return
		}
		detail = d
	}, func() {
		t.recordLoad = false
		t.record, t.recordErr = detail, detailErr
		a.tempChanged()
	})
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

// resourcePane 是资源标签的整页：左树右记录/详情。
func (a *root) resourcePane() {
	c := ui.Current()
	th := themeOf(c)
	tb := a.activeResourceTab()
	if tb == nil {
		return
	}
	a.maybeLoadResourceRoots(tb)
	ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(240), s.Height(s.Fill), s.Gap(4), s.Padding(0, th.Space(1)),
			s.BorderWidth(0, 1, 0, 0), s.BorderColor(th.Border)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Text(a.connName(tb.connID)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
				ui.Spacer()
				if tb.health != nil {
					ui.Text("●").Style(s.FontSize(10), s.TextColor(healthColor(th, tb.health.Status))).Tooltip(healthText(tb.health))
				}
				iconButtonPlain(iconRefresh, locales.ResourceRefresh(), s.Palette.TextMuted).OnClick(func() {
					tb.loaded, tb.roots, tb.children = false, nil, map[engine.ResourceID]*engine.ResourcePage{}
					a.maybeLoadResourceRoots(tb)
					a.tempChanged()
				})
			})
			ui.TextInput(tb.filter).Placeholder(locales.ResourceSearch()).Label(locales.ResourceSearch()).
				Style(s.Radius(controlRadius())).OnChange(func() { a.tempChanged() })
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
		ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.Gap(6), s.Padding(0, th.Space(1))).Children(func() {
			a.resourceRecordsPane(tb)
		})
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
		if filter != "" && !strings.Contains(strings.ToLower(r.DisplayName()), filter) {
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

func (a *root) resourceRecordsPane(t *resourceTab) {
	th := themeOf(ui.Current())
	if t.selected == "" {
		ui.Text(locales.ResourceSelectHint()).Style(s.TextColor(th.TextMuted))
		return
	}
	if t.detail != nil {
		for _, p := range t.detail.Properties {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Text(p.Label).Style(s.FontSize(11), s.TextColor(th.TextMuted), s.Width(120), s.SingleLine(true))
				ui.Text(p.Value).Style(s.FontSize(11), s.SingleLine(true)).Tooltip(p.Value)
			})
		}
	}
	if t.detailEr != "" {
		ui.Text(t.detailEr).Style(s.FontSize(11), s.TextColor(th.Danger))
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Text(locales.ResourceRecords()).Style(s.FontWeight(s.Bold))
		if t.pages != nil && t.pages.Total >= 0 {
			ui.Text(strconv.FormatInt(t.pages.Total, 10)).Style(s.FontSize(11), s.TextColor(th.TextMuted))
		}
		ui.Spacer()
		if t.pageLoad {
			ui.Spinner()
		}
	})
	if t.pageErr != "" {
		ui.Text(t.pageErr).Style(s.FontSize(11), s.TextColor(th.Danger))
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
	a.resourceRecordDetail(t)
}

func (a *root) resourceRecordTable(t *resourceTab) {
	th := themeOf(ui.Current())
	page := t.pages
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		for i, rowVals := range page.Rows {
			i := i
			vals := rowVals
			row := ui.ButtonBase().Label(strings.Join(resourceCellStrings(vals), " | "))
			row.Style(s.Width(s.Fill), s.Justify(s.Start), s.Gap(8), s.Padding(3, 4))
			row.Style(s.Hover(s.Background(th.SurfaceHover)))
			row.Children(func() {
				for j := range page.Columns {
					var text string
					if j < len(vals) {
						text = resourceCellString(vals[j])
					}
					ui.Text(text).Style(s.Grow(1), s.FontSize(11), s.SingleLine(true)).Tooltip(text)
				}
			})
			row.OnClick(func() {
				id := strconv.Itoa(i)
				if i < len(page.IDs) && page.IDs[i] != "" {
					id = page.IDs[i]
				}
				a.loadResourceRecord(t, id)
			})
		}
	})
}

func (a *root) resourceRecordDetail(t *resourceTab) {
	th := themeOf(ui.Current())
	if t.recordLoad {
		ui.Spinner()
		return
	}
	if t.recordErr != "" {
		ui.Text(t.recordErr).Style(s.FontSize(11), s.TextColor(th.Danger))
		return
	}
	if t.record == nil {
		return
	}
	ui.Column().Style(s.Gap(4), s.MaxHeight(220)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(locales.ResourceDetail()).Style(s.FontWeight(s.Bold))
			if t.record.Truncated {
				ui.Text(locales.ResourceTruncated()).Style(s.FontSize(10), s.TextColor(th.Warning))
			}
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(2)).Children(func() {
			for i, col := range t.record.Columns {
				if col == "value" || col == "_source" || i >= len(t.record.Row) {
					continue
				}
				val := resourceCellString(t.record.Row[i])
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Text(col).Style(s.FontSize(11), s.TextColor(th.TextMuted), s.Width(100), s.SingleLine(true))
					ui.Text(val).Style(s.FontSize(11), s.SingleLine(true)).Tooltip(val)
				})
			}
			if len(t.record.Body) > 0 {
				ui.Text(string(t.record.Body)).Style(s.FontSize(11), s.TextColor(th.Text), s.SingleLine(false))
			}
		})
	})
}

func resourceCellStrings(vals []any) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = resourceCellString(v)
	}
	return out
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
