package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// dbTab 是 Redis 的 DB 浏览标签：左侧键前缀树、右侧当前键详情，
// 顶部是本 DB 自己的键子标签；键不再进全局标签条。
type dbTab struct {
	id     string
	connID string
	db     string

	keys      map[string]*keyTab // key → 子视图状态
	order     []string           // 子标签的打开顺序
	activeKey string             // 右侧当前键（"" = 空态）
	treeWidth float32            // 左侧键树的宽度（Split）
	tabScroll ui.ScrollState     // 键子标签条的横向滚动
	shownKey  string             // 上次已滚进可视区的活动键（避免每帧抢滚动）
}

const (
	dbTreeWidthDefault float32 = 280
	dbTreeWidthMin     float32 = 140
	dbTreeWidthMax     float32 = 560
)

func (t *dbTab) tempID() string     { return t.id }
func (t *dbTab) tempConnID() string { return t.connID }

func dbTabID(connID, db string) string { return "db|" + connID + "|" + db }

func (a *root) dbByID(id string) *dbTab {
	t, _ := a.tabs.TempTabs[id].(*dbTab)
	return t
}

func (a *root) activeDBTab() *dbTab {
	return a.dbByID(a.tabs.ActiveTemp)
}

func (a *root) openDBTab(p app.ConnProfile, db string) {
	id := dbTabID(p.ID, db)
	if a.tabs.TempTabs == nil {
		a.tabs.TempTabs = map[string]tempTab{}
	}
	t := a.dbByID(id)
	if t == nil {
		t = &dbTab{
			id: id, connID: p.ID, db: db,
			keys:      map[string]*keyTab{},
			treeWidth: dbTreeWidthDefault,
		}
		a.tabs.TempTabs[id] = t
		a.tabs.TempOrder = append(a.tabs.TempOrder, id)
		app.LogInfo("catalog", "redis db tab open", "conn", p.Name, "db", db)
	}
	a.activateDBTab(id)
}

func (a *root) activateDBTab(id string) {
	t := a.dbByID(id)
	if t == nil {
		return
	}
	if t.keys == nil {
		t.keys = map[string]*keyTab{}
	}
	if a.tabs.ActiveTemp == id {
		if k := t.keys[t.activeKey]; k != nil {
			a.ensureKeyTab(k)
		}
		return
	}
	if a.viewerActive() {
		a.leaveViewer()
	}
	a.tabs.ActiveTemp = id
	a.stopInlineEdit()
	a.edit.CellOpen, a.edit.PreviewOpen, a.grid.filterOpen = false, false, false
	if a.tabs.ConsoleGrid == nil {
		a.tabs.ConsoleGrid = newGridState()
	}
	a.grid = a.tabs.ConsoleGrid
	if k := t.keys[t.activeKey]; k != nil {
		a.ensureKeyTab(k)
	}
}

func (a *root) closeDBTab(id string) {
	t := a.dbByID(id)
	if t == nil {
		return
	}
	// 键子视图随 DB 页签一起丢弃：异步回调靠 closed 判活。
	for _, k := range t.keys {
		k.closed = true
	}
	t.keys = map[string]*keyTab{}
	t.order, t.activeKey = nil, ""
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
	app.LogInfo("catalog", "redis db tab close", "db", t.db)
}

func (a *root) dbTabPane(c *ui.Context, t *dbTab) {
	p, ok := a.store.Get(t.connID)
	if !ok {
		ui.Text(c, locales.RunConnDeleted()).TextColor(c.Theme().TextMuted)
		return
	}
	if t.keys == nil {
		t.keys = map[string]*keyTab{}
	}
	if t.treeWidth <= 0 {
		t.treeWidth = dbTreeWidthDefault
	}
	t.treeWidth = max(dbTreeWidthMin, min(dbTreeWidthMax, t.treeWidth))
	th := c.Theme()
	ui.Column(c).Fill().Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconDatabase).FontSize(16).TextColor(connKindColor("redis"))
			ui.Text(c, t.db).Bold()
			ui.Text(c, p.Name).FontSize(12).TextColor(th.TextMuted)
			ui.Spacer(c)
			if iconButtonPlain(c, iconRefresh, locales.KeyspaceRefresh(), th.TextMuted).Clicked() {
				a.reloadKeyspace(p, t.db)
			}
		})
		if len(t.order) > 0 {
			a.keyViewTabs(c, t)
		}
		split := ui.Split(c, &t.treeWidth, func() {
			ui.Column(c).FillHeight().Children(func() {
				a.keyspaceHeader(c, p, t.db, 0)
				ui.Scroll(c).Grow(1).Children(func() {
					a.keyspaceTree(c, p, t.db, 0)
				})
			})
		}, func() {
			ui.Column(c).FillHeight().Grow(1).Children(func() {
				if k := t.keys[t.activeKey]; k != nil {
					a.keyPane(c, k)
					return
				}
				ui.Text(c, locales.DbKeyEmpty()).TextColor(th.TextMuted)
			})
		})
		split.Fill()
	})
}

func (a *root) dbTabButton(c *ui.Context, t *dbTab, first bool) ui.Element {
	th := c.Theme()
	size := a.tabFontSize()
	height := a.tabContentHeight(c)
	active := a.tabs.ActiveTemp == t.id
	btn := ui.ButtonBase(c).Label(t.db).Gap(5).Height(height).Padding(2, 9)
	if !first {
		btn.BorderWidth(0, 0, 0, 1).BorderColor(th.Border)
	}
	if active {
		btn.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, th.Accent, 0)
		})
	} else if btn.Hovered() {
		btn.Background(th.SurfaceHover)
	}
	btn.Children(func() {
		ui.Icon(c, iconDatabase).FontSize(size).TextColor(th.TextMuted)
		txt := ui.Text(c, t.db).FontSize(size).SingleLine()
		if active {
			txt.Bold()
		}
	})
	btn.Tooltip(locales.ViewerTabTooltip(a.connName(t.connID), t.db))
	if btn.Clicked() {
		a.activateDBTab(t.id)
	}
	btn.ContextMenu(func(m *ui.Menu) {
		if m.Item(locales.CommonClose()).Chosen() {
			a.closeDBTab(t.id)
		}
	})
	return btn
}

func (a *root) tabPanelDBRow(c *ui.Context, t *dbTab, collapsed bool) ui.Element {
	th := c.Theme()
	active := a.tabs.ActiveTemp == t.id
	row := a.tabPanelRowFrame(c, t.db, collapsed, active)
	row.Tooltip(locales.ViewerTabTooltip(a.connName(t.connID), t.db))
	row.Children(func() {
		ui.Icon(c, iconDatabase).FontSize(15).TextColor(th.TextMuted)
		if collapsed {
			return
		}
		txt := ui.Text(c, t.db).FontSize(a.tabFontSize()).SingleLine()
		if active {
			txt.Bold()
		}
	})
	if row.Clicked() {
		a.activateDBTab(t.id)
	}
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item(locales.CommonClose()).Chosen() {
			a.closeDBTab(t.id)
		}
	})
	return row
}
