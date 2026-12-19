package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
)

// completionLabels 取某连接的候选标签（completionItems 对未知连接也返回词表）。
func completionLabels(t *testing.T, a *root) []string {
	t.Helper()
	var out []string
	for _, it := range a.completionItems(a.activeConnID()) {
		out = append(out, it.Label)
	}
	return out
}

func TestCompletionWithoutSessionHasOnlyWords(t *testing.T) {
	a := newConsoleRoot(t)
	labels := completionLabels(t, a)
	if len(labels) == 0 {
		t.Fatal("keywords must always be available")
	}
	for _, l := range labels {
		if l == "users" {
			t.Fatal("no session → no tables")
		}
	}
}

func TestCompletionIncludesTablesAndViews(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	tables, _, err := a.loadCatalog(a.testConnID(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) == 0 || tables[0] != "users" {
		t.Fatalf("tables: %v", tables)
	}
	a.ensureCatalog(a.testConnID(t)) // headless：同步加载，便于断言
	labels := completionLabels(t, a)
	found := false
	for _, l := range labels {
		if l == "users" {
			found = true
		}
	}
	if !found {
		t.Fatal("users must appear after the catalog loads")
	}
}

func TestCompletionMenuShowsTable(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "补全")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Click("编辑器")
	tt.Frame()
	tt.TypeKey(0, ui.KeyU, "u")
	tt.TypeKey(0, ui.KeyS, "s")
	for range 5 {
		tt.Frame()
	}
	if !tt.HasText("users") {
		t.Fatalf("completion menu must list the table: %q", tt.Texts())
	}
}

func TestRefreshCompletionsInvalidatesCache(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.loadCatalog(prof.ID); err != nil {
		t.Fatal(err)
	}
	a.ensureCatalog(prof.ID)
	if _, ok := a.session.Catalog.get(prof.ID); !ok {
		t.Fatal("catalog must be cached after a load")
	}
	a.refreshCompletions()
	if _, ok := a.session.Catalog.get(prof.ID); !ok {
		t.Fatal("refresh must repopulate the cache")
	}
}

func TestOpenConnInvalidatesCatalog(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	a.session.Catalog.begin(prof.ID)
	a.session.Catalog.finish(prof.ID, []string{"stale"}, nil, "")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.session.Catalog.get(prof.ID); ok {
		t.Fatal("openConn must invalidate the connection's catalog")
	}
}

func typeText(tt *testRootTester, s string) {
	for _, ch := range s {
		tt.TypeKey(0, 0, string(ch))
	}
}

func TestCompletionColumnsAfterDot(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	if _, err := a.testSession(t).RunStatement(t.Context(), `CREATE TABLE a3_t (id INTEGER PRIMARY KEY, zz_col TEXT)`); err != nil {
		t.Fatal(err)
	}
	a.session.Catalog.invalidate(prof.ID)
	rec, err := a.consoleMgr().Create(prof.ID, "列补全")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Click("编辑器")
	tt.Frame()
	typeText(tt, "select * from a3_t.")
	for range 6 {
		tt.Frame()
	}
	if !tt.HasText("zz_col") {
		t.Fatalf("column completion missing: %q", tt.Texts())
	}
}

func TestCompletionUnknownTableAfterDotKeepsKeywords(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	a.session.Catalog.invalidate(prof.ID)
	rec, _ := a.consoleMgr().Create(prof.ID, "列补全")
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Click("编辑器")
	tt.Frame()
	typeText(tt, "select * from nosuch.")
	for range 6 {
		tt.Frame()
	}
	if !tt.HasText("select") && !tt.HasText("SELECT") {
		t.Fatalf("keywords must remain for unknown relations: %q", tt.Texts())
	}
}

type noColumnsSession struct {
	// 只声明 CapObjects：旧驱动/第三方实现的形态。
}

func (s noColumnsSession) Open(context.Context) error { return nil }
func (s noColumnsSession) Close() error               { return nil }
func (s noColumnsSession) Cancel() bool               { return false }
func (s noColumnsSession) Caps() engine.Capabilities  { return engine.CapObjects }
func (s noColumnsSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{}, nil
}
func (s noColumnsSession) ObjectsIn(context.Context, string, engine.ObjectKind) ([]engine.DBObject, error) {
	return []engine.DBObject{{Name: "t"}}, nil
}

func TestEnsureColumnsDegradesWithoutCapability(t *testing.T) {
	a := newConsoleRoot(t)
	a.session.Sessions["c1"] = noColumnsSession{}
	a.session.Use["c1"] = 1
	a.ensureColumns("c1", "t") // 不得 panic，也不得写缓存
	if _, ok := a.session.Catalog.getColumns("c1", "t"); ok {
		t.Fatal("session without CapColumns must not produce column items")
	}
	if found := a.completionItems("c1"); len(found) == 0 {
		t.Fatal("keywords must remain available")
	}
}

func TestShowCompletionsAtCursorLoadsColumnsAfterCatalog(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	if _, err := a.testSession(t).RunStatement(t.Context(), `CREATE TABLE a3_u (zz_two TEXT)`); err != nil {
		t.Fatal(err)
	}
	a.session.Catalog.invalidate(prof.ID)
	rec, _ := a.consoleMgr().Create(prof.ID, "列补全")
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	// 模拟真实路径：编辑器有焦点时，目录加载完成的重弹会顺手把列取上。
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Click("编辑器")
	tt.Frame()
	a.ensureCatalog(prof.ID)
	a.setActiveText("select * from a3_u.")
	n := len([]rune("select * from a3_u."))
	a.code.SetSelection(n, n)
	a.showCompletionsAtCursor()
	if _, ok := a.session.Catalog.getColumns(prof.ID, "a3_u"); !ok {
		t.Fatal("dot context must trigger a column load")
	}
}

func setupA4(t *testing.T) (*root, app.ConnProfile) {
	t.Helper()
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE med_school (id INTEGER PRIMARY KEY, name TEXT, zz_col TEXT)`,
		`CREATE TABLE b (id INTEGER PRIMARY KEY, bcol TEXT)`,
		`CREATE TABLE inner_t (zz_inner TEXT)`,
	} {
		if _, err := a.testSession(t).RunStatement(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	a.session.Catalog.invalidate(prof.ID)
	rec, err := a.consoleMgr().Create(prof.ID, "语句列")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	return a, prof
}

func hasText(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// menuAt 把 sql（用 | 标光标）写进编辑器，光标放到标记处，敲 typed 触发补全，返回菜单文本。
func menuAt(t *testing.T, a *root, sql string, typed string) []string {
	t.Helper()
	marker := strings.Index(sql, "|")
	if marker < 0 {
		t.Fatal("missing marker")
	}
	text := strings.Replace(sql, "|", "", 1)
	a.setActiveText(text)
	caret := len([]rune(text[:marker]))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Click("编辑器")
	tt.Frame()
	a.code.SetSelection(caret, caret)
	if typed != "" {
		tt.TypeKey(0, 0, typed)
	}
	for range 8 {
		tt.Frame()
	}
	return tt.Texts()
}

func TestStatementColumnsInSelectList(t *testing.T) {
	a, _ := setupA4(t)
	if texts := menuAt(t, a, "select id, na| from med_school;", "m"); !hasText(texts, "name") {
		t.Fatalf("select-list column missing: %v", texts)
	}
}

func TestStatementColumnsInGroupAndOrderBy(t *testing.T) {
	a, _ := setupA4(t)
	if texts := menuAt(t, a, "select id from med_school group by na|", "m"); !hasText(texts, "name") {
		t.Fatalf("group by column missing: %v", texts)
	}
	if texts := menuAt(t, a, "select id from med_school order by zz|", "_"); !hasText(texts, "zz_col") {
		t.Fatalf("order by column missing: %v", texts)
	}
}

func TestStatementColumnsJoinMultipleTables(t *testing.T) {
	a, _ := setupA4(t)
	if texts := menuAt(t, a, "select * from med_school m join b on m.id = b.id where bc|", "o"); !hasText(texts, "bcol") {
		t.Fatalf("join column from b missing: %v", texts)
	}
	if texts := menuAt(t, a, "select * from med_school m join b on m.id = b.id where na|", "m"); !hasText(texts, "name") {
		t.Fatalf("join column from med_school missing: %v", texts)
	}
}

func TestStatementColumnsCTE(t *testing.T) {
	a, _ := setupA4(t)
	if texts := menuAt(t, a, "with x as (select * from med_school) select na| from x", "m"); !hasText(texts, "name") {
		t.Fatalf("cte column missing: %v", texts)
	}
}

func TestStatementColumnsSubqueryScope(t *testing.T) {
	a, _ := setupA4(t)
	if texts := menuAt(t, a, "select * from med_school where id in (select zz| from inner_t)", "_"); !hasText(texts, "zz_inner") {
		t.Fatalf("inner scope column missing: %v", texts)
	}
	if texts := menuAt(t, a, "select * from med_school where id in (select zz_inner from inner_t) and na|", "m"); !hasText(texts, "name") {
		t.Fatalf("outer scope column missing: %v", texts)
	}
}

func TestNoTableNoColumns(t *testing.T) {
	a, _ := setupA4(t)
	if texts := menuAt(t, a, "select na|", "m"); hasText(texts, "name") || hasText(texts, "zz_col") {
		t.Fatalf("no table mentioned → no columns: %v", texts)
	}
}

func TestAliasDotColumns(t *testing.T) {
	a, _ := setupA4(t)
	if texts := menuAt(t, a, "select m.na| from med_school m", "m"); !hasText(texts, "name") {
		t.Fatalf("alias dot column missing: %v", texts)
	}
}

// 函数括号内也要补字段：sum/avg/coalesce 等表达式不切断语句的表。
func TestStatementColumnsInsideFunction(t *testing.T) {
	a, _ := setupA4(t)
	cases := []struct{ sql, typed, want string }{
		{"select sum(na|) from med_school", "m", "name"},
		{"select avg(na| from med_school", "m", "name"}, // 括号还没闭合
		{"select count(*) from med_school where coalesce(zz|, '') <> ''", "_", "zz_col"},
		{"select sum(bc|) from med_school m join b on m.id = b.id", "o", "bcol"},
	}
	for _, tc := range cases {
		if texts := menuAt(t, a, tc.sql, tc.typed); !hasText(texts, tc.want) {
			t.Fatalf("%q: missing %q in %v", tc.sql, tc.want, texts)
		}
	}
	// 函数里的子查询仍按子查询自己的表补列。
	if texts := menuAt(t, a, "select max((select zz| from inner_t)) from med_school", "_"); !hasText(texts, "zz_inner") {
		t.Fatalf("subquery in function: %v", texts)
	}
}

func TestCompletionRelationPositionWithPreviousStatement(t *testing.T) {
	a, _ := setupA4(t)
	// 上一条语句没写分号，作用域里混进了 b；光标在第二条的 FROM 后面。
	texts := menuAt(t, a, "select * from b\nselect * from m|", "e")
	if !hasText(texts, "med_school") {
		t.Fatalf("FROM position must offer tables: %v", texts)
	}
	if hasText(texts, "bcol") {
		t.Fatalf("FROM position must not offer columns of the previous relation: %v", texts)
	}
}

func TestCompletionRelationPositionIgnoresFollowingStatement(t *testing.T) {
	a, _ := setupA4(t)
	// 后面的 SELECT 没有分号；补全作用域不能把它并进当前语句。
	texts := menuAt(t, a, "select * from m|\n\nselect * from b;", "e")
	if !hasText(texts, "med_school") {
		t.Fatalf("FROM position must offer tables: %v", texts)
	}
	if hasText(texts, "bcol") {
		t.Fatalf("following statement must not leak columns: %v", texts)
	}
}

func TestAutomaticCompletionSkipsComments(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	a.ensureCatalog(prof.ID) // headless：同步加载，users 进入词表
	rec, err := a.consoleMgr().Create(prof.ID, "注释补全")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()

	request := func(text string, offset int, explicit bool) {
		a.setActiveText(text)
		n := len([]rune(text[:offset]))
		a.code.SetSelection(n, n)
		a.onCompletion(myeditor.CompletionRequest{
			Offset: offset, Prefix: "us", Explicit: explicit,
		})
		tt.Frame()
	}

	// 普通语句里的单词照常补全。
	request("SELECT us", len("SELECT us"), false)
	if !tt.HasText("users") {
		t.Fatalf("normal completion missing: %q", tt.Texts())
	}
	// -- 行注释与 /* */ 块注释里不弹自动补全。
	request("SELECT 1 -- us", len("SELECT 1 -- us"), false)
	if tt.HasText("users") {
		t.Fatalf("line comment must not auto-complete: %q", tt.Texts())
	}
	request("SELECT /* us */ 1", len("SELECT /* us"), false)
	if tt.HasText("users") {
		t.Fatalf("block comment must not auto-complete: %q", tt.Texts())
	}
	// 显式 Ctrl+Space 仍然可以调出候选。
	request("SELECT 1 -- us", len("SELECT 1 -- us"), true)
	if !tt.HasText("users") {
		t.Fatalf("explicit completion must work in comments: %q", tt.Texts())
	}
	// 字符串里的 -- 不是注释。
	request("SELECT '-- x' AS us", len("SELECT '-- x' AS us"), false)
	if !tt.HasText("users") {
		t.Fatalf("string literal must not be treated as comment: %q", tt.Texts())
	}
}

func TestSQLInComment(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		offset int
		kind   string
		want   bool
	}{
		{"line", "SELECT 1 -- us", len("SELECT 1 -- us"), "sqlite", true},
		{"line end", "SELECT 1 -- us\nSELECT 2", len("SELECT 1 -- us"), "sqlite", true},
		{"after line", "SELECT 1 -- us\nSELECT 2", len("SELECT 1 -- us\nSELECT 2"), "sqlite", false},
		{"block", "SELECT /* us */ 1", len("SELECT /* us"), "sqlite", true},
		{"block closed", "SELECT /* us */ 1", len("SELECT /* us */ 1"), "sqlite", false},
		{"unterminated block", "SELECT /* us", len("SELECT /* us"), "sqlite", true},
		{"string", "SELECT '-- us'", len("SELECT '-- us'"), "sqlite", false},
		{"comment after string", "SELECT 'x' -- us", len("SELECT 'x' -- us"), "sqlite", true},
		{"quoted ident", "SELECT `-- us`", len("SELECT `-- us`"), "sqlite", false},
		{"mysql hash", "SELECT 1 # us", len("SELECT 1 # us"), "mysql", true},
		{"pg hash operator", "SELECT 1 # us", len("SELECT 1 # us"), "postgres", false},
	}
	for _, tc := range cases {
		if got := sqlInComment(tc.text, tc.offset, tc.kind); got != tc.want {
			t.Errorf("%s: sqlInComment(%q, %d, %s) = %v, want %v", tc.name, tc.text, tc.offset, tc.kind, got, tc.want)
		}
	}
}

func TestSQLInString(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		offset int
		kind   string
		want   bool
	}{
		{"single", "name = 'alice", len("name = 'alice"), "sqlite", true},
		{"single closed", "name = 'alice'", len("name = 'alice'"), "sqlite", false},
		{"after close", "name = 'alice' AND", len("name = 'alice' AND"), "sqlite", false},
		{"double ident", `SELECT "na`, len(`SELECT "na`), "sqlite", true},
		{"backtick", "SELECT `na", len("SELECT `na"), "mysql", true},
		{"comment quote", "SELECT 1 -- 'x", len("SELECT 1 -- 'x"), "sqlite", false},
		{"dash in string", "SELECT '-- x", len("SELECT '-- x"), "sqlite", true},
	}
	for _, tc := range cases {
		if got := sqlInString(tc.text, tc.offset, tc.kind); got != tc.want {
			t.Errorf("%s: sqlInString(%q, %d, %s) = %v, want %v", tc.name, tc.text, tc.offset, tc.kind, got, tc.want)
		}
	}
}

// 后台列加载完成时，如果用户已经移走光标、并没有在补全，不能凭空弹出补全浮窗。
// （长查询结束 → 结果区判定可编辑 → 顺手加载列 → 加载完成重弹，就是这个路径。）
func TestColumnLoadDoesNotPopCompletionsWithoutRequest(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	if _, err := a.testSession(t).RunStatement(t.Context(),
		`CREATE TABLE zz_phantom_tbl (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	a.session.Catalog.invalidate(prof.ID)
	rec, err := a.consoleMgr().Create(prof.ID, "浮窗")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Click("编辑器")
	tt.Frame()
	a.setActiveText("select * from ")
	n := len("select * from ")
	a.code.SetSelection(n, n)
	// 结果区判定可编辑时会这样加载列；headless 下同步完成并回投「重弹」。
	a.ensureColumns(prof.ID, "zz_phantom_tbl")
	for range 3 {
		tt.Frame()
	}
	if tt.HasText("Completions") {
		t.Fatalf("没有补全请求时不该弹补全浮窗: %v", tt.Texts())
	}
}

func TestSQLInCommentAtScopesToStatement(t *testing.T) {
	prefix := strings.Repeat("SELECT 1;\n", 20000)
	text := prefix + "SELECT 1 -- tail"
	if !sqlInCommentAt(text, len(text), "sqlite") {
		t.Fatal("comment at end of long script")
	}
	text2 := text + "\nSELECT 2"
	if sqlInCommentAt(text2, len(text2), "sqlite") {
		t.Fatal("code after comment must not be treated as comment")
	}
	// 前一条语句的字符串/注释不能影响后一条语句的注释判断。
	text3 := "SELECT '-- x'; SELECT 1 -- tail"
	if !sqlInCommentAt(text3, len(text3), "sqlite") {
		t.Fatal("second statement comment")
	}
	if sqlInCommentAt("SELECT '-- x'; SELECT 1", len("SELECT '-- x'; SELECT 1"), "sqlite") {
		t.Fatal("string in previous statement must not leak")
	}
}
