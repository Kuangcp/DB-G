package ui

import (
	"sync"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"
)

// imeFocus 记录每个窗口最近获得焦点的文本输入/编辑器。
// 窗口重新获得焦点时，GTK 的 gtkIMContextFocusIn 只在控件已经有窗口焦点时
// 生效，而引擎先发文本状态、后拿到 GTK 焦点，输入法会掉线；用最近聚焦的
// 元素做一次 Blur+Focus 让文本状态重新走 inactive → active。
var imeFocus struct {
	sync.Mutex
	last map[*ui.Context]ui.Element
}

// trackIME 记录 el 的焦点状态：获得焦点时成为该窗口的当前输入元素，失焦时清掉。
func trackIME(el ui.Element) ui.Element {
	c := ui.Current()
	el.OnFocus(func(in bool) {
		imeFocus.Lock()
		defer imeFocus.Unlock()
		if imeFocus.last == nil {
			imeFocus.last = map[*ui.Context]ui.Element{}
		}
		if in {
			imeFocus.last[c] = el
			return
		}
		if cur, ok := imeFocus.last[c]; ok && cur == el {
			delete(imeFocus.last, c)
		}
	})
	return el
}

// focusedIME 返回该窗口上下文当前聚焦的文本输入/编辑器。
func focusedIME(c *ui.Context) (ui.Element, bool) {
	if c == nil {
		return ui.Element{}, false
	}
	imeFocus.Lock()
	el, ok := imeFocus.last[c]
	imeFocus.Unlock()
	if !ok || !ui.Untrack(func() bool { return el.Focused() }) {
		return ui.Element{}, false
	}
	return el, true
}

// forgetIME 清理已关闭窗口的输入法焦点记录。
func forgetIME(c *ui.Context) {
	if c == nil {
		return
	}
	imeFocus.Lock()
	delete(imeFocus.last, c)
	imeFocus.Unlock()
}

// reinstateIME 在窗口重新获得焦点后重挂输入法上下文。
func (a *root) reinstateIME(c *ui.Context) {
	focused, ok := focusedIME(c)
	if !ok {
		return
	}
	c.Blur()
	focused.Focus(ui.FocusOptions{PreventScroll: true})
}

// textInput 创建单行输入框并纳入窗口输入法焦点跟踪。
func textInput(value *ui.Signal[string]) *ui.TextInputElement {
	el := ui.TextInput(value)
	trackIME(el.Element)
	return el
}

// textArea 创建多行输入框并纳入窗口输入法焦点跟踪。
func textArea(value *ui.Signal[string]) *ui.TextAreaElement {
	el := ui.TextArea(value)
	trackIME(el.Element)
	return el
}

// combobox 创建可输入组合框并纳入窗口输入法焦点跟踪。
func combobox(selected *ui.Signal[string], options []string) *ui.TextInputElement {
	el := ui.Combobox(selected, options)
	trackIME(el.Element)
	return el
}

// comboboxBase 创建无外观组合框并跟踪其内部输入框。
func comboboxBase(text *ui.Signal[string]) *ui.ComboboxParts {
	cb := ui.ComboboxBase(text)
	trackIME(cb.Input.Element)
	return cb
}

// numberInput 创建数字输入框并跟踪其内部输入框。
func numberInput(value *ui.Signal[float64], lo, hi, step float64, options ...ui.NumberInputOptions) *ui.NumberInputElement {
	el := ui.NumberInput(value, lo, hi, step, options...)
	trackIME(el.Input().Element)
	return el
}

// editorView 创建代码编辑器并纳入窗口输入法焦点跟踪。
func editorView(st *myeditor.State) ui.Element {
	return trackIME(myeditor.View(st))
}
