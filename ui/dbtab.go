package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// dbTab 是 Redis 的 DB 浏览标签：左侧键前缀树、右侧当前键详情，
// 顶部是本 DB 自己的键子标签；键不再进全局标签条。
type dbTab struct {
	id     string
	connID string
	db     string

	keys      map[string]*keyTab  // key → 子视图状态
	order     []string            // 子标签的打开顺序
	activeKey string              // 右侧当前键（"" = 空态）
	treeWidth *ui.Signal[float32] // 左侧键树的宽度（Split）
	tabScroll *ui.ScrollState     // 键子标签条的横向滚动
	shownKey  string              // 上次已滚进可视区的活动键（避免每帧抢滚动）

	// 新建键表单（内联在 DB 头部下方）。
	newOpen   bool
	newKey    *ui.Signal[string]
	newType   *ui.Signal[string]
	newField  *ui.Signal[string]
	newValue  *ui.Signal[string]
	newScore  *ui.Signal[string]
	newErr    string
	newSaving bool

	// 命令 REPL（DB 页签内的页内标签）。
	replOpen        bool // REPL 页内标签已打开
	replActive      bool // 右侧当前显示 REPL（否则显示键详情/空态）
	replInput       string
	replSig         *ui.Signal[string]
	replLines       []replLine
	replBusy        bool
	replScroll      *ui.ScrollState
	replScrollToEnd bool
	replHistory     []string
	replHistFilter  string   // 浏览历史时锁定的前缀（shell 式 history-search）
	replHistView    []string // 按前缀过滤后的历史，旧 → 新
	replHistViewIx  int      // 当前在 replHistView 的位置；-1 = 正在编辑草稿
	replDraft       string

	replCompItems   []string
	replCompIdx     int
	replCompApplied string
	replCompKind    replCompKind
	replCompBase    string
	replCompCmd     string
}

type replLineKind int

const (
	replInput replLineKind = iota
	replOutput
	replError
)

type replLine struct {
	text string
	kind replLineKind
}

const (
	replMaxLines   = 500
	replMaxRows    = 200
	replMaxHistory = 200
)

// replRemember 把成功提交前的命令记入历史；连续重复命令只记一次。
func (t *dbTab) replRemember(cmd string) {
	if cmd == "" {
		return
	}
	if n := len(t.replHistory); n == 0 || t.replHistory[n-1] != cmd {
		t.replHistory = append(t.replHistory, cmd)
		if len(t.replHistory) > replMaxHistory {
			t.replHistory = append([]string(nil), t.replHistory[len(t.replHistory)-replMaxHistory:]...)
		}
	}
	t.replResetHistoryNav()
	t.replCompItems, t.replCompApplied = nil, ""
}

// replResetHistoryNav 结束历史浏览：下次按 ↑ 会重新用当前输入做前缀过滤。
func (t *dbTab) replResetHistoryNav() {
	t.replHistFilter, t.replHistView, t.replHistViewIx = "", nil, -1
	t.replDraft = ""
}

// replHistoryMatches 返回历史里以 prefix 开头的命令（大小写不敏感，旧 → 新）。
func (t *dbTab) replHistoryMatches(prefix string) []string {
	lp := strings.ToLower(prefix)
	out := make([]string, 0, min(len(t.replHistory), 64))
	for _, cmd := range t.replHistory {
		if lp == "" || strings.HasPrefix(strings.ToLower(cmd), lp) {
			out = append(out, cmd)
		}
	}
	return out
}

// replHistoryPrev 像 shell 的 history-search-backward：开始浏览时以当前输入为前缀
// 过滤历史，之后 ↑ 在过滤结果里向前；没有匹配就留在原输入。
func (a *root) replHistoryPrev(t *dbTab) {
	if len(t.replHistory) == 0 {
		return
	}
	if t.replHistViewIx < 0 {
		view := t.replHistoryMatches(t.replInput)
		if len(view) == 0 {
			return
		}
		t.replDraft = t.replInput
		t.replHistFilter = t.replInput
		t.replHistView = view
		t.replHistViewIx = len(view) - 1
	} else if t.replHistViewIx > 0 {
		t.replHistViewIx--
	} else {
		return
	}
	a.setReplInput(t, t.replHistView[t.replHistViewIx])
}

// replHistoryNext 向下翻历史；越过最新一条回到浏览前的草稿。
func (a *root) replHistoryNext(t *dbTab) {
	if t.replHistViewIx < 0 {
		return
	}
	if t.replHistViewIx+1 >= len(t.replHistView) {
		draft := t.replDraft
		t.replResetHistoryNav()
		a.setReplInput(t, draft)
		return
	}
	t.replHistViewIx++
	a.setReplInput(t, t.replHistView[t.replHistViewIx])
}

// replHistoryHint 是浏览历史时显示在输入框下方的位置提示。
func (a *root) replHistoryHint(t *dbTab) string {
	if t.replHistViewIx < 0 || len(t.replHistView) == 0 {
		return ""
	}
	if t.replHistFilter == "" {
		return locales.ReplHistoryHintAll(t.replHistViewIx+1, len(t.replHistView))
	}
	return locales.ReplHistoryHint(t.replHistViewIx+1, len(t.replHistView), t.replHistFilter)
}

// setReplInput 同步 REPL 输入框信号与字段（历史/补全/执行都经过这里）。
func (a *root) setReplInput(t *dbTab, v string) {
	t.replInput = v
	if t.replSig != nil {
		t.replSig.Set(v)
	}
}

func (t *dbTab) replAppend(lines ...replLine) {
	t.replLines = append(t.replLines, lines...)
	if len(t.replLines) > replMaxLines {
		t.replLines = append([]replLine(nil), t.replLines[len(t.replLines)-replMaxLines:]...)
	}
	t.replScrollToEnd = true
}

const (
	dbTreeWidthDefault float32 = 280
	dbTreeWidthMin     float32 = 140
	dbTreeWidthMax     float32 = 560
)

func (t *dbTab) tempID() string     { return t.id }
func (t *dbTab) tempConnID() string { return t.connID }

func dbTabID(connID, db string) string { return "db|" + connID + "|" + db }

func (a *root) dbByID(id string) *dbTab {
	t, _ := a.tabs.tempTabOf(id).(*dbTab)
	return t
}

func (a *root) activeDBTab() *dbTab {
	return a.dbByID(a.tabs.ActiveTemp)
}

func (a *root) openDBTab(p app.ConnProfile, db string) {
	defer a.tabsChanged()
	id := dbTabID(p.ID, db)
	if a.tabs.TempTabs == nil {
		a.tabs.TempTabs = map[string]tempTab{}
	}
	t := a.dbByID(id)
	if t == nil {
		t = &dbTab{
			tabScroll: ui.NewScrollState(), replScroll: ui.NewScrollState(),
			id: id, connID: p.ID, db: db,
			keys:      map[string]*keyTab{},
			treeWidth: ui.NewSignal(dbTreeWidthDefault),
			newKey:    ui.NewSignal(""),
			newType:   ui.NewSignal("string"),
			newField:  ui.NewSignal(""),
			newValue:  ui.NewSignal(""),
			newScore:  ui.NewSignal("0"),
		}
		if a.replHistory != nil {
			t.replHistory = a.replHistory.Load(p.ID, db)
			if len(t.replHistory) > replMaxHistory {
				t.replHistory = t.replHistory[len(t.replHistory)-replMaxHistory:]
			}
			t.replResetHistoryNav()
		}
		a.tabs.TempTabs[id] = t
		a.tabs.TempOrder = append(a.tabs.TempOrder, id)
		app.LogInfo("catalog", "redis db tab open", "conn", p.Name, "db", db)
	}
	a.activateDBTab(id)
}

func (a *root) activateDBTab(id string) {
	defer a.tabsChanged()
	t := a.dbByID(id)
	if t == nil {
		return
	}
	if t.keys == nil {
		t.keys = map[string]*keyTab{}
	}
	if a.tabs.ActiveTemp == id {
		if k := t.keys[t.activeKey]; k != nil {
			a.ensureKeyTab(k)
		}
		return
	}
	if a.viewerActive() {
		a.leaveViewer()
	}
	a.tabs.ActiveTemp = id
	a.stopInlineEdit()
	a.edit.CellOpen, a.edit.PreviewOpen = false, false
	a.setDialogFlag(&a.grid.filterOpen, false)
	if a.tabs.ConsoleGrid == nil {
		a.tabs.ConsoleGrid = newGridState()
	}
	a.grid = a.tabs.ConsoleGrid
	if k := t.keys[t.activeKey]; k != nil {
		a.ensureKeyTab(k)
	}
}

func (a *root) closeDBTab(id string) {
	defer a.tabsChanged()
	t := a.dbByID(id)
	if t == nil {
		return
	}
	// 键子视图随 DB 页签一起丢弃：异步回调靠 closed 判活。
	for _, k := range t.keys {
		k.closed = true
	}
	t.keys = map[string]*keyTab{}
	t.order, t.activeKey = nil, ""
	delete(a.tabs.TempTabs, id)
	for i, v := range a.tabs.TempOrder {
		if v == id {
			a.tabs.TempOrder = append(a.tabs.TempOrder[:i], a.tabs.TempOrder[i+1:]...)
			break
		}
	}
	if a.tabs.ActiveTemp == id {
		a.tabs.ActiveTemp = ""
		if a.tabs.ConsoleGrid == nil {
			a.tabs.ConsoleGrid = newGridState()
		}
		a.grid = a.tabs.ConsoleGrid
	}
	app.LogInfo("catalog", "redis db tab close", "db", t.db)
}

func (a *root) dbTabPane(t *dbTab) {
	p, ok := a.store.Get(t.connID)
	if !ok {
		ui.Text(locales.RunConnDeleted()).Style(s.TextColor(s.Palette.TextMuted))
		return
	}
	if t.keys == nil {
		t.keys = map[string]*keyTab{}
	}

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(iconDatabase).Style(s.FontSize(16), s.TextColor(connKindColor("redis")))
			ui.Text(t.db).Style(s.FontWeight(s.Bold))
			ui.Text(p.Name).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.Spacer()
			iconButtonPlain(iconTerminal, locales.ReplOpen(), s.Palette.TextMuted).OnClick(func() {
				a.openReplView(t)
			})
			iconButtonPlain(iconPlus, locales.KeyCreate(), s.Palette.TextMuted).OnClick(func() {
				a.keyCreateBegin(t)
			})
			iconButtonPlain(iconRefresh, locales.KeyspaceRefresh(), s.Palette.TextMuted).OnClick(func() {
				a.reloadKeyspace(p, t.db)
			})
		})
		a.keyCreatePane(t, p)
		if t.replOpen || len(t.order) > 0 {
			a.keyViewTabs(t)
		}
		split := ui.Split(t.treeWidth, func() {
			ui.Column().Style(s.Height(s.Fill)).Children(func() {
				a.keyspaceHeader(p, t.db, 0)
				ui.ScrollView().Style(s.Grow(1)).Children(func() {
					a.keyspaceTree(p, t.db, 0)
				})
			})
		}, func() {
			ui.Column().Style(s.Height(s.Fill), s.Grow(1)).Children(func() {
				if t.replActive {
					a.replPane(t, p)
					return
				}
				if k := t.keys[t.activeKey]; k != nil {
					a.keyPane(k)
					return
				}
				ui.Text(locales.DbKeyEmpty()).Style(s.TextColor(s.Palette.TextMuted))
			})
		})
		split.Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

func (a *root) tabPanelDBRow(t *dbTab, collapsed bool) ui.Element {
	active := a.tabs.ActiveTemp == t.id
	row := a.tabPanelRowFrame(t.db, collapsed, active)
	row.Tooltip(locales.ViewerTabTooltip(a.connName(t.connID), t.db))
	row.Children(func() {
		ui.Icon(iconDatabase).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		if collapsed {
			return
		}
		txt := ui.Text(t.db).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
		if active {
			txt.Style(s.FontWeight(s.Bold))
		}
	})
	row.OnClick(func() {
		a.activateDBTab(t.id)
	})
	row.ContextMenu(func(m *ui.Menu) {
		m.Item(locales.CommonClose()).OnClick(func() {
			a.closeDBTab(t.id)
		})
	})
	return row
}

var redisKeyCreateTypes = []string{"string", "hash", "list", "set", "zset", "stream"}

func (a *root) keyCreateBegin(t *dbTab) {
	t.newOpen = true
	t.newKey.Set("")
	t.newField.Set("")
	t.newValue.Set("")
	t.newErr = ""
	t.newScore.Set("0")
	t.newType.Set("string")
}

func (a *root) keyCreateSubmit(t *dbTab, p app.ConnProfile) {
	if t.newSaving {
		return
	}
	name := strings.TrimSpace(t.newKey.Peek())
	if name == "" {
		t.newErr = locales.KeyCreateNameEmpty()
		return
	}
	create := engine.KeyCreate{Type: t.newType.Peek(), Field: t.newField.Peek(), Value: t.newValue.Peek()}
	switch t.newType.Peek() {
	case "hash", "stream", "zset":
		if strings.TrimSpace(create.Field) == "" {
			t.newErr = locales.KeyCreateFieldRequired()
			return
		}
	}
	if t.newType.Peek() == "zset" {
		score, err := strconv.ParseFloat(strings.TrimSpace(t.newScore.Peek()), 64)
		if err != nil {
			t.newErr = locales.KeyCreateScoreInvalid()
			return
		}
		create.Score = score
	}
	sess := a.sessionFor(t.connID)
	creator, ok := sess.(engine.KeyCreator)
	if !ok {
		t.newErr = locales.KeyCreateUnsupported()
		return
	}
	t.newErr = ""
	t.newSaving = true
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = creator.CreateKey(ctx, t.db, name, create)
	}, func() {
		t.newSaving = false
		if a.dbByID(t.id) != t {
			return
		}
		if err != nil {
			if errors.Is(err, engine.ErrKeyExists) {
				t.newErr = locales.KeyCreateExists()
			} else {
				t.newErr = app.ErrorText(err)
			}
			return
		}
		t.newOpen = false
		t.newKey.Set("")
		t.newField.Set("")
		t.newValue.Set("")
		t.newScore.Set("0")
		t.newErr = ""
		a.reloadKeyspace(p, t.db)
		a.openKeyTab(p, t.db, name)
	})
}

func (a *root) keyCreatePane(t *dbTab, p app.ConnProfile) {
	c := ui.Current()
	if !t.newOpen {
		return
	}
	th := themeOf(c)
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.TextInput(t.newKey).Placeholder(locales.KeyCreateName()).Style(s.Width(200))
			sel := ui.SelectBase(t.newType)
			sel.Trigger.Style(s.Gap(4)).Style(s.Padding(4, 8)).Style(s.Radius(th.Radius)).Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
				Tooltip(locales.KeyCreateType()).Children(func() {
				ui.Text(keyTypeLabel(t.newType.Peek())).Style(s.FontSize(12), s.SingleLine(true))
				ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			sel.Popup(func(panel ui.Element) {
				panel.Style(s.Padding(4)).Style(s.Radius(th.Radius)).Style(s.Background(s.Palette.Background)).Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Width(160))
				for _, typ := range redisKeyCreateTypes {
					it := sel.Item(typ).Style(s.Padding(6, 10)).Style(s.Radius(controlRadius()))
					it.Style(s.Hover(s.Background(s.Palette.Accent.Alpha(0.12))))
					it.Children(func() {
						ui.Text(keyTypeLabel(typ)).Style(s.SingleLine(true))
					})
				}
			})
			switch t.newType.Peek() {
			case "string", "list":
				ui.TextInput(t.newValue).Placeholder(locales.KeyCreateValue()).Style(s.Width(s.Fill), s.Height(s.Fill))
			case "set":
				ui.TextInput(t.newValue).Placeholder(locales.KeyCreateMember()).Style(s.Width(s.Fill), s.Height(s.Fill))
			case "hash", "stream":
				ui.TextInput(t.newField).Placeholder(locales.KeyCreateField()).Style(s.Width(140))
				ui.TextInput(t.newValue).Placeholder(locales.KeyCreateValue()).Style(s.Width(s.Fill), s.Height(s.Fill))
			case "zset":
				ui.TextInput(t.newScore).Placeholder(locales.KeyCreateScore()).Style(s.Width(80))
				ui.TextInput(t.newField).Placeholder(locales.KeyCreateMember()).Style(s.Width(140))
			}
			if t.newSaving {
				ui.Spinner()
			}
			ui.PrimaryButton(locales.KeyCreateSubmit()).OnClick(func() {
				a.keyCreateSubmit(t, p)
			})
			ui.Button(locales.KeyCancel()).OnClick(func() {
				t.newOpen, t.newErr = false, ""
			})
		})
		if t.newErr != "" {
			ui.Text(t.newErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(t.newErr)
		}
	})
}

// replScalar 按 redis-cli 的风格格式化一个回复值。
func replScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return "(nil)"
	case string:
		return `"` + escapeControlChars(x) + `"`
	case []byte:
		return `"` + escapeControlChars(string(x)) + `"`
	case int64:
		return "(integer) " + strconv.FormatInt(x, 10)
	case int:
		return "(integer) " + strconv.Itoa(x)
	case float64:
		return "(double) " + strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return "(boolean) " + strconv.FormatBool(x)
	default:
		return escapeControlChars(fmt.Sprint(v))
	}
}

// replScalarLines 把一个单列回复转成 REPL 行：多行 bulk string（INFO、CLIENT LIST…）
// 按真实换行铺开，和 redis-cli 一样不再显示成一行 `\r\n` 转义；其余值仍按单行引号风格。
func replScalarLines(v any) []replLine {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case []byte:
		s = string(x)
	default:
		return []replLine{{text: replScalar(v), kind: replOutput}}
	}
	if !strings.ContainsAny(s, "\r\n") {
		return []replLine{{text: replScalar(v), kind: replOutput}}
	}
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) <= 1 {
		// 只有换行结尾的普通字符串仍按引号风格展示。
		return []replLine{{text: replScalar(v), kind: replOutput}}
	}
	if len(lines) > replMaxRows {
		rest := len(lines) - replMaxRows
		lines = append(lines[:replMaxRows:replMaxRows], fmt.Sprintf("… (%d more)", rest))
	}
	out := make([]replLine, 0, len(lines))
	for _, ln := range lines {
		out = append(out, replLine{text: escapeControlChars(ln), kind: replOutput})
	}
	return out
}

// replFormatResult 把查询结果转成 REPL 里的文本行。
func replFormatResult(res *engine.QueryResult) []replLine {
	if res == nil {
		return []replLine{{text: "(nil)", kind: replOutput}}
	}
	if len(res.Columns) == 0 {
		if !res.IsQuery && res.Affected > 0 {
			return []replLine{{text: fmt.Sprintf("(affected) %d", res.Affected), kind: replOutput}}
		}
		return []replLine{{text: "(ok)", kind: replOutput}}
	}
	if len(res.Rows) == 0 {
		return []replLine{{text: locales.ReplEmpty(), kind: replOutput}}
	}
	rows := res.Rows
	if len(rows) > replMaxRows {
		rows = rows[:replMaxRows]
	}
	out := make([]replLine, 0, len(rows)+1)
	if len(res.Columns) == 1 {
		for _, row := range rows {
			var v any
			if len(row) > 0 {
				v = row[0]
			}
			out = append(out, replScalarLines(v)...)
		}
		return out
	}
	out = append(out, replLine{text: strings.Join(res.Columns, "  "), kind: replOutput})
	for i, row := range rows {
		if len(res.Columns) == 2 {
			var a, b any
			if len(row) > 0 {
				a = row[0]
			}
			if len(row) > 1 {
				b = row[1]
			}
			out = append(out, replLine{text: fmt.Sprintf("%d) %s => %s", i+1, replScalar(a), replScalar(b)), kind: replOutput})
			continue
		}
		parts := make([]string, 0, len(row))
		for _, v := range row {
			parts = append(parts, replScalar(v))
		}
		out = append(out, replLine{text: fmt.Sprintf("%d) %s", i+1, strings.Join(parts, "  ")), kind: replOutput})
	}
	if len(res.Rows) > len(rows) {
		out = append(out, replLine{text: fmt.Sprintf("… (%d more)", len(res.Rows)-len(rows)), kind: replOutput})
	}
	return out
}

// replRun 执行一行命令并把回复追加到 REPL 输出。
func (a *root) replRun(t *dbTab, p app.ConnProfile) {
	cmd := strings.TrimSpace(t.replInput)
	if cmd == "" || t.replBusy {
		return
	}
	a.setReplInput(t, "")
	t.replRemember(cmd)
	if a.replHistory != nil {
		if saveErr := a.replHistory.Add(t.connID, t.db, cmd); saveErr != nil {
			app.LogWarn("console", "repl history save failed", "conn", t.connID, "db", t.db, "err", saveErr.Error())
		}
	}
	t.replAppend(replLine{text: "> " + escapeControlChars(cmd), kind: replInput})
	a.tempChanged()
	sess := a.sessionFor(t.connID)
	if sess == nil {
		t.replAppend(replLine{text: locales.ReplNotConnected(), kind: replError})
		return
	}
	t.replBusy = true
	var res *engine.QueryResult
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// 命令走会话当前库；REPL 绑定到 DB 页签，执行前切到该库。
		if sw, ok := sess.(engine.SchemaSwitcher); ok && t.db != "" {
			if switchErr := sw.UseSchema(ctx, t.db); switchErr != nil {
				err = switchErr
				return
			}
		}
		res, err = sess.RunStatement(ctx, cmd)
	}, func() {
		t.replBusy = false
		if a.dbByID(t.id) != t {
			return
		}
		if err != nil {
			t.replAppend(replLine{text: "(error) " + app.ErrorText(err), kind: replError})
			a.tempChanged()
			return
		}
		t.replAppend(replFormatResult(res)...)
		a.tempChanged()
	})
}

// openReplView 打开（或激活）DB 页签里的 REPL 页内标签。
func (a *root) openReplView(t *dbTab) {
	if t == nil {
		return
	}
	t.replOpen, t.replActive = true, true
	a.tempChanged()
}

// activateReplView 切到 REPL 标签。
func (a *root) activateReplView(t *dbTab) {
	if t == nil || !t.replOpen {
		return
	}
	t.replActive = true
	a.tempChanged()
}

// closeReplView 关掉 REPL 标签；输出保留在 DB 页签里，重新打开还能看到。
func (a *root) closeReplView(t *dbTab) {
	if t == nil {
		return
	}
	t.replOpen, t.replActive = false, false
	a.tempChanged()
}

// replPane 渲染 DB 页签内的 REPL 视图：输出区 + 命令输入，不再是弹窗。
func (a *root) replPane(t *dbTab, p app.ConnProfile) {
	if t.replScrollToEnd {
		t.replScroll.ScrollTo(0, math.MaxFloat32)
		t.replScrollToEnd = false
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(iconTerminal).Style(s.FontSize(16), s.TextColor(s.Palette.TextMuted))
			ui.Text(locales.ReplTitle()).Style(s.FontWeight(s.Bold))
			ui.Text(p.Name+" · "+t.db).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.Spacer()
			iconButtonPlain(iconTrash, locales.ReplClear(), s.Palette.TextMuted).OnClick(func() {
				t.replLines = nil
				t.replScrollToEnd = true
				a.tempChanged()
			})
		})
		ui.ScrollView().Style(s.Grow(1)).TrackScroll(t.replScroll).Children(func() {
			for _, ln := range t.replLines {
				col := s.Palette.Text
				switch ln.kind {
				case replInput:
					col = s.Palette.Accent
				case replError:
					col = s.Palette.Danger
				}
				ui.Text(ln.text).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(col))
			}
			if t.replBusy {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Spinner()
					ui.Text(locales.ReplRunning()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				})
			}
		})
		if t.replSig == nil {
			t.replSig = ui.NewSignal(t.replInput)
		}
		in := ui.TextInput(t.replSig)
		in.Placeholder(locales.ReplPlaceholder()).Style(s.Font("monospace")).AutoFocus()
		in.Style(s.Width(s.Fill))
		// 打字/粘贴是编辑中的文本来源：历史前缀过滤与 Tab 补全都读 t.replInput。
		// 用户改过输入就结束历史浏览，下次 ↑ 重新按当前前缀过滤；程序化的
		// setReplInput 会先写字段，这里看到值相同直接返回，不会打断浏览。
		in.OnChange(func() {
			v := t.replSig.Peek()
			if v == t.replInput {
				return
			}
			t.replInput = v
			t.replResetHistoryNav()
		})
		ui.Dynamic(func() {
			t.replSig.Get()
			if hint := a.replHistoryHint(t); hint != "" {
				ui.Text(hint).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				return
			}
			if hints := a.replCompletionHints(t); hints != "" {
				ui.Text(hints).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
		})
		in.OnKey(func(ev ui.KeyEvent) bool {
			switch ev.Key {
			case ui.KeyUp:
				a.replHistoryPrev(t)
				return true
			case ui.KeyDown:
				a.replHistoryNext(t)
				return true
			case ui.KeyTab:
				a.replComplete(t)
				return true
			}
			return false
		})
		in.OnSubmit(func() {
			a.setReplInput(t, t.replSig.Peek())
			a.replRun(t, p)
		})
	})
}

// replCommandSpecs 返回当前会话的 Redis 命令目录。
func (a *root) replCommandSpecs(t *dbTab) []engine.CommandSpec {
	sess := a.sessionFor(t.connID)
	lister, ok := sess.(engine.CommandLister)
	if !ok {
		return nil
	}
	return lister.Commands(context.Background())
}

// replMatches 返回名称以 prefix 开头的命令/子命令，排序后最多 200 个。
func replMatches(specs []engine.CommandSpec, prefix string) []string {
	prefix = strings.ToUpper(prefix)
	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		if prefix != "" && !strings.HasPrefix(strings.ToUpper(spec.Name), prefix) {
			continue
		}
		out = append(out, spec.Name)
	}
	sort.Strings(out)
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

type replCompKind int

const (
	replCompCommand replCompKind = iota
	replCompSubcommand
	replCompKey
)

// replCompletion 描述当前输入末尾可以补全什么。
type replCompletion struct {
	kind  replCompKind
	cmd   string // 子命令所属命令
	base  string // 键补全：命令 token（补全的是第一个参数）
	names []string
}

// replCompletion 计算当前输入末尾的补全候选。
// 命令 / 子命令走 CommandLister；第一个参数补全已加载的键名，不触发 SCAN。
func (a *root) replCompletion(t *dbTab) replCompletion {
	raw := t.replInput
	if strings.ContainsAny(raw, `"'`) {
		return replCompletion{}
	}
	trailing := len(raw) > 0 && (raw[len(raw)-1] == ' ' || raw[len(raw)-1] == '\t')
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return replCompletion{}
	}
	specs := a.replCommandSpecs(t)
	if len(fields) == 1 && !trailing {
		return replCompletion{kind: replCompCommand, names: replMatches(specs, fields[0])}
	}
	cmd := strings.ToUpper(fields[0])
	var spec *engine.CommandSpec
	for i := range specs {
		if strings.EqualFold(specs[i].Name, cmd) {
			spec = &specs[i]
			break
		}
	}
	// 命令后还有参数时不继续补全（避免把值/键混在一起猜）。
	if trailing && len(fields) > 1 {
		return replCompletion{}
	}
	if len(fields) > 2 {
		return replCompletion{}
	}
	// 命令 + 空格：补子命令或第一个键参数。
	if len(fields) == 1 {
		if spec != nil && len(spec.Subcommands) > 0 {
			return replCompletion{kind: replCompSubcommand, cmd: cmd, names: replMatches(spec.Subcommands, "")}
		}
		return replCompletion{kind: replCompKey, base: fields[0], names: a.replKeyMatches(t, "")}
	}
	// 命令 + 第二个词：有子命令补子命令，否则补键名。
	if spec != nil && len(spec.Subcommands) > 0 {
		return replCompletion{kind: replCompSubcommand, cmd: cmd, names: replMatches(spec.Subcommands, fields[1])}
	}
	return replCompletion{kind: replCompKey, base: fields[0], names: a.replKeyMatches(t, fields[1])}
}

// replKeyMatches 返回已加载、且能安全插入命令行的键名。
func (a *root) replKeyMatches(t *dbTab, prefix string) []string {
	st := a.keyspaceFor(t.connID, t.db)
	if st == nil || len(st.keys) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(st.keys), 200))
	for key := range st.keys {
		if !strings.HasPrefix(key, prefix) || !replKeySafe(key) {
			continue
		}
		out = append(out, key)
	}
	sort.Strings(out)
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// replKeySafe 只把不带空白/引号/反斜杠的键名作为补全候选，避免插入后改变命令切词。
func replKeySafe(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		if r <= ' ' || r == '"' || r == '\'' || r == '\\' || r == 0x7f {
			return false
		}
	}
	return true
}

// replComplete 执行 Tab 补全：首次选第一个候选，连续 Tab 在同一组候选里循环。
func (a *root) replComplete(t *dbTab) {
	c := a.replCompletion(t)
	cycle := t.replInput == t.replCompApplied && len(t.replCompItems) > 0 &&
		t.replCompKind == c.kind && t.replCompCmd == c.cmd && t.replCompBase == c.base
	if cycle {
		c.names = t.replCompItems
		t.replCompIdx = (t.replCompIdx + 1) % len(c.names)
	} else {
		if len(c.names) == 0 {
			t.replCompItems, t.replCompApplied = nil, ""
			return
		}
		t.replCompItems, t.replCompIdx = c.names, 0
		t.replCompKind, t.replCompBase, t.replCompCmd = c.kind, c.base, c.cmd
	}
	chosen := c.names[t.replCompIdx]
	space := ""
	if len(c.names) == 1 {
		space = " "
	}
	switch c.kind {
	case replCompSubcommand:
		t.replInput = c.cmd + " " + chosen + space
	case replCompKey:
		t.replInput = c.base + " " + chosen + space
	default:
		t.replInput = chosen + space
	}
	t.replCompApplied = t.replInput
	if t.replSig != nil {
		t.replSig.Set(t.replInput)
	}
}

// replCompletionHints 返回输入框下方提示的候选（最多 8 个）。
func (a *root) replCompletionHints(t *dbTab) string {
	c := a.replCompletion(t)
	if len(c.names) <= 1 {
		return ""
	}
	names := c.names
	if len(names) > 8 {
		names = append(names[:8:8], "…")
	}
	label := locales.ReplTabHint()
	if c.kind == replCompKey {
		label = locales.ReplTabKeys()
	}
	return label + " " + strings.Join(names, "  ")
}
