package ui

import (
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
)

// editState 是结果网格的编辑集、内联编辑与提交/预览弹窗状态。
type editState struct {
	Sets      map[string]*app.EditSet
	Busy      *ui.Signal[bool]
	Status    string
	StatusSeq atomic.Uint64

	CellOpen          bool
	CellRow           int
	CellCol           int
	CellText          string
	CellEditor        *myeditor.State // 弹窗内多行编辑器：滚动条可拖动，正文在保存时读取
	CellEditorMounted bool

	InlineOn       bool
	InlineRow      int
	InlineCol      int
	InlineText     *ui.Signal[string]
	InlineHadFocus bool
	// 时间列内联编辑的日期/时间选择浮层（timepick.go）。
	PickOpen  *ui.Signal[bool]
	PickShape app.TimeShape
	PickTime  *ui.Signal[time.Time]
	PickBase  time.Time

	PreviewOpen  bool
	PreviewLines []string
}
