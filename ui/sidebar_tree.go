package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// treeRowHeight 是所有树行统一的固定高度；窗口化的占位高度必须与之一致。
// 紧凑密度或放大界面字号时，行高不能压到文字放不下。
func treeRowHeight() float32 {
	t := themeOf(ui.Current())
	return max(t.Space(treeRowSpan), t.FontSize*1.3+t.Space(1.5))
}

// treeRowBase 是侧栏树/控制台的一行：没有按钮外观，悬停浅底，整行可点。
// 有 Spacer 的行会铺满可用宽度。
func (a *root) treeRowBase(label string) ui.Element {
	c := ui.Current()
	t := themeOf(c)
	a.treeWindow.next++
	row := ui.ButtonBase().Label(label).Style(s.Gap(6), s.Align(s.Center), s.Padding(t.Space(0.75), t.Space(1)), s.Radius(t.Space(1)), s.Width(s.Fill), s.Height(treeRowHeight()))
	row.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
	return row
}

// treeSpacer 撑住被窗口跳过的行；高度按统一行高换算出精确占位。
func treeSpacer(rows int) {
	if rows <= 0 {
		return
	}
	ui.Box().Style(s.Width(s.Fill), s.Height(float32(rows)*treeRowHeight()))
}

// treeArrow 是树行的展开箭头：统一 Lucide 描线，标签带名称，读屏和测试都能定位。
func treeArrow(label string, open bool) ui.Element {
	c := ui.Current()
	t := themeOf(c)
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Padding(t.Space(0.5)), s.Radius(t.Space(1)))
	b.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
	b.Children(func() {
		ic := ui.Icon(iconChevronDown).Style(s.FontSize(14))
		if !open {
			ic.Style(s.Rotate(-90))
		}
		ic.Style(s.TextColor(s.Palette.TextMuted))
	})
	return b
}

// treeGroupRow 是对象树里的可折叠分组行：箭头 + 图标 + 文案 + 可选尾部控件。
// 整行可点，箭头也能单独展开/收起。展开状态由 treeModel 的 Set 持有，
// key 是稳定分组键，defOpen 是该组没有状态时的默认值。
func (a *root) treeGroupRow(key, label string, defOpen bool, depth int, icon *ui.SVG, iconColor s.Color, trailing func(), onToggle func(bool)) ui.Element {
	open := a.groupOpen(key, defOpen)
	toggle := func() {
		if a.objSearchActive() {
			return // 搜索时全部强制展开，点击不改状态
		}
		now := a.tree.toggleGroup(key, defOpen)
		if onToggle != nil && now {
			onToggle(now)
		}
		a.connChanged()
	}
	row := a.treeRowBase(label).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	row.Children(func() {
		arrow := locales.FolderExpand(label)
		if open {
			arrow = locales.FolderCollapse(label)
		}
		treeArrow(arrow, open).OnClick(toggle)
		if icon != nil {
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(iconColor))
		}
		ui.Text(label).Style(s.SingleLine(true)).OnClick(toggle)
		ui.Spacer()
		if trailing != nil {
			trailing()
		}
	})
	row.OnClick(toggle)
	return row
}

// treeInfoRow 是树里的提示行（加载中/错误/已显示上限），不可折叠。
func (a *root) treeInfoRow(text string, depth int, color s.Color) {
	a.treeWindow.next++
	ui.Text(text).Style(s.SingleLine(true), s.FontSize(12), s.TextColor(color), s.PaddingStart(float32(4+depth*folderIndent)), s.Height(treeRowHeight()))
}

// treeErrorRow 是树里的可恢复错误行：完整错误放 Tooltip，尾部给重试图标。
// 它不再清空已加载内容——缓存/已取到的对象继续显示。
func (a *root) treeErrorRow(text string, depth int, retry func()) {
	row := a.treeRowBase(text).Style(s.PaddingStart(float32(4 + depth*folderIndent)))
	row.Tooltip(text)
	row.Children(func() {
		ui.Text(text).Style(s.SingleLine(true), s.FontSize(12), s.TextColor(s.Palette.Danger))
		ui.Spacer()
		if retry != nil {
			iconButtonPlain(iconRefresh, locales.TreeRetry(), s.Palette.Danger).OnClick(retry)
		}
	})
}

// attachTreeDrag 只在按住 Ctrl 时把行接成拖拽源，避免普通点击误拖。
// 是否按着 Ctrl 在拖拽真正开始时判断（视图体只构建一次，不能用构建时的修饰键）。
func attachTreeDrag(row ui.Element, v treeDrag) {
	row.DragFrom(func() any {
		if ui.Current().Modifiers()&ui.Ctrl == 0 {
			return nil
		}
		return v
	})
}

// treeDropSpot 根据指针在行内的位置决定插入到前面/后面，还是移入文件夹。
func treeDropSpot(targetKind, targetID string, drag treeDrag, idx *connTreeIndex, y, h float32) dropSpot {
	switch drag.kind {
	case treeDragFolder:
		if targetKind != "folder" || idx.folderWithin(drag.id, targetID) {
			return dropNone
		}
	case treeDragConn:
		if targetKind == "conn" && drag.id == targetID {
			return dropNone
		}
	default:
		return dropNone
	}
	if h <= 0 {
		return dropNone
	}
	if targetKind == "folder" {
		if drag.kind == treeDragConn {
			return dropInto
		}
		switch {
		case y < h*0.28:
			return dropBefore
		case y > h*0.72:
			return dropAfter
		default:
			return dropInto
		}
	}
	if y < h/2 {
		return dropBefore
	}
	return dropAfter
}

func styleTreeDrop(row ui.Element, spot dropSpot, t *ui.Theme) {
	switch spot {
	case dropInto:
		row.Style(s.Background(t.Accent.Alpha(0.12)))
	case dropBefore:
		row.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, t.Accent, 1)
		})
	case dropAfter:
		row.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 2, W: r.W, H: 2}, t.Accent, 1)
		})
	}
}

func nextFolderSibling(idx *connTreeIndex, f app.ConnFolder) string {
	sib := idx.foldersByParent[f.ParentID]
	for i := range sib {
		if sib[i].ID == f.ID && i+1 < len(sib) {
			return sib[i+1].ID
		}
	}
	return ""
}

func nextConnSibling(idx *connTreeIndex, p app.ConnProfile) string {
	sib := idx.connsByFolder[p.FolderID]
	for i := range sib {
		if sib[i].ID == p.ID && i+1 < len(sib) {
			return sib[i+1].ID
		}
	}
	return ""
}

func (a *root) applyTreeDrop(drag treeDrag, targetKind, targetID string, spot dropSpot, idx *connTreeIndex) {
	if a.store == nil {
		return
	}
	var parent, before string
	switch targetKind {
	case "folder":
		f, ok := idx.folders[targetID]
		if !ok {
			return
		}
		switch spot {
		case dropInto:
			parent, before = targetID, ""
		case dropBefore:
			parent, before = f.ParentID, targetID
		case dropAfter:
			parent, before = f.ParentID, nextFolderSibling(idx, f)
		default:
			return
		}
	case "conn":
		p, ok := idx.conns[targetID]
		if !ok {
			return
		}
		switch spot {
		case dropBefore:
			parent, before = p.FolderID, targetID
		case dropAfter:
			parent, before = p.FolderID, nextConnSibling(idx, p)
		default:
			return
		}
	default:
		return
	}
	var err error
	switch drag.kind {
	case treeDragConn:
		err = a.store.MoveConnectionTo(drag.id, parent, before)
	case treeDragFolder:
		err = a.store.MoveFolderTo(drag.id, parent, before)
	default:
		return
	}
	if err != nil {
		app.LogWarn("conn", "tree move failed", "kind", drag.kind, "id", drag.id,
			"parent", parent, "before", before, "err", err.Error())
		return
	}
	if spot == dropInto && targetKind == "folder" {
		a.setFolderCollapsed(targetID, false) // 移入后展开，结果立即可见
	}
	app.LogInfo("conn", "tree moved", "kind", drag.kind, "id", drag.id, "parent", parent, "before", before)
	a.bumpLayout()
}

// attachTreeDrop 把行接成拖拽目标：按落点在行内的位置决定插入到前面/后面，
// 或把文件夹拖进去。
func (a *root) attachTreeDrop(row ui.Element, targetKind, targetID string, idx *connTreeIndex) {
	row.OnDrop(func(drag treeDrag, at ui.Point) {
		b := row.Bounds()
		spot := treeDropSpot(targetKind, targetID, drag, idx, at.Y-b.Y, b.H)
		a.applyTreeDrop(drag, targetKind, targetID, spot, idx)
	})
}
