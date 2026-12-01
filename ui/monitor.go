package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// monitorTab 是一个数据源的临时监控标签；不落盘，一个连接一个。
type monitorTab struct {
	connID  string
	name    string
	profile app.ConnProfile
}

func (t *monitorTab) id() string { return t.connID }

func (a *root) newMonitorTab(p app.ConnProfile) *monitorTab {
	name := p.Name
	if name == "" {
		name = p.ID
	}
	return &monitorTab{connID: p.ID, name: name, profile: p}
}

// openMonitorTab 打开或激活一个数据源的监控标签；不支持的数据源直接忽略。
func (a *root) openMonitorTab(p app.ConnProfile) {
	meta, ok := engine.Meta(p.Kind)
	if !ok || !meta.Monitor {
		return
	}
	if a.tabs.MonitorTabs == nil {
		a.tabs.MonitorTabs = map[string]*monitorTab{}
	}
	t := a.tabs.MonitorTabs[p.ID]
	if t == nil {
		t = a.newMonitorTab(p)
		a.tabs.MonitorTabs[p.ID] = t
		a.tabs.MonitorOrder = append(a.tabs.MonitorOrder, p.ID)
		app.LogInfo("monitor", "open", "conn", p.Name, "kind", p.Kind)
	}
	a.activateMonitor(p.ID)
}

// activateMonitor 切到监控标签；监控标签不拥有编辑器/结果网格。
func (a *root) activateMonitor(connID string) {
	if a.tabs.MonitorTabs[connID] == nil {
		return
	}
	if a.tabs.ActiveMonitor == connID {
		return
	}
	if a.tabs.ActiveMonitor != "" {
		a.tabs.ActiveMonitor = connID
		a.touchConsoleMRU("mon:" + connID)
		return
	}
	if a.viewerActive() {
		a.leaveViewer()
	} else if a.tabs.ActiveConsole != "" {
		if err := a.flushActive(); err != nil {
			a.externalFlushFailed(err)
			return
		}
		a.tabs.ConsoleGrid = a.grid
	}
	a.tabs.ActiveMonitor = connID
	a.stopInlineEdit()
	a.edit.CellOpen, a.edit.PreviewOpen, a.grid.filterOpen = false, false, false
	a.touchConsoleMRU("mon:" + connID)
}

// leaveMonitor 离开监控标签，回到原来的控制台/表视图。
func (a *root) leaveMonitor() {
	a.tabs.ActiveMonitor = ""
}

func (a *root) monitorActive() bool {
	return a.tabs.ActiveMonitor != "" && a.tabs.MonitorTabs[a.tabs.ActiveMonitor] != nil
}

func (a *root) activeMonitorTab() *monitorTab {
	if !a.monitorActive() {
		return nil
	}
	return a.tabs.MonitorTabs[a.tabs.ActiveMonitor]
}

func (a *root) closeMonitorTab(connID string) {
	t := a.tabs.MonitorTabs[connID]
	if t == nil {
		return
	}
	delete(a.tabs.MonitorTabs, connID)
	for i, id := range a.tabs.MonitorOrder {
		if id == connID {
			a.tabs.MonitorOrder = append(a.tabs.MonitorOrder[:i], a.tabs.MonitorOrder[i+1:]...)
			break
		}
	}
	if a.tabs.ActiveMonitor == connID {
		a.tabs.ActiveMonitor = ""
	}
	app.LogInfo("monitor", "close", "conn", t.name)
}

// closeMonitorsOf 关闭某个数据源的全部监控标签（删连接/改目标/同步刷新时用）。
func (a *root) closeMonitorsOf(connID string) {
	for _, id := range append([]string(nil), a.tabs.MonitorOrder...) {
		if t := a.tabs.MonitorTabs[id]; t != nil && t.connID == connID {
			a.closeMonitorTab(id)
		}
	}
}

// monitorPane 是监控标签的内容区。Task 8 接入快照后替换为真实仪表盘。
func (a *root) monitorPane(c *ui.Context) {
	t := a.activeMonitorTab()
	if t == nil {
		return
	}
	th := c.Theme()
	ui.Column(c).Fill().Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if icon := connKindIcon(t.profile.Kind); icon != nil {
				ui.Icon(c, icon).FontSize(16).TextColor(connKindColor(t.profile.Kind))
			}
			ui.Text(c, t.name).FontSize(14).Bold()
			ui.Text(c, locales.MonitorTabTitle()).FontSize(12).TextColor(th.TextMuted)
			ui.Spacer(c)
		})
		ui.Text(c, locales.ViewerLoading()).FontSize(12).TextColor(th.TextMuted)
		ui.Spacer(c)
	})
}
