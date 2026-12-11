package app

import (
	"bufio"
	"container/heap"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"db-g/engine"
)

// DumpMode 是整库导出的内容模式。
type DumpMode int

const (
	DumpStructure DumpMode = iota // 仅结构
	DumpData                      // 仅数据
	DumpBoth                      // 结构 + 数据
)

const (
	// DefaultDumpBatchRows 是一条 INSERT 最多包含的行数。
	DefaultDumpBatchRows = 500
	// dumpMaxStatementBytes 是单条 INSERT 的软上限；超过就提前 flush。
	dumpMaxStatementBytes = 4 << 20
	// dumpPageSize 是枚举对象时的一页大小。
	dumpPageSize = 500
)

// DumpOptions 是整库导出的选项。
type DumpOptions struct {
	Kind       string
	Schemas    []string // 显式选中的 schema/库；SQLite/rqlite 传 [""]
	Mode       DumpMode
	BatchRows  int
	Passphrase string // 空 = 不加密
}

// DumpProgress 是导出进度；回调必须节流。
type DumpProgress struct {
	Phase      string // "planning" / "structure" / "data" / "finishing"
	Schema     string
	Object     string
	ObjectKind engine.ObjectKind
	Index      int // 当前对象序号（从 1 开始）
	Total      int // 计划中的对象总数
	Tables     int // 数据阶段已完成表数
	TableTotal int
	Rows       int64
	Bytes      int64
}

// DumpResult 是一次导出的统计。
type DumpResult struct {
	Tables int
	Rows   int64
	Bytes  int64
}

type dumpObject struct {
	schema string
	kind   engine.ObjectKind
	obj    engine.DBObject
}

type dumpPlan struct {
	pre    []dumpObject // 数据之前的结构
	post   []dumpObject // 数据之后的结构
	tables []dumpObject // 需要导出数据的表
}

var dumpPreKinds = []engine.ObjectKind{
	engine.ObjectSequence,
	engine.ObjectTable,
	engine.ObjectFunction,
	engine.ObjectProcedure,
	engine.ObjectView,
}

var dumpPostKinds = []engine.ObjectKind{
	engine.ObjectMaterializedView,
	engine.ObjectIndex,
	engine.ObjectTrigger,
	engine.ObjectEvent,
}

var dumpAllKinds = append(append([]engine.ObjectKind{}, dumpPreKinds...), dumpPostKinds...)

// WriteDumpFile 把整库导出到文件：同目录临时文件 + 成功后原子重命名，
// 失败/取消删除临时文件。加密包装在 DumpDB 之前完成。
func WriteDumpFile(ctx context.Context, path string, sess engine.Session, opt DumpOptions,
	progress func(DumpProgress)) (DumpResult, error) {
	if strings.TrimSpace(path) == "" {
		return DumpResult{}, errors.New("dump: empty path")
	}
	dir := filepath.Dir(path)
	if dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return DumpResult{}, err
		}
	}
	tmp := path + ".part-" + fmt.Sprint(os.Getpid())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return DumpResult{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()

	var w io.Writer = f
	var enc io.WriteCloser
	if opt.Passphrase != "" {
		ew, err := NewEncryptWriter(f, opt.Passphrase)
		if err != nil {
			return DumpResult{}, err
		}
		enc = ew
		defer func() {
			if !ok {
				_ = enc.Close()
			}
		}()
		w = ew
	}
	res, err := DumpDB(ctx, w, sess, opt, progress)
	if err != nil {
		return res, err
	}
	if enc != nil {
		if err := enc.Close(); err != nil {
			return res, err
		}
	}
	if err := f.Close(); err != nil {
		return res, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return res, err
	}
	ok = true
	return res, nil
}

// DumpDB 把整库 SQL 写到 w。内存只保留当前行与一小批 INSERT。
func DumpDB(ctx context.Context, w io.Writer, sess engine.Session, opt DumpOptions,
	progress func(DumpProgress)) (DumpResult, error) {
	opt = normalizeDumpOptions(opt)
	if sess == nil {
		return DumpResult{}, errors.New("dump: nil session")
	}
	cw := &countingWriter{w: w}
	bw := bufio.NewWriterSize(cw, 1<<20)
	res, err := dumpDB(ctx, bw, sess, opt, progress)
	if err != nil {
		return res, err
	}
	if err := bw.Flush(); err != nil {
		return res, err
	}
	res.Bytes = cw.n
	return res, nil
}

func normalizeDumpOptions(opt DumpOptions) DumpOptions {
	if opt.Mode != DumpStructure && opt.Mode != DumpData && opt.Mode != DumpBoth {
		opt.Mode = DumpBoth
	}
	if opt.BatchRows <= 0 {
		opt.BatchRows = DefaultDumpBatchRows
	}
	if len(opt.Schemas) == 0 {
		opt.Schemas = []string{""}
	}
	return opt
}

func dumpDB(ctx context.Context, w io.Writer, sess engine.Session, opt DumpOptions,
	progress func(DumpProgress)) (DumpResult, error) {
	meta, ok := engine.Meta(opt.Kind)
	if !ok {
		return DumpResult{}, fmt.Errorf("dump: unknown data source kind %q", opt.Kind)
	}
	if !meta.Dump {
		return DumpResult{}, fmt.Errorf("dump: %s does not support SQL dumps", opt.Kind)
	}
	if progress != nil {
		progress(DumpProgress{Phase: "planning", Total: 0, TableTotal: 0})
	}
	plan, err := buildDumpPlan(ctx, sess, meta, opt)
	if err != nil {
		return DumpResult{}, err
	}
	if err := writeHeader(w, opt); err != nil {
		return DumpResult{}, err
	}
	if err := writePreamble(w, opt); err != nil {
		return DumpResult{}, err
	}
	result := DumpResult{Tables: len(plan.tables)}
	total := len(plan.pre) + len(plan.post)
	if opt.Mode != DumpStructure {
		total += len(plan.tables)
	}
	idx := 0
	report := func(phase, schema, name string, kind engine.ObjectKind, tables int, rows int64) {
		if progress == nil {
			return
		}
		progress(DumpProgress{
			Phase: phase, Schema: schema, Object: name, ObjectKind: kind,
			Index: idx, Total: total, Tables: tables, TableTotal: len(plan.tables),
			Rows: rows, Bytes: 0,
		})
	}
	var deferred []string
	if opt.Mode != DumpData {
		for _, o := range plan.pre {
			idx++
			report("structure", o.schema, o.obj.Name, o.kind, 0, result.Rows)
			if err := writeObjectDDL(ctx, w, sess, opt.Kind, meta, o, &deferred); err != nil {
				return result, err
			}
		}
		// 序列的 OWNED BY 依赖表已存在：CREATE SEQUENCE 必须在前，
		// ALTER SEQUENCE ... OWNED BY 放到表建好之后。
		for _, stmt := range deferred {
			if _, err := io.WriteString(w, stmt+"\n"); err != nil {
				return result, err
			}
		}
	}
	if opt.Mode != DumpStructure && len(plan.tables) > 0 {
		// MySQL 的 TIMESTAMP 会按会话时区做转换；导出会话也固定 UTC，
		// 与文件前缀的 SET TIME_ZONE 保持一致。
		if engine.Family(opt.Kind) == "mysql" {
			if _, err := sess.RunStatement(ctx, "SET TIME_ZONE='+00:00'"); err != nil {
				return result, fmt.Errorf("dump: set time zone: %w", err)
			}
		}
		if dumpUsesTransaction(opt.Kind) {
			if _, err := io.WriteString(w, "BEGIN;\n"); err != nil {
				return result, err
			}
		}
		for i, t := range plan.tables {
			idx++
			report("data", t.schema, t.obj.Name, engine.ObjectTable, i, result.Rows)
			n, err := writeTableData(ctx, w, sess, opt, t, func(rows int64) {
				report("data", t.schema, t.obj.Name, engine.ObjectTable, i, rows)
			})
			if err != nil {
				return result, err
			}
			result.Rows += n
		}
		if dumpUsesTransaction(opt.Kind) {
			if _, err := io.WriteString(w, "COMMIT;\n"); err != nil {
				return result, err
			}
		}
		if sv, ok := sess.(engine.SequenceValuer); ok && opt.Mode != DumpStructure {
			for _, schema := range opt.Schemas {
				values, err := sv.SequenceValues(ctx, schema)
				if err != nil {
					return result, err
				}
				for _, v := range values {
					if restorer, ok := sess.(engine.SequenceRestorer); ok {
						if stmt := strings.TrimSpace(restorer.RestoreSequenceSQL(v)); stmt != "" {
							if _, err := io.WriteString(w, stmt+";\n"); err != nil {
								return result, err
							}
							continue
						}
					}
					seq := quoteSQLString(opt.Kind, qualifiedName(opt.Kind, v.Schema, v.Name))
					if _, err := fmt.Fprintf(w, "SELECT pg_catalog.setval(%s, %d, %t);\n", seq, v.Last, v.Called); err != nil {
						return result, err
					}
				}
			}
		}
	}
	if opt.Mode != DumpData {
		for _, o := range plan.post {
			idx++
			report("structure", o.schema, o.obj.Name, o.kind, 0, result.Rows)
			if err := writeObjectDDL(ctx, w, sess, opt.Kind, meta, o, nil); err != nil {
				return result, err
			}
		}
	}
	if err := writeFooter(w, opt); err != nil {
		return result, err
	}
	if progress != nil {
		progress(DumpProgress{Phase: "finishing", Index: idx, Total: total, Tables: len(plan.tables), TableTotal: len(plan.tables), Rows: result.Rows})
	}
	return result, nil
}

func buildDumpPlan(ctx context.Context, sess engine.Session, meta engine.DriverMeta, opt DumpOptions) (dumpPlan, error) {
	var plan dumpPlan
	structure := opt.Mode != DumpData
	data := opt.Mode != DumpStructure
	for _, schema := range opt.Schemas {
		for _, kind := range dumpAllKinds {
			if kind == engine.ObjectIndex && meta.TableDDLIncludesIndexes {
				continue
			}
			if !dumpKindEnabled(meta, kind, structure || (data && kind == engine.ObjectTable)) {
				continue
			}
			objs, err := listDumpObjects(ctx, sess, schema, kind)
			if err != nil {
				return dumpPlan{}, fmt.Errorf("dump: list %s in %q: %w", kind, schema, err)
			}
			sort.SliceStable(objs, func(i, j int) bool {
				if objs[i].Name != objs[j].Name {
					return objs[i].Name < objs[j].Name
				}
				return objs[i].Owner < objs[j].Owner
			})
			for _, obj := range objs {
				o := dumpObject{schema: schema, kind: kind, obj: obj}
				if kind == engine.ObjectTable {
					plan.tables = append(plan.tables, o)
				}
				if !structure {
					continue
				}
				if kind == engine.ObjectTable || containsKind(dumpPreKinds, kind) {
					plan.pre = append(plan.pre, o)
				} else {
					plan.post = append(plan.post, o)
				}
			}
		}
	}
	plan.tables = orderDumpTables(ctx, sess, plan.tables)
	// 表 DDL 也按外键依赖顺序输出（MySQL 的 CREATE TABLE 带外键，父表必须先建）。
	if len(plan.tables) > 0 {
		byKey := make(map[string]dumpObject, len(plan.tables))
		for _, t := range plan.tables {
			byKey[dumpTableKey(t.schema, t.obj.Name)] = t
		}
		for i, o := range plan.pre {
			if o.kind == engine.ObjectTable {
				if t, ok := byKey[dumpTableKey(o.schema, o.obj.Name)]; ok {
					plan.pre[i] = t
				}
			}
		}
	}
	return plan, nil
}

func dumpKindEnabled(meta engine.DriverMeta, kind engine.ObjectKind, need bool) bool {
	if !need {
		return false
	}
	for _, ot := range meta.ObjectTypes {
		if ot.Kind != kind {
			continue
		}
		return ot.DDL || kind == engine.ObjectTable
	}
	return false
}

func containsKind(kinds []engine.ObjectKind, kind engine.ObjectKind) bool {
	for _, k := range kinds {
		if k == kind {
			return true
		}
	}
	return false
}

func listDumpObjects(ctx context.Context, sess engine.Session, schema string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	if _, ok := sess.(engine.PagedObjectLister); !ok {
		return engine.ObjectsOf(ctx, sess, schema, kind)
	}
	var out []engine.DBObject
	for offset := 0; ; {
		page, err := engine.ObjectsPageOf(ctx, sess, schema, kind, offset, dumpPageSize)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < dumpPageSize {
			break
		}
		offset += len(page)
	}
	return out, nil
}

// orderDumpTables 用外键依赖给数据表排序；失败或成环时回退到名称序。
func orderDumpTables(ctx context.Context, sess engine.Session, tables []dumpObject) []dumpObject {
	if len(tables) < 2 {
		return tables
	}
	keys := make([]string, len(tables))
	byKey := make(map[string]int, len(tables))
	for i, t := range tables {
		k := dumpTableKey(t.schema, t.obj.Name)
		keys[i] = k
		byKey[k] = i
	}
	adj := make([][]int, len(tables))
	indeg := make([]int, len(tables))
	for i, t := range tables {
		fks, err := engine.ForeignKeysOf(ctx, sess, t.schema, t.obj.Name)
		if err != nil {
			continue
		}
		for _, fk := range fks {
			refSchema := fk.RefSchema
			if refSchema == "" {
				refSchema = t.schema
			}
			j, ok := byKey[dumpTableKey(refSchema, fk.RefTable)]
			if !ok || j == i {
				continue
			}
			adj[j] = append(adj[j], i)
			indeg[i]++
		}
	}
	h := &tableHeap{keys: keys}
	for i := range tables {
		if indeg[i] == 0 {
			heap.Push(h, i)
		}
	}
	out := make([]dumpObject, 0, len(tables))
	seen := make([]bool, len(tables))
	for h.Len() > 0 {
		i := heap.Pop(h).(int)
		if seen[i] {
			continue
		}
		seen[i] = true
		out = append(out, tables[i])
		for _, j := range adj[i] {
			indeg[j]--
			if indeg[j] == 0 {
				heap.Push(h, j)
			}
		}
	}
	if len(out) < len(tables) {
		var rest []int
		for i := range tables {
			if !seen[i] {
				rest = append(rest, i)
			}
		}
		sort.Slice(rest, func(i, j int) bool { return keys[rest[i]] < keys[rest[j]] })
		for _, i := range rest {
			out = append(out, tables[i])
		}
	}
	return out
}

func dumpTableKey(schema, table string) string { return schema + "\x00" + table }

type tableHeap struct {
	indices []int
	keys    []string
}

func (h tableHeap) Len() int           { return len(h.indices) }
func (h tableHeap) Less(i, j int) bool { return h.keys[h.indices[i]] < h.keys[h.indices[j]] }
func (h tableHeap) Swap(i, j int)      { h.indices[i], h.indices[j] = h.indices[j], h.indices[i] }
func (h *tableHeap) Push(x any)        { h.indices = append(h.indices, x.(int)) }
func (h *tableHeap) Pop() any {
	old := h.indices
	n := len(old)
	x := old[n-1]
	h.indices = old[:n-1]
	return x
}

func writeHeader(w io.Writer, opt DumpOptions) error {
	schemas := strings.Join(opt.Schemas, ", ")
	if schemas == "" {
		schemas = "(default)"
	}
	mode := "structure+data"
	switch opt.Mode {
	case DumpStructure:
		mode = "structure"
	case DumpData:
		mode = "data"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "-- db-g database dump\n")
	fmt.Fprintf(&b, "-- Generated: %s\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(&b, "-- Source: %s\n", opt.Kind)
	fmt.Fprintf(&b, "-- Schemas: %s\n", schemas)
	fmt.Fprintf(&b, "-- Mode: %s\n", mode)
	fmt.Fprintf(&b, "-- WARNING: each table is read separately; this is not a consistent snapshot.\n\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func writePreamble(w io.Writer, opt DumpOptions) error {
	var b strings.Builder
	switch engine.Family(opt.Kind) {
	case "sqlite":
		if opt.Kind != "rqlite" {
			b.WriteString("PRAGMA foreign_keys=OFF;\n")
		}
	case "mysql":
		b.WriteString("SET NAMES utf8mb4;\n")
		b.WriteString("SET FOREIGN_KEY_CHECKS=0;\n")
		b.WriteString("SET UNIQUE_CHECKS=0;\n")
		b.WriteString("SET SQL_MODE='NO_AUTO_VALUE_ON_ZERO';\n")
		b.WriteString("SET TIME_ZONE='+00:00';\n")
	case "postgres":
		b.WriteString("SET client_encoding='UTF8';\n")
		b.WriteString("SET standard_conforming_strings=on;\n")
		b.WriteString("SET statement_timeout=0;\n")
		b.WriteString("SET check_function_bodies=false;\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeFooter(w io.Writer, opt DumpOptions) error {
	var b strings.Builder
	switch engine.Family(opt.Kind) {
	case "sqlite":
		if opt.Kind != "rqlite" {
			b.WriteString("PRAGMA foreign_keys=ON;\n")
		}
	case "mysql":
		b.WriteString("SET FOREIGN_KEY_CHECKS=1;\n")
		b.WriteString("SET UNIQUE_CHECKS=1;\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func dumpUsesTransaction(kind string) bool { return kind != "rqlite" }

func writeObjectDDL(ctx context.Context, w io.Writer, sess engine.Session, kind string, meta engine.DriverMeta, o dumpObject, deferred *[]string) error {
	if o.kind == engine.ObjectIndex {
		primary, err := indexIsPrimary(ctx, sess, o)
		if err == nil && primary {
			return nil
		}
	}
	ddl, err := engine.ObjectDDLOf(ctx, sess, o.schema, o.obj)
	if err != nil {
		if ue, ok := engine.AsUserError(err); ok {
			switch ue.Code {
			case engine.ErrDDLUnsupported:
				return nil
			case engine.ErrDDLNotFound:
				if o.kind == engine.ObjectIndex {
					return nil
				}
			}
		}
		return fmt.Errorf("dump %s %s.%s: %w", o.kind, o.schema, o.obj.Name, err)
	}
	ddl = strings.TrimRight(ddl, " \t\r\n;")
	if ddl == "" {
		return nil
	}
	if o.kind == engine.ObjectSequence && engine.Family(kind) == "postgres" {
		if i := strings.LastIndex(strings.ToUpper(ddl), " OWNED BY "); i >= 0 && deferred != nil {
			owned := strings.TrimSpace(ddl[i+len(" OWNED BY "):])
			create := strings.TrimSpace(ddl[:i])
			if create != "" {
				if _, err := io.WriteString(w, create+";\n"); err != nil {
					return err
				}
			}
			if owned != "" {
				*deferred = append(*deferred, fmt.Sprintf("ALTER SEQUENCE %s OWNED BY %s;",
					qualifiedName(kind, o.schema, o.obj.Name), owned))
			}
			return nil
		}
	}
	if engine.Family(kind) == "mysql" && mysqlNeedsDelimiter(o.kind) {
		delim := mysqlDelimiter(ddl)
		_, err = fmt.Fprintf(w, "DELIMITER %s\n%s%s\nDELIMITER ;\n", delim, ddl, delim)
		return err
	}
	_, err = io.WriteString(w, ddl+";\n")
	return err
}

func indexIsPrimary(ctx context.Context, sess engine.Session, o dumpObject) (bool, error) {
	if o.obj.Owner == "" {
		return false, nil
	}
	idxs, err := engine.IndexesOf(ctx, sess, o.schema, o.obj.Owner)
	if err != nil {
		return false, err
	}
	for _, idx := range idxs {
		if idx.Name == o.obj.Name {
			return idx.Primary, nil
		}
	}
	return false, nil
}

func mysqlNeedsDelimiter(kind engine.ObjectKind) bool {
	switch kind {
	case engine.ObjectTrigger, engine.ObjectFunction, engine.ObjectProcedure, engine.ObjectEvent:
		return true
	}
	return false
}

func mysqlDelimiter(ddl string) string {
	for _, d := range []string{"$$", "//", "$dbg$"} {
		if !strings.Contains(ddl, d) {
			return d
		}
	}
	return "$$dbg$$"
}

func qualifiedName(kind, schema, table string) string {
	if schema == "" || engine.Family(kind) == "sqlite" {
		return engine.QuoteIdent(kind, table)
	}
	return engine.QuoteIdent(kind, schema) + "." + engine.QuoteIdent(kind, table)
}

func writeTableData(ctx context.Context, w io.Writer, sess engine.Session, opt DumpOptions, t dumpObject,
	progress func(int64)) (int64, error) {
	cols, err := engine.ColumnsOf(ctx, sess, t.schema, t.obj.Name)
	if err != nil {
		return 0, fmt.Errorf("dump columns %s.%s: %w", t.schema, t.obj.Name, err)
	}
	names := make([]string, 0, len(cols))
	types := make([]string, 0, len(cols))
	for _, c := range cols {
		if c.Generated {
			continue
		}
		names = append(names, c.Name)
		types = append(types, c.Type)
	}
	if len(names) == 0 {
		return 0, nil
	}
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = engine.QuoteIdent(opt.Kind, name)
	}
	query := "SELECT " + strings.Join(quoted, ", ") + " FROM " + qualifiedName(opt.Kind, t.schema, t.obj.Name)
	streamer, ok := sess.(engine.RowStreamer)
	if !ok {
		return 0, errors.New("dump: session does not support streaming")
	}
	batch := &insertBatch{w: w, kind: opt.Kind, target: qualifiedName(opt.Kind, t.schema, t.obj.Name),
		names: names, types: types, maxRows: opt.BatchRows}
	var rows int64
	last := time.Now()
	err = streamer.Stream(ctx, query, nil, func(row []any) error {
		if err := batch.add(row); err != nil {
			return err
		}
		rows++
		if progress != nil && (rows%500 == 0 || time.Since(last) >= 200*time.Millisecond) {
			last = time.Now()
			progress(rows)
		}
		return nil
	})
	if err != nil {
		return rows, fmt.Errorf("dump data %s.%s: %w", t.schema, t.obj.Name, err)
	}
	if err := batch.flush(); err != nil {
		return rows, err
	}
	if progress != nil {
		progress(rows)
	}
	return rows, nil
}

type insertBatch struct {
	w       io.Writer
	kind    string
	target  string
	names   []string
	types   []string
	rows    [][]any
	bytes   int
	maxRows int
}

func (b *insertBatch) add(row []any) error {
	cp := make([]any, len(b.names))
	for i := range cp {
		if i < len(row) {
			cp[i] = row[i]
		}
	}
	b.rows = append(b.rows, cp)
	b.bytes += 32
	if len(b.rows) >= b.maxRows || b.bytes >= dumpMaxStatementBytes {
		return b.flush()
	}
	return nil
}

func (b *insertBatch) flush() error {
	if len(b.rows) == 0 {
		return nil
	}
	quoted := make([]string, len(b.names))
	for i, name := range b.names {
		quoted[i] = engine.QuoteIdent(b.kind, name)
	}
	var sb strings.Builder
	sb.WriteString("INSERT INTO ")
	sb.WriteString(b.target)
	sb.WriteString(" (")
	sb.WriteString(strings.Join(quoted, ", "))
	sb.WriteString(") VALUES\n")
	for i, row := range b.rows {
		if i > 0 {
			sb.WriteString(",\n")
		}
		sb.WriteByte('(')
		for j := range b.names {
			if j > 0 {
				sb.WriteString(", ")
			}
			var v any
			if j < len(row) {
				v = row[j]
			}
			sb.WriteString(QuoteDumpValue(b.kind, b.types[j], v))
		}
		sb.WriteByte(')')
	}
	sb.WriteString(";\n")
	b.rows = b.rows[:0]
	b.bytes = 0
	_, err := io.WriteString(b.w, sb.String())
	return err
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
