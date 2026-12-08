package ui

// modalRegistry 是按顺序询问「要不要画」的弹窗列表；弹窗层重建时依次调用。
// 新增弹窗只需在 newRoot 里注册（或测试里 add），不再改 view 的手写调用列表。
type modalRegistry struct {
	drawFns []func()
}

// add 追加弹窗绘制函数；nil 忽略。
func (r *modalRegistry) add(fns ...func()) {
	for _, fn := range fns {
		if fn != nil {
			r.drawFns = append(r.drawFns, fn)
		}
	}
}

// draw 按注册顺序绘制当前激活的弹窗；没有激活的弹窗函数会自行早退。
// 弹窗各自的打开状态是信号，因此不需要每帧轮询。
func (r *modalRegistry) draw() {
	for _, fn := range r.drawFns {
		fn()
	}
}

// len 返回注册的弹窗数量（测试/诊断用）。
func (r *modalRegistry) len() int { return len(r.drawFns) }
