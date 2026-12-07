package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// exportConnForm 把当前表单的完整连接配置（含明文密码）写进剪贴板。
// 与「复制」的 key: value 文本不同，这个格式能被「导入」无损还原。
func (a *root) exportConnForm() {
	c := ui.Current()
	p, err := a.connFormProfile()
	if err != nil {
		a.connForm.TestMsg, a.connForm.TestErr = err.Error(), true
		return
	}
	text := app.ExportConnProfile(p)
	if text == "" {
		a.connForm.TestMsg, a.connForm.TestErr = locales.ConnFormImportInvalid(), true
		return
	}
	c.WriteClipboard(text)
	a.connForm.TestMsg, a.connForm.TestErr = locales.ConnFormExported(), false
}

// importConnForm 从剪贴板读取 db-g 连接配置并覆盖当前表单；失败不改动已填字段。
func (a *root) importConnForm() {
	c := ui.Current()
	// TODO(mygo 1.0): c.ReadClipboard is gone: c.Clipboard().Text() (Data for other formats)
	p, err := app.ParseConnProfileExport(c.Clipboard().Text())
	if err == nil {
		if _, ok := defaultKindMeta(p.Kind); !ok {
			err = app.ErrConnShareInvalid
		}
	}
	if err != nil {
		a.connForm.TestMsg, a.connForm.TestErr = locales.ConnFormImportInvalid(), true
		return
	}
	a.fillConnForm(p)
	a.connForm.URL, a.connForm.URLErr = "", ""
	a.resetConnTest()
	a.connForm.TestMsg, a.connForm.TestErr = locales.ConnFormImported(), false
}
