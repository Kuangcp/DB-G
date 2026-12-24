package toolui

import (
	"strings"
	"testing"
	"time"
)

func validTool() Tool {
	return Tool{
		ID:      "string",
		Label:   "String",
		AutoRun: "convert",
		UI: Widget{
			Type: TypeColumn,
			Gap:  6,
			Children: []Widget{
				{
					Type: TypeRow,
					Children: []Widget{
						{Type: TypeText, Text: "Input"},
						{Type: TypeSpacer},
						{Type: TypeButton, Host: HostCopy, Source: "output", Label: "Copy"},
						{Type: TypeButton, Host: HostReset, Label: "Reset"},
					},
				},
				{
					Type: TypeRow,
					Grow: 1,
					Children: []Widget{
						{Type: TypeEditor, ID: "input", Grow: 1},
						{
							Type:  TypeColumn,
							Width: 160,
							Children: []Widget{
								{Type: TypeToggle, ID: "dedupe", Label: "Dedupe"},
								{
									Type: TypeSegmented, ID: "quote", Label: "Quotes", Default: "none",
									Choices: []Choice{
										{Value: "none", Label: "None"},
										{Value: "single", Label: "Single"},
									},
								},
								{Type: TypeButton, Action: "convert", Label: "Convert", Primary: true},
							},
						},
						{Type: TypeEditor, ID: "output", Grow: 1, ReadOnly: true},
					},
				},
			},
		},
	}
}

func TestValidTool(t *testing.T) {
	tl := validTool()
	if err := tl.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := tl.Actions(); len(got) != 1 || got[0] != "convert" {
		t.Fatalf("actions = %v", got)
	}
	if !tl.HasAction("convert") || tl.HasAction("nope") {
		t.Fatal("HasAction mismatch")
	}
	values := tl.ValueWidgets()
	if len(values) != 4 || values["input"] != TypeEditor || values["quote"] != TypeSegmented {
		t.Fatalf("values = %v", values)
	}
	if tl.LabelFor("zh-Hans") != "String" {
		t.Fatalf("label fallback = %q", tl.LabelFor("zh-Hans"))
	}
	tl.Labels = map[string]string{"zh-Hans": "字符串"}
	if tl.LabelFor("zh-Hans") != "字符串" {
		t.Fatalf("label = %q", tl.LabelFor("zh-Hans"))
	}
}

func TestJSONWidget(t *testing.T) {
	tl := Tool{ID: "json", Label: "JSON", UI: Widget{Type: TypeColumn, Children: []Widget{
		{Type: TypeJSON, ID: "tree"},
		{Type: TypeButton, Host: HostCopy, Source: "tree", Label: "Copy"},
	}}}
	if err := tl.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, ok := tl.ValueWidgets()["tree"]; ok {
		t.Fatal("json is an output widget, not an input value")
	}
	bad := []struct {
		name string
		w    Widget
		want string
	}{
		{"no id", Widget{Type: TypeJSON}, "needs id"},
		{"children", Widget{Type: TypeJSON, ID: "tree", Children: []Widget{{Type: TypeText, Text: "x"}}}, "takes no children"},
	}
	for _, tc := range bad {
		cp := tl
		cp.UI.Children = append([]Widget(nil), tl.UI.Children...)
		cp.UI.Children[0] = tc.w
		if err := cp.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestToolTimeout(t *testing.T) {
	tl := validTool()
	if got := tl.Timeout(); got != DefaultTimeout {
		t.Fatalf("default timeout = %v", got)
	}
	tl.TimeoutMS = 12000
	if got := tl.Timeout(); got != 12*time.Second {
		t.Fatalf("timeout = %v", got)
	}
	tl.TimeoutMS = 999999
	if got := tl.Timeout(); got != MaxTimeout {
		t.Fatalf("clamped timeout = %v", got)
	}
}

func TestToolRejects(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Tool)
		want string
	}{
		{"bad id", func(tl *Tool) { tl.ID = "String Tool" }, "tool id"},
		{"empty label", func(tl *Tool) { tl.Label = "" }, "empty label"},
		{"bad timeout", func(tl *Tool) { tl.TimeoutMS = 31000 }, "timeoutMs"},
		{"bad root", func(tl *Tool) { tl.UI.Type = TypeEditor; tl.UI.ID = "x" }, "ui root"},
		{"unknown widget", func(tl *Tool) { tl.UI.Children = append(tl.UI.Children, Widget{Type: "chart"}) }, "unknown widget"},
		{"empty container", func(tl *Tool) { tl.UI.Children = append(tl.UI.Children, Widget{Type: TypeColumn}) }, "no children"},
		{"duplicate id", func(tl *Tool) { tl.UI.Children[1].Children[2].ID = "input" }, "duplicate widget id"},
		{"toggle default type", func(tl *Tool) { tl.UI.Children[1].Children[1].Children[0].Default = "yes" }, "toggle default"},
		{"segmented no choices", func(tl *Tool) { tl.UI.Children[1].Children[1].Children[1].Choices = nil }, "needs choices"},
		{"segmented bad default", func(tl *Tool) { tl.UI.Children[1].Children[1].Children[1].Default = "both" }, "not a choice"},
		{"button both", func(tl *Tool) { tl.UI.Children[0].Children[2].Action = "copy" }, "both action and host"},
		{"copy no source", func(tl *Tool) { tl.UI.Children[0].Children[2].Source = "" }, "copy button needs source"},
		{"copy bad source", func(tl *Tool) { tl.UI.Children[0].Children[2].Source = "missing" }, "not an editor"},
		{"reset with source", func(tl *Tool) { tl.UI.Children[0].Children[3].Source = "input" }, "takes no source"},
		{"button no action", func(tl *Tool) { tl.UI.Children[0].Children[3].Host = "" }, "needs action or host"},
		{"autoRun mismatch", func(tl *Tool) { tl.AutoRun = "nope" }, "does not match"},
		{"negative grow", func(tl *Tool) { tl.UI.Grow = -1 }, "negative"},
		{"bad align", func(tl *Tool) { tl.UI.Align = "middle" }, "unknown align"},
		{"value field on container", func(tl *Tool) { tl.UI.ID = "x" }, "takes no value fields"},
		{"text field on divider", func(tl *Tool) { tl.UI.Children = append(tl.UI.Children, Widget{Type: TypeDivider, Text: "x"}) }, "takes no content"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tl := validTool()
			tc.edit(&tl)
			err := tl.Validate()
			if err == nil {
				t.Fatalf("wanted error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestToolLimits(t *testing.T) {
	tl := validTool()
	deep := Widget{Type: TypeColumn, Children: []Widget{{Type: TypeText, Text: "x"}}}
	for range MaxDepth + 1 {
		deep = Widget{Type: TypeColumn, Children: []Widget{deep}}
	}
	tl.UI = deep
	if err := tl.Validate(); err == nil || !strings.Contains(err.Error(), "deeper") {
		t.Fatalf("depth err = %v", err)
	}

	tl = validTool()
	var kids []Widget
	for range MaxWidgets + 1 {
		kids = append(kids, Widget{Type: TypeSpacer})
	}
	tl.UI = Widget{Type: TypeColumn, Children: kids}
	if err := tl.Validate(); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("count err = %v", err)
	}
}

// 多工具页：tabs 的子项只能是带标题的 page，页的 autoRun 必须对应页内按钮。
func TestTabsTool(t *testing.T) {
	tl := Tool{
		ID: "pages", Label: "Pages",
		UI: Widget{Type: TypeColumn, Children: []Widget{{
			Type: TypeTabs, ID: "pages",
			Children: []Widget{
				{
					Type: TypePage, Label: "One", AutoRun: "one",
					Children: []Widget{
						{Type: TypeEditor, ID: "in", Grow: 1},
						{Type: TypeButton, Action: "one", Label: "Run", Primary: true},
					},
				},
				{
					Type: TypePage, Label: "Two", AutoRun: "two",
					Children: []Widget{
						{Type: TypeEditor, ID: "out", Grow: 1, ReadOnly: true},
						{Type: TypeDiff, ID: "diff", Grow: 1},
						{Type: TypeButton, Action: "two", Label: "Compare"},
					},
				},
			},
		}}},
	}
	if err := tl.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		edit func(*Tool)
		want string
	}{
		{"one page", func(tl *Tool) {
			tabs := &tl.UI.Children[0]
			tabs.Children = tabs.Children[:1]
		}, "at least two pages"},
		{"non-page child", func(tl *Tool) {
			tl.UI.Children[0].Children[0].Type = TypeRow
		}, "takes only pages"},
		{"page without label", func(tl *Tool) {
			tl.UI.Children[0].Children[0].Label = ""
		}, "page needs label"},
		{"page autorun mismatch", func(tl *Tool) {
			tl.UI.Children[0].Children[0].AutoRun = "nope"
		}, "page autoRun"},
		{"nested page", func(tl *Tool) {
			tl.UI.Children[0].Children[0].Children = append(tl.UI.Children[0].Children[0].Children, Widget{Type: TypePage, Label: "Inner", Children: []Widget{{Type: TypeText, Text: "x"}}})
		}, "cannot nest"},
		{"autorun outside page", func(tl *Tool) {
			tl.UI.Children[0].AutoRun = "one"
		}, "only allowed on pages"},
		{"diff with children", func(tl *Tool) {
			tl.UI.Children[0].Children[1].Children[1].Children = []Widget{{Type: TypeText, Text: "x"}}
		}, "diff takes no"},
		{"diff without id", func(tl *Tool) {
			tl.UI.Children[0].Children[1].Children[1].ID = ""
		}, "needs id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := tl
			bad.UI.Children = append([]Widget(nil), tl.UI.Children...)
			bad.UI.Children[0].Children = append([]Widget(nil), tl.UI.Children[0].Children...)
			for i := range bad.UI.Children[0].Children {
				page := &bad.UI.Children[0].Children[i]
				page.Children = append([]Widget(nil), page.Children...)
			}
			tc.edit(&bad)
			err := bad.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDecodeDiff(t *testing.T) {
	segs, err := DecodeDiff([]any{
		map[string]any{"op": "equal", "text": "a"},
		map[string]any{"op": "insert", "text": "b"},
		map[string]any{"op": "skip", "text": "12"},
		map[string]any{"op": "equal", "text": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 3 || segs[1].Op != DiffInsert || segs[2].Text != "12" {
		t.Fatalf("segments = %#v", segs)
	}
	if _, err := DecodeDiff([]any{map[string]any{"op": "move", "text": "x"}}); err == nil {
		t.Fatal("unknown op must fail")
	}
	if got, err := DecodeDiff(nil); err != nil || got != nil {
		t.Fatalf("nil = %#v, %v", got, err)
	}
	if _, err := DecodeDiff("x"); err == nil {
		t.Fatal("string value must fail")
	}
}

func TestSplitTool(t *testing.T) {
	tl := Tool{
		ID: "split", Label: "Split",
		UI: Widget{Type: TypeColumn, Children: []Widget{{
			Type: TypeSplit, ID: "main", Direction: "column", Ratio: 60,
			Children: []Widget{
				{Type: TypeEditor, ID: "top", Grow: 1},
				{Type: TypeDiff, ID: "bottom", Grow: 1},
			},
		}}},
	}
	if err := tl.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		edit func(*Widget)
		want string
	}{
		{"one child", func(w *Widget) { w.Children = w.Children[:1] }, "exactly two"},
		{"three children", func(w *Widget) {
			w.Children = append(w.Children, Widget{Type: TypeText, Text: "x"})
		}, "exactly two"},
		{"bad direction", func(w *Widget) { w.Direction = "diagonal" }, "unknown split direction"},
		{"ratio", func(w *Widget) { w.Ratio = 100 }, "ratio"},
		{"page child", func(w *Widget) {
			w.Children[1] = Widget{Type: TypePage, Label: "P", Children: []Widget{{Type: TypeText, Text: "x"}}}
		}, "page cannot be inside a split"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := tl
			bad.UI.Children = append([]Widget(nil), tl.UI.Children...)
			split := bad.UI.Children[0]
			split.Children = append([]Widget(nil), tl.UI.Children[0].Children...)
			bad.UI.Children[0] = split
			tc.edit(&bad.UI.Children[0])
			err := bad.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
