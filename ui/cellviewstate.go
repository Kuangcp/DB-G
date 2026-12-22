package ui

import "github.com/egoist/mygo/ui"

// cellViewState 是单元格查看/编辑弹窗与 JSON 树的状态。
type cellViewState struct {
	Open          bool
	Title         string // 标题栏文本（BaseTitle + 格式后缀）
	BaseTitle     string // 不含格式后缀的标题
	Raw           string // 原始值：切换格式时重建
	Format        string // 当前格式：text/binary/json/xml
	FormatSig     *ui.Signal[string]
	Notice        string // 格式解析失败的提示
	Text          string
	JSONOK        bool          // 当前内容按 JSON 树渲染
	JSONRoot      *jsonTreeNode // 解析后的 JSON 树
	JSONRows      []jsonTreeRow // 当前展开状态下的可见行
	JSONExpanded  map[string]bool
	JSONTruncated bool
	FindOpen      bool
	FindQuery     *ui.Signal[string]
	FindHits      []*jsonTreeNode
	FindCur       int
	FindLast      string
	Wrap          bool            // 长文本是否自动折行
	TimeZone      string          // 时间列带时区时的只读提示；不参与复制
	ModalW        float32         // 单元格查看/编辑弹窗宽度
	ModalH        float32         // 单元格查看/编辑弹窗高度
	Version       *ui.Signal[int] // 弹窗内容或尺寸变化版本
}

func newCellViewState() cellViewState {
	return cellViewState{
		ModalW:    cellModalDefaultW,
		ModalH:    cellModalDefaultH,
		Wrap:      true,
		FindQuery: ui.NewSignal(""),
		FormatSig: ui.NewSignal(keyFormatText),
		Version:   ui.NewSignal(0),
	}
}
