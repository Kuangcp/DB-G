package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// connTagDraft 是连接弹窗里一个已添加标签的编辑态。
type connTagDraft struct {
	label string
	color string
}

// resetConnTagForm 清空标签列表与输入框，颜色回到默认蓝。
func (a *root) setConnTagInput(v string) {
	a.connForm.TagInput = v
	if a.connTagSig != nil {
		a.connTagSig.Set(v)
	}
}

func (a *root) resetConnTagForm() {
	a.connForm.Tags = nil
	a.setConnTagInput("")
	a.connForm.TagColor = defaultTagColor(0)
}

// setConnTagForm 用档案里的标签填充编辑列表。
func (a *root) setConnTagForm(tags []app.ConnTag) {
	a.resetConnTagForm()
	for _, tag := range app.NormalizeTags(tags) {
		a.connForm.Tags = append(a.connForm.Tags, connTagDraft{label: tag.Label, color: tag.Color})
	}
}

// connTagFormList 把编辑列表读成数据层标签。
func (a *root) connTagFormList() []app.ConnTag {
	tags := make([]app.ConnTag, 0, len(a.connForm.Tags))
	for _, tag := range a.connForm.Tags {
		tags = append(tags, app.ConnTag{Label: tag.label, Color: tag.color})
	}
	return app.NormalizeTags(tags)
}

// addConnFormTag 添加一个标签：去空、去重（忽略大小写）、最多 MaxConnTags 个。
// color 为空时用输入框左侧色点当前的颜色。
func (a *root) addConnFormTag(label, color string) bool {
	label = strings.TrimSpace(label)
	if label == "" || len(a.connForm.Tags) >= app.MaxConnTags {
		return false
	}
	for _, tag := range a.connForm.Tags {
		if strings.EqualFold(tag.label, label) {
			return false
		}
	}
	if color == "" {
		color = a.connForm.TagColor
	}
	a.connForm.Tags = append(a.connForm.Tags, connTagDraft{label: label, color: color})
	a.setConnTagInput("")
	return true
}

// removeConnFormTag 移除已添加的标签（调用方保证 label 来自当前列表）。
func (a *root) removeConnFormTag(label string) {
	for i, tag := range a.connForm.Tags {
		if strings.EqualFold(tag.label, label) {
			a.connForm.Tags = append(a.connForm.Tags[:i], a.connForm.Tags[i+1:]...)
			return
		}
	}
}

// tagColorByLabel 在已有数据源里找同名标签的颜色；找不到返回空串（用当前色点颜色）。
func (a *root) tagColorByLabel(label string) string {
	if a.store == nil {
		return ""
	}
	for _, p := range a.store.List() {
		for _, tag := range p.Tags {
			if strings.EqualFold(tag.Label, label) {
				return tag.Color
			}
		}
	}
	return ""
}

// tagSuggestions 返回可复用的已有标签：排除当前已选的，按「前缀匹配 → 包含匹配」
// 排序；查询为空时给全部。同名标签只保留第一次出现的颜色。
func (a *root) tagSuggestions() []app.ConnTag {
	if a.store == nil {
		return nil
	}
	selected := make(map[string]bool, len(a.connForm.Tags))
	for _, tag := range a.connForm.Tags {
		selected[strings.ToLower(tag.label)] = true
	}
	query := strings.ToLower(strings.TrimSpace(a.connForm.TagInput))
	seen := map[string]bool{}
	var starts, contains []app.ConnTag
	for _, p := range a.store.List() {
		for _, tag := range p.Tags {
			key := strings.ToLower(tag.Label)
			if selected[key] || seen[key] {
				continue
			}
			seen[key] = true
			switch {
			case query == "" || strings.HasPrefix(key, query):
				starts = append(starts, tag)
			case strings.Contains(key, query):
				contains = append(contains, tag)
			}
		}
	}
	return append(starts, contains...)
}

// tagColorSpec 是标签调色板的一项：Key 落盘，Label 给人看，
// Light/Dark 是浅色与深色主题下各自的颜色。
type tagColorSpec struct {
	Key   string
	Label func() string
	Light style.Color
	Dark  style.Color
}

// tagColorSpecs 是固定调色板：浅色主题用更深、更饱和的一档（白底上更浓），
// 深色主题用更亮的一档（暗底上更跳）。标签只存 Key，主题切换不影响已保存的标签。
// Label 用函数以便切语言即时生效。
var tagColorSpecs = []tagColorSpec{
	{Key: "red", Label: locales.TagColorRed, Light: style.Hex("#ce2c31"), Dark: style.Hex("#ff6369")},
	{Key: "orange", Label: locales.TagColorOrange, Light: style.Hex("#cc4e00"), Dark: style.Hex("#ff801f")},
	{Key: "amber", Label: locales.TagColorAmber, Light: style.Hex("#a35200"), Dark: style.Hex("#ffc53d")},
	{Key: "green", Label: locales.TagColorGreen, Light: style.Hex("#218358"), Dark: style.Hex("#3dd68c")},
	{Key: "teal", Label: locales.TagColorTeal, Light: style.Hex("#008573"), Dark: style.Hex("#0eb39e")},
	{Key: "blue", Label: locales.TagColorBlue, Light: style.Hex("#0d74ce"), Dark: style.Hex("#52a9ff")},
	{Key: "violet", Label: locales.TagColorViolet, Light: style.Hex("#6e56cf"), Dark: style.Hex("#a78bfa")},
	{Key: "pink", Label: locales.TagColorPink, Light: style.Hex("#c0369d"), Dark: style.Hex("#f75fb4")},
	{Key: "gray", Label: locales.TagColorGray, Light: style.Hex("#6f717c"), Dark: style.Hex("#b0b4ba")},
}

func tagColorSpecOf(key string) tagColorSpec {
	for _, spec := range tagColorSpecs {
		if spec.Key == key {
			return spec
		}
	}
	for _, spec := range tagColorSpecs {
		if spec.Key == app.DefaultConnTagColor {
			return spec
		}
	}
	return tagColorSpecs[0]
}

// tagColor 把落盘的调色板键换成当前主题的颜色；未知键回落默认蓝。
func tagColor(t *ui.Theme, key string) style.Color {
	spec := tagColorSpecOf(key)
	if t != nil && t.Dark {
		return spec.Dark
	}
	return spec.Light
}

// tagColorLabel 把落盘的调色板键换成当前语言的色名。
func tagColorLabel(key string) string { return tagColorSpecOf(key).Label() }

// nextTagColor 返回调色板里的下一个键，用于点色块循环换色。
func nextTagColor(key string) string {
	spec := tagColorSpecOf(key)
	for i, s := range tagColorSpecs {
		if s.Key == spec.Key {
			return tagColorSpecs[(i+1)%len(tagColorSpecs)].Key
		}
	}
	return app.DefaultConnTagColor
}

// defaultTagColor 返回第 i 个标签槽的默认颜色：蓝 / 绿 / 橙。
func defaultTagColor(i int) string {
	keys := []string{"blue", "green", "orange"}
	if i >= 0 && i < len(keys) {
		return keys[i]
	}
	return app.DefaultConnTagColor
}

// tagChip 是只读标签胶囊：彩色圆点 + 标签名，底色取同色低透明度。
func tagChip(tag app.ConnTag) {
	c := ui.Current()
	t := c.Theme()
	col := tagColor(t, tag.Color)
	// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(col.Alpha(0.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Padding(1, 7), style.Radius(t.Space(1)), style.Background(col.Alpha(0.16))).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("●").Style(style.FontSize(8), style.TextColor(col))
			ui.Text(tag.Label).Style(style.FontSize(11), style.TextColor(style.Palette.Text), style.SingleLine(true))
		})
}

// editTagChip 是连接弹窗里的可删除标签胶囊：右侧 × 移除标签。
func editTagChip(tag connTagDraft, remove func()) {
	c := ui.Current()
	t := c.Theme()
	col := tagColor(t, tag.color)
	// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(col.Alpha(0.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Gap(3), style.Align(style.Center), style.NoShrink(true), style.Padding(1, 5), style.Radius(t.Space(1)), style.Background(col.Alpha(0.16))).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("●").Style(style.FontSize(8), style.TextColor(col))
			ui.Text(tag.label).Style(style.FontSize(11), style.TextColor(style.Palette.Text), style.SingleLine(true))
			iconButtonPlain(iconClose, locales.TagRemove(tag.label), style.Transparent).OnClick(func() {
				remove()
			})
		})
}
