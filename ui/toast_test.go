package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// 打开数据源 B 失败时，错误提示不能渲染在当前控制台（数据源 A）的顶栏里：
// 改成底部浮窗、自动消失，且不影响 A 的会话。
func TestConnFailureShowsToastNotTopBar(t *testing.T) {
	a := newConsoleRoot(t)
	profA := seedConsoleConn(t, a, "甲")
	badPath := seedConnFile(t)
	if err := a.store.Add(app.ConnProfile{Name: "乙", Kind: "sqlite", Path: badPath}); err != nil {
		t.Fatal(err)
	}
	bad := a.store.List()[1]
	if err := os.Remove(badPath); err != nil {
		t.Fatal(err)
	}
	if err := a.openConn(profA); err != nil {
		t.Fatal(err)
	}
	a.session.Mgr = app.NewConsoleManager(a.store, app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store})
	rec, err := a.session.Mgr.Create(profA.ID, "q")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}

	a.expandConnAndTree(bad)
	if a.connErrOf(bad.ID) == "" {
		t.Fatal("失败原因要记在数据源名下")
	}
	if !a.connected(profA.ID) {
		t.Fatal("B 打开失败不该影响 A 的会话")
	}

	tt := ui.NewTester(rootView(a), 1200, 800)
	tt.Frame()
	// 浮窗文本带原始驱动错误，按前缀从实际文案里取完整那一行。
	full := ""
	for _, msg := range tt.Texts() {
		if strings.Contains(msg, "数据源 乙 连接失败") {
			full = msg
			break
		}
	}
	if full == "" {
		t.Fatalf("应弹出错误浮窗: %q", tt.Texts())
	}
	// 浮窗在窗口底部：顶栏（控制台 A）里不应出现这条错误。
	rect, ok := tt.Find(full)
	if !ok {
		t.Fatalf("找不到浮窗文本 %q: %q", full, tt.Texts())
	}
	if rect.Y < 400 {
		t.Fatalf("错误提示跑到了顶栏区域: y=%v", rect.Y)
	}

	tt.Advance(toastTimeout + time.Second)
	if tt.HasText("数据源 乙 连接失败") {
		t.Fatalf("浮窗应在超时后自动消失: %q", tt.Texts())
	}
}

// 浮窗右侧的关闭按钮能立即关掉提示（不必等超时）。
func TestToastCloseButtonDismisses(t *testing.T) {
	a := newConsoleRoot(t)
	a.toastError("可以手动关掉")
	tt := ui.NewTester(rootView(a), 800, 600)
	tt.Frame()
	if !tt.HasText("可以手动关掉") {
		t.Fatalf("浮窗没显示: %q", tt.Texts())
	}
	if err := tt.Click(locales.CommonClose()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("可以手动关掉") {
		t.Fatalf("点关闭后提示应消失: %q", tt.Texts())
	}
}

// 关闭左边是复制按钮：错误文本要能整段拷出去分析。
func TestToastCopyButtonCopiesText(t *testing.T) {
	a := newConsoleRoot(t)
	msg := "Error 1045 (28000): Access denied for user 'root'@'172.25.0.1' (using password: NO)"
	a.toastError(msg)
	tt := ui.NewTester(rootView(a), 900, 600)
	tt.Frame()
	copyRect, ok := tt.Find(locales.CommonCopy())
	if !ok {
		t.Fatalf("浮窗里应有复制按钮: %q", tt.Texts())
	}
	closeRect, ok := tt.Find(locales.CommonClose())
	if !ok || copyRect.X >= closeRect.X {
		t.Fatalf("复制应在关闭左边: copy=%v close=%v", copyRect, closeRect)
	}
	if err := tt.Click(locales.CommonCopy()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != msg {
		t.Fatalf("复制内容: %q", got)
	}
	// 复制后弹的是普通提示：只有文字，没有复制/关闭按钮。
	tt.Frame()
	if !tt.HasText(locales.ViewerCopied()) {
		t.Fatalf("复制后应有「已复制」提示: %q", tt.Texts())
	}
	if got := countLabels(tt, locales.CommonCopy()); got != 1 {
		t.Fatalf("普通提示不该带复制按钮，copy 按钮数=%d", got)
	}
	if got := countLabels(tt, locales.CommonClose()); got != 1 {
		t.Fatalf("普通提示不该带关闭按钮，close 按钮数=%d", got)
	}
}

// 普通提示（如「已复制」）只有一行文字、无按钮，且比错误浮窗消失得快。
func TestInfoToastIsCompactAndShort(t *testing.T) {
	a := newConsoleRoot(t)
	a.toastInfo(locales.ViewerCopied())
	a.toastError("连接失败：错误要留得久一些")
	tt := ui.NewTester(rootView(a), 900, 600)
	tt.Frame()
	if !tt.HasText(locales.ViewerCopied()) || !tt.HasText("错误要留得久一些") {
		t.Fatalf("两条提示都应显示: %q", tt.Texts())
	}
	if got := countLabels(tt, locales.CommonCopy()); got != 1 {
		t.Fatalf("只有错误浮窗带复制按钮，copy 按钮数=%d", got)
	}
	tt.Advance(toastInfoTimeout + 100*time.Millisecond)
	if tt.HasText(locales.ViewerCopied()) {
		t.Fatalf("普通提示应更快消失: %q", tt.Texts())
	}
	if !tt.HasText("错误要留得久一些") {
		t.Fatal("错误浮窗应比普通提示留得久")
	}
}

// countLabels 数一帧里同名标签出现几次。
func countLabels(tt *ui.Tester, text string) int {
	n := 0
	for _, s := range tt.Texts() {
		if s == text {
			n++
		}
	}
	return n
}

// 执行前兜底建连失败只弹浮窗、标红圆点；不再把错误写进顶栏，紧挨数据源
// 按钮再渲染一遍。
func TestEnsureConsoleConnFailureLeavesTopBarClean(t *testing.T) {
	a := newConsoleRoot(t)
	badPath := seedConnFile(t)
	if err := a.store.Add(app.ConnProfile{Name: "坏库", Kind: "sqlite", Path: badPath}); err != nil {
		t.Fatal(err)
	}
	p := a.store.List()[0]
	if err := os.Remove(badPath); err != nil {
		t.Fatal(err)
	}
	a.session.Mgr = app.NewConsoleManager(a.store, app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store})
	rec, err := a.session.Mgr.Create(p.ID, "q")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	ran := false
	a.ensureConsoleConnAsync(func() { ran = true })
	if ran {
		t.Fatal("建连失败不应继续执行")
	}
	if a.consoleErr != "" {
		t.Fatalf("建连失败不应写顶栏错误: %q", a.consoleErr)
	}
	if a.connErrOf(p.ID) == "" {
		t.Fatal("失败原因要记在数据源名下（红点 + Tooltip）")
	}
	tt := ui.NewTester(rootView(a), 1200, 800)
	tt.Frame()
	if !tt.HasText("坏库 连接失败") {
		t.Fatalf("应弹出连接失败浮窗: %q", tt.Texts())
	}
}
