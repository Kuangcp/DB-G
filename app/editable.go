package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"db-g/engine"
	"db-g/locales"
)

// ColumnInfo 是表的一列元数据（可编辑判定用）。
type ColumnInfo struct {
	Name       string
	Type       string
	Nullable   bool
	PrimaryKey bool
	Generated  bool
}

// EditPlan 描述「这个结果是否可写、怎么写」。
type EditPlan struct {
	Kind     string
	Schema   string
	Table    string
	Columns  []string // 结果列（必须都能在表列里找到）
	Types    []string // 与 Columns 对齐的表列声明类型；写值时据此做类型转换
	Editable []bool   // 每列是否可改（主键列不可改）
	Nullable []bool   // 每列是否允许 NULL（设 NULL 快捷键用）
	PKIdx    []int    // 主键列在结果里的下标
	PKNames  []string
}

var (
	ErrNoPrimaryKey = newLocaleError(func() string { return locales.AppEditNoPrimaryKey() })
	ErrColumnRange  = newLocaleError(func() string { return locales.AppEditColumnMismatch() })
)

// BuildEditPlan 判定结果能否写：单表、结果列都来自该表、主键列全部在结果里。
func BuildEditPlan(kind, table string, resultCols []string, tableCols []ColumnInfo) (*EditPlan, error) {
	return BuildEditPlanInSchema(kind, "", table, resultCols, tableCols)
}

// BuildEditPlanInSchema 在 BuildEditPlan 基础上记录对象所在 schema；
// 写操作与预览会用 schema.table 限定表名，避免 SQL Server 等默认 schema 与树选中 schema 不一致。
func BuildEditPlanInSchema(kind, schema, table string, resultCols []string, tableCols []ColumnInfo) (*EditPlan, error) {
	if table == "" {
		return nil, ErrColumnRange
	}
	if len(tableCols) == 0 {
		return nil, ErrColumnRange
	}
	byName := map[string]ColumnInfo{}
	for _, c := range tableCols {
		byName[strings.ToLower(c.Name)] = c
	}
	var pkNames []string
	for _, c := range tableCols {
		if c.PrimaryKey {
			pkNames = append(pkNames, c.Name)
		}
	}
	if len(pkNames) == 0 {
		return nil, ErrNoPrimaryKey
	}

	plan := &EditPlan{Kind: kind, Schema: schema, Table: table, Columns: append([]string(nil), resultCols...)}
	seen := map[string]bool{}
	for _, name := range resultCols {
		key := strings.ToLower(name)
		if seen[key] {
			return nil, errors.New(locales.AppEditDuplicateColumn(ErrColumnRange.Error(), name))
		}
		seen[key] = true
		col, ok := byName[key]
		if !ok {
			return nil, errors.New(locales.AppEditColumnMissing(ErrColumnRange.Error(), name, table))
		}
		plan.Types = append(plan.Types, col.Type)
		plan.Editable = append(plan.Editable, !col.PrimaryKey && !col.Generated)
		plan.Nullable = append(plan.Nullable, col.Nullable)
	}
	for _, pk := range pkNames {
		idx := -1
		for i, name := range resultCols {
			if strings.EqualFold(name, pk) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, errors.New(locales.AppEditNoPrimaryKeyColumn(ErrColumnRange.Error(), pk))
		}
		plan.PKIdx = append(plan.PKIdx, idx)
		plan.PKNames = append(plan.PKNames, pk)
	}
	return plan, nil
}

// CellKey 是一个结果单元格（行下标 + 结果列下标）。
type CellKey struct{ Row, Col int }

// EditSet 是结果区的本地改动（不落库、不重跑 SQL）。
type EditSet struct {
	Cells   map[CellKey]any
	Inserts []map[int]any
	Deletes map[int]bool

	rev       uint64
	rowRev    map[int]uint64
	insertRev uint64
	epoch     uint64
}

func NewEditSet() *EditSet {
	return &EditSet{Cells: map[CellKey]any{}, Deletes: map[int]bool{}}
}

// Count 返回改动数（改格 + 新增行 + 删除行）。
func (e *EditSet) Count() int { return len(e.Cells) + len(e.Inserts) + len(e.Deletes) }

// RowRevision 返回某结果行的改动修订号；每次该行改动递增，供表格只重挂
// 受影响的行。整体清空由 Epoch 统一体现。
func (e *EditSet) RowRevision(row int) uint64 {
	if e.rowRev == nil {
		return 0
	}
	return e.rowRev[row]
}

// InsertRevision 返回新增行集合的改动修订号（插入/删除/改格都会递增）。
func (e *EditSet) InsertRevision() uint64 { return e.insertRev }

// Epoch 在整体清空改动时递增，让所有行都刷新。
func (e *EditSet) Epoch() uint64 { return e.epoch }

func (e *EditSet) bumpRow(row int) {
	e.rev++
	if e.rowRev == nil {
		e.rowRev = map[int]uint64{}
	}
	e.rowRev[row] = e.rev
}

func (e *EditSet) bumpInserts() { e.insertRev++ }

func (e *EditSet) SetCell(row, col int, v any) {
	e.Cells[CellKey{Row: row, Col: col}] = v
	e.bumpRow(row)
}

func (e *EditSet) ClearCell(row, col int) {
	delete(e.Cells, CellKey{Row: row, Col: col})
	e.bumpRow(row)
}

func (e *EditSet) MarkDeleted(row int) {
	e.Deletes[row] = true
	for k := range e.Cells {
		if k.Row == row {
			delete(e.Cells, k) // 既改又删：以删为准
		}
	}
	e.bumpRow(row)
}

func (e *EditSet) RestoreRow(row int) {
	delete(e.Deletes, row)
	e.bumpRow(row)
}

// ClearRow 丢弃某结果行的改格与删除标记（还原该行）。
func (e *EditSet) ClearRow(row int) {
	delete(e.Deletes, row)
	for k := range e.Cells {
		if k.Row == row {
			delete(e.Cells, k)
		}
	}
	e.bumpRow(row)
}

// AddInsert 追加一行待新增（返回其下标）；未填的列走库默认。
func (e *EditSet) AddInsert() int {
	e.Inserts = append(e.Inserts, map[int]any{})
	e.bumpInserts()
	return len(e.Inserts) - 1
}

func (e *EditSet) RemoveInsert(i int) {
	if i < 0 || i >= len(e.Inserts) {
		return
	}
	e.Inserts = append(e.Inserts[:i], e.Inserts[i+1:]...)
	e.bumpInserts()
}

// SetInsertCell 设置新增行的一列；col 是结果列下标。
func (e *EditSet) SetInsertCell(i, col int, v any) {
	if i < 0 || i >= len(e.Inserts) || col < 0 {
		return
	}
	if e.Inserts[i] == nil {
		e.Inserts[i] = map[int]any{}
	}
	e.Inserts[i][col] = v
	e.bumpInserts()
}

// ClearInsertCell 清掉新增行的一列（该列走库默认）。
func (e *EditSet) ClearInsertCell(i, col int) {
	if i < 0 || i >= len(e.Inserts) || col < 0 {
		return
	}
	delete(e.Inserts[i], col)
	e.bumpInserts()
}

// Clear 丢弃全部本地改动。
func (e *EditSet) Clear() {
	e.Cells = map[CellKey]any{}
	e.Inserts = nil
	e.Deletes = map[int]bool{}
	e.epoch++
}

// Op 是一条待执行的写操作。
type Op struct {
	SQL  string
	Args []any
	Want int64  // 期望影响行数；0 表示不检查
	Kind string // 数据源方言，预览内联字面量用
}

// TxLike 是 ApplyOps 需要的最小事务能力（engine.Tx 满足它）。
type TxLike interface {
	Exec(ctx context.Context, query string, args ...any) (int64, error)
}

// columnType 返回结果列对应的表列声明类型；没有元数据时为空（不强转）。
func (p *EditPlan) columnType(col int) string {
	if col < 0 || col >= len(p.Types) {
		return ""
	}
	return p.Types[col]
}

// coerce 按列声明类型把用户输入转成该列能接受的值。
// 类型来自表的 DDL，而不是输入的样子：TEXT 列里输入 123 写成 '123'，
// INTEGER 列里输入 123 写成 123。
func (p *EditPlan) coerce(col int, v any) (any, error) {
	out, err := CoerceColumnValue(p.Kind, p.columnType(col), p.Columns[col], v)
	if err != nil {
		return nil, err
	}
	// NOT NULL 列上的空值在预览阶段就报错，别等到数据库回一句难懂的约束错误。
	// 只在元数据明确说“不可空”时拦：类型里写着 Nullable(...)（ClickHouse）时放行，
	// 免得误判。
	if out == nil && col < len(p.Nullable) && !p.Nullable[col] &&
		!strings.HasPrefix(strings.ToUpper(strings.TrimSpace(p.columnType(col))), "NULLABLE(") {
		return nil, errors.New(locales.EditColumnNotNull(p.Columns[col]))
	}
	return out, nil
}

// BuildOps 生成参数化写操作（顺序：UPDATE → INSERT → DELETE）。
func (e *EditSet) BuildOps(plan *EditPlan, rows [][]any) ([]Op, error) {
	if plan == nil {
		return nil, ErrColumnRange
	}
	var ops []Op

	// UPDATE：改格；跳过被删除的行与「值与原来相同」的格。
	keys := make([]CellKey, 0, len(e.Cells))
	for k := range e.Cells {
		if e.Deletes[k.Row] {
			continue
		}
		if k.Row < 0 || k.Row >= len(rows) || k.Col < 0 || k.Col >= len(plan.Columns) {
			continue
		}
		if !plan.Editable[k.Col] {
			continue
		}
		old := cellValue(rows[k.Row], k.Col)
		if EqualCell(old, e.Cells[k]) {
			continue
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Row != keys[j].Row {
			return keys[i].Row < keys[j].Row
		}
		return keys[i].Col < keys[j].Col
	})
	for _, k := range keys {
		where, whereArgs, err := pkWhere(plan, rows[k.Row], 2)
		if err != nil {
			return nil, err
		}
		value, err := plan.coerce(k.Col, e.Cells[k])
		if err != nil {
			return nil, err
		}
		set := QuoteIdent(plan.Kind, plan.Columns[k.Col]) + " = " + Placeholder(plan.Kind, 1)
		args := []any{value}
		args = append(args, whereArgs...)
		ops = append(ops, Op{
			SQL:  fmt.Sprintf("UPDATE %s SET %s WHERE %s", plan.qualifiedTable(), set, where),
			Args: args,
			Want: 1,
			Kind: plan.Kind,
		})
	}

	// INSERT：只写已填的列。
	for i, ins := range e.Inserts {
		cols := make([]int, 0, len(ins))
		for c := range ins {
			// 新增行可以填主键（自增列留空走默认）；Editable 只约束已有行改格。
			if c >= 0 && c < len(plan.Columns) {
				cols = append(cols, c)
			}
		}
		if len(cols) == 0 {
			return nil, errors.New(locales.AppEditInsertEmpty(i + 1))
		}
		sort.Ints(cols)
		names := make([]string, len(cols))
		marks := make([]string, len(cols))
		args := make([]any, len(cols))
		for j, c := range cols {
			value, err := plan.coerce(c, ins[c])
			if err != nil {
				return nil, err
			}
			names[j] = QuoteIdent(plan.Kind, plan.Columns[c])
			marks[j] = Placeholder(plan.Kind, j+1)
			args[j] = value
		}
		ops = append(ops, Op{
			SQL:  fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", plan.qualifiedTable(), strings.Join(names, ", "), strings.Join(marks, ", ")),
			Args: args,
			Want: 1,
			Kind: plan.Kind,
		})
	}

	// DELETE：按主键。
	delRows := make([]int, 0, len(e.Deletes))
	for r := range e.Deletes {
		if r >= 0 && r < len(rows) {
			delRows = append(delRows, r)
		}
	}
	sort.Ints(delRows)
	for _, r := range delRows {
		where, args, err := pkWhere(plan, rows[r], 1)
		if err != nil {
			return nil, err
		}
		ops = append(ops, Op{
			SQL:  fmt.Sprintf("DELETE FROM %s WHERE %s", plan.qualifiedTable(), where),
			Args: args,
			Want: 1,
			Kind: plan.Kind,
		})
	}
	return ops, nil
}

func (p *EditPlan) qualifiedTable() string {
	table := QuoteIdent(p.Kind, p.Table)
	if p.Schema == "" {
		return table
	}
	return QuoteIdent(p.Kind, p.Schema) + "." + table
}

// Preview 把操作渲染成可读 SQL（内联字面量，只用于确认弹窗）。
func (e *EditSet) Preview(plan *EditPlan, rows [][]any) ([]string, error) {
	ops, err := e.BuildOps(plan, rows)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(ops))
	for i, op := range ops {
		out[i] = renderOp(op)
	}
	return out, nil
}

// ApplyOps 逐条执行；任一失败或影响行数不符即停止（调用方负责回滚）。
func ApplyOps(ctx context.Context, tx TxLike, ops []Op) error {
	for i, op := range ops {
		n, err := tx.Exec(ctx, op.SQL, op.Args...)
		if err != nil {
			return errors.New(locales.AppEditRowFailed(i+1, err.Error()))
		}
		if op.Want > 0 && n != op.Want {
			return errors.New(locales.AppEditRowAffected(i+1, int(n), int(op.Want)))
		}
	}
	return nil
}

// pkWhere 生成「全部主键」的 WHERE 子句与参数；start 是占位符起始序号（PostgreSQL 用）。
func pkWhere(plan *EditPlan, row []any, start int) (string, []any, error) {
	if len(plan.PKIdx) == 0 {
		return "", nil, ErrNoPrimaryKey
	}
	parts := make([]string, len(plan.PKIdx))
	args := make([]any, len(plan.PKIdx))
	for i, idx := range plan.PKIdx {
		parts[i] = QuoteIdent(plan.Kind, plan.PKNames[i]) + " = " + Placeholder(plan.Kind, start+i)
		args[i] = cellValue(row, idx)
	}
	return strings.Join(parts, " AND "), args, nil
}

func cellValue(row []any, col int) any {
	if col < 0 || col >= len(row) {
		return nil
	}
	return row[col]
}

// EqualCell 比较两个单元格值（[]byte 按文本/字节比较）。
func EqualCell(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	as, aok := textOf(a)
	bs, bok := textOf(b)
	if aok && bok {
		return as == bs
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func textOf(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case []byte:
		return string(t), true
	}
	return "", false
}

// renderOp 把占位符（? 或 $n）依次替换成内联字面量（预览用）。
func renderOp(op Op) string {
	s := op.SQL
	switch engine.Family(op.Kind) {
	case "postgres":
		s = renderOrdinalPlaceholders(s, "$", op.Args, op.Kind)
	case "sqlserver":
		s = renderOrdinalPlaceholders(s, "@p", op.Args, op.Kind)
	case "oracle":
		s = renderOrdinalPlaceholders(s, ":", op.Args, op.Kind)
	default:
		for _, arg := range op.Args {
			if j := strings.IndexByte(s, '?'); j >= 0 {
				s = s[:j] + QuoteValueFor(op.Kind, arg) + s[j+1:]
			}
		}
	}
	return strings.TrimSuffix(s, ";")
}

// renderOrdinalPlaceholders 从大到小替换 $n / @pn / :n，避免 :1 误伤 :10。
func renderOrdinalPlaceholders(sql, prefix string, args []any, kind string) string {
	for i := len(args); i >= 1; i-- {
		sql = strings.ReplaceAll(sql, prefix+fmt.Sprint(i), QuoteValueFor(kind, args[i-1]))
	}
	return sql
}

// Placeholder 返回第 n 个参数占位符（从 1 计数）：PostgreSQL 族用 $n，其余用 ?。
func Placeholder(kind string, n int) string {
	switch engine.Family(kind) {
	case "postgres":
		return fmt.Sprintf("$%d", n)
	case "sqlserver":
		return fmt.Sprintf("@p%d", n)
	case "oracle":
		return fmt.Sprintf(":%d", n)
	}
	return "?"
}
