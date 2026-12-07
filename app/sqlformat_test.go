package app

import (
	"strings"
	"testing"

	"db-g/sql"
)

func TestFormatSQLBasic(t *testing.T) {
	got := FormatSQL("", "select a,b from t where x=1 and y='z' order by a desc")
	want := "SELECT a,\n       b\nFROM t\nWHERE x = 1 AND y = 'z'\nORDER BY a DESC"
	if got != want {
		t.Fatalf("format:\n%q\nwant\n%q", got, want)
	}
}

func TestFormatSQLIdempotent(t *testing.T) {
	inputs := []string{
		"select 1",
		"select a,b from t where x=1",
		"insert into t (a) values (1)",
		"select * from a join b on a.id=b.id where a.x in (select y from c)",
		`CREATE TABLE "category" ("id" integer PRIMARY KEY autoincrement,"created_at" datetime,"name" varchar(255),"type_id" integer )`,
		"create table if not exists t (a integer, b text not null default 'x,y', primary key (a, b))",
		"CREATE TABLE t AS SELECT (a+b) FROM x",
	}
	for _, in := range inputs {
		once := FormatSQL("", in)
		twice := FormatSQL("", once)
		if once != twice {
			t.Fatalf("not idempotent for %q:\n%q\n%q", in, once, twice)
		}
	}
}

func TestFormatSQLKeepsStringsAndComments(t *testing.T) {
	in := "select 'select from where', \"FROM\" -- select x\nfrom t /* from y */ where a = 1"
	got := FormatSQL("", in)
	if !strings.Contains(got, "'select from where'") || !strings.Contains(got, `"FROM"`) {
		t.Fatalf("string literals changed: %q", got)
	}
	if !strings.Contains(got, "-- select x") || !strings.Contains(got, "/* from y */") {
		t.Fatalf("comments changed: %q", got)
	}
}

func TestFormatSQLUnbalancedReturnsOriginal(t *testing.T) {
	for _, in := range []string{"select (1", "select 'x", "select 1 /* not closed"} {
		got := FormatSQL("", in)
		if got != in {
			t.Fatalf("%q must stay as is, got %q", in, got)
		}
	}
}

// 关键字表补齐标准 SQL 词后，PARTITION BY 不再出现「partition BY」。
func TestFormatSQLWindowKeywords(t *testing.T) {
	got := FormatSQL("", "select count(*) over (partition by a order by b) from t")
	want := "SELECT count(*) OVER (PARTITION BY a ORDER BY b)\nFROM t"
	if got != want {
		t.Fatalf("format:\n%q\nwant\n%q", got, want)
	}
}

// 数字字面量整体保留，不会被拆成数字+词再插入空格。
func TestFormatSQLNumericLiterals(t *testing.T) {
	got := FormatSQL("", "select 1e3,0x1f,0b1010,1_000,1.5e-3 from t")
	want := "SELECT 1e3,\n       0x1f,\n       0b1010,\n       1_000,\n       1.5e-3\nFROM t"
	if got != want {
		t.Fatalf("format:\n%q\nwant\n%q", got, want)
	}
}

// sqlite 的建表 DDL 常常是一整行、逗号后不带空格：列定义要断行并缩进。
func TestFormatSQLCreateTableColumns(t *testing.T) {
	in := `CREATE TABLE "category" ("id" integer PRIMARY KEY autoincrement,"created_at" datetime,"name" varchar(255),"type_id" integer )`
	want := `CREATE TABLE "category" (
  "id" integer PRIMARY KEY autoincrement,
  "created_at" datetime,
  "name" varchar(255),
  "type_id" integer
)`
	if got := FormatSQL("", in); got != want {
		t.Fatalf("format:\n%s\nwant:\n%s", got, want)
	}
	// 表约束也当一行处理
	got := FormatSQL("", "create table t (a integer, b text, primary key (a, b))")
	want = "CREATE TABLE t (\n  a integer,\n  b text,\n  PRIMARY KEY (a, b)\n)"
	if got != want {
		t.Fatalf("constraint:\n%s\nwant:\n%s", got, want)
	}
}

// CTAS 与查询里的括号不能被当成列定义拆开。
func TestFormatSQLCreateTableAsSelect(t *testing.T) {
	got := FormatSQL("", "CREATE TABLE t AS SELECT (a+b) FROM x")
	if want := "CREATE TABLE t AS\nSELECT (a+b)\nFROM x"; got != want {
		t.Fatalf("ctas:\n%s\nwant:\n%s", got, want)
	}
	if got := FormatSQL("", "select * from t where a in (1,2,3)"); !strings.Contains(got, "IN (1, 2, 3)") {
		t.Fatalf("inline parens should stay: %q", got)
	}
}

// 方言字面量：heredoc / 反斜杠字符串 / # 注释 / // 注释 / 嵌套块注释都逐字节保留。
func TestFormatSQLDialectLiterals(t *testing.T) {
	cases := []struct {
		kind, in, want string
	}{
		{
			"postgres",
			"create function f() returns int as $$ select 1 from t where x='a' $$ language sql",
			"CREATE function f() returns int AS $$ select 1 from t where x='a' $$ language sql",
		},
		{
			"mysql",
			"select 'it\\'s; ok' from t",
			"SELECT 'it\\'s; ok'\nFROM t",
		},
		{
			"mysql",
			"select 1 # comment from x",
			"SELECT 1 # comment from x",
		},
		{
			"clickhouse",
			"select 1 // comment from x",
			"SELECT 1 // comment from x",
		},
		{
			"clickhouse",
			"select 1 #! note from x",
			"SELECT 1 #! note from x",
		},
		{
			"clickhouse",
			"select 1 /* a /* b */ c */ from t",
			"SELECT 1 /* a /* b */ c */\nFROM t",
		},
	}
	for _, c := range cases {
		if got := FormatSQL(c.kind, c.in); got != c.want {
			t.Fatalf("%s %q:\n%q\nwant\n%q", c.kind, c.in, got, c.want)
		}
	}
}

// 未闭合的方言字面量整体返回原文，不做部分格式化。
func TestFormatSQLDialectUnclosedReturnsOriginal(t *testing.T) {
	cases := []struct{ kind, in string }{
		{"postgres", "select $tag$ select 1"},
		{"postgres", "select 1 /* x"},
		{"clickhouse", "select 1 /* a /* b */"},
		{"mysql", "select 'it\\'s"},
	}
	for _, c := range cases {
		if got := FormatSQL(c.kind, c.in); got != c.in {
			t.Fatalf("%s %q must stay as is, got %q", c.kind, c.in, got)
		}
	}
}

// 契约：非空白 token 流等价（词只允许大小写变化），字面量/注释/数字/标点逐字节不变。
func TestFormatSQLTokenContract(t *testing.T) {
	corpus := []struct{ kind, text string }{
		{"", "select a,b from t where x=1 and y='z' order by a desc"},
		{"", "insert into t (a) values (1)"},
		{"", "select * from a join b on a.id=b.id where a.x in (select y from c)"},
		{"", `CREATE TABLE "category" ("id" integer PRIMARY KEY autoincrement,"created_at" datetime)`},
		{"", "create table if not exists t (a integer, b text not null default 'x,y', primary key (a, b))"},
		{"", "CREATE TABLE t AS SELECT (a+b) FROM x"},
		{"", "select 'select from where', \"FROM\" -- select x\nfrom t /* from y */ where a = 1"},
		{"", "select 1e3,0x1f,0b1010,1_000,1.5e-3 from t"},
		{"", "select count(*) over (partition by a order by b) from t"},
		{"mysql", "select 'it\\'s; ok', \"a\\\"b\" from t # tail"},
		{"postgres", "create function f() returns int as $$ select 1; from t $$ language sql"},
		{"postgres", "select $a$ x $a$, $$ y; $$ from t"},
		{"clickhouse", "select 1 #! note\nfrom t // tail\n/* a /* b */ c */"},
		{"sqlite", "select [a b], `x``y`, 'z''w' from t"},
	}
	for _, c := range corpus {
		in, ok := sql.LexComplete(c.kind, c.text)
		if !ok {
			t.Fatalf("%s: setup corpus must be complete: %q", c.kind, c.text)
		}
		out := FormatSQL(c.kind, c.text)
		if out == c.text {
			continue // 原样返回也算满足契约
		}
		got, ok := sql.LexComplete(c.kind, out)
		if !ok {
			t.Fatalf("%s: formatted output is incomplete:\n%s", c.kind, out)
		}
		inCode := withoutSpace(in)
		outCode := withoutSpace(got)
		if len(inCode) != len(outCode) {
			t.Fatalf("%s: token count changed for %q:\n%d -> %d\n%s", c.kind, c.text, len(inCode), len(outCode), out)
		}
		for i := range inCode {
			a, b := inCode[i], outCode[i]
			if a.Kind != b.Kind {
				t.Fatalf("%s: token %d kind %v -> %v (%q -> %q)", c.kind, i, a.Kind, b.Kind, a.Text, b.Text)
			}
			switch a.Kind {
			case sql.LexWord:
				if !strings.EqualFold(a.Text, b.Text) {
					t.Fatalf("%s: word changed %q -> %q", c.kind, a.Text, b.Text)
				}
			default:
				if a.Text != b.Text {
					t.Fatalf("%s: token %d changed %q -> %q", c.kind, i, a.Text, b.Text)
				}
			}
		}
		if again := FormatSQL(c.kind, out); again != out {
			t.Fatalf("%s: not idempotent:\n%q\n%q", c.kind, out, again)
		}
	}
}

func withoutSpace(toks []sql.LexToken) []sql.LexToken {
	out := make([]sql.LexToken, 0, len(toks))
	for _, tok := range toks {
		if tok.Kind != sql.LexSpace {
			out = append(out, tok)
		}
	}
	return out
}

// 结构层：JOIN 修饰符整组输出，ON 只在 JOIN 后断行。
func TestFormatSQLJoinGroups(t *testing.T) {
	cases := []struct{ in, want string }{
		{
			"select * from a left outer join b on a.id=b.id where a.x=1",
			"SELECT *\nFROM a\n  LEFT OUTER JOIN b ON a.id = b.id\nWHERE a.x = 1",
		},
		{
			"select * from a natural join b",
			"SELECT *\nFROM a\n  NATURAL JOIN b",
		},
		{
			"select * from a cross join b join c on c.id=a.id",
			"SELECT *\nFROM a\n  CROSS JOIN b\n  JOIN c ON c.id = a.id",
		},
		{
			// 函数名 LEFT 不能被当成 JOIN 修饰符（只做关键字大写）。
			"select left(name,3) from t",
			"SELECT LEFT(name, 3)\nFROM t",
		},
		{
			// 修饰符之间原有换行被吸收成一行。
			"select * from a LEFT\nOUTER\nJOIN b on a.id=b.id",
			"SELECT *\nFROM a\n  LEFT OUTER JOIN b ON a.id = b.id",
		},
	}
	for _, c := range cases {
		if got := FormatSQL("", c.in); got != c.want {
			t.Fatalf("%q:\n%q\nwant\n%q", c.in, got, c.want)
		}
	}
}

// 结构层：语句头决定断行，DDL / 授权 / 元命令不再按查询子句拆行。
func TestFormatSQLStatementHeads(t *testing.T) {
	cases := []struct{ in, want string }{
		{"delete from t where id=1", "DELETE FROM t\nWHERE id = 1"},
		{"select 1 ;", "SELECT 1;"},
		{"select 1; delete from t;", "SELECT 1;\nDELETE FROM t;"},
		{"grant select on t to u", "GRANT SELECT ON t to u"},
		{"show create table t", "SHOW CREATE TABLE t"},
		{"create index i on t(a)", "CREATE INDEX i ON t(a)"},
		{"explain select * from t where x=1", "EXPLAIN\nSELECT *\nFROM t\nWHERE x = 1"},
		{"insert into t(a) select x from s where x=1", "INSERT INTO t(a)\nSELECT x\nFROM s\nWHERE x = 1"},
		{"update t set a=1 from b join c on b.id=c.id where c.x=1", "UPDATE t\nSET a = 1\nFROM b\n  JOIN c ON b.id = c.id\nWHERE c.x = 1"},
	}
	for _, c := range cases {
		if got := FormatSQL("", c.in); got != c.want {
			t.Fatalf("%q:\n%q\nwant\n%q", c.in, got, c.want)
		}
	}
}

// 结构层：ON CONFLICT / ON DUPLICATE KEY UPDATE 保持一段，不在 DO / UPDATE 处拆行。
func TestFormatSQLOnConflict(t *testing.T) {
	cases := []struct{ kind, in, want string }{
		{
			"",
			"insert into t(a) values (1) on conflict (a) do update set b=2",
			"INSERT INTO t(a)\nVALUES (1)\nON CONFLICT (a) DO UPDATE SET b = 2",
		},
		{
			"",
			"insert into t(a) values (1) on conflict (a) where a>1 do nothing",
			"INSERT INTO t(a)\nVALUES (1)\nON CONFLICT (a) WHERE a > 1 DO NOTHING",
		},
		{
			"mysql",
			"insert into t(a) values (1) on duplicate key update b=2",
			"INSERT INTO t(a)\nVALUES (1)\nON DUPLICATE KEY UPDATE b = 2",
		},
	}
	for _, c := range cases {
		if got := FormatSQL(c.kind, c.in); got != c.want {
			t.Fatalf("%q:\n%q\nwant\n%q", c.in, got, c.want)
		}
	}
}

// 结构层的新语料也要满足词法契约（token 流等价 + 幂等）。
func TestFormatSQLStructureContract(t *testing.T) {
	corpus := []struct{ kind, text string }{
		{"", "select * from a left outer join b on a.id=b.id where a.x=1"},
		{"", "select * from a natural join b"},
		{"", "select * from a cross join b join c on c.id=a.id"},
		{"", "select left(name,3), right(name,1) from t"},
		{"", "grant select on t to u"},
		{"", "show create table t"},
		{"", "create index i on t(a)"},
		{"", "explain analyze select * from t where x=1"},
		{"", "insert into t(a) select x from s where x=1"},
		{"", "insert into t(a) values (1) on conflict (a) do update set b=2"},
		{"", "insert into t(a) values (1) on conflict (a) where a>1 do nothing"},
		{"mysql", "insert into t(a) values (1) on duplicate key update b=2"},
		{"", "update t set a=1 from b join c on b.id=c.id where c.x=1"},
		{"", "delete from t where id in (1,2) and x is not null"},
		{"", "create table t (a integer, primary key (a))"},
		{"", "create table t as select a from s"},
		{"", "select 1; delete from t"},
		{"", "select * from (select a from b where b.x>1) d where d.a=1"},
		{"", "with x as (select 1), y as (select 2) select * from x, y"},
		{"", "select * from t where a in (select b from s where s.x=1)"},
		{"", "select * from t where a in (1,2,3)"},
		{"", "select x::int, y->'k', z->>'k', a||b, c @> d from t"},
		{"", "select * from t where a=1 and b>=2 and c<>3 and d!=4 and e<=5 and f>6"},
		{"", "select coalesce(a,b,c), count(*) from t where a in (1,2)"},
		{"", "select * from (select * from (select 1) a) b"},
		{"", "select * from t where exists (select 1 from s)"},
	}
	for _, c := range corpus {
		in, ok := sql.LexComplete(c.kind, c.text)
		if !ok {
			t.Fatalf("%s: setup corpus must be complete: %q", c.kind, c.text)
		}
		out := FormatSQL(c.kind, c.text)
		if out == c.text {
			continue
		}
		got, ok := sql.LexComplete(c.kind, out)
		if !ok {
			t.Fatalf("%s: formatted output is incomplete:\n%s", c.kind, out)
		}
		inCode, outCode := withoutSpace(in), withoutSpace(got)
		if len(inCode) != len(outCode) {
			t.Fatalf("%s: token count changed for %q:\n%d -> %d\n%s", c.kind, c.text, len(inCode), len(outCode), out)
		}
		for i := range inCode {
			a, b := inCode[i], outCode[i]
			if a.Kind != b.Kind {
				t.Fatalf("%s: token %d kind %v -> %v (%q -> %q)", c.kind, i, a.Kind, b.Kind, a.Text, b.Text)
			}
			if a.Kind == sql.LexWord {
				if !strings.EqualFold(a.Text, b.Text) {
					t.Fatalf("%s: word changed %q -> %q", c.kind, a.Text, b.Text)
				}
				continue
			}
			if a.Text != b.Text {
				t.Fatalf("%s: token %d changed %q -> %q", c.kind, i, a.Text, b.Text)
			}
		}
		if again := FormatSQL(c.kind, out); again != out {
			t.Fatalf("%s: not idempotent:\n%q\n%q", c.kind, out, again)
		}
	}
}

// 排版层：子查询 / CTE 缩进，内联括号保持单行。
func TestFormatSQLIndentation(t *testing.T) {
	cases := []struct{ in, want string }{
		{
			"select * from (select a from b where b.x>1) d where d.a=1",
			"SELECT *\nFROM (\n  SELECT a\n  FROM b\n  WHERE b.x > 1\n) d\nWHERE d.a = 1",
		},
		{
			"with x as (select 1), y as (select 2) select * from x, y",
			"WITH x AS (\n  SELECT 1\n), y AS (\n  SELECT 2\n)\nSELECT *\nFROM x, y",
		},
		{
			"select * from t where a in (1,2,3)",
			"SELECT *\nFROM t\nWHERE a IN (1, 2, 3)",
		},
		{
			// 嵌套子查询缩进累积
			"select * from (select * from (select 1) a) b",
			"SELECT *\nFROM (\n  SELECT *\n  FROM (\n    SELECT 1\n  ) a\n) b",
		},
		{
			"select * from t where exists (select 1 from s)",
			"SELECT *\nFROM t\nWHERE EXISTS (\n  SELECT 1\n  FROM s\n)",
		},
	}
	for _, c := range cases {
		if got := FormatSQL("", c.in); got != c.want {
			t.Fatalf("%q:\n%q\nwant\n%q", c.in, got, c.want)
		}
	}
}

// 排版层：比较运算符补空格，复合运算符原样，逗号规范化。
func TestFormatSQLOperatorSpacing(t *testing.T) {
	cases := []struct{ in, want string }{
		{
			"select * from t where a=1 and b>=2 and c<>3 and d!=4 and e<=5 and f>6",
			"SELECT *\nFROM t\nWHERE a = 1 AND b >= 2 AND c <> 3 AND d != 4 AND e <= 5 AND f > 6",
		},
		{
			"select x::int,y->'k',z->>'k',a||b,c @> d from t",
			"SELECT x::int,\n       y->'k',\n       z->>'k',\n       a||b,\n       c @> d\nFROM t",
		},
		{
			"select a,b , c from t",
			"SELECT a,\n       b,\n       c\nFROM t",
		},
		{
			// 函数实参与 IN 列表里的逗号
			"select coalesce(a,b,c), count(*) from t where a in (1,2)",
			"SELECT coalesce(a, b, c),\n       count(*)\nFROM t\nWHERE a IN (1, 2)",
		},
	}
	for _, c := range cases {
		if got := FormatSQL("", c.in); got != c.want {
			t.Fatalf("%q:\n%q\nwant\n%q", c.in, got, c.want)
		}
	}
}

// 光标映射：格式化后源偏移落在对应 token 的输出位置上。
func TestFormatSQLMapped(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		offs   []int
		wantOf func(out string) []int
	}{
		{
			name:   "caret in keyword that gets uppercased",
			in:     "select a from t where x=1",
			offs:   []int{0, 7},
			wantOf: func(string) []int { return []int{0, 7} },
		},
		{
			name: "caret on from before clause break",
			in:   "select a from t",
			offs: []int{9},
			wantOf: func(out string) []int {
				return []int{strings.Index(out, "FROM")}
			},
		},
		{
			name: "caret inside identifier after reindent",
			in:   "select * from (select abc from t) d",
			offs: []int{22},
			wantOf: func(out string) []int {
				return []int{strings.Index(out, "abc")}
			},
		},
		{
			name: "caret at very start (leading space)",
			in:   "   select 1",
			offs: []int{0},
			wantOf: func(out string) []int {
				return []int{strings.Index(out, "SELECT")}
			},
		},
		{
			name:   "caret at end",
			in:     "select 1   ",
			offs:   []int{11},
			wantOf: func(out string) []int { return []int{len(out)} },
		},
		{
			name: "selection boundaries cover a column",
			in:   "select a,b from t",
			offs: []int{7, 10},
			wantOf: func(out string) []int {
				i := strings.Index(out, "a,")
				j := strings.Index(out, "b\n")
				return []int{i, j + 1}
			},
		},
	}
	for _, c := range cases {
		out, mapped := FormatSQLMapped("", c.in, c.offs...)
		want := c.wantOf(out)
		if len(mapped) != len(want) {
			t.Fatalf("%s: mapped = %v want %v (out %q)", c.name, mapped, want, out)
		}
		for i := range want {
			if mapped[i] != want[i] {
				t.Fatalf("%s: mapped = %v want %v (out %q)", c.name, mapped, want, out)
			}
		}
	}
}

// 兜底返回原文（结构可疑）时不提供映射。
func TestFormatSQLMappedFallback(t *testing.T) {
	out, mapped := FormatSQLMapped("", "select (1", 8)
	if out != "select (1" || mapped != nil {
		t.Fatalf("out=%q mapped=%v", out, mapped)
	}
}

// 无映射请求时与 FormatSQL 完全一致，不做额外词法扫描。
func TestFormatSQLMappedNoOffsets(t *testing.T) {
	in := "select a,b from t"
	if out, mapped := FormatSQLMapped("", in); out != FormatSQL("", in) || mapped != nil {
		t.Fatalf("out=%q mapped=%v", out, mapped)
	}
}

// 映射在排版中逐 token 完成，不会跨 token 漂移：每个源偏移都落在其 token 内。
func TestFormatSQLMappedStaysInsideToken(t *testing.T) {
	in := "with x as (select a from b where b.k=1) select * from x where x.a>2"
	out, _ := FormatSQLMapped("", in)
	inToks, _ := sql.LexComplete("", in)
	outToks, _ := sql.LexComplete("", out)
	inToks, outToks = withoutSpace(inToks), withoutSpace(outToks)
	if len(inToks) != len(outToks) {
		t.Fatalf("token count %d vs %d", len(inToks), len(outToks))
	}
	for i := range inToks {
		for off := inToks[i].Start; off < inToks[i].End; off++ {
			_, mapped := FormatSQLMapped("", in, off)
			if mapped[0] < outToks[i].Start || mapped[0] >= outToks[i].End {
				t.Fatalf("token %d %q off %d -> %d not inside %q",
					i, inToks[i].Text, off, mapped[0], outToks[i].Text)
			}
		}
	}
}

// 对齐列：每列一行，AS 按最长表达式对齐；嵌套 JOIN 括号按层级缩进。
func TestFormatSQLAlignSelectAliasesAndJoinIndent(t *testing.T) {
	in := "SELECT `cr`.`msg_id` AS `msg_id`, `cr`.`question` AS `question`, `cr`.`answer` AS `answer`, coalesce(`u`.`name`, '') AS `name`, cast(round(`crs`.`score`, 1) AS decimal(10, 1)) AS `score`\n" +
		"FROM ((((`chat_record` `cr` LEFT JOIN `user_info` `u` ON(((`u`.`user_id` = `cr`.`uid`) AND (`u`.`deleted` = 0)))) " +
		"LEFT JOIN `sdc_uaa_employee` `e` ON(((`e`.`user_id` = `cr`.`uid`) AND (`e`.`deleted` = 0)))) " +
		"LEFT JOIN `chat_record_score` `crs` ON((`cr`.`id` = `crs`.`record_id`))) " +
		"LEFT JOIN `user_phone_tag` `pt` ON((`cr`.`phone` = `pt`.`phone`)))\n" +
		"WHERE (`cr`.`category` IN ('ai_qa', 'clinical_react'));"
	want := "SELECT `cr`.`msg_id`                                   AS `msg_id`,\n" +
		"       `cr`.`question`                                 AS `question`,\n" +
		"       `cr`.`answer`                                   AS `answer`,\n" +
		"       coalesce(`u`.`name`, '')                        AS `name`,\n" +
		"       cast(round(`crs`.`score`, 1) AS decimal(10, 1)) AS `score`\n" +
		"FROM ((((`chat_record` `cr`\n" +
		"          LEFT JOIN `user_info` `u` ON (((`u`.`user_id` = `cr`.`uid`) AND (`u`.`deleted` = 0))))\n" +
		"        LEFT JOIN `sdc_uaa_employee` `e` ON (((`e`.`user_id` = `cr`.`uid`) AND (`e`.`deleted` = 0))))\n" +
		"      LEFT JOIN `chat_record_score` `crs` ON ((`cr`.`id` = `crs`.`record_id`)))\n" +
		"    LEFT JOIN `user_phone_tag` `pt` ON ((`cr`.`phone` = `pt`.`phone`)))\n" +
		"WHERE (`cr`.`category` IN ('ai_qa', 'clinical_react'));"
	got := FormatSQL("mysql", in)
	if got != want {
		t.Fatalf("format:\n%s\nwant:\n%s", got, want)
	}
	if again := FormatSQL("mysql", got); again != got {
		t.Fatalf("not idempotent:\n%s\n%s", got, again)
	}
}

// 对齐插入的空格要计入光标映射。
func TestFormatSQLMappedShiftsForAlignment(t *testing.T) {
	in := "select a as x, long_name as y from t"
	out, mapped := FormatSQLMapped("", in, strings.Index(in, "y"))
	asY := strings.Index(out, "AS y")
	want := asY + len("AS ") // 光标在 y 上，映射到 AS 后的 y
	if mapped[0] != want {
		t.Fatalf("mapped = %v want %d out:\n%s", mapped, want, out)
	}
}

// 列间注释后的源换行仍对齐到列起点，不把下一列顶到行首。
func TestFormatSQLSelectCommentIndent(t *testing.T) {
	got := FormatSQL("", "select a, -- note\n b, c from t")
	want := "SELECT a,\n       -- note\n       b,\n       c\nFROM t"
	if got != want {
		t.Fatalf("format:\n%q\nwant\n%q", got, want)
	}
}
