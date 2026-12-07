package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// inlinePickButtonW 是结果单元格里时间选择按钮的宽度：输入框让出这一条。
const inlinePickButtonW = 22

// columnTimeShape 返回结果某列声明类型的时间形态；非时间列或没有编辑计划时
// 返回 app.TimeShapeNone。
func (a *root) columnTimeShape(col int) app.TimeShape {
	if a.grid.plan == nil || col < 0 || col >= len(a.grid.plan.Types) {
		return app.TimeShapeNone
	}
	return app.TimeShapeOf(a.grid.plan.Types[col])
}

// columnDBType 返回结果某列的声明类型（与 plan.Types 对齐）；未知时为空串。
func (a *root) columnDBType(col int) string {
	if a.grid.plan == nil || col < 0 || col >= len(a.grid.plan.Types) {
		return ""
	}
	return a.grid.plan.Types[col]
}

// inlinePickButton 是内联编辑时单元格右侧的日历按钮，点开日期/时间选择浮层。
// KeepFocus 让点击它不把焦点从输入框移走，内联编辑不会因为失焦提前提交。
func (a *root) inlinePickButton() {
	tip := locales.EditPickDateTime()
	switch a.edit.PickShape {
	case app.TimeShapeDate:
		tip = locales.EditPickDate()
	case app.TimeShapeTime:
		tip = locales.EditPickTime()
	}
	b := ui.ButtonBase().Style(style.Position(style.Absolute), style.Right(0), style.Top(0), style.Bottom(0), style.Width(inlinePickButtonW), style.Radius(0)).Label(tip).Tooltip(tip).KeepFocus()
	b.Children(func() { iconChild(iconEvent, style.Transparent) })
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if legacyHovered(b) || a.edit.PickOpen {
		// TODO(mygo 1.0): .Background is an attribute now: put style.Background(…) in the element's Style, given a signal or a function of the state
		b.Style(style.Background(style.Palette.SurfaceHover))
	}
	// TODO(mygo 1.0): this handler changes a.edit.PickOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		if a.edit.PickOpen {
			a.edit.PickOpen = false
			a.bumpResult()
			a.bumpResult()
		} else {
			// 重新打开时按输入框当前文本对齐，用户可能刚手改过日期。
			shape := a.edit.PickShape
			a.startInlinePick(a.edit.InlineText, shape)
			a.edit.PickOpen = true
			a.bumpResult()
		}
	})
	a.timePickerPopover(b)
}

// timePickerPopover 是内联编辑的日期/时间选择浮层：日期给日历，时间给时分
// 分段与秒数，日期时间两者都给。选择结果立刻写回编辑框文本；日期选完自动收起，
// 其余靠点击别处或 Esc(此时的 Esc 取消整次内联编辑)关闭。
func (a *root) timePickerPopover(anchor ui.Element) {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep a.edit.PickOpen in a *ui.Signal and pass it
	ui.Popover(anchor, ptrSignal(&a.edit.PickOpen), func(panel ui.Element) {
		pick := ptrSignal(&a.edit.PickTime)
		ui.Watch(func() time.Time { return pick.Get() }, func(t time.Time, _ time.Time) {
			if t.Equal(a.edit.PickBase) {
				return
			}
			a.applyInlinePickTime(t)
		})
		if a.edit.PickShape != app.TimeShapeTime {
			ui.Calendar(pick)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.edit.PickShape != app.TimeShapeDate {
			// TODO(mygo 1.0): .Gap(t.Space(2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Gap(t.Space(2)), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): ui.TimeInput takes a signal in 1.0, not a pointer: keep a.edit.PickTime in a *ui.Signal and pass it
				ui.TimeInput(pick).Label(locales.EditTimeOfDay())
				secs := float64(a.edit.PickTime.Second())
				// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep secs in a *ui.Signal and pass it
				ui.NumberInput(ptrSignal(&secs), 0, 59, 1).Label(locales.EditSeconds())
				ui.Text(locales.EditSeconds()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				if s := int(secs); s != a.edit.PickTime.Second() {
					y, mo, d := a.edit.PickTime.Date()
					a.edit.PickTime = time.Date(y, mo, d, a.edit.PickTime.Hour(), a.edit.PickTime.Minute(),
						s, a.edit.PickTime.Nanosecond(), a.edit.PickTime.Location())
				}
			})
		}
	})
}

// applyInlinePickTime writes a chosen date/time back into the inline editor.
func (a *root) applyInlinePickTime(t time.Time) {
	a.edit.PickTime = t
	if text, ok := app.TimeTextFor(a.gridKind(), a.columnDBType(a.edit.InlineCol), t); ok {
		a.edit.InlineText = text
	}
	if a.edit.PickShape == app.TimeShapeDate {
		a.commitCellEdit(a.edit.InlineRow, a.edit.InlineCol, a.edit.InlineText)
		a.edit.PickOpen = false
		a.bumpResult()
	}
}

// startInlinePick 用编辑框当前文本初始化时间选择器；文本解析不了时退回当前
// 时间，选择器只是可选的辅助途径，不改写原文本。
func (a *root) startInlinePick(text string, shape app.TimeShape) {
	a.edit.PickShape = shape
	a.edit.PickOpen = false
	t, ok := app.ParseTimeText(a.columnDBType(a.edit.InlineCol), text)
	if !ok {
		t = time.Now()
	}
	a.edit.PickTime, a.edit.PickBase = t, t
}

// stopInlinePick 退出内联编辑时清掉选择器状态。
func (a *root) stopInlinePick() {
	a.edit.PickOpen = false
	a.edit.PickShape = app.TimeShapeNone
	a.edit.PickTime, a.edit.PickBase = time.Time{}, time.Time{}
}
