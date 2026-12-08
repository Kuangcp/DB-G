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
