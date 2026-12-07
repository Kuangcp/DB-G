package ui

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// toastTimeout 是错误浮窗的展示时长：到点自动消失，悬停时暂停计时。
const toastTimeout = 4 * time.Second

// toastInfoTimeout 是普通提示（如「已复制」）的展示时长：一闪而过。
const toastInfoTimeout = 1500 * time.Millisecond

// toastError 让下一帧在窗口底部弹出一条错误提示（自动消失）。
// 网络/建连这类发生在后台、且不属于当前控制台的错误走这里，不要占顶栏。
func (a *root) toastError(msg string) {
	a.pushToast(msg, "error", toastTimeout)
}

// toastInfo 让下一帧弹出一条普通提示：只有一行字、更矮、消失更快，
// 不带复制/关闭按钮；错误才是需要细看和复制的那种。
func (a *root) toastInfo(msg string) {
	a.pushToast(msg, "info", toastInfoTimeout)
}

func (a *root) pushToast(msg, typ string, timeout time.Duration) {
	if msg == "" {
		return
	}
	a.toasts.Seq++
	a.toasts.Queue = append(a.toasts.Queue, ui.Toast{
		ID:      fmt.Sprintf("dbg-toast-%d", a.toasts.Seq),
		Title:   msg,
		Type:    typ,
		Timeout: timeout,
	})
}

// flushToasts 在帧首把排队的提示交给 mygo 的 toast 视口。
func (a *root) flushToasts() {
	c := ui.Current()
	for _, t := range a.toasts.Queue {
		c.AddToast(t)
	}
	a.toasts.Queue = nil
}

// toastViewport 是浮窗提示的视口：底部居中、单行、错误用 Danger 描边，
// 右侧可点关闭；展示时长由 Toast.Timeout 决定（mygo 计时，悬停暂停）。
// 视口只在本函数里建一次，替代 mygo 的默认外观，颜色全部取主题。
func (a *root) toastViewport() {
	t := ui.Current().Theme()
	ui.ToastViewportBase(func(viewport ui.Element) {
		viewport.Style(s.Bottom(t.Space(6)), s.Align(s.Center), s.Gap(t.Space(2)))
	}, func(parts ui.ToastParts) {
		if parts.Type == "error" {
			parts.Root.Style(s.Background(s.Palette.Surface), s.BorderWidth(1),
				s.BorderColor(s.Palette.Danger), s.Radius(t.Space(1.5)))
		}
		ui.Text(parts.Title).Style(s.FontSize(12), s.TextColor(s.Palette.Text), s.SingleLine(true))
		parts.ActionButton()
	})
}
