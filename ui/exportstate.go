package ui

import (
	"sync/atomic"
	"time"
)

// exportState 是结果导出的弹窗参数、进度与最近一次成功路径。
type exportState struct {
	Open      bool
	Selection bool
	SelRows   []int // 选区导出的结果行下标
	SelCols   []int // 选区导出的结果列下标
	Full      bool  // 弹窗里选了「全部行」（会重新执行查询）
	Format    string
	// 弹窗里的 CSV 选项（导出时连同默认值一起落盘）。
	Delimiter string
	Quote     string
	Header    bool
	RowLimit  int

	Status       string
	Path         string // 最近一次成功导出的文件，双击状态可打开所在目录
	Busy         bool
	Rows         atomic.Int64
	CloseConfirm bool
	LastClick    time.Time
}
