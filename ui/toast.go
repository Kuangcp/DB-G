package ui

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// toastTimeout 是错误浮窗的展示时长：到点自动消失，悬停时暂停计时。
const toastTimeout = 4 * time.Second

// toastInfoTimeout 是普通提示（如「已复制」）的展示时长：一闪而过。
const toastInfoTimeout = 1500 * time.Millisecond

// toastError 弹出一条错误提示（自动消失）。
// 网络/建连这类发生在后台、且不属于当前控制台的错误走这里，不要占顶栏。
func (a *root) toastError(msg string) {
	a.pushToast(msg, "error", toastTimeout)
}

// toastInfo 弹出一条普通提示：只有一行字、更矮、消失更快，
// 不带复制/关闭按钮；错误才是需要细看和复制的那种。
func (a *root) toastInfo(msg string) {
	a.pushToast(msg, "info", toastInfoTimeout)
}

func (a *root) pushToast(msg, typ string, timeout time.Duration) {
	if msg == "" {
		return
	}
	a.toasts.Seq++
	t := ui.Toast{
		ID:      fmt.Sprintf("dbg-toast-%d", a.toasts.Seq),
		Title:   msg,
		Type:    typ,
		Timeout: timeout,
	}
	// 视图起来之后直接交给视口；窗口构建前（启动阶段）先排队，
	// 首帧由 flushToasts 交付。
	if a.addToastNow(t) {
		return
	}
	a.toasts.Queue = append(a.toasts.Queue, t)
}

// addToastNow 在当前窗口里立刻显示一条提示；不在 UI 上下文时返回 false。
func (a *root) addToastNow(t ui.Toast) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	ui.Current().AddToast(t)
	return true
}

// flushToasts 在首帧把窗口构建前排队的提示交给 mygo 的 toast 视口。
// 视图体不能写信号：排到帧后再交给窗口（AddToast 会写视口状态）。
func (a *root) flushToasts() {
	if len(a.toasts.Queue) == 0 {
		return
	}
	c := ui.Current()
	queue := a.toasts.Queue
	a.toasts.Queue = nil
	c.Post(func() {
		for _, t := range queue {
			c.AddToast(t)
		}
	})
}

// toastViewport 是浮窗提示的视口：底部居中、单行，错误用 Danger 描边并带
// 复制/关闭按钮；展示时长由 Toast.Timeout 决定（mygo 计时，悬停暂停）。
// 视口只在本函数里建一次，替代 mygo 的默认外观，颜色全部取主题。
func (a *root) toastViewport() {
	t := themeOf(ui.Current())
	ui.ToastViewportBase(func(viewport ui.Element) {
		// 只占底部一条：全屏填充会盖住整个窗口，挡住下面的点击。
		viewport.Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(t.Space(6)),
			s.Align(s.Center), s.Gap(t.Space(2)), s.Padding(0, 16))
	}, func(parts ui.ToastParts) {
		look := s.Of(s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
		if parts.Type == "error" {
			look = s.Of(s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Danger))
		}
		parts.Root.Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(t.Space(1.5)),
			s.Padding(t.Space(1), t.Space(2)), s.Radius(t.Space(1.5)), s.MaxWidth(720), look)
		ui.Text(parts.Title).Style(s.FontSize(12), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Grow(1))
		if parts.Type == "error" {
			iconButtonPlain(iconCopy, locales.CommonCopy(), s.Palette.TextMuted).OnClick(func() {
				ui.Current().WriteClipboard(parts.Title)
				a.toastInfo(locales.ViewerCopied())
			})
			iconButtonPlain(iconClose, locales.CommonClose(), s.Palette.TextMuted).OnClick(parts.Dismiss)
		} else if parts.Action != "" {
			parts.ActionButton().Children(func() {
				ui.Text(parts.Action)
			})
		}
	})
}
