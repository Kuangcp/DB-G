package ui

import (
	"github.com/egoist/mygo/ui"
)

// dialogFlagState 把弹窗的普通 bool 开关绑到持久的打开信号。
//
// 弹窗状态仍保存在结构体的 bool 字段上（便于测试与直接读写），
// 但打开/关闭通过 setDialogFlag 同步到信号，ui.Dialog 由信号驱动；
// 用户按 Esc/点背景关闭时，Watch 把信号写回 bool 并跑关闭回调。
type dialogFlagState struct {
	sigs    map[*bool]*ui.Signal[bool]
	watched map[*bool]bool
	onClose map[*bool][]func()
}

// dialogFlag 返回某个开关的持久信号；首次调用时建信号并注册回写。
func (a *root) dialogFlag(p *bool) *ui.Signal[bool] {
	if a.dialogs.sigs == nil {
		a.dialogs.sigs = map[*bool]*ui.Signal[bool]{}
		a.dialogs.watched = map[*bool]bool{}
		a.dialogs.onClose = map[*bool][]func(){}
	}
	if sig, ok := a.dialogs.sigs[p]; ok {
		return sig
	}
	sig := ui.NewSignal(*p)
	a.dialogs.sigs[p] = sig
	// 视图构建（弹窗函数每帧被询问一次）时注册回写；事件回调里创建则先跳过，
	// 下一次构建会补上。
	if a.dialogs.watched[p] {
		return sig
	}
	func() {
		defer func() { _ = recover() }()
		ui.Watch(sig.Get, func(v, prev bool) {
			if v == prev {
				return
			}
			*p = v
			if !v {
				if fns := a.dialogs.onClose[p]; len(fns) > 0 {
					for _, fn := range fns {
						fn()
					}
				}
			}
		})
		a.dialogs.watched[p] = true
	}()
	return sig
}

// setDialogFlag 写开关并同步信号；没有建立信号时只写 bool（首次构建前）。
func (a *root) setDialogFlag(p *bool, v bool) {
	*p = v
	if sig, ok := a.dialogs.sigs[p]; ok {
		sig.Set(v)
	}
}

// onDialogClose 注册用户关闭弹窗（Esc/点背景）后的清理；关闭按钮自行处理后
// 也会调用 setDialogFlag(false)，不会重复触发这个回调。
func (a *root) onDialogClose(p *bool, fn func()) {
	if a.dialogs.onClose == nil {
		a.dialogs.onClose = map[*bool][]func(){}
	}
	a.dialogs.onClose[p] = append(a.dialogs.onClose[p], fn)
}
