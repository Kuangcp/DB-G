package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

func TestResultFooterShowsDatabaseVersionAndTags(t *testing.T) {
	a := newConsoleRoot(t)
	path := filepath.Join(t.TempDir(), "footer.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := app.ConnProfile{
		Name: "底栏库", Kind: "sqlite", Path: path,
		Tags: []app.ConnTag{
			{Label: "生产", Color: "red"},
			{Label: "只读", Color: "blue"},
		},
	}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	if err := a.openConn(p); err != nil {
		t.Fatal(err)
	}
	info, ok := a.session.ServerInfo[p.ID]
	if !ok || info.Version == "" {
		t.Fatalf("server info = %+v", info)
	}
	tt := ui.NewTester(rootView(a), 1200, 800)
	tt.Frame()
	for _, want := range []string{"数据库", "footer.db", "版本", info.Version, "生产", "只读"} {
		if !tt.HasText(want) {
			t.Fatalf("footer missing %q in %q", want, tt.Texts())
		}
	}
}

func TestConnFormSavesTags(t *testing.T) {
	a := newSidebarRoot(t)
	path := seedConnFile(t)
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 「标签」文字已移除：输入框改成贴左缘，色点也在它左侧的同一行里。
	if _, ok := tt.AccessByRole(ui.RoleComboBox, locales.ConnFormAddTag()); !ok {
		t.Fatalf("tag editor missing: %q", tt.Texts())
	}
	colLeft := float32(1 << 30)
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleTextField || info.Role == ui.RoleComboBox) && info.Bounds.X < colLeft {
			colLeft = info.Bounds.X
		}
	}
	var swatch *ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && strings.HasPrefix(info.Name, "新标签颜色") {
			info := info
			swatch = &info
		}
	}
	if swatch == nil {
		t.Fatalf("找不到标签色点: %q", tt.Texts())
	}
	if diff := swatch.Bounds.X - colLeft; diff < -1 || diff > 1 {
		t.Fatalf("「标签」文字应已移除，色点应贴着左缘: swatch.x=%v column.x=%v", swatch.Bounds.X, colLeft)
	}
	a.connForm.Name = "带标签的库"
	a.connForm.Path = path
	a.connForm.Tags = []connTagDraft{
		{label: "  生产  ", color: "red"},
		{label: "只读", color: "violet"},
	}
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	list := a.store.List()
	if len(list) != 1 {
		t.Fatalf("store: %+v", list)
	}
	tags := list[0].Tags
	if len(tags) != 2 || tags[0].Label != "生产" || tags[0].Color != "red" ||
		tags[1].Label != "只读" || tags[1].Color != "violet" {
		t.Fatalf("saved tags: %+v", tags)
	}
}

func TestConnFormLoadsTagsForEdit(t *testing.T) {
	a := newSidebarRoot(t)
	path := seedConnFile(t)
	p := app.ConnProfile{
		Name: "带标签", Kind: "sqlite", Path: path,
		Tags: []app.ConnTag{{Label: "生产", Color: "red"}, {Label: "只读", Color: "green"}},
	}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	a.setConnTagForm(p.Tags)
	if len(a.connForm.Tags) != 2 {
		t.Fatalf("tags = %+v", a.connForm.Tags)
	}
	if got := a.connForm.Tags[0]; got.label != "生产" || got.color != "red" {
		t.Fatalf("tag 0 = %+v", got)
	}
	if a.connForm.TagInput != "" || a.connForm.TagColor != defaultTagColor(0) {
		t.Fatalf("input state = %q %q", a.connForm.TagInput, a.connForm.TagColor)
	}
}

func TestNextTagColorCyclesPalette(t *testing.T) {
	key := app.DefaultConnTagColor
	seen := map[string]bool{key: true}
	for range len(tagColorSpecs) - 1 {
		key = nextTagColor(key)
		if seen[key] {
			t.Fatalf("cycle repeated %q early", key)
		}
		seen[key] = true
	}
	if got := nextTagColor(key); got != app.DefaultConnTagColor {
		t.Fatalf("cycle end = %q, want %q", got, app.DefaultConnTagColor)
	}
	if tagColorLabel("nope") != tagColorLabel(app.DefaultConnTagColor) {
		t.Fatal("unknown color must fall back to default")
	}
}

func TestAddConnFormTagLimits(t *testing.T) {
	a := newTestRoot()
	a.resetConnTagForm()
	if !a.addConnFormTag("  生产  ", "red") {
		t.Fatal("first tag must be added")
	}
	if a.connForm.Tags[0].label != "生产" {
		t.Fatalf("label = %q", a.connForm.Tags[0].label)
	}
	if a.addConnFormTag("生产", "blue") {
		t.Fatal("duplicate tag must be rejected")
	}
	a.addConnFormTag("只读", "")
	a.addConnFormTag("灰度", "green")
	if got := a.connForm.Tags[1].color; got != a.connForm.TagColor {
		t.Fatalf("empty color must use current swatch: %q", got)
	}
	if a.addConnFormTag("第四个", "red") {
		t.Fatal("fourth tag must be rejected")
	}
	if len(a.connForm.Tags) != app.MaxConnTags {
		t.Fatalf("tags = %+v", a.connForm.Tags)
	}
	a.removeConnFormTag("只读")
	if len(a.connForm.Tags) != 2 || a.connForm.Tags[1].label != "灰度" {
		t.Fatalf("after remove: %+v", a.connForm.Tags)
	}
}

func TestTagSuggestionsExcludeSelectedAndMatchFuzzy(t *testing.T) {
	a := newSidebarRoot(t)
	path := seedConnFile(t)
	p := app.ConnProfile{
		Name: "已有标签", Kind: "sqlite", Path: path,
		Tags: []app.ConnTag{
			{Label: "生产", Color: "red"},
			{Label: "灰度", Color: "green"},
			{Label: "只读", Color: "gray"},
		},
	}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	a.resetConnTagForm()
	a.addConnFormTag("生产", "red")
	a.connForm.TagInput = "灰"
	got := a.tagSuggestions()
	if len(got) != 1 || got[0].Label != "灰度" || got[0].Color != "green" {
		t.Fatalf("fuzzy matches = %+v", got)
	}
	a.connForm.TagInput = ""
	if got := a.tagSuggestions(); len(got) != 2 {
		t.Fatalf("all matches = %+v", got)
	}
}

func TestTagInputChoosesExistingSuggestion(t *testing.T) {
	a := newSidebarRoot(t)
	path := seedConnFile(t)
	p := app.ConnProfile{
		Name: "已有标签", Kind: "sqlite", Path: path,
		Tags: []app.ConnTag{{Label: "灰度", Color: "green"}},
	}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(rootView(a), 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("添加标签"); err != nil {
		t.Fatal(err)
	}
	tt.Type("灰")
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(a.connForm.Tags) != 1 {
		t.Fatalf("tags = %+v", a.connForm.Tags)
	}
	if got := a.connForm.Tags[0]; got.label != "灰度" || got.color != "green" {
		t.Fatalf("chosen tag = %+v", got)
	}
	if a.connForm.TagInput != "" {
		t.Fatalf("input must clear after choosing: %q", a.connForm.TagInput)
	}
}

func TestTagChipRemove(t *testing.T) {
	a := newSidebarRoot(t)
	tt := ui.NewTester(rootView(a), 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("添加标签"); err != nil {
		t.Fatal(err)
	}
	tt.Type("生产")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(a.connForm.Tags) != 1 {
		t.Fatalf("tags = %+v", a.connForm.Tags)
	}
	if err := tt.Click("移除标签 生产"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.connForm.Tags) != 0 {
		t.Fatalf("tag not removed: %+v", a.connForm.Tags)
	}
}

func TestTagInputEnterAddsTag(t *testing.T) {
	a := newSidebarRoot(t)
	tt := ui.NewTester(rootView(a), 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("添加标签"); err != nil {
		t.Fatal(err)
	}
	tt.Type("生产")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(a.connForm.Tags) != 1 || a.connForm.Tags[0].label != "生产" {
		t.Fatalf("tags = %+v", a.connForm.Tags)
	}
	if a.connForm.TagInput != "" {
		t.Fatalf("input must clear after adding: %q", a.connForm.TagInput)
	}
	if !tt.HasText("生产") {
		t.Fatalf("chip missing: %q", tt.Texts())
	}
}

// 标签调色板按主题分档：深色主题用更亮的一档，浅色主题用更浓的一档。
func TestTagColorsFollowTheme(t *testing.T) {
	dark := &ui.Theme{Dark: true}
	light := &ui.Theme{}
	lum := func(c s.Color) float64 {
		return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
	}
	for _, spec := range tagColorSpecs {
		dl, dd := tagColor(light, spec.Key), tagColor(dark, spec.Key)
		if dl != spec.Light || dd != spec.Dark {
			t.Fatalf("%s: light=%v dark=%v", spec.Key, dl, dd)
		}
		if lum(dd) <= lum(dl) {
			t.Fatalf("%s: dark variant must be brighter (light=%.0f dark=%.0f)",
				spec.Key, lum(dl), lum(dd))
		}
		if lum(dl) > 150 {
			t.Fatalf("%s: light variant too pale on white (lum=%.0f)", spec.Key, lum(dl))
		}
	}
	if tagColor(nil, "blue") != tagColor(light, "blue") {
		t.Fatal("nil theme must fall back to the light colors")
	}
}
