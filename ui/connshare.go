package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// exportConnForm 把当前表单的完整连接配置（含明文密码）写进剪贴板。
// 与「复制」的 key: value 文本不同，这个格式能被「导入」无损还原。
func (a *root) exportConnForm() {
	c := ui.Current()
	p, err := a.connFormProfile()
	if err != nil {
		a.connForm.TestMsg, a.connForm.TestErr = err.Error(), true
		a.bumpConnForm()
		return
	}
	text := app.ExportConnProfile(p)
	if text == "" {
		a.connForm.TestMsg, a.connForm.TestErr = locales.ConnFormImportInvalid(), true
		a.bumpConnForm()
		return
	}
	c.WriteClipboard(text)
	a.connForm.TestMsg, a.connForm.TestErr = locales.ConnFormExported(), false
	a.bumpConnForm()
}

func knownConnKind(kind string) bool {
	if _, ok := engine.Meta(kind); ok {
		return true
	}
	_, ok := defaultKindMeta(kind)
	return ok
}

// importConnForm 从剪贴板读取 db-g 连接配置并覆盖当前表单；失败不改动已填字段。
func (a *root) importConnForm() {
	c := ui.Current()
	p, err := app.ParseConnProfileExport(c.Clipboard().Text())
	if err == nil && !knownConnKind(p.Kind) {
		err = app.ErrConnShareInvalid
	}
	if err != nil {
		a.connForm.TestMsg, a.connForm.TestErr = locales.ConnFormImportInvalid(), true
		a.bumpConnForm()
		return
	}
	a.fillConnForm(p)
	a.connForm.URL, a.connForm.URLErr = "", ""
	a.resetConnTest()
	a.connForm.TestMsg, a.connForm.TestErr = locales.ConnFormImported(), false
	a.bumpConnForm()
}
