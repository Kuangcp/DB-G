package ui

import (
	"fmt"
	"time"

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
func (a *root) flushToasts(c *ui.Context) {
	for _, t := range a.toasts.Queue {
		c.AddToast(t)
	}
	a.toasts.Queue = nil
}

// toastViewport 是浮窗提示的视口：底部居中、单行、错误用 Danger 描边，
// 右侧可点关闭；展示时长由 Toast.Timeout 决定（mygo 计时，悬停暂停）。
// 视口只在本函数里建一次，替代 mygo 的默认外观，颜色全部取主题。
func (a *root) toastViewport(c *ui.Context) {
	t := c.Theme()
	w, _ := c.Size()
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		if len(toasts) == 0 {
			return
		}
		viewport.Bottom(t.Space(6)).AlignItems(ui.Center).Gap(t.Space(2))
		for _, msg := range toasts {
			parts := ui.ToastBase(c, msg)
			if msg.Type != "error" {
				// 普通提示：一行中性文字，无边框、无按钮，矮一些，一闪而过。
				parts.Root.Row().AlignItems(ui.Center).
					Padding(t.Space(1), t.Space(2.5)).Radius(t.Space(1)).
					MaxWidth(w - t.Space(12)).Background(t.Surface)
				parts.Root.Children(func() {
					ui.Text(c, msg.Title).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
				})
				continue
			}
			// 错误：Danger 描边，右侧给复制与关闭——错误文本常要拷出去分析。
			box := parts.Root.Row().AlignItems(ui.Center).Gap(t.Space(2)).
				Padding(t.Space(1.5), t.Space(3)).Radius(t.Space(1.5)).
				MaxWidth(w-t.Space(12)).Background(t.Surface).
				Border(1, t.Danger)
			box.Children(func() {
				ui.Text(c, msg.Title).FontSize(12.5).TextColor(t.Text).
					SingleLine().Tooltip(msg.Title)
				// 复制在关闭左边：错误文本往往要贴出去分析。
				copyBtn := ui.ButtonBase(c).Label(locales.CommonCopy()).Tooltip(locales.CommonCopy()).
					Padding(t.Space(0.75)).Radius(t.Space(0.75))
				copyBtn.Children(func() { iconChild(c, iconCopy, t.TextMuted) })
				if copyBtn.Hovered() {
					copyBtn.Background(t.SurfaceHover)
				}
				if copyBtn.Clicked() {
					c.WriteClipboard(msg.Title)
					a.toastInfo(locales.ViewerCopied())
				}
				closeBtn := parts.CloseButton().Label(locales.CommonClose()).
					Tooltip(locales.CommonClose()).Padding(t.Space(0.75)).Radius(t.Space(0.75))
				closeBtn.Children(func() { iconChild(c, iconClose, t.TextMuted) })
				if closeBtn.Hovered() {
					closeBtn.Background(t.SurfaceHover)
				}
			})
		}
	})
}
