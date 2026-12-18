package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// sideNavRow 是侧边导航的一行：没有按钮外观，行底一条分隔线，选中项用 accent
	// 浅底 + 加粗，悬停浮浅底。连接弹窗的数据源列表和设置窗口的分区导航共用。
)

func sideNavRow(label string, icon *ui.SVG, iconColor s.Color, selected bool) ui.Element {
	row := ui.ButtonBase().Label(label).Style(s.Padding(10, 10), s.Gap(10), s.Justify(s.Start), s.Align(s.Center))
	row.Style(s.BorderWidth(0, 0, 1, 0)).Style(s.BorderColor(s.Palette.Border))
	if selected {
		row.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
	} else {
		row.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
	}
	row.Children(func() {
		if icon != nil {
			ic := ui.Icon(icon).Style(s.FontSize(16))
			if iconColor.A > 0 {
				ic.Style(s.TextColor(iconColor))
			}
		}
		txt := ui.Text(label).Style(s.SingleLine(true))
		if selected {
			txt.Style(s.FontWeight(s.Bold))
		} else {
			txt.Style(s.TextColor(s.Palette.TextMuted))
		}
	})
	return row
}

// sideNavRowBound 是 sideNavRow 的响应式版本：选中状态由 Selector 逐行读取，
// 切换分区时只有两行（旧选中/新选中）更新，不重建整个导航。
func sideNavRowBound(label string, icon *ui.SVG, iconColor s.Color, selected func() bool) ui.Element {
	row := ui.ButtonBase().Label(label).Style(s.Padding(10, 10), s.Gap(10), s.Justify(s.Start), s.Align(s.Center))
	row.Style(s.BorderWidth(0, 0, 1, 0)).Style(s.BorderColor(s.Palette.Border))
	row.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
	row.Style(s.Dynamic(func() s.Attr {
		if selected() {
			return s.Background(s.Palette.Accent.Alpha(0.12))
		}
		return s.Background(s.Transparent)
	}))
	row.Children(func() {
		if icon != nil {
			ic := ui.Icon(icon).Style(s.FontSize(16))
			if iconColor.A > 0 {
				ic.Style(s.TextColor(iconColor))
			}
		}
		txt := ui.Text(label).Style(s.SingleLine(true))
		txt.Style(s.Dynamic(func() s.Attr {
			if selected() {
				return s.FontWeight(s.Bold)
			}
			return s.TextColor(s.Palette.TextMuted)
		}))
	})
	return row
}
