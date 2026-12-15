package ui

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// initConnFields 按 kind 的 manifest 字段重建表单信号：已有档案值优先，否则用默认值。
func (a *root) initConnFields(kind string, options, secrets map[string]string) {
	meta := kindMeta(kind)
	a.connForm.Fields = make(map[string]*ui.Signal[string], len(meta.Fields))
	a.connForm.FieldBools = make(map[string]*ui.Signal[bool], len(meta.Fields))
	a.connForm.FieldShow = make(map[string]*bool, len(meta.Fields))
	for _, f := range meta.Fields {
		value, ok := options[f.Key]
		if !ok {
			value, ok = secrets[f.Key]
		}
		if !ok {
			value = f.Default
		}
		a.connForm.Fields[f.Key] = ui.NewSignal(value)
		if f.Type == engine.FieldBool {
			a.connForm.FieldBools[f.Key] = ui.NewSignal(strings.EqualFold(value, "true") || value == "1")
		}
		show := false
		a.connForm.FieldShow[f.Key] = &show
	}
}

// connFieldValue 返回字段当前值（bool 归一成 true/false）。
func (a *root) connFieldValue(f engine.ConnField) string {
	if f.Type == engine.FieldBool {
		if sig := a.connForm.FieldBools[f.Key]; sig != nil {
			if sig.Peek() {
				return "true"
			}
			return "false"
		}
		return f.Default
	}
	if sig := a.connForm.Fields[f.Key]; sig != nil {
		return sig.Peek()
	}
	return f.Default
}

// connFieldVisible 判断字段的 VisibleWhen 是否满足。
func (a *root) connFieldVisible(f engine.ConnField) bool {
	if f.VisibleWhen == nil {
		return true
	}
	for _, other := range kindMeta(a.connForm.Kind).Fields {
		if other.Key == f.VisibleWhen.Key {
			return a.connFieldValue(other) == f.VisibleWhen.Equals
		}
	}
	return false
}

// connPluginFields 渲染 manifest 声明的连接字段；half 宽度两列并排。
func (a *root) connPluginFields(radius float32, fields []engine.ConnField) {
	visible := make([]engine.ConnField, 0, len(fields))
	for _, f := range fields {
		if a.connFieldVisible(f) {
			visible = append(visible, f)
		}
	}
	for i := 0; i < len(visible); i++ {
		f := visible[i]
		if f.Width == "half" && i+1 < len(visible) && visible[i+1].Width == "half" {
			next := visible[i+1]
			ui.Row().Style(s.Gap(8), s.Align(s.Start)).Children(func() {
				a.connFieldControl(radius, f, true)
				a.connFieldControl(radius, next, true)
			})
			i++
			continue
		}
		a.connFieldControl(radius, f, false)
	}
}

// connFieldControl 渲染一个字段：标签、控件与帮助文字。
func (a *root) connFieldControl(radius float32, f engine.ConnField, half bool) {
	c := ui.Current()
	label := f.LabelFor(c.Locale())
	style := s.Gap(4)
	if half {
		style = s.Of(style, s.Grow(1), s.Width(s.Fill))
	}
	ui.Column().Style(style).Children(func() {
		if f.Type == engine.FieldBool {
			sig := a.connForm.FieldBools[f.Key]
			if sig == nil {
				sig = ui.NewSignal(false)
			}
			ui.Checkbox(sig, label)
		} else {
			text := label
			if f.Required {
				text += " *"
			}
			ui.Text(text).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			switch f.Type {
			case engine.FieldSelect:
				a.connSelectField(radius, f, label)
			case engine.FieldSecret:
				sig := a.connForm.Fields[f.Key]
				show := a.connForm.FieldShow[f.Key]
				if show == nil {
					show = new(bool)
				}
				passwordSignalField(sig, show, radius, f.Placeholder, label, a.bumpConnForm).Style(s.Width(s.Fill))
			case engine.FieldFile:
				a.connFileField(radius, f, label)
			case engine.FieldTextarea:
				ui.TextArea(a.connForm.Fields[f.Key]).Lines(3, 6).Placeholder(f.Placeholder).
					Label(label).Style(s.Radius(radius), s.Width(s.Fill))
			default:
				input := ui.TextInput(a.connForm.Fields[f.Key]).Placeholder(f.Placeholder).Label(label).
					Style(s.Radius(radius), s.Width(s.Fill))
				if f.Type == engine.FieldNumber {
					input.Style(s.Align(s.End))
				}
			}
		}
		if f.Help != "" {
			ui.Text(f.Help).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
		}
	})
}

func (a *root) connSelectField(radius float32, f engine.ConnField, label string) {
	th := themeOf(ui.Current())
	sig := a.connForm.Fields[f.Key]
	if sig == nil {
		sig = ui.NewSignal(f.Default)
		a.connForm.Fields[f.Key] = sig
	}
	sel := ui.SelectBase(sig)
	bindChange(sig, func(string) { a.bumpConnForm() })
	sel.Trigger.Style(s.Gap(4), s.Padding(4, 8), s.Radius(radius), s.BorderWidth(1), s.BorderColor(th.Border)).
		Label(label).Children(func() {
		ui.Text(a.connFieldOptionLabel(f, sig.Peek())).Style(s.FontSize(12), s.SingleLine(true))
		ui.Spacer()
		ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(th.TextMuted))
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(s.Padding(4), s.Radius(radius), s.Background(th.Background), s.BorderWidth(1), s.BorderColor(th.Border), s.Width(220))
		for _, opt := range f.Options {
			it := sel.Item(opt.Value).Style(s.Padding(6, 10), s.Radius(controlRadius()))
			it.Style(s.Hover(s.Background(th.Accent.Alpha(0.12))))
			it.Children(func() {
				ui.Text(opt.Label).Style(s.SingleLine(true))
			})
		}
	})
}

func (a *root) connFieldOptionLabel(f engine.ConnField, value string) string {
	for _, opt := range f.Options {
		if opt.Value == value {
			return opt.Label
		}
	}
	if value == "" && len(f.Options) > 0 {
		return f.Options[0].Label
	}
	return value
}

func (a *root) connFileField(radius float32, f engine.ConnField, label string) {
	sig := a.connForm.Fields[f.Key]
	ui.Row().Style(s.Gap(6)).Children(func() {
		ui.TextInput(sig).Placeholder(f.Placeholder).Label(label).Style(s.Radius(radius), s.Width(s.Fill))
		ui.Button(locales.ConnFormBrowse()).Style(s.Radius(radius)).OnClick(func() {
			a.browseConnField(sig, label)
		})
	})
}

// browseConnField 为 file 类型字段选择本地文件。
func (a *root) browseConnField(sig *ui.Signal[string], title string) {
	if a.headless() {
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: title})
		if err != nil || len(paths) == 0 {
			return
		}
		a.safeUpdate(win, func() { sig.Set(paths[0]) })
	}()
}

// connFieldsProfile 把插件字段写回档案；空值删除，避免旧值残留。
func (a *root) connFieldsProfile(p *app.ConnProfile, meta engine.DriverMeta) {
	if len(meta.Fields) == 0 {
		return
	}
	for _, f := range meta.Fields {
		value := a.connFieldValue(f)
		target := p.Options
		if f.Type == engine.FieldSecret {
			target = p.Secrets
		}
		if target == nil {
			target = map[string]string{}
			if f.Type == engine.FieldSecret {
				p.Secrets = target
			} else {
				p.Options = target
			}
		}
		if strings.TrimSpace(value) == "" {
			delete(target, f.Key)
		} else {
			target[f.Key] = value
		}
	}
}
