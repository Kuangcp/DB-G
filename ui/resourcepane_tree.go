package ui

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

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
				textInput(tb.filter).Placeholder(locales.ResourceSearch()).Label(locales.ResourceSearch()).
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
