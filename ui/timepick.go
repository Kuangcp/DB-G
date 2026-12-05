package ui

import (
	"time"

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
func (a *root) inlinePickButton(c *ui.Context) {
	t := c.Theme()
	tip := locales.EditPickDateTime()
	switch a.edit.PickShape {
	case app.TimeShapeDate:
		tip = locales.EditPickDate()
	case app.TimeShapeTime:
		tip = locales.EditPickTime()
	}
	b := ui.ButtonBase(c).Absolute().Right(0).Top(0).Bottom(0).Width(inlinePickButtonW).
		Label(tip).Tooltip(tip).KeepFocus().Radius(0)
	b.Children(func() { iconChild(c, iconEvent, ui.Transparent) })
	if b.Hovered() || a.edit.PickOpen {
		b.Background(t.SurfaceHover)
	}
	if b.Clicked() {
		if a.edit.PickOpen {
			a.edit.PickOpen = false
		} else {
			// 重新打开时按输入框当前文本对齐，用户可能刚手改过日期。
			shape := a.edit.PickShape
			a.startInlinePick(a.edit.InlineText, shape)
			a.edit.PickOpen = true
		}
	}
	a.timePickerPopover(c, b, tip)
}

// timePickerPopover 是内联编辑的日期/时间选择浮层：日期给日历，时间给时分
// 分段与秒数，日期时间两者都给。选择结果立刻写回编辑框文本；日期选完自动收起，
// 其余靠点击别处或 Esc(此时的 Esc 取消整次内联编辑)关闭。
func (a *root) timePickerPopover(c *ui.Context, anchor ui.Element, title string) {
	t := c.Theme()
	ui.Popover(c, anchor, &a.edit.PickOpen, func() {
		ui.Text(c, title).FontSize(12).TextColor(t.TextMuted)
		if a.edit.PickShape != app.TimeShapeTime {
			ui.Calendar(c, &a.edit.PickTime)
		}
		if a.edit.PickShape != app.TimeShapeDate {
			ui.Row(c).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
				ui.TimeInput(c, &a.edit.PickTime).Label(locales.EditTimeOfDay())
				secs := float64(a.edit.PickTime.Second())
				ui.NumberInput(c, &secs, 0, 59, 1).Label(locales.EditSeconds())
				ui.Text(c, locales.EditSeconds()).FontSize(12).TextColor(t.TextMuted)
				if s := int(secs); s != a.edit.PickTime.Second() {
					y, mo, d := a.edit.PickTime.Date()
					a.edit.PickTime = time.Date(y, mo, d, a.edit.PickTime.Hour(), a.edit.PickTime.Minute(),
						s, a.edit.PickTime.Nanosecond(), a.edit.PickTime.Location())
				}
			})
		}
	})
	if a.edit.PickTime.Equal(a.edit.PickBase) {
		return
	}
	a.edit.PickBase = a.edit.PickTime
	if text, ok := app.TimeTextFor(a.gridKind(), a.columnDBType(a.edit.InlineCol), a.edit.PickTime); ok {
		a.edit.InlineText = text
	}
	if a.edit.PickShape == app.TimeShapeDate {
		// 日期选完就收起浮层，回到输入框等 Enter/失焦提交。
		a.edit.PickOpen = false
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
