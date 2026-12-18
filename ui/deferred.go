package ui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// deferUI 把一个动作排到当前事件回合之后执行。1.0 里视图只构建一次，
// 不能再靠下一帧队列；用 c.Post 回投 UI 线程。测试在视图外调用时立即执行。
func (a *root) deferUI(fn func()) {
	if fn == nil {
		return
	}
	if a.treeProbe.on {
		t0 := time.Now()
		defer func() { a.treeProbe.post += time.Since(t0) }()
	}
	posted := false
	func() {
		defer func() {
			if recover() != nil && !posted {
				fn()
			}
		}()
		ui.Current().Post(fn)
		posted = true
	}()
	if posted {
		return
	}
}

// drainDeferred 按 FIFO 执行队列；执行期间新增的动作也会在同一轮排空。
func (a *root) drainDeferred() {
	for len(a.deferred) > 0 {
		fn := a.deferred[0]
		a.deferred = a.deferred[1:]
		fn()
	}
}

// deferActivateConsole 安排下一帧激活控制台；appendSQL 非空时随后插入正文。
func (a *root) deferActivateConsole(id, appendSQL string) {
	if id == "" && appendSQL == "" {
		return
	}
	a.deferUI(func() {
		if id != "" {
			a.activateConsole(id)
		}
		if appendSQL != "" {
			a.insertSQLAtCaret(appendSQL)
		}
	})
}

// deferActivateViewer 安排下一帧激活表视图标签。
func (a *root) deferActivateViewer(id string) {
	if id == "" {
		return
	}
	a.deferUI(func() { a.activateViewer(id) })
}

// deferActivateMonitor 安排下一帧激活监控标签。
func (a *root) deferActivateMonitor(connID string) {
	if connID == "" {
		return
	}
	a.deferUI(func() { a.activateMonitor(connID) })
}

// deferCloseConsole 安排下一帧关闭控制台。
func (a *root) deferCloseConsole(id string) {
	if id == "" {
		return
	}
	a.deferUI(func() { a.closeConsole(id) })
}

// deferSwitchWorkspace 安排下一帧切工作区，并激活该工作区上次的控制台。
func (a *root) deferSwitchWorkspace(id string) {
	defer a.tabsChanged()
	if id == "" {
		return
	}
	a.deferUI(func() {
		m := a.consoleMgr()
		if m == nil {
			return
		}
		if _, ok := m.SetActiveWorkspace(id); !ok {
			return
		}
		if rec, ok := m.Active(); ok {
			a.activateConsole(rec.ID)
		} else {
			a.clearEditorConsole()
		}
	})
}
