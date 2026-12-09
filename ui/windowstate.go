package ui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// settingsStateKey 是设置窗口在 window-state.json 里的键。
const settingsStateKey = "settings"

// SetWindowStateStore 注入窗口位置/大小的存储（main 的 window-state.json）。
// 设置窗口不经过 main，打开时由这里补回上次的普通窗口位置与尺寸。
func (a *root) SetWindowStateStore(s mygo.WindowStateStore) {
	a.windowStates = s
}

// applyMenuPresentation 让当前窗口的右键菜单与菜单按钮在窗口内绘制，
// 跟随应用主题；没有真实窗口（headless 测试）时保持系统菜单。
func (a *root) applyMenuPresentation() {
	if a.drawnMenus {
		ui.Current().SetMenuPresentation(ui.PopoverMenus)
	}
}

// restoreSettingsBounds 把保存的普通窗口位置/大小补到新开的设置窗口上。
// mygo 在 X11 上恢复尺寸但不恢复位置；这里两者都显式设置，并跳过已最大化、
// 全屏或不在任何显示器上的记录，避免窗口出现在够不到的地方。
func (a *root) restoreSettingsBounds(win settingsWin) {
	if win == nil || a.windowStates == nil {
		return
	}
	states, err := a.windowStates.LoadWindowStates()
	if err != nil {
		return
	}
	st, ok := states[settingsStateKey]
	if !ok || st.Width <= 0 || st.Height <= 0 || st.Maximized || st.FullScreen {
		return
	}
	// 只有真实窗口才查显示器；headless 测试里 Screen 会等主循环。
	if a.drawnMenus && !windowStateOnScreen(st) {
		return
	}
	win.SetSize(st.Width, st.Height)
	win.SetPosition(st.X, st.Y)
}

// windowStateOnScreen 判断保存的窗口范围是否与某个显示器工作区相交；
// 测试环境没有显示器信息时按可见处理。
func windowStateOnScreen(st mygo.WindowState) bool {
	displays := mygo.Screen.Displays()
	if len(displays) == 0 {
		return true
	}
	for _, d := range displays {
		wa := d.WorkArea
		if st.X < wa.X+wa.Width && st.X+st.Width > wa.X &&
			st.Y < wa.Y+wa.Height && st.Y+st.Height > wa.Y {
			return true
		}
	}
	return false
}
