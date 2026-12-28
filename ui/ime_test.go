package ui

import (
	"strings"
	"testing"

	"db-g/locales"
)

// 控制台 SQL 编辑器聚焦后要被输入法跟踪；窗口切回时重挂输入法不能丢焦点，
// 中文输入仍落到同一个编辑器。
func TestReinstateIMEConsoleEditor(t *testing.T) {
	a, tt := focusEditor(t, "SELECT 1;\n")
	if _, ok := focusedIME(a.uiCtx); !ok {
		t.Fatal("console editor not tracked for IME")
	}
	a.reinstateIME(a.uiCtx)
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("text input lost after reinstating IME")
	}
	tt.Type("中文")
	tt.Frame()
	if got := a.activeText(); !strings.Contains(got, "中文") {
		t.Fatalf("typing did not reach console editor: %q", got)
	}
}

// 新建连接弹窗里的输入框同样要能重挂输入法。
func TestReinstateIMENewConnForm(t *testing.T) {
	a := newConsoleRoot(t)
	a.openNewConnForm("")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Focus(locales.ConnFormName()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := focusedIME(a.uiCtx); !ok {
		t.Fatal("conn form input not tracked for IME")
	}
	a.reinstateIME(a.uiCtx)
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("text input lost after reinstating IME")
	}
	tt.Type("中文")
	tt.Frame()
	if got := a.connForm.Name.Get(); got != "中文" {
		t.Fatalf("typing did not reach conn form input: %q", got)
	}
}
