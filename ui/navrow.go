package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// sideNavRow 是侧边导航的一行：没有按钮外观，行底一条分隔线，选中项用 accent
	// 浅底 + 加粗，悬停浮浅底。连接弹窗的数据源列表和设置窗口的分区导航共用。
)

func sideNavRow(label string, icon *ui.SVG, iconColor s.Color, selected bool) ui.Element {
	row := ui.ButtonBase().Label(label).Style(s.Padding(10, 10), s.Gap(10), s.Justify(s.Start), s.Align(s.Center))
	// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
	row.Style(s.BorderWidth(0, 0, 1, 0)).Style(s.BorderColor(s.Palette.Border))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case selected:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
	case legacyHovered(row):
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Background(s.Palette.SurfaceHover))
	}
	row.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if icon != nil {
			ic := ui.Icon(icon).Style(s.FontSize(16))
			if iconColor.A > 0 {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				ic.Style(s.TextColor(iconColor))
			}
		}
		txt := ui.Text(label).Style(s.SingleLine(true))
		if selected {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			txt.Style(s.FontWeight(s.Bold))
		} else {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			txt.Style(s.TextColor(s.Palette.TextMuted))
		}
	})
	return row
}
