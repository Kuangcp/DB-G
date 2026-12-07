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
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, _ := c.Size()
	ui.ToastViewportBase(func(viewport ui.Element, toasts []ui.Toast) {
		if len(toasts) == 0 {
			return
		}
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
		viewport.Bottom(t.Space(6)).AlignItems(s.Center).Gap(t.Space(2))
		for _, msg := range toasts {
			// TODO(mygo 1.0): ui.ToastBase is gone: ToastViewportBase's toast function gets each toast's ToastParts, and c.AddToast adds one
			parts := ui.ToastBase(msg)
			if msg.Type != "error" {
				// 普通提示：一行中性文字，无边框、无按钮，矮一些，一闪而过。
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .MaxWidth is an attribute now: put s.MaxWidth(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Row is an attribute now: put s.Direction(s.Horizontal) in the element's Style, given a signal or a function of the state
				parts.Root.Row().AlignItems(s.Center).
					Padding(t.Space(1), t.Space(2.5)).Radius(t.Space(1)).
					MaxWidth(w - t.Space(12)).Background(s.Palette.Surface)
				parts.Root.Children(func() {
					ui.Text(msg.Title).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
				continue
			}
			// 错误：Danger 描边，右侧给复制与关闭——错误文本常要拷出去分析。
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .MaxWidth is an attribute now: put s.MaxWidth(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Row is an attribute now: put s.Direction(s.Horizontal) in the element's Style, given a signal or a function of the state
			box := parts.Root.Row().AlignItems(s.Center).Gap(t.Space(2)).
				Padding(t.Space(1.5), t.Space(3)).Radius(t.Space(1.5)).
				MaxWidth(w-t.Space(12)).Background(s.Palette.Surface).
				Border(1, s.Palette.Danger)
			box.Children(func() {
				ui.Text(msg.Title).Style(s.FontSize(12.5), s.TextColor(s.Palette.Text), s.SingleLine(true)).Tooltip(msg.Title)
				// 复制在关闭左边：错误文本往往要贴出去分析。
				// TODO(mygo 1.0): .Padding(t.Space(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Radius(t.Space(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				copyBtn := ui.ButtonBase().Label(locales.CommonCopy()).Tooltip(locales.CommonCopy()).
					Style(s.Padding(t.Space(0.75)), s.Radius(t.Space(0.75)))
				copyBtn.Children(func() { iconChild(iconCopy, s.Palette.TextMuted) })
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if copyBtn.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					copyBtn.Background(s.Palette.SurfaceHover)
				}
				copyBtn.OnClick(func() {
					c.WriteClipboard(msg.Title)
					a.toastInfo(locales.ViewerCopied())
				})
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				closeBtn := parts.CloseButton().Label(locales.CommonClose()).
					Tooltip(locales.CommonClose()).Padding(t.Space(0.75)).Radius(t.Space(0.75))
				closeBtn.Children(func() { iconChild(iconClose, s.Palette.TextMuted) })
				if closeBtn.Hovered() {
					closeBtn.Background(s.Palette.SurfaceHover)
				}
			})
		}
	})
}
