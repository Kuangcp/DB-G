// Package toolui 定义插件自带原生 UI 的声明式控件树。
//
// 插件在 manifest 的 tools[].ui 里描述界面与动作绑定；宿主用 mygo 原生控件
// 渲染。本包是纯叶层：只依赖标准库与 engine，不 import app/ui/plugin。
package toolui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"db-g/engine"
)

// 值控件与按钮动作的上限，避免插件树或单次数据无限膨胀。
const (
	MaxDepth       = 8
	MaxWidgets     = 200
	MaxValuesBytes = 8 << 20
	DefaultTimeout = 5 * time.Second
	MaxTimeout     = 30 * time.Second
)

// 控件类型。
const (
	TypeColumn    = "column"
	TypeRow       = "row"
	TypeTabs      = "tabs"
	TypePage      = "page"
	TypeSplit     = "split"
	TypeText      = "text"
	TypeSpacer    = "spacer"
	TypeDivider   = "divider"
	TypeEditor    = "editor"
	TypeToggle    = "toggle"
	TypeSegmented = "segmented"
	TypeButton    = "button"
	TypeDiff      = "diff"
	TypeJSON      = "json"
)

// diff 值里单个片段的操作。
const (
	DiffEqual  = "equal"
	DiffInsert = "insert"
	DiffDelete = "delete"
	DiffSkip   = "skip" // 折叠掉的相同片段，Text 是字符数
)

// 宿主动作；插件只声明按钮，不实现剪贴板/重置。
const (
	HostCopy  = "copy"
	HostReset = "reset"
)

var toolIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// Tool 是一个插件工具的完整声明。
type Tool struct {
	ID        string            `json:"id"`
	Label     string            `json:"label"`
	Labels    map[string]string `json:"labels,omitempty"`
	Icon      *engine.IconSpec  `json:"icon,omitempty"`
	TimeoutMS int               `json:"timeoutMs,omitempty"` // 0 = 5s，上限 30s
	AutoRun   string            `json:"autoRun,omitempty"`   // 值变化后防抖重跑的动作 id
	UI        Widget            `json:"ui"`
}

// Widget 是 UI 树的一个节点。字段按控件类型取用，未用字段由校验器拒绝。
type Widget struct {
	Type   string            `json:"type"`
	ID     string            `json:"id,omitempty"`
	Text   string            `json:"text,omitempty"`
	Label  string            `json:"label,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`

	Children []Widget `json:"children,omitempty"`

	Grow    float32 `json:"grow,omitempty"`
	Width   float32 `json:"width,omitempty"`
	Height  float32 `json:"height,omitempty"`
	Gap     float32 `json:"gap,omitempty"`
	Padding float32 `json:"padding,omitempty"`
	Align   string  `json:"align,omitempty"` // start/center/end
	Muted   bool    `json:"muted,omitempty"` // text

	Direction string  `json:"direction,omitempty"` // split：row（左右，默认）/ column（上下）
	Ratio     float32 `json:"ratio,omitempty"`     // split 第一块占的百分比，0 = 50

	Default       any      `json:"default,omitempty"`
	Placeholder   string   `json:"placeholder,omitempty"`
	ReadOnly      bool     `json:"readOnly,omitempty"`
	NoLineNumbers bool     `json:"noLineNumbers,omitempty"`
	SoftWrap      bool     `json:"softWrap,omitempty"`
	Choices       []Choice `json:"choices,omitempty"`

	Action  string `json:"action,omitempty"`
	Host    string `json:"host,omitempty"`
	Source  string `json:"source,omitempty"`
	Primary bool   `json:"primary,omitempty"`

	AutoRun string `json:"autoRun,omitempty"` // page：这一页值变化后重跑的动作
}

// DiffSegment 是 diff 控件值的一个片段：Op 是 DiffEqual/DiffInsert/DiffDelete/DiffSkip。
type DiffSegment struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

// DecodeDiff 把插件回写的值解析成 diff 片段。真实链路是 JSON 解出的 []any，
// 直接调用时可以给 []DiffSegment。
func DecodeDiff(v any) ([]DiffSegment, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case []DiffSegment:
		return validSegments(x)
	case []any:
		out := make([]DiffSegment, 0, len(x))
		for i, item := range x {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("diff[%d]: want object", i)
			}
			op, _ := m["op"].(string)
			text, _ := m["text"].(string)
			out = append(out, DiffSegment{Op: op, Text: text})
		}
		return validSegments(out)
	default:
		return nil, fmt.Errorf("diff: want array, got %T", v)
	}
}

func validSegments(in []DiffSegment) ([]DiffSegment, error) {
	out := make([]DiffSegment, 0, len(in))
	for i, seg := range in {
		switch seg.Op {
		case DiffEqual, DiffInsert, DiffDelete, DiffSkip:
		default:
			return nil, fmt.Errorf("diff[%d]: unknown op %q", i, seg.Op)
		}
		if seg.Text == "" {
			continue
		}
		out = append(out, seg)
	}
	return out, nil
}

// Choice 是 segmented 的一个选项。
type Choice struct {
	Value  string            `json:"value"`
	Label  string            `json:"label"`
	Labels map[string]string `json:"labels,omitempty"`
}

// LabelFor 返回指定界面语言的工具名；没有本地化时回退 Label。
func (t Tool) LabelFor(locale string) string {
	if v := t.Labels[locale]; v != "" {
		return v
	}
	return t.Label
}

// LabelFor 返回指定界面语言的控件文案；没有本地化时回退 Label，其次 Text。
func (w Widget) LabelFor(locale string) string {
	if v := w.Labels[locale]; v != "" {
		return v
	}
	if w.Label != "" {
		return w.Label
	}
	return w.Text
}

// LabelFor 返回指定界面语言的选项名；没有本地化时回退 Label。
func (c Choice) LabelFor(locale string) string {
	if v := c.Labels[locale]; v != "" {
		return v
	}
	return c.Label
}

// Timeout 返回该工具的运行超时。
func (t Tool) Timeout() time.Duration {
	ms := t.TimeoutMS
	if ms <= 0 {
		return DefaultTimeout
	}
	if ms > int(MaxTimeout/time.Millisecond) {
		return MaxTimeout
	}
	return time.Duration(ms) * time.Millisecond
}

// Actions 返回 UI 树里声明的所有动作 id（去重，按出现顺序）。
func (t Tool) Actions() []string {
	var out []string
	seen := map[string]bool{}
	t.UI.walk(func(w Widget) {
		if w.Type == TypeButton && w.Action != "" && !seen[w.Action] {
			seen[w.Action] = true
			out = append(out, w.Action)
		}
	})
	return out
}

// HasAction 报告动作是否在 UI 树里声明过。
func (t Tool) HasAction(id string) bool {
	if id == "" {
		return false
	}
	found := false
	t.UI.walk(func(w Widget) {
		if w.Type == TypeButton && w.Action == id {
			found = true
		}
	})
	return found
}

// Walk 按树序访问控件及其后代。
func (w Widget) Walk(fn func(Widget)) { w.walk(fn) }

// ValueWidgets 返回值控件的 id → 类型。
func (t Tool) ValueWidgets() map[string]string {
	out := map[string]string{}
	t.UI.walk(func(w Widget) {
		if isValueType(w.Type) && w.ID != "" {
			out[w.ID] = w.Type
		}
	})
	return out
}

// Validate 检查工具声明；UI 树非法时返回第一条错误。
func (t *Tool) Validate() error {
	if !toolIDPattern.MatchString(t.ID) {
		return fmt.Errorf("tool id %q must match [a-z0-9][a-z0-9._-]*", t.ID)
	}
	if t.Label == "" && len(t.Labels) == 0 {
		return fmt.Errorf("tool %q has empty label", t.ID)
	}
	for locale, label := range t.Labels {
		if strings.TrimSpace(locale) == "" || strings.TrimSpace(label) == "" {
			return fmt.Errorf("tool %q has empty label for locale %q", t.ID, locale)
		}
	}
	if t.TimeoutMS < 0 || t.TimeoutMS > int(MaxTimeout/time.Millisecond) {
		return fmt.Errorf("tool %q timeoutMs must be 0..%d", t.ID, MaxTimeout/time.Millisecond)
	}
	if !isContainer(t.UI.Type) {
		return fmt.Errorf("tool %q ui root must be %q or %q", t.ID, TypeColumn, TypeRow)
	}
	st := &walkState{ids: map[string]string{}, editors: map[string]bool{}, diffs: map[string]bool{}, jsons: map[string]bool{}, actions: map[string]bool{}}
	if err := t.UI.validate("ui", 0, st); err != nil {
		return fmt.Errorf("tool %q: %w", t.ID, err)
	}
	for _, source := range st.copySources {
		if !st.editors[source] && !st.diffs[source] && !st.jsons[source] {
			return fmt.Errorf("tool %q: copy source %q is not an editor, diff or json", t.ID, source)
		}
	}
	if t.AutoRun != "" && !st.actions[t.AutoRun] {
		return fmt.Errorf("tool %q: autoRun %q does not match any button action", t.ID, t.AutoRun)
	}
	for _, action := range st.autoRuns {
		if !st.actions[action] {
			return fmt.Errorf("tool %q: page autoRun %q does not match any button action", t.ID, action)
		}
	}
	return nil
}

type walkState struct {
	count       int
	ids         map[string]string
	editors     map[string]bool
	diffs       map[string]bool
	jsons       map[string]bool
	actions     map[string]bool
	copySources []string
	autoRuns    []string
}

func (w *Widget) validate(path string, depth int, st *walkState) error {
	st.count++
	if st.count > MaxWidgets {
		return fmt.Errorf("%s: more than %d widgets", path, MaxWidgets)
	}
	if depth > MaxDepth {
		return fmt.Errorf("%s: nesting deeper than %d", path, MaxDepth)
	}
	if w.Grow < 0 || w.Width < 0 || w.Height < 0 || w.Gap < 0 || w.Padding < 0 {
		return fmt.Errorf("%s: negative size/grow/gap/padding", path)
	}
	switch w.Align {
	case "", "start", "center", "end":
	default:
		return fmt.Errorf("%s: unknown align %q", path, w.Align)
	}
	switch w.Type {
	case TypeColumn, TypeRow:
		if len(w.Children) == 0 {
			return fmt.Errorf("%s: %s has no children", path, w.Type)
		}
		if w.AutoRun != "" {
			return fmt.Errorf("%s: autoRun is only allowed on pages", path)
		}
		if err := w.rejectValueFields(path); err != nil {
			return err
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		if err := w.rejectTextFields(path); err != nil {
			return err
		}
		for i := range w.Children {
			child := fmt.Sprintf("%s.children[%d]", path, i)
			if err := w.Children[i].validate(child, depth+1, st); err != nil {
				return err
			}
		}
		return nil
	case TypeSplit:
		if err := w.requireID(path, st); err != nil {
			return err
		}
		if len(w.Children) != 2 {
			return fmt.Errorf("%s: split takes exactly two children", path)
		}
		switch w.Direction {
		case "", "row", "column":
		default:
			return fmt.Errorf("%s: unknown split direction %q", path, w.Direction)
		}
		if w.Ratio < 0 || w.Ratio >= 100 {
			return fmt.Errorf("%s: split ratio must be in [0, 100)", path)
		}
		if w.AutoRun != "" {
			return fmt.Errorf("%s: autoRun is only allowed on pages", path)
		}
		if w.Default != nil || len(w.Choices) > 0 || w.Placeholder != "" ||
			w.ReadOnly || w.NoLineNumbers || w.SoftWrap {
			return fmt.Errorf("%s: split takes no value fields", path)
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		if err := w.rejectTextFields(path); err != nil {
			return err
		}
		for i := range w.Children {
			child := fmt.Sprintf("%s.children[%d]", path, i)
			if w.Children[i].Type == TypePage {
				return fmt.Errorf("%s: page cannot be inside a split", child)
			}
			if err := w.Children[i].validate(child, depth+1, st); err != nil {
				return err
			}
		}
		return nil
	case TypeTabs:
		if err := w.requireID(path, st); err != nil {
			return err
		}
		if len(w.Children) < 2 {
			return fmt.Errorf("%s: tabs needs at least two pages", path)
		}
		if w.AutoRun != "" {
			return fmt.Errorf("%s: autoRun is only allowed on pages", path)
		}
		if w.Default != nil || len(w.Choices) > 0 || w.Placeholder != "" ||
			w.ReadOnly || w.NoLineNumbers || w.SoftWrap {
			return fmt.Errorf("%s: tabs takes no value fields", path)
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		if err := w.rejectTextFields(path); err != nil {
			return err
		}
		for i := range w.Children {
			child := fmt.Sprintf("%s.children[%d]", path, i)
			if w.Children[i].Type != TypePage {
				return fmt.Errorf("%s: tabs takes only pages, got %q", child, w.Children[i].Type)
			}
			if err := w.Children[i].validate(child, depth+1, st); err != nil {
				return err
			}
		}
		return nil
	case TypePage:
		if !hasText(w.Text, w.Label, w.Labels) {
			return fmt.Errorf("%s: page needs label", path)
		}
		if len(w.Children) == 0 {
			return fmt.Errorf("%s: page has no children", path)
		}
		if err := w.rejectValueFields(path); err != nil {
			return err
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		if w.AutoRun != "" {
			st.autoRuns = append(st.autoRuns, w.AutoRun)
		}
		for i := range w.Children {
			child := fmt.Sprintf("%s.children[%d]", path, i)
			if w.Children[i].Type == TypePage {
				return fmt.Errorf("%s: page cannot nest another page", child)
			}
			if err := w.Children[i].validate(child, depth+1, st); err != nil {
				return err
			}
		}
		return nil
	case TypeDiff:
		if err := w.requireID(path, st); err != nil {
			return err
		}
		st.diffs[w.ID] = true
		if len(w.Children) > 0 || w.Default != nil || len(w.Choices) > 0 ||
			w.ReadOnly || w.NoLineNumbers || w.SoftWrap {
			return fmt.Errorf("%s: diff takes no children/choices/editor fields", path)
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		return nil
	case TypeJSON:
		if err := w.requireID(path, st); err != nil {
			return err
		}
		st.jsons[w.ID] = true
		if w.Default != nil {
			if _, ok := w.Default.(string); !ok {
				return fmt.Errorf("%s: json default must be a string", path)
			}
		}
		if len(w.Children) > 0 || len(w.Choices) > 0 ||
			w.ReadOnly || w.NoLineNumbers || w.SoftWrap {
			return fmt.Errorf("%s: json takes no children/choices/editor fields", path)
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		return nil
	case TypeText:
		if !hasText(w.Text, w.Label, w.Labels) {
			return fmt.Errorf("%s: text needs text or labels", path)
		}
		if err := w.rejectValueFields(path); err != nil {
			return err
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		return nil
	case TypeSpacer, TypeDivider:
		if w.ID != "" || w.Text != "" || w.Label != "" || len(w.Labels) > 0 || len(w.Children) > 0 || w.Muted {
			return fmt.Errorf("%s: %s takes no content", path, w.Type)
		}
		if err := w.rejectValueFields(path); err != nil {
			return err
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		return nil
	case TypeEditor:
		if err := w.requireID(path, st); err != nil {
			return err
		}
		if w.Default != nil {
			if _, ok := w.Default.(string); !ok {
				return fmt.Errorf("%s: editor default must be a string", path)
			}
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		if w.Text != "" || len(w.Children) > 0 || len(w.Choices) > 0 {
			return fmt.Errorf("%s: editor takes no text/children/choices", path)
		}
		st.editors[w.ID] = true
		return nil
	case TypeToggle:
		if err := w.requireID(path, st); err != nil {
			return err
		}
		if !hasText(w.Text, w.Label, w.Labels) {
			return fmt.Errorf("%s: toggle needs label", path)
		}
		if w.Default != nil {
			if _, ok := w.Default.(bool); !ok {
				return fmt.Errorf("%s: toggle default must be a bool", path)
			}
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		if len(w.Children) > 0 || len(w.Choices) > 0 || w.ReadOnly ||
			w.NoLineNumbers || w.SoftWrap || w.Placeholder != "" {
			return fmt.Errorf("%s: toggle takes no children/choices/editor fields", path)
		}
		return nil
	case TypeSegmented:
		if err := w.requireID(path, st); err != nil {
			return err
		}
		if !hasText(w.Text, w.Label, w.Labels) {
			return fmt.Errorf("%s: segmented needs label", path)
		}
		if len(w.Choices) == 0 {
			return fmt.Errorf("%s: segmented needs choices", path)
		}
		seen := map[string]bool{}
		values := map[string]bool{}
		for i := range w.Choices {
			ch := &w.Choices[i]
			if strings.TrimSpace(ch.Value) == "" {
				return fmt.Errorf("%s.choices[%d]: empty value", path, i)
			}
			if seen[ch.Value] {
				return fmt.Errorf("%s.choices[%d]: duplicate value %q", path, i, ch.Value)
			}
			seen[ch.Value] = true
			values[ch.Value] = true
			if !hasText("", ch.Label, ch.Labels) {
				return fmt.Errorf("%s.choices[%d]: empty label", path, i)
			}
		}
		if w.Default != nil {
			v, ok := w.Default.(string)
			if !ok {
				return fmt.Errorf("%s: segmented default must be a string", path)
			}
			if v != "" && !values[v] {
				return fmt.Errorf("%s: segmented default %q is not a choice", path, v)
			}
		}
		if err := w.rejectButtonFields(path); err != nil {
			return err
		}
		if len(w.Children) > 0 || w.ReadOnly || w.NoLineNumbers || w.SoftWrap || w.Placeholder != "" {
			return fmt.Errorf("%s: segmented takes no children/editor fields", path)
		}
		return nil
	case TypeButton:
		if !hasText(w.Text, w.Label, w.Labels) {
			return fmt.Errorf("%s: button needs label", path)
		}
		if w.ID != "" || len(w.Children) > 0 || w.Default != nil || len(w.Choices) > 0 ||
			w.ReadOnly || w.NoLineNumbers || w.SoftWrap || w.Placeholder != "" {
			return fmt.Errorf("%s: button takes no id/children/value fields", path)
		}
		switch {
		case w.Action != "" && w.Host != "":
			return fmt.Errorf("%s: button has both action and host", path)
		case w.Action != "":
			if w.Source != "" {
				return fmt.Errorf("%s: action button takes no source", path)
			}
			st.actions[w.Action] = true
		case w.Host != "":
			switch w.Host {
			case HostCopy:
				if w.Source == "" {
					return fmt.Errorf("%s: copy button needs source", path)
				}
				st.copySources = append(st.copySources, w.Source)
			case HostReset:
				if w.Source != "" {
					return fmt.Errorf("%s: reset button takes no source", path)
				}
			default:
				return fmt.Errorf("%s: unknown host action %q", path, w.Host)
			}
		default:
			return fmt.Errorf("%s: button needs action or host", path)
		}
		return nil
	default:
		return fmt.Errorf("%s: unknown widget type %q", path, w.Type)
	}
}

func (w *Widget) requireID(path string, st *walkState) error {
	if strings.TrimSpace(w.ID) == "" {
		return fmt.Errorf("%s: %s needs id", path, w.Type)
	}
	if _, ok := st.ids[w.ID]; ok {
		return fmt.Errorf("%s: duplicate widget id %q", path, w.ID)
	}
	st.ids[w.ID] = w.Type
	return nil
}

func (w *Widget) rejectValueFields(path string) error {
	if w.ID != "" || w.Default != nil || len(w.Choices) > 0 || w.Placeholder != "" ||
		w.ReadOnly || w.NoLineNumbers || w.SoftWrap {
		return fmt.Errorf("%s: %s takes no value fields", path, w.Type)
	}
	return nil
}

func (w *Widget) rejectButtonFields(path string) error {
	if w.Action != "" || w.Host != "" || w.Source != "" || w.Primary {
		return fmt.Errorf("%s: %s takes no button fields", path, w.Type)
	}
	return nil
}

func (w *Widget) rejectTextFields(path string) error {
	if w.Text != "" || w.Label != "" || len(w.Labels) > 0 || w.Muted {
		return fmt.Errorf("%s: %s takes no text fields", path, w.Type)
	}
	return nil
}

func (w Widget) walk(fn func(Widget)) {
	fn(w)
	for _, child := range w.Children {
		child.walk(fn)
	}
}

func isContainer(t string) bool { return t == TypeColumn || t == TypeRow }

func isValueType(t string) bool {
	return t == TypeEditor || t == TypeToggle || t == TypeSegmented
}

func hasText(text, label string, labels map[string]string) bool {
	if strings.TrimSpace(text) != "" || strings.TrimSpace(label) != "" {
		return true
	}
	for locale, v := range labels {
		if strings.TrimSpace(locale) != "" && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}
