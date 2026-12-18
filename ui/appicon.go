package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/assets"
)

// appIconBitmap 是侧栏工具条上展示的应用图标，启动时解码一次。
var appIconBitmap = func() *ui.Bitmap {
	b, err := ui.DecodeBitmap(assets.IconPNG)
	if err != nil {
		return nil
	}
	return b
}()
