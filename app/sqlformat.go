package app

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf8"

	"db-g/sql"
)

// formatKeywords 会被大写的关键字（只影响大小写，不改变语义）。
// 单一超集、不随方言变化：同一段 SQL 在任何连接上格式化结果一致。
var formatKeywords = func() map[string]bool {
	words := `select from where group by order having limit offset insert into values update set
	delete join left right inner outer full cross on using union all as and or not null is in exists
	between like case when then else end create table view index drop alter add column primary key
	foreign references default unique check constraint begin commit rollback with recursive distinct
	asc desc returning if replace temporary temp database grant revoke cascade do nothing
	natural explain analyze pragma vacuum
	partition over rows range preceding following unbounded current row nulls filter lateral window
	materialized fetch next only ilike qualify for
	show use call merge describe conflict duplicate straight_join truncate rename`
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[strings.ToUpper(w)] = true
	}
	return m
}()

// joinMod 是缓冲中的 JOIN 修饰符：词与它在原文里的字节区间。
type joinMod struct {
	word       string
	start, end int
}

// joinModifiers 是 JOIN 的前缀词：它们不单独断行，只和后面的 JOIN 一起输出。
var joinModifiers = map[string]bool{
	"LEFT": true, "RIGHT": true, "FULL": true, "INNER": true,
	"OUTER": true, "CROSS": true, "NATURAL": true,
}

// 各语句类型在顶层断行的子句词。断行规则由语句头决定，不再用一张全局表。
var (
	queryClauses = map[string]bool{
		"SELECT": true, "FROM": true, "WHERE": true, "GROUP": true, "ORDER": true,
		"HAVING": true, "LIMIT": true, "OFFSET": true, "UNION": true, "EXCEPT": true,
		"INTERSECT": true, "RETURNING": true, "WINDOW": true, "QUALIFY": true, "FOR": true,
	}
	insertClauses = map[string]bool{
		"INSERT": true, "VALUES": true, "SELECT": true, "WITH": true,
		"RETURNING": true, "ON": true,
	}
	updateClauses = map[string]bool{
		"UPDATE": true, "SET": true, "FROM": true, "WHERE": true, "RETURNING": true,
	}
	deleteClauses = map[string]bool{
		"DELETE": true, "WHERE": true, "RETURNING": true, "USING": true,
	}
)

// compareOps 是统一补空格的比较运算符；复合运算符（::、->、|| 等）不在此列，原样保留。
var compareOps = map[string]bool{
	"=": true, "<>": true, "!=": true, "<=": true, ">=": true, "<": true, ">": true, "<=>": true,
}

// isOpChar 报告字节是否属于操作符字符（用于把相邻操作符合并成一个运算串）。
func isOpChar(b byte) bool {
	switch b {
	case '=', '<', '>', '!', '~', '@', '#', '?', '|', '&', '^', '+', '-', '*', '/', '%', ':':
		return true
	}
	return false
}

// FormatSQL 做保守格式化：只改空白与关键字大小写，字符串/注释/数字原样保留。
// kind 决定词法方言（heredoc、反斜杠转义、# 注释等），空串按通用 SQL。
// 结构看不懂（引号/注释未闭合、括号不平衡）时返回原文。
func FormatSQL(kind, text string) string {
	out, _ := formatCore(kind, text)
	return out
}

// formatCore 是格式化实现：返回结果与是否成功（false = 结构可疑，结果即原文）。
func formatCore(kind, text string) (string, bool) {
	f := &sqlFormatter{
		frames:      []fmtFrame{{kind: frameRoot}},
		atLineStart: true,
		stmtStart:   true,
	}
	complete := sql.Scan(kind, text, f.token)
	// 结尾还悬着未输出的操作符 / JOIN 修饰符时补上。
	f.flushOps()
	f.flushJoinPrefix(true)
	f.finishSelectBlock(&f.frames[0])
	if !complete || f.bad || len(f.frames) != 1 {
		return text, false
	}
	return f.output(), true
}

// FormatSpot 是一个要映射的源字节偏移。Prev 控制「正好落在两个 token 之间」时
// 贴向前一个 token（选区右端）还是后一个 token（光标）；token 内部的偏移不受影响。
type FormatSpot struct {
	Off  int
	Prev bool
}

// CaretSpot / SelectionEndSpot 是两个常见用法：光标贴向后一个词，选区右端贴向前一个词。
func CaretSpot(off int) FormatSpot        { return FormatSpot{Off: off} }
func SelectionEndSpot(off int) FormatSpot { return FormatSpot{Off: off, Prev: true} }

// FormatSQLMapped 与 FormatSQL 相同，额外把 srcs 里的源字节偏移映射到结果里。
// 映射在排版过程中同步完成：落在 token 内的偏移按字节随该 token 走，
// 落在空白里（含 token 之间的边界）的偏移贴前一个 token 的输出末尾，
// 尾部空白给结果末尾。兜底返回原文时 mapped 为 nil。
func FormatSQLMapped(kind, text string, srcs ...int) (string, []int) {
	f := &sqlFormatter{
		frames:      []fmtFrame{{kind: frameRoot}},
		atLineStart: true,
		stmtStart:   true,
	}
	if len(srcs) > 0 {
		f.targets = make([]mapTarget, len(srcs))
		for i, src := range srcs {
			f.targets[i].src = clampOffset(src, len(text))
		}
	}
	complete := sql.Scan(kind, text, f.token)
	// 结尾还悬着未输出的操作符 / JOIN 修饰符时补上。
	f.flushOps()
	f.flushJoinPrefix(true)
	f.finishSelectBlock(&f.frames[0])
	if !complete || f.bad || len(f.frames) != 1 {
		return text, nil
	}
	out := f.output()
	if len(f.targets) == 0 {
		return out, nil
	}
	mapped := make([]int, len(f.targets))
	for i := range f.targets {
		if !f.targets[i].done {
			f.targets[i].out = len(out)
		}
		mapped[i] = f.targets[i].out + f.shiftAt(f.targets[i].out)
		if mapped[i] > len(out) {
			mapped[i] = len(out)
		}
	}
	return out, mapped
}

// output 把对齐插入的空格应用后返回最终文本。
func (f *sqlFormatter) output() string {
	return strings.TrimSpace(string(applyInsertions(f.b, f.inserts)))
}

// shiftAt 返回输出位置 pos 之前（含该位置）插入的空格总数。
func (f *sqlFormatter) shiftAt(pos int) int {
	shift := 0
	for _, ins := range f.inserts {
		if ins.at <= pos {
			shift += ins.n
		}
	}
	return shift
}

// applyInsertions 按位置从小到大把空格插入缓冲。
func applyInsertions(b []byte, ins []insertion) []byte {
	if len(ins) == 0 {
		return b
	}
	ins = append([]insertion(nil), ins...)
	sort.Slice(ins, func(i, j int) bool { return ins[i].at < ins[j].at })
	out := make([]byte, 0, len(b))
	prev := 0
	for _, it := range ins {
		if it.at < prev || it.at > len(b) || it.n <= 0 {
			continue
		}
		out = append(out, b[prev:it.at]...)
		for range it.n {
			out = append(out, ' ')
		}
		prev = it.at
	}
	out = append(out, b[prev:]...)
	return out
}

// mapTarget 是一个待映射的源偏移及其结果。
type mapTarget struct {
	src, out int
	done     bool
}

func clampOffset(off, n int) int {
	if off < 0 {
		return 0
	}
	if off > n {
		return n
	}
	return off
}

// resolveBefore 把落在 srcStart 之前的未决偏移贴到前一个 token 的输出末尾。
func (f *sqlFormatter) resolveBefore(srcStart, prevEnd int) {
	for i := range f.targets {
		t := &f.targets[i]
		if !t.done && t.src < srcStart {
			t.out, t.done = prevEnd, true
		}
	}
}

// resolveRange 把落在 [srcStart,srcEnd) 里的偏移按字节映射到输出区间。
func (f *sqlFormatter) resolveRange(srcStart, srcEnd, outStart int) {
	if srcEnd <= srcStart {
		return
	}
	for i := range f.targets {
		t := &f.targets[i]
		if t.done || t.src < srcStart || t.src >= srcEnd {
			continue
		}
		t.out, t.done = outStart+t.src-srcStart, true
	}
}

// colListIndent 是嵌套层的缩进（两个空格）。
const colListIndent = 2

type frameKind uint8

const (
	frameRoot frameKind = iota
	frameSubquery
	frameInline
	frameColumnList
)

// fmtFrame 是括号栈里的一层：根语句、子查询、内联括号（函数实参/IN 列表等）或列定义。
type fmtFrame struct {
	kind         frameKind
	pending      bool   // inline 帧尚未见到首词，可能是子查询
	indent       int    // 本帧子句断行时的行首缩进
	head         string // root/subquery 的语句头
	createTable  bool   // CREATE 语句里已见过 TABLE
	ctas         bool   // CREATE 语句里已见过顶层 AS
	inFrom       bool   // 在 FROM/JOIN 列表里
	broke        bool   // 本帧内部断过行（子查询关闭时另起一行）
	expectSource bool   // FROM 列表里下一个 token 应是表/join 源
	joinIndent   int    // JOIN 断行时的缩进；0 = 不按 JOIN 断行
	// SELECT 列表状态：每列一行，AS 按列对齐。
	inSelect     bool
	selectIndent int // 第二列起的行首列；-1 = 尚未确定
	itemStart    int // 当前列在输出缓冲里的起点；-1 = 未开始
	itemAs       int // 当前列顶层 AS 前的输出位置；-1 = 无
	itemAsCol    int // 当前列顶层 AS 的列号
	items        []selectItem
	selectMulti  bool // 本 SELECT 列表含多行项，整块不对齐
}

// selectItem 是一个待对齐的 SELECT 列。
type selectItem struct {
	asOut int // 顶层 AS 前的输出位置；-1 = 该列没有 AS
	asCol int
}

// insertion 是对齐阶段要在输出缓冲指定位置插入的空格。
type insertion struct {
	at int
	n  int
}

// sqlFormatter 是 token 驱动的保守排版状态机：只插入/删除空白、调整关键字大小写。
type sqlFormatter struct {
	b            []byte
	frames       []fmtFrame
	lineIndent   int       // 行首缩进空格数
	atLineStart  bool      // 当前在行首（下一段内容要补缩进）
	pendingSpace bool      // 下一个 token 前要补一个空格
	ourBreak     bool      // 上一件事就是本函数断的行（用来吸掉输入里的重复换行）
	bad          bool      // 结构可疑（右括号多于左括号）
	stmtStart    bool      // 下个词是一条新语句的首词（; 之后）
	opBuf        []byte    // 相邻操作符缓冲
	opStart      int       // opBuf 在原文里的起点
	lastEnd      int       // 最近一个已输出 token 的输出末尾
	tokSrc       [2]int    // 当前 token 的源区间
	joinPrefix   []joinMod // 待输出的 JOIN 修饰符（带源区间）
	targets      []mapTarget
	lineStart    int // 当前行在输出缓冲里的起点
	inserts      []insertion
}

func (f *sqlFormatter) cur() *fmtFrame { return &f.frames[len(f.frames)-1] }

// currentCol 返回下一个字符将落在的列号（行首会算上尚未写出的缩进）。
func (f *sqlFormatter) currentCol() int {
	if f.atLineStart {
		return f.lineIndent
	}
	return displayWidth(f.b[f.lineStart:])
}

// maybeStartItem 在 SELECT 列表的第一列首个有效 token 前记录列起点。
func (f *sqlFormatter) maybeStartItem(w string) {
	fr := f.cur()
	if !fr.inSelect || fr.itemStart >= 0 {
		return
	}
	if w == "DISTINCT" || w == "ALL" {
		return
	}
	if f.pendingSpace {
		f.writeSpace()
		f.pendingSpace = false
	}
	fr.itemStart = len(f.b)
	if fr.selectIndent < 0 {
		fr.selectIndent = f.currentCol()
	}
}

// finishSelectItem 收尾当前列，记录可对齐的 AS 位置。
func (f *sqlFormatter) finishSelectItem(fr *fmtFrame) {
	if fr.itemStart < 0 {
		return
	}
	item := selectItem{asOut: -1}
	end := len(f.b)
	if fr.itemAs >= fr.itemStart && fr.itemAs <= len(f.b) {
		end = fr.itemAs
	}
	// 只检查列内容本身；列后到下一个子句的源换行不算多行。
	body := bytes.TrimRight(f.b[fr.itemStart:end], " \t\r\n")
	if bytes.IndexByte(body, '\n') >= 0 {
		fr.selectMulti = true
	}
	if fr.itemAs >= fr.itemStart && fr.itemAs <= len(f.b) &&
		bytes.IndexByte(f.b[fr.itemStart:fr.itemAs], '\n') < 0 {
		item.asOut, item.asCol = fr.itemAs, fr.itemAsCol
	}
	fr.items = append(fr.items, item)
	fr.itemStart, fr.itemAs = -1, -1
}

// finishSelectBlock 结束一个 SELECT 列表；没有多行项时把 AS 对齐到同一列。
func (f *sqlFormatter) finishSelectBlock(fr *fmtFrame) {
	if !fr.inSelect {
		return
	}
	f.finishSelectItem(fr)
	if !fr.selectMulti {
		maxCol := 0
		for _, it := range fr.items {
			if it.asOut >= 0 && it.asCol > maxCol {
				maxCol = it.asCol
			}
		}
		for _, it := range fr.items {
			if it.asOut >= 0 && it.asCol < maxCol {
				f.inserts = append(f.inserts, insertion{at: it.asOut, n: maxCol - it.asCol})
			}
		}
	}
	fr.inSelect = false
	fr.selectIndent = -1
	fr.items = nil
	fr.selectMulti = false
}

// displayWidth 按等宽终端估算列宽：CJK 等全角字符占两列。
func displayWidth(b []byte) int {
	w := 0
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			w++
			b = b[1:]
			continue
		}
		if wideRune(r) {
			w += 2
		} else {
			w++
		}
		b = b[size:]
	}
	return w
}

// wideRune 覆盖常见的全角/宽字符区段；用于对齐而不是精确排版。
func wideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115F,
		r == 0x2329, r == 0x232A,
		r >= 0x2E80 && r <= 0xA4CF && r != 0x303F,
		r >= 0xAC00 && r <= 0xD7A3,
		r >= 0xF900 && r <= 0xFAFF,
		r >= 0xFE30 && r <= 0xFE4F,
		r >= 0xFF00 && r <= 0xFF60,
		r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x1F300 && r <= 0x1F64F,
		r >= 0x1F900 && r <= 0x1F9FF,
		r >= 0x20000 && r <= 0x3FFFD:
		return true
	}
	return false
}

func (f *sqlFormatter) token(tok sql.LexToken) {
	if f.bad {
		return
	}
	f.tokSrc[0], f.tokSrc[1] = tok.Start, tok.End
	switch tok.Kind {
	case sql.LexSpace:
		f.flushOps()
		f.space(tok.Text)
	case sql.LexWord:
		f.flushOps()
		f.word(tok.Text)
	case sql.LexPunct:
		if isOpChar(tok.Text[0]) {
			f.queueOp(tok)
			return
		}
		f.flushOps()
		f.flushJoinPrefix(tok.Text != "(")
		f.punct(tok.Text)
	default: // 字符串 / 注释 / 数字：原文照抄
		f.flushOps()
		f.flushJoinPrefix(true)
		if tok.Kind != sql.LexComment {
			f.maybeStartItem("")
			f.clearPending()
		}
		if f.pendingSpace {
			f.writeSpace()
			f.pendingSpace = false
		}
		f.emit(tok.Start, tok.End, tok.Text)
	}
}

// clearPending 标记当前内联帧不会再升级成子查询（首个有效 token 不是查询词）。
func (f *sqlFormatter) clearPending() {
	if fr := f.cur(); fr.pending {
		fr.pending = false
	}
}

// queueOp 缓冲相邻操作符；遇到空白或其它 token 时由 flushOps 决定空格。
func (f *sqlFormatter) queueOp(tok sql.LexToken) {
	f.maybeStartItem("")
	if len(f.opBuf) == 0 {
		f.opStart = tok.Start
	}
	f.opBuf = append(f.opBuf, tok.Text...)
}

// flushOps 输出缓冲的操作符：比较运算符两侧补空格，其余原样。
func (f *sqlFormatter) flushOps() {
	if len(f.opBuf) == 0 {
		return
	}
	op := string(f.opBuf)
	start := f.opStart
	f.opBuf = f.opBuf[:0]
	if compareOps[op] {
		if f.pendingSpace {
			f.writeSpace()
			f.pendingSpace = false
		} else if !f.atLineStart {
			f.writeSpace()
		}
		f.emit(start, start+len(op), op)
		f.pendingSpace = true
		return
	}
	if f.pendingSpace {
		f.writeSpace()
		f.pendingSpace = false
	}
	f.emit(start, start+len(op), op)
}

// space 处理空白：换行按 ourBreak 规则输出并把缩进切到当前帧；其余置 pendingSpace。
func (f *sqlFormatter) space(text string) {
	for i := range len(text) {
		if text[i] != '\n' || len(f.joinPrefix) > 0 {
			// JOIN 修饰符之间的空白（含换行）不保留：整组由 emitJoin 重新排版。
			f.pendingSpace = true
			continue
		}
		if f.ourBreak {
			// 本函数刚断过行，输入里的这个换行是重复的。
			f.ourBreak = false
			continue
		}
		f.b = append(f.b, '\n')
		f.lineStart = len(f.b)
		f.atLineStart = true
		f.pendingSpace = false
		f.lineIndent = f.cur().indent
		if fr := f.cur(); fr.inSelect && fr.selectIndent >= 0 {
			// SELECT 列内的源换行（如行尾注释后）继续对齐到列起点。
			f.lineIndent = fr.selectIndent
		}
	}
}

func (f *sqlFormatter) word(text string) {
	w := strings.ToUpper(text)
	f.maybeStartItem(w)
	f.promote(w)
	fr := f.cur()
	if fr.kind == frameRoot || fr.kind == frameSubquery {
		if fr.inSelect && w == "AS" && fr.itemStart >= 0 && fr.itemAs < 0 {
			gap := 0
			if f.pendingSpace {
				gap = 1
			}
			fr.itemAs = len(f.b)
			fr.itemAsCol = f.currentCol() + gap
		}
		if joinModifiers[w] && fr.inFrom && joinAllowed(fr.head) {
			f.joinPrefix = append(f.joinPrefix, joinMod{word: w, start: f.tokSrc[0], end: f.tokSrc[1]})
			return
		}
		if (w == "JOIN" || w == "STRAIGHT_JOIN") && joinAllowed(fr.head) && fr.joinIndent > 0 {
			f.emitJoin()
			f.wordText(w, text)
			fr.expectSource = true
			return
		}
		f.flushJoinPrefix(true)
		if fr.kind == frameRoot && f.stmtStart && fr.head == "" {
			// 分号后的新语句另起一行；行首时 newline 不会多断一次。
			f.newline()
			f.stmtStart = false
		}
		f.trackHead(fr, w)
		clause := f.clauseStart(fr, w)
		if clause {
			f.finishSelectBlock(fr)
			f.newline()
			if w == "FROM" {
				fr.inFrom = true
				fr.joinIndent = fr.indent + colListIndent
				fr.expectSource = true
			} else if w != "ON" {
				fr.inFrom = false
				fr.joinIndent = 0
				fr.expectSource = false
			}
		} else if f.pendingSpace {
			f.writeSpace()
			f.pendingSpace = false
		}
		f.wordText(w, text)
		if w == "ON" {
			f.pendingSpace = true
			if fr.inFrom {
				fr.expectSource = false
			}
		} else if fr.inFrom && fr.expectSource && !clause {
			// 表/函数名已占用一个源位置；后面的 "(" 是参数而不是 join 组。
			fr.expectSource = false
		}
		if clause && w == "SELECT" {
			fr.inSelect = true
			fr.selectIndent = -1
			fr.itemStart = -1
			fr.itemAs = -1
			fr.items = nil
			fr.selectMulti = false
		}
		return
	}
	// 内联括号：默认只做大小写与空格；FROM 源括号里允许 JOIN 断行。
	if fr.inFrom && fr.joinIndent > 0 && joinModifiers[w] {
		f.joinPrefix = append(f.joinPrefix, joinMod{word: w, start: f.tokSrc[0], end: f.tokSrc[1]})
		return
	}
	if fr.inFrom && fr.joinIndent > 0 && (w == "JOIN" || w == "STRAIGHT_JOIN") {
		f.emitJoin()
		f.wordText(w, text)
		fr.expectSource = true
		return
	}
	f.flushJoinPrefix(true)
	f.clearPending()
	if f.pendingSpace {
		f.writeSpace()
		f.pendingSpace = false
	}
	f.wordText(w, text)
	if w == "ON" {
		f.pendingSpace = true
		if fr.inFrom {
			fr.expectSource = false
		}
	} else if fr.inFrom && fr.expectSource {
		fr.expectSource = false
	}
}

// promote 把首词是查询开头的内联帧升级为子查询帧，并在 "(" 后断行缩进。
func (f *sqlFormatter) promote(w string) {
	fr := f.cur()
	if !fr.pending {
		return
	}
	fr.pending = false
	switch w {
	case "SELECT", "WITH", "VALUES":
	default:
		return
	}
	parentIndent := 0
	if len(f.frames) > 1 {
		parentIndent = f.frames[len(f.frames)-2].indent
	}
	fr.kind = frameSubquery
	fr.indent = parentIndent + colListIndent
	fr.broke = true
	fr.inFrom, fr.joinIndent, fr.expectSource = false, 0, false
	f.newlineAt(fr.indent)
}

// wordText 输出一个词：关键字大写，其余保留原大小写。
func (f *sqlFormatter) wordText(w, text string) {
	if formatKeywords[w] {
		f.emit(f.tokSrc[0], f.tokSrc[1], w)
	} else {
		f.emit(f.tokSrc[0], f.tokSrc[1], text)
	}
}

// trackHead 在语句开头或目标语句首词出现时切换语句头。
func (f *sqlFormatter) trackHead(fr *fmtFrame, w string) {
	if fr.head == "" {
		// 语句以 "(" 开头时首个顶层词可能是 UNION/EXCEPT/INTERSECT：仍按查询处理。
		switch w {
		case "UNION", "EXCEPT", "INTERSECT":
			fr.head = "SELECT"
		default:
			fr.head = w
		}
		return
	}
	switch fr.head {
	case "EXPLAIN":
		switch w {
		case "SELECT", "WITH", "INSERT", "UPDATE", "DELETE":
			f.switchHead(fr, w)
		}
	case "CREATE":
		switch w {
		case "TABLE":
			fr.createTable = true
		case "AS":
			fr.ctas = true
		case "SELECT", "WITH":
			if fr.ctas {
				f.switchHead(fr, w)
			}
		}
	case "INSERT":
		if w == "SELECT" || w == "WITH" {
			f.switchHead(fr, w)
		}
	}
}

// switchHead 在语句中途遇到目标语句（INSERT … SELECT / CREATE … AS SELECT /
// EXPLAIN SELECT）：目标语句另起一行，再按它的子句规则断行。
func (f *sqlFormatter) switchHead(fr *fmtFrame, w string) {
	if fr.head != "" {
		f.newline()
	}
	fr.head = w
	fr.inFrom = false
}

// joinAllowed 报告当前语句里 JOIN 是否按连接子句断行（DDL/GRANT 等不参与）。
func joinAllowed(head string) bool {
	switch head {
	case "SELECT", "WITH", "UPDATE", "DELETE":
		return true
	}
	return false
}

// clauseStart 报告这个词在当前语句类型下是否开启一个新子句。
func (f *sqlFormatter) clauseStart(fr *fmtFrame, w string) bool {
	switch fr.head {
	case "SELECT", "WITH":
		return queryClauses[w]
	case "UPDATE":
		return updateClauses[w]
	case "DELETE":
		return deleteClauses[w]
	case "INSERT":
		return insertClauses[w]
	case "":
		return fr.kind == frameRoot && queryClauses[w]
	}
	return false
}

// emitJoin 断行并输出缓冲的修饰符（"LEFT OUTER "）；JOIN 本身由调用方紧跟输出。
func (f *sqlFormatter) emitJoin() {
	indent := f.cur().joinIndent
	if indent <= 0 {
		indent = f.cur().indent + colListIndent
	}
	f.newlineAt(indent)
	for i, mod := range f.joinPrefix {
		if i > 0 {
			f.writeSpace()
		}
		f.emit(mod.start, mod.end, mod.word)
	}
	if len(f.joinPrefix) > 0 {
		f.writeSpace()
		f.joinPrefix = f.joinPrefix[:0]
	}
	fr := f.cur()
	fr.inFrom = true
}

// flushJoinPrefix 冲刷尚未等到 JOIN 的修饰符（后接其它 token 时），
// 保证 LEFT(x) 这类函数名或列名不会被吞进 JOIN 前缀。spaceAfter 为假时
// 下一个 token 是 "("，按函数调用紧贴输出。
func (f *sqlFormatter) flushJoinPrefix(spaceAfter bool) {
	if len(f.joinPrefix) == 0 {
		return
	}
	if f.pendingSpace {
		f.writeSpace()
		f.pendingSpace = false
	}
	for i, mod := range f.joinPrefix {
		if i > 0 {
			f.writeSpace()
		}
		f.emit(mod.start, mod.end, mod.word)
	}
	f.joinPrefix = f.joinPrefix[:0]
	f.pendingSpace = spaceAfter
}

func (f *sqlFormatter) punct(text string) {
	if text != "," {
		f.maybeStartItem("")
	}
	f.clearPending()
	switch text {
	case "(":
		f.openGroup()
	case ")":
		f.closeGroup()
	case ",":
		f.pendingSpace = false
		f.emit(f.tokSrc[0], f.tokSrc[1], ",")
		fr := f.cur()
		switch {
		case fr.kind == frameColumnList:
			f.newline()
		case fr.inSelect:
			f.finishSelectItem(fr)
			indent := fr.selectIndent
			if indent < 0 {
				indent = fr.indent + colListIndent
			}
			f.newlineAt(indent)
		default:
			if fr.inFrom {
				fr.expectSource = true
			}
			f.pendingSpace = true
		}
	case ";":
		fr := f.cur()
		f.finishSelectBlock(fr)
		f.pendingSpace = false
		f.emit(f.tokSrc[0], f.tokSrc[1], ";")
		if len(f.frames) == 1 {
			f.stmtStart = true
			f.frames[0] = fmtFrame{kind: frameRoot}
		}
	default:
		if f.pendingSpace {
			f.writeSpace()
			f.pendingSpace = false
		}
		f.emit(f.tokSrc[0], f.tokSrc[1], text)
	}
}

// openGroup 打开一层括号：识别列定义，其余先按内联帧处理（可能升级为子查询）。
func (f *sqlFormatter) openGroup() {
	if f.frames[len(f.frames)-1].kind == frameRoot && f.stmtStart && f.cur().head == "" {
		// 以括号开头的新语句（分号后 `(SELECT …) UNION …`）另起一行。
		f.newline()
		f.stmtStart = false
	}
	parent := f.cur()
	kind := frameInline
	indent := parent.indent
	fromGroup := false
	joinIndent := 0
	if len(f.frames) == 1 && parent.head == "CREATE" && parent.createTable && !parent.ctas {
		kind = frameColumnList
		indent = parent.indent + colListIndent
	} else if parent.inFrom && parent.expectSource {
		// FROM 源位置的括号：内容按括号层级再缩进一级，内部继续按 JOIN 断行。
		fromGroup = true
		indent = parent.indent + colListIndent
		joinIndent = parent.joinIndent + colListIndent
		parent.expectSource = false
	}
	if f.pendingSpace {
		f.writeSpace()
		f.pendingSpace = false
	}
	f.emit(f.tokSrc[0], f.tokSrc[1], "(")
	child := fmtFrame{
		kind:    kind,
		pending: kind == frameInline,
		indent:  indent,
	}
	if fromGroup {
		child.inFrom = true
		child.joinIndent = joinIndent
		child.expectSource = true
	}
	f.frames = append(f.frames, child)
	if kind == frameColumnList {
		f.cur().broke = true
		f.newlineAt(indent)
	}
}

// closeGroup 关闭当前括号层；子查询/列定义按帧缩进另起一行收尾。
func (f *sqlFormatter) closeGroup() {
	if len(f.frames) == 1 {
		f.bad = true
		return
	}
	parent := f.frames[len(f.frames)-2]
	fr := f.cur()
	f.finishSelectBlock(fr)
	f.frames = f.frames[:len(f.frames)-1]
	switch fr.kind {
	case frameColumnList:
		f.newlineAt(parent.indent)
		f.emit(f.tokSrc[0], f.tokSrc[1], ")")
	case frameSubquery:
		if fr.broke {
			f.newlineAt(parent.indent)
		}
		f.emit(f.tokSrc[0], f.tokSrc[1], ")")
	default:
		f.pendingSpace = false
		f.emit(f.tokSrc[0], f.tokSrc[1], ")")
	}
}

// writeIndent 在行首补缩进并把行标记为已开始。
func (f *sqlFormatter) writeIndent() {
	if f.atLineStart && f.lineIndent > 0 {
		for range f.lineIndent {
			f.b = append(f.b, ' ')
		}
	}
	f.atLineStart = false
}

// emit 输出与源区间 [srcStart,srcEnd) 一一对应的文本（行首会补缩进），
// 同时把落在该区间里的目标偏移按字节解析出来。
func (f *sqlFormatter) emit(srcStart, srcEnd int, s string) {
	outStart := len(f.b)
	if f.atLineStart && f.lineIndent > 0 {
		outStart += f.lineIndent
	}
	if len(f.targets) > 0 {
		// 空白里的偏移贴在前一个 token 的输出末尾（选区右端因此仍覆盖同一段文本）。
		f.resolveBefore(srcStart, f.lastEnd)
		f.resolveRange(srcStart, srcEnd, outStart)
	}
	f.writeIndent()
	f.b = append(f.b, s...)
	f.ourBreak = false
	f.lastEnd = len(f.b)
}

func (f *sqlFormatter) writeSpace() {
	if f.atLineStart {
		return
	}
	f.b = append(f.b, ' ')
	f.atLineStart = false
}

// newline 在当前帧断行（标记本帧已多行，子查询关闭时据此换行）。
func (f *sqlFormatter) newline() {
	f.cur().broke = true
	f.newlineAt(f.cur().indent)
}

// newlineAt 断行并切到指定缩进；已在行首时不重复断行（保证幂等）。
func (f *sqlFormatter) newlineAt(indent int) {
	f.b = trimTrailingSpace(f.b)
	if !f.atLineStart {
		f.b = append(f.b, '\n')
		f.lineStart = len(f.b)
	}
	f.atLineStart = true
	f.pendingSpace = false
	f.ourBreak = true
	f.lineIndent = indent
}

// trimTrailingSpace 截掉缓冲区末尾的空格/制表符（O(截掉的长度)，不再整体复制）。
func trimTrailingSpace(b []byte) []byte {
	for len(b) > 0 {
		last := b[len(b)-1]
		if last != ' ' && last != '\t' {
			break
		}
		b = b[:len(b)-1]
	}
	return b
}
