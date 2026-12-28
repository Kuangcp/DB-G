package ui

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
	"db-g/plugin"
	"db-g/toolui"
)

type fakeToolCall struct {
	pluginID string
	toolID   string
	action   string
	values   map[string]any
}

type fakeToolSvc struct {
	tools []app.PluginTool
	calls []fakeToolCall
	fn    func(action string, values map[string]any) (map[string]any, error)
}

func (f *fakeToolSvc) Tools() []app.PluginTool { return f.tools }

func (f *fakeToolSvc) RunTool(_ context.Context, pluginID, toolID, action string, values map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, fakeToolCall{pluginID: pluginID, toolID: toolID, action: action, values: values})
	if f.fn != nil {
		return f.fn(action, values)
	}
	input, _ := values["input"].(string)
	return map[string]any{"output": "out:" + input}, nil
}

func testStringPlugin() app.PluginTool {
	return app.PluginTool{
		PluginID: "io.test.string", PluginName: "String", Version: "0.1.0",
		Tool: toolui.Tool{
			ID: "string", Label: "String", Labels: map[string]string{"zh-Hans": "字符串"},
			AutoRun: "convert",
			UI: toolui.Widget{Type: toolui.TypeColumn, Gap: 6, Children: []toolui.Widget{
				{Type: toolui.TypeRow, Grow: 1, Children: []toolui.Widget{
					{Type: toolui.TypeEditor, ID: "input", Grow: 1, Label: "Input", Labels: map[string]string{"zh-Hans": "输入"}},
					{Type: toolui.TypeColumn, Width: 160, Gap: 6, Children: []toolui.Widget{
						{Type: toolui.TypeToggle, ID: "dedupe", Label: "Dedupe", Labels: map[string]string{"zh-Hans": "去重"}},
						{
							Type: toolui.TypeSegmented, ID: "quote", Label: "Quotes", Labels: map[string]string{"zh-Hans": "引号"},
							Default: "none",
							Choices: []toolui.Choice{
								{Value: "none", Label: "None", Labels: map[string]string{"zh-Hans": "无"}},
								{Value: "single", Label: "Single", Labels: map[string]string{"zh-Hans": "单引号"}},
							},
						},
						{Type: toolui.TypeButton, Action: "convert", Label: "Convert", Labels: map[string]string{"zh-Hans": "转换"}, Primary: true},
					}},
					{Type: toolui.TypeEditor, ID: "output", Grow: 1, ReadOnly: true, Label: "Output", Labels: map[string]string{"zh-Hans": "结果"}},
				}},
				{Type: toolui.TypeRow, Children: []toolui.Widget{
					{Type: toolui.TypeButton, Host: toolui.HostCopy, Source: "output", Label: "Copy", Labels: map[string]string{"zh-Hans": "复制"}},
					{Type: toolui.TypeButton, Host: toolui.HostReset, Label: "Reset", Labels: map[string]string{"zh-Hans": "重置"}},
				}},
			}},
		},
	}
}

func TestToolTabRendersRunsCopiesResets(t *testing.T) {
	oldDelay := toolAutoRunDelay
	toolAutoRunDelay = time.Hour
	defer func() { toolAutoRunDelay = oldDelay }()

	a := newTestRoot()
	f := &fakeToolSvc{tools: []app.PluginTool{testStringPlugin()}}
	a.toolSvc = f
	a.openToolTab(testStringPlugin())
	tr := a.activeToolTab()
	if tr == nil {
		t.Fatal("tool tab not active")
	}
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	for _, want := range []string{"字符串", "去重", "引号", "无", "单引号", "转换", "复制", "重置"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	for _, id := range []string{"输入", "结果"} {
		r, ok := tt.Find(id)
		if !ok || r.W < 80 || r.H < 200 {
			t.Fatalf("%s editor rect = %+v found=%v", id, r, ok)
		}
	}

	tr.editors["input"].Buffer.Reset("b\na")
	tt.Click("去重")
	tt.Click("单引号")
	tt.Click("转换")
	tt.Frame()
	if got := tr.editors["output"].Buffer.String(); got != "out:b\na" {
		t.Fatalf("output = %q", got)
	}
	if tr.toggles["dedupe"].Peek() != true {
		t.Fatal("dedupe toggle not set")
	}
	if tr.values["quote"] != "single" {
		t.Fatalf("quote = %v", tr.values["quote"])
	}
	if len(f.calls) != 1 || f.calls[0].action != "convert" {
		t.Fatalf("calls = %+v", f.calls)
	}
	if f.calls[0].values["input"] != "b\na" || f.calls[0].values["dedupe"] != true || f.calls[0].values["quote"] != "single" {
		t.Fatalf("values = %#v", f.calls[0].values)
	}

	tt.Click("复制")
	tt.Frame()
	if got := tt.Clipboard(); got != "out:b\na" {
		t.Fatalf("clipboard = %q", got)
	}

	tt.Click("重置")
	tt.Frame()
	if got := tr.editors["input"].Buffer.String(); got != "" {
		t.Fatalf("input after reset = %q", got)
	}
	if got := tr.editors["output"].Buffer.String(); got != "" {
		t.Fatalf("output after reset = %q", got)
	}
	if tr.toggles["dedupe"].Peek() || tr.values["quote"] != "none" {
		t.Fatalf("values after reset = %#v", tr.values)
	}
}

func TestToolTabAutoRun(t *testing.T) {
	oldDelay := toolAutoRunDelay
	toolAutoRunDelay = time.Millisecond
	defer func() { toolAutoRunDelay = oldDelay }()

	a := newTestRoot()
	f := &fakeToolSvc{tools: []app.PluginTool{testStringPlugin()}}
	a.toolSvc = f
	a.openToolTab(testStringPlugin())
	tr := a.activeToolTab()
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	outR, ok := tt.Find("结果")
	if !ok {
		t.Fatal("output editor missing")
	}
	before := tt.Image()

	tr.editors["input"].Buffer.Reset("hello")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
		tt.Frame()
		if len(f.calls) > 0 && tr.editors["output"].Buffer.String() == "out:hello" {
			break
		}
	}
	if len(f.calls) == 0 || f.calls[0].action != "convert" {
		t.Fatalf("auto run calls = %+v", f.calls)
	}
	if got := tr.editors["output"].Buffer.String(); got != "out:hello" {
		t.Fatalf("output = %q", got)
	}
	// 自动运行不重建页面：输出必须靠编辑器状态自己重画出来。
	after := tt.Image()
	changed := 0
	for y := int(outR.Y); y < int(outR.Y+outR.H); y++ {
		for x := int(outR.X); x < int(outR.X+outR.W); x++ {
			if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				changed++
			}
		}
	}
	if changed == 0 {
		t.Fatal("output editor did not repaint after auto run")
	}
}

func TestToolTabCloseAndGrouping(t *testing.T) {
	a := newTestRoot()
	f := &fakeToolSvc{tools: []app.PluginTool{testStringPlugin()}}
	a.toolSvc = f
	a.settings.ConsolePrefs.TabGroup = app.TabGroupConnection
	a.openToolTab(testStringPlugin())
	tr := a.activeToolTab()
	if tr == nil {
		t.Fatal("tool tab not active")
	}
	groups := a.groupTabItems(a.collectTabItems())
	found := false
	for _, g := range groups {
		if g.Label == locales.ToolsGroup() {
			found = true
		}
	}
	if !found {
		t.Fatalf("tool group missing: %+v", groups)
	}
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText(locales.ToolsMenu()) {
		t.Fatalf("top tools menu missing: %q", tt.Texts())
	}

	a.closeToolTab(tr.id)
	tt.Frame()
	if a.activeToolTab() != nil || len(a.tabs.TempTabs) != 0 || len(a.tabs.TempOrder) != 0 {
		t.Fatalf("tool tab not closed: active=%v tabs=%d order=%d", a.activeToolTab() != nil, len(a.tabs.TempTabs), len(a.tabs.TempOrder))
	}
}

func uiToolPackage(t *testing.T, dir, id string) string {
	t.Helper()
	m := plugin.Manifest{
		ManifestVersion: plugin.ManifestVersion,
		ID:              id,
		Name:            "UI tool",
		Version:         "1.0.0",
		Protocol:        2,
		Entrypoint:      "bin/plugin",
		Target:          plugin.Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Tools: []toolui.Tool{{
			ID: "string", Label: "String", Labels: map[string]string{"zh-Hans": "字符串"},
			UI: toolui.Widget{Type: toolui.TypeColumn, Children: []toolui.Widget{
				{Type: toolui.TypeEditor, ID: "input"},
				{Type: toolui.TypeButton, Action: "convert", Label: "Convert", Labels: map[string]string{"zh-Hans": "转换"}},
			}},
		}},
	}
	mf, _ := json.Marshal(m)
	files := map[string][]byte{"manifest.json": mf, "bin/plugin": []byte("#!/bin/sh\n")}
	sums := map[string]string{}
	for name, data := range files {
		h := sha256.Sum256(data)
		sums[name] = hex.EncodeToString(h[:])
	}
	cs, _ := json.Marshal(sums)
	files["checksums.json"] = cs
	path := filepath.Join(dir, id+".dbgp")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestToolPluginCenterOpenAndUninstallClosesTab(t *testing.T) {
	const id = "io.test.ui.tool"
	svc := app.NewPluginService(t.TempDir(), "1.0.0")
	svc.CatalogURL = ""
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if _, err := svc.InstallFile(uiToolPackage(t, t.TempDir(), id)); err != nil {
		t.Fatal(err)
	}

	a := newTestRoot()
	a.SetPluginService(svc)
	tt := newTester(t, a.pluginCenterSection, 760, 600)
	tt.Frame()
	if !tt.HasText(locales.ToolsOpen()) {
		t.Fatalf("open button missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.ToolsOpen()); err != nil {
		t.Fatal(err)
	}
	tr := a.activeToolTab()
	if tr == nil || tr.pluginID != id {
		t.Fatalf("tool tab not opened: %+v", tr)
	}

	a.uninstallPlugin(id)
	tt.Frame()
	if a.activeToolTab() != nil || len(a.tabs.TempTabs) != 0 {
		t.Fatalf("uninstall left tool tab: active=%v tabs=%d", a.activeToolTab() != nil, len(a.tabs.TempTabs))
	}
	if strings.Contains(strings.Join(infoIDs(svc.Installed()), ","), id) {
		t.Fatalf("plugin still installed: %+v", svc.Installed())
	}
}

func infoIDs(list []app.PluginInfo) []string {
	out := make([]string, len(list))
	for i, info := range list {
		out[i] = info.ID
	}
	return out
}

func TestToolTrayOpensTool(t *testing.T) {
	a := newTestRoot()
	f := &fakeToolSvc{tools: []app.PluginTool{testStringPlugin()}}
	a.toolSvc = f
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click(locales.ToolsMenu()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("字符串") {
		t.Fatalf("tray missing tool label: %q", tt.Texts())
	}
	if err := tt.Click("字符串"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.activeToolTab() == nil {
		t.Fatal("tray click did not open the tool")
	}
	if a.toolsTrayOpen.Peek() {
		t.Fatal("tray stayed open after opening the tool")
	}
}

// 打开工具标签后，标签条里的控制台标签仍要能点回去：leaveTemp 漏掉工具页时
// ActiveTemp 一直指向工具页，点击控制台没有任何反应。
func TestToolTabLetsConsoleTabSwitchBack(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	first, err := m.Create(p.ID, "查询一")
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Create(p.ID, "查询二")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(first.ID) {
		t.Fatal("activate first console failed")
	}
	pt := testStringPlugin()
	a.toolSvc = &fakeToolSvc{tools: []app.PluginTool{pt}}
	a.openToolTab(pt)
	toolID := toolTabID(pt.PluginID, pt.Tool.ID)
	if a.tabs.ActiveTemp != toolID {
		t.Fatalf("tool tab not active: %q", a.tabs.ActiveTemp)
	}

	// 点回当前控制台。
	if !a.activateConsole(first.ID) {
		t.Fatal("switch back to the same console failed")
	}
	if a.tabs.ActiveTemp != "" || a.activeToolTab() != nil {
		t.Fatalf("tool tab still active after console switch: %q", a.tabs.ActiveTemp)
	}

	// 再从激活的工具页点另一个控制台标签。
	a.activateToolTab(toolID)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("查询二"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveTemp != "" || a.activeToolTab() != nil {
		t.Fatalf("clicking console tab left the tool tab active: %q", a.tabs.ActiveTemp)
	}
	if a.tabs.ActiveConsole != second.ID {
		t.Fatalf("console tab click selected %q, want %q", a.tabs.ActiveConsole, second.ID)
	}
	if tt.HasText("转换") {
		t.Fatalf("tool pane still rendered: %q", tt.Texts())
	}
}

// 工具标签跨工作区、没有所属数据源：打开它时不能显示「数据源 <名>」那一行，
// 否则只会显示当前控制台的数据源，点一下就替无关的工具页建连/断连。
func TestToolTabHidesConnBar(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, err := m.Create(p.ID, "查询一")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console failed")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	label := locales.SessionDatasource(p.Name)
	if !tt.HasText(label) {
		t.Fatalf("console is missing the datasource row %q: %q", label, tt.Texts())
	}

	pt := testStringPlugin()
	a.toolSvc = &fakeToolSvc{tools: []app.PluginTool{pt}}
	a.openToolTab(pt)
	tt.Frame()
	if tt.HasText(label) {
		t.Fatalf("tool tab still shows the datasource row: %q", tt.Texts())
	}

	if !a.activateConsole(rec.ID) {
		t.Fatal("switch back to console failed")
	}
	tt.Frame()
	if !tt.HasText(label) {
		t.Fatalf("datasource row missing after switching back: %q", tt.Texts())
	}
}

func TestStringManifestLayout(t *testing.T) {
	raw, err := os.ReadFile("../plugins/string/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Tools []toolui.Tool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Tools) != 1 {
		t.Fatalf("tools = %d", len(m.Tools))
	}
	pt := app.PluginTool{PluginID: "io.db-g.string", PluginName: "String", Version: "0.4.0", Tool: m.Tools[0]}
	a := newTestRoot()
	f := &fakeToolSvc{tools: []app.PluginTool{pt}}
	f.fn = func(action string, values map[string]any) (map[string]any, error) {
		switch action {
		case "diff":
			return map[string]any{"diff_out": []toolui.DiffSegment{{Op: toolui.DiffInsert, Text: "added"}}}, nil
		case "unescape_lines":
			return map[string]any{"esc_output": "converted"}, nil
		case "json":
			in, _ := values["json_input"].(string)
			return map[string]any{"json_tree": in}, nil
		}
		return map[string]any{"output": ""}, nil
	}
	a.toolSvc = f
	a.openToolTab(pt)
	tr := a.activeToolTab()
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	in, ok := tt.Find("输入")
	if !ok || in.W < 80 || in.H < 200 {
		t.Fatalf("input editor rect = %+v found=%v", in, ok)
	}
	out, ok := tt.Find("结果")
	if !ok || out.W < 80 || out.H < 200 {
		t.Fatalf("output editor rect = %+v found=%v", out, ok)
	}
	if in.X >= out.X || in.Y != out.Y {
		t.Fatalf("editors are not side by side: input=%+v output=%+v", in, out)
	}
	// 输入/输出之间的分隔线可拖动：把中间的把手往右拖，输入变宽、输出变窄。
	midX, midY := (in.X+in.W+out.X)/2, in.Y+in.H/2
	tt.Drag(ui.Point{X: midX, Y: midY}, ui.Point{X: midX + 80, Y: midY})
	tt.Frame()
	in2, _ := tt.Find("输入")
	out2, _ := tt.Find("结果")
	if in2.W <= in.W+40 || out2.W >= out.W-40 {
		t.Fatalf("split did not resize: input %v->%v output %v->%v", in.W, in2.W, out.W, out2.W)
	}
	conv, ok := tt.Find("转换")
	if !ok {
		t.Fatal("convert button missing")
	}
	if conv.Y+conv.H > in.Y {
		t.Fatalf("actions are not on top: convert=%+v input=%+v", conv, in)
	}

	if err := tt.Click("文本对比"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	before, ok := tt.Find("变更前")
	if !ok || before.W < 80 || before.H < 150 {
		t.Fatalf("before editor rect = %+v found=%v", before, ok)
	}
	after, ok := tt.Find("变更后")
	if !ok || after.X <= before.X || after.Y != before.Y {
		t.Fatalf("diff editors not side by side: before=%+v after=%+v", before, after)
	}
	cmp, ok := tt.Find("比较")
	if !ok || cmp.Y+cmp.H > before.Y {
		t.Fatalf("compare button not on top: cmp=%+v before=%+v", cmp, before)
	}
	// 上下分栏的分隔线也能拖：往下拖让输入区变高。
	divY := before.Y + before.H + 1
	tt.Drag(ui.Point{X: before.X + before.W/2, Y: divY}, ui.Point{X: before.X + before.W/2, Y: divY + 60})
	tt.Frame()
	before2, _ := tt.Find("变更前")
	if before2.H <= before.H+30 {
		t.Fatalf("vertical split did not resize: %v -> %v", before.H, before2.H)
	}
	if err := tt.Click("比较"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("added") {
		t.Fatalf("diff output missing: %q", tt.Texts())
	}

	// 转义页：输入在上、按钮在中间、输出在下，一次转换后可复制结果。
	if err := tt.Click("转义"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	escIn, ok := tt.Find("输入")
	if !ok || escIn.W < 80 || escIn.H < 120 {
		t.Fatalf("escape input rect = %+v found=%v", escIn, ok)
	}
	escOut, ok := tt.Find("结果")
	if !ok || escOut.W < 80 || escOut.H < 120 {
		t.Fatalf("escape output rect = %+v found=%v", escOut, ok)
	}
	if escIn.Y >= escOut.Y {
		t.Fatalf("escape editors are not stacked: input=%+v output=%+v", escIn, escOut)
	}
	buttons := make(map[string]ui.Rect, 4)
	for _, label := range []string{"换行转义", "换行还原", "引号转义", "引号还原"} {
		btn, ok := tt.Find(label)
		if !ok || btn.Y < escIn.Y+escIn.H || btn.Y+btn.H > escOut.Y {
			t.Fatalf("%s button not between editors: btn=%+v in=%+v out=%+v", label, btn, escIn, escOut)
		}
		buttons[label] = btn
	}
	lineEsc, lineUn := buttons["换行转义"], buttons["换行还原"]
	jsonEsc, jsonUn := buttons["引号转义"], buttons["引号还原"]
	if lineEsc.Y != jsonEsc.Y || lineUn.Y != jsonUn.Y {
		t.Fatalf("escape/restore rows not aligned: lineEsc=%+v jsonEsc=%+v lineUn=%+v jsonUn=%+v", lineEsc, jsonEsc, lineUn, jsonUn)
	}
	if lineEsc.Y >= lineUn.Y {
		t.Fatalf("escape row must be above restore row: esc=%+v un=%+v", lineEsc, lineUn)
	}
	if lineEsc.X != lineUn.X || jsonEsc.X != jsonUn.X {
		t.Fatalf("same kind not in one column: lineEsc=%+v lineUn=%+v jsonEsc=%+v jsonUn=%+v", lineEsc, lineUn, jsonEsc, jsonUn)
	}
	tr.editors["esc_input"].Buffer.Reset(`a\nb\nc`)
	if err := tt.Click("换行还原"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tr.editors["esc_output"].Buffer.String(); got != "converted" {
		t.Fatalf("escape output = %q", got)
	}
	last := f.calls[len(f.calls)-1]
	if last.action != "unescape_lines" || last.values["esc_input"] != `a\nb\nc` {
		t.Fatalf("escape call = %+v", last)
	}
	if err := tt.Click("复制"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "converted" {
		t.Fatalf("escape clipboard = %q", got)
	}

	// JSON 页：左侧输入、右侧树；点节点折叠/展开；非法 JSON 显示行列与出错行。
	if err := tt.Click("JSON"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	jsonIn, ok := tt.Find("输入")
	if !ok || jsonIn.W < 80 {
		t.Fatalf("json input rect = %+v found=%v", jsonIn, ok)
	}
	tree, ok := tt.Find("树")
	if !ok || tree.W < 80 || jsonIn.X >= tree.X || jsonIn.Y != tree.Y {
		t.Fatalf("json panes are not side by side: input=%+v tree=%+v found=%v", jsonIn, tree, ok)
	}
	if !tt.HasText(locales.ToolJSONEmpty()) {
		t.Fatalf("empty JSON hint missing: %q", tt.Texts())
	}
	tr.editors["json_input"].Buffer.Reset(`{"name":{"a":1}}`)
	if err := tt.Click("渲染"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	st := tr.jsons["json_tree"]
	if st == nil || st.root == nil || len(st.rows) != 2 {
		t.Fatalf("json tree = %+v", st)
	}
	if err := tt.Click(locales.JsonExpandKey("name")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(st.rows) != 3 {
		t.Fatalf("expand did not show children: %d rows", len(st.rows))
	}
	if err := tt.Click(locales.JsonCollapseKey("name")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(st.rows) != 2 {
		t.Fatalf("collapse did not hide children: %d rows", len(st.rows))
	}
	if err := tt.Click("复制"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != `{"name":{"a":1}}` {
		t.Fatalf("json clipboard = %q", got)
	}

	tr.editors["json_input"].Buffer.Reset(`{"name":}`)
	if err := tt.Click("渲染"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.parseErr == nil || st.root != nil {
		t.Fatalf("invalid JSON should clear the tree: %+v", st)
	}
	if st.parseErr.line != 1 || st.parseErr.col != 9 {
		t.Fatalf("parse error position = %d:%d", st.parseErr.line, st.parseErr.col)
	}
	if !tt.HasText(locales.ToolJSONInvalid(st.parseErr.line, st.parseErr.col)) {
		t.Fatalf("JSON error text missing: %q", tt.Texts())
	}
}

// testTabbedPlugin 是一个两页工具：第一页转换，第二页字符 diff。
func testTabbedPlugin() app.PluginTool {
	return app.PluginTool{
		PluginID: "io.test.tabs", PluginName: "Pages", Version: "0.2.0",
		Tool: toolui.Tool{
			ID: "pages", Label: "Pages", Labels: map[string]string{"zh-Hans": "多页工具"},
			UI: toolui.Widget{Type: toolui.TypeColumn, Children: []toolui.Widget{{
				Type: toolui.TypeTabs, ID: "pages", Grow: 1,
				Children: []toolui.Widget{
					{
						Type: toolui.TypePage, Label: "One", Labels: map[string]string{"zh-Hans": "一页"},
						AutoRun: "convert", Grow: 1, Gap: 6,
						Children: []toolui.Widget{
							{Type: toolui.TypeEditor, ID: "input", Grow: 1, Label: "Input", Labels: map[string]string{"zh-Hans": "输入"}},
							{Type: toolui.TypeEditor, ID: "output", Grow: 1, ReadOnly: true, Label: "Output", Labels: map[string]string{"zh-Hans": "结果"}},
							{Type: toolui.TypeButton, Action: "convert", Label: "Convert", Labels: map[string]string{"zh-Hans": "转换"}, Primary: true},
						},
					},
					{
						Type: toolui.TypePage, Label: "Diff", Labels: map[string]string{"zh-Hans": "二页"},
						AutoRun: "diff", Grow: 1, Gap: 6,
						Children: []toolui.Widget{
							{Type: toolui.TypeRow, Gap: 6, Grow: 1, Children: []toolui.Widget{
								{Type: toolui.TypeEditor, ID: "before", Grow: 1, Label: "Before", Labels: map[string]string{"zh-Hans": "变更前"}},
								{Type: toolui.TypeEditor, ID: "after", Grow: 1, Label: "After", Labels: map[string]string{"zh-Hans": "变更后"}},
							}},
							{Type: toolui.TypeDiff, ID: "diff_out", Grow: 1},
							{Type: toolui.TypeRow, Children: []toolui.Widget{
								{Type: toolui.TypeButton, Host: toolui.HostCopy, Source: "diff_out", Label: "Copy", Labels: map[string]string{"zh-Hans": "复制结果"}},
								{Type: toolui.TypeButton, Host: toolui.HostReset, Label: "Reset", Labels: map[string]string{"zh-Hans": "重置"}},
								{Type: toolui.TypeButton, Action: "diff", Label: "Compare", Labels: map[string]string{"zh-Hans": "比较"}, Primary: true},
							}},
						},
					},
				},
			}}},
		},
	}
}

func TestToolTabsAndDiffPage(t *testing.T) {
	oldDelay := toolAutoRunDelay
	toolAutoRunDelay = time.Hour
	defer func() { toolAutoRunDelay = oldDelay }()

	a := newTestRoot()
	pt := testTabbedPlugin()
	f := &fakeToolSvc{tools: []app.PluginTool{pt}}
	f.fn = func(action string, values map[string]any) (map[string]any, error) {
		if action == "diff" {
			return map[string]any{"diff_out": []toolui.DiffSegment{
				{Op: toolui.DiffEqual, Text: "same"},
				{Op: toolui.DiffDelete, Text: "old"},
				{Op: toolui.DiffInsert, Text: "new"},
			}}, nil
		}
		input, _ := values["input"].(string)
		return map[string]any{"output": "out:" + input}, nil
	}
	a.toolSvc = f
	a.openToolTab(pt)
	tr := a.activeToolTab()
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	for _, want := range []string{"一页", "二页", "输入", "结果", "转换"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	if tt.HasText("变更前") {
		t.Fatalf("hidden page rendered: %q", tt.Texts())
	}

	tr.editors["input"].Buffer.Reset("keep")
	if err := tt.Click("二页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tr.tabs["pages"].Peek(); got != 1 {
		t.Fatalf("tab index = %d", got)
	}
	if !tt.HasText("变更前") || tt.HasText("输入") {
		t.Fatalf("page switch did not swap content: %q", tt.Texts())
	}
	if got := tr.primaryAction(); got != "diff" {
		t.Fatalf("active primary = %q", got)
	}

	if err := tt.Click("比较"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(f.calls) == 0 || f.calls[len(f.calls)-1].action != "diff" {
		t.Fatalf("calls = %+v", f.calls)
	}
	if got := tr.diffOf("diff_out"); len(got) != 3 {
		t.Fatalf("diff segs = %#v", got)
	}
	for _, want := range []string{"same", "old", "new"} {
		if !tt.HasText(want) {
			t.Fatalf("diff output missing %q in %q", want, tt.Texts())
		}
	}
	if err := tt.Click("复制结果"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "samenew" {
		t.Fatalf("clipboard = %q", got)
	}

	tr.editors["before"].Buffer.Reset("x")
	if err := tt.Click("重置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tr.editors["before"].Buffer.String(); got != "" {
		t.Fatalf("before after reset = %q", got)
	}
	if got := tr.diffOf("diff_out"); len(got) != 0 {
		t.Fatalf("diff after reset = %#v", got)
	}
	if got := tr.editors["input"].Buffer.String(); got != "keep" {
		t.Fatalf("other page reset too: %q", got)
	}
}

// 值变化触发所在页的 autoRun：diff 页编辑输入只能跑 diff，不能跑第一页的 convert。
func TestToolPageAutoRunAction(t *testing.T) {
	oldDelay := toolAutoRunDelay
	toolAutoRunDelay = time.Millisecond
	defer func() { toolAutoRunDelay = oldDelay }()

	a := newTestRoot()
	pt := testTabbedPlugin()
	f := &fakeToolSvc{tools: []app.PluginTool{pt}}
	f.fn = func(action string, values map[string]any) (map[string]any, error) {
		if action == "diff" {
			return map[string]any{"diff_out": []toolui.DiffSegment{{Op: toolui.DiffInsert, Text: "new"}}}, nil
		}
		return map[string]any{"output": "converted"}, nil
	}
	a.toolSvc = f
	a.openToolTab(pt)
	tr := a.activeToolTab()
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click("二页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 自动运行不能 bump TempVersion：那会重建整页、卸载编辑器视图，
	// 正在输入法组合中的中文会被打断。
	tempBefore := a.tabs.TempVersion.Peek()
	tr.editors["before"].Buffer.Reset("x")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
		tt.Frame()
		if len(tr.diffOf("diff_out")) > 0 {
			break
		}
	}
	if len(tr.diffOf("diff_out")) == 0 {
		t.Fatalf("auto run did not fill diff: calls = %+v", f.calls)
	}
	if got := a.tabs.TempVersion.Peek(); got != tempBefore {
		t.Fatalf("auto run rebuilt the tool page: TempVersion %d -> %d", tempBefore, got)
	}
	for _, call := range f.calls {
		if call.action != "diff" {
			t.Fatalf("page auto run used wrong action: %+v", f.calls)
		}
	}
}

// 深色主题下 diff 的绿/红必须真的看得出来：渲染后的新增、删除片段里
// 要能找到明显偏绿与偏红的像素，而不是和背景糊成一片。
func TestToolDiffDarkThemeTints(t *testing.T) {
	a := newTestRoot()
	a.settings.ThemePrefs.Mode = app.ThemeModeDark
	a.bumpTheme()
	pt := testTabbedPlugin()
	f := &fakeToolSvc{tools: []app.PluginTool{pt}}
	f.fn = func(action string, _ map[string]any) (map[string]any, error) {
		return map[string]any{"diff_out": []toolui.DiffSegment{
			{Op: toolui.DiffEqual, Text: "same"},
			{Op: toolui.DiffDelete, Text: "old"},
			{Op: toolui.DiffInsert, Text: "new"},
		}}, nil
	}
	a.toolSvc = f
	a.openToolTab(pt)
	tr := a.activeToolTab()
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click("二页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.runToolPrimary(tr)
	tt.Frame()
	r, ok := tt.Find("sameoldnew")
	if !ok {
		t.Fatalf("diff output missing: %q", tt.Texts())
	}
	img := tt.Image()
	green, red := false, false
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			c := img.RGBAAt(x, y)
			if int(c.G)-int(c.R) >= 30 && int(c.G)-int(c.B) >= 30 {
				green = true
			}
			if int(c.R)-int(c.G) >= 50 && int(c.R)-int(c.B) >= 50 {
				red = true
			}
		}
	}
	if !green || !red {
		t.Fatalf("diff tints not visible in dark theme: green=%v red=%v", green, red)
	}
}

// 运行错误与运行中状态只刷新页头，不重建页面：错误要显示出来，
// 但 TempVersion 不能变（输入法组合不能被打断）。
func TestToolErrorShowsWithoutRebuild(t *testing.T) {
	a := newTestRoot()
	pt := testStringPlugin()
	f := &fakeToolSvc{tools: []app.PluginTool{pt}}
	f.fn = func(string, map[string]any) (map[string]any, error) {
		return nil, errors.New("boom")
	}
	a.toolSvc = f
	a.openToolTab(pt)
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	tempBefore := a.tabs.TempVersion.Peek()
	if err := tt.Click("转换"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("boom") {
		t.Fatalf("tool error missing: %q", tt.Texts())
	}
	if got := a.tabs.TempVersion.Peek(); got != tempBefore {
		t.Fatalf("error rebuilt the tool page: TempVersion %d -> %d", tempBefore, got)
	}
	if err := tt.Click("重置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("boom") {
		t.Fatalf("reset left the error: %q", tt.Texts())
	}
}

// 窗口切走再回来时输入法上下文会失效：reinstateIME 通过 Blur+Focus 让文本状态
// 走一遍 inactive → active。这里验证工具编辑器被跟踪，且只在真的聚焦时才动手。
func TestFocusedToolEditor(t *testing.T) {
	a := newTestRoot()
	pt := testTabbedPlugin()
	a.toolSvc = &fakeToolSvc{tools: []app.PluginTool{pt}}
	a.openToolTab(pt)
	tr := a.activeToolTab()
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click("二页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	r, ok := tt.Find("变更前")
	if !ok {
		t.Fatal("before editor missing")
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("editor did not take text input")
	}

	if _, ok := focusedIME(a.uiCtx); !ok {
		t.Fatal("focused editor not found")
	}

	// 重挂输入法：焦点不丢，文本输入仍然有效。
	a.reinstateIME(a.uiCtx)
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("text input lost after reinstating IME")
	}
	tt.Type("x")
	tt.Frame()
	if got := tr.editors["before"].Buffer.String(); got != "x" {
		t.Fatalf("editor lost focus: %q", got)
	}

	// 聚焦按钮后不能把编辑器当成焦点所在，也不能抢焦点。
	if err := tt.Click("比较"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := focusedIME(a.uiCtx); ok {
		t.Fatal("button focus reported as editor focus")
	}
	before := tr.editors["before"].Buffer.String()
	a.reinstateIME(a.uiCtx)
	tt.Frame()
	tt.Type("y")
	tt.Frame()
	if got := tr.editors["before"].Buffer.String(); got != before {
		t.Fatalf("reinstate stole focus: %q", got)
	}
}

// 文本对比只有一侧有内容时没有可比对象：不输出全量新增/删除，
// 显示「没有差异」；重置后回到点比较的提示。
func TestToolDiffOneSideEmpty(t *testing.T) {
	a := newTestRoot()
	pt := testTabbedPlugin()
	f := &fakeToolSvc{tools: []app.PluginTool{pt}}
	f.fn = func(string, map[string]any) (map[string]any, error) {
		return map[string]any{"diff_out": []toolui.DiffSegment{}}, nil
	}
	a.toolSvc = f
	a.openToolTab(pt)
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if err := tt.Click("二页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.ToolDiffIdle()) {
		t.Fatalf("idle hint missing: %q", tt.Texts())
	}
	if err := tt.Click("比较"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.ToolDiffNone()) {
		t.Fatalf("empty diff hint missing: %q", tt.Texts())
	}
	if err := tt.Click("重置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.ToolDiffIdle()) {
		t.Fatalf("reset did not restore idle hint: %q", tt.Texts())
	}
}

// 工具页字体设置：编辑器直接换字体，差异输出靠 fontVersion 重排。
func TestToolFontPrefs(t *testing.T) {
	a := newTestRoot()
	a.settings.FontPrefs.Tool = app.FontSpec{Family: "Sarasa Mono SC", Size: 18}
	a.applyFontPrefs()
	pt := testTabbedPlugin()
	a.toolSvc = &fakeToolSvc{tools: []app.PluginTool{pt}}
	a.openToolTab(pt)
	tr := a.activeToolTab()
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	st := tr.editors["input"]
	if st == nil || st.Font.Family != "Sarasa Mono SC" || st.Font.Size != 18 {
		t.Fatalf("tool editor font = %+v", st)
	}

	r, ok := tt.Find("输入")
	if !ok {
		t.Fatal("input editor missing")
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	caret, ok := tt.TextCaret()
	if !ok {
		t.Fatal("editor did not take text input")
	}
	a.settings.FontPrefs.Tool = app.FontSpec{Family: "JetBrains Mono", Size: 15}
	a.applyFontPrefs()
	tt.Frame()
	if st.Font.Family != "JetBrains Mono" || st.Font.Size != 15 {
		t.Fatalf("font change not applied: %+v", st)
	}
	// 重建后重新聚焦，量新的行高。
	r, _ = tt.Find("输入")
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	caret2, _ := tt.TextCaret()
	if caret2.H >= caret.H {
		t.Fatalf("editor line height did not follow the smaller font: %v -> %v", caret.H, caret2.H)
	}
	if before := a.fontVersion.Peek(); before == 0 {
		t.Fatal("fontVersion not bumped")
	}
}
