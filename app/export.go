package app

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"db-g/engine"
)

// QuoteIdent 按数据源方言引用标识符（与各驱动共用 engine 的同一实现）。
func QuoteIdent(kind, name string) string {
	return engine.QuoteIdent(kind, name)
}

// QuoteValue 把值渲染成标准 SQL 字面量；没有方言信息时按 SQLite/PostgreSQL 处理。
func QuoteValue(v any) string { return QuoteValueFor("", v) }

// QuoteValueFor 按数据源方言渲染 SQL 字面量。
// MySQL/ClickHouse 的字符串支持反斜杠转义，必须把 JSON 里的 \ 和 \" 再转义一层；
// PostgreSQL/SQLite 默认把反斜杠当普通字符，只能双写单引号。
func QuoteValueFor(kind string, v any) string {
	return QuoteValueForType(kind, "", v)
}

// MySQLDateTimeType 报告 DatabaseTypeName 是否是 MySQL 的 DATETIME/TIMESTAMP。
// 只看 time.Time 无法区分 DATE：ParseTime 下 MySQL 的 DATE 也会解析成 time.Time。
func MySQLDateTimeType(dbType string) bool {
	switch strings.ToUpper(strings.TrimSpace(dbType)) {
	case "DATETIME", "TIMESTAMP":
		return true
	}
	return false
}

// MySQLDateTimeText 把时间渲染成 MySQL 惯用的字面量：YYYY-MM-DD HH:MM:SS[.ffffff]。
// 有小微秒时最多保留 6 位并去掉尾零（MySQL 的小数秒精度上限是 6）。
func MySQLDateTimeText(t time.Time) string {
	if t.IsZero() {
		return "0000-00-00 00:00:00"
	}
	if t.Nanosecond() != 0 {
		return t.Format("2006-01-02 15:04:05.999999")
	}
	return t.Format("2006-01-02 15:04:05")
}

// QuoteValueForType 在 QuoteValueFor 基础上带列类型：MySQL DATETIME/TIMESTAMP
// 用 "YYYY-MM-DD HH:MM:SS" 字面量，其余情况保持原行为。
func QuoteValueForType(kind, dbType string, v any) string {
	if kind == "mysql" && MySQLDateTimeType(dbType) {
		if t, ok := v.(time.Time); ok {
			return quoteSQLString(kind, MySQLDateTimeText(t))
		}
	}
	switch t := v.(type) {
	case nil:
		return "NULL"
	case string:
		return quoteSQLString(kind, t)
	case []byte:
		if utf8.Valid(t) && !hasControl(t) {
			return QuoteValueForType(kind, dbType, string(t))
		}
		return "NULL"
	case bool:
		if t {
			return "1"
		}
		return "0"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(t)
	case float32:
		return fmt.Sprintf("%v", t)
	case float64:
		return fmt.Sprintf("%v", t)
	case time.Time:
		return quoteSQLString(kind, t.Format(time.RFC3339Nano))
	default:
		return quoteSQLString(kind, fmt.Sprint(t))
	}
}

// quoteSQLString 生成字符串字面量。MySQL/ClickHouse 先转义反斜杠与控制字符，
// 再双写单引号；PostgreSQL/SQLite 只双写单引号，保留 JSON 里的反斜杠。
func quoteSQLString(kind, s string) string {
	return engine.QuoteString(kind, s)
}

// InsertStatement 生成一条 INSERT（不带列类型）。
func InsertStatement(kind, table string, cols []string, row []any) string {
	return InsertStatementFor(kind, table, cols, nil, row)
}

// InsertStatementFor 生成一条 INSERT；types 与 cols 对齐，供 MySQL 时间列选对字面量。
func InsertStatementFor(kind, table string, cols, types []string, row []any) string {
	quoted := make([]string, len(cols))
	values := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = QuoteIdent(kind, c)
		switch {
		case i >= len(row):
			values[i] = "NULL"
		case i < len(types):
			values[i] = QuoteValueForType(kind, types[i], row[i])
		default:
			values[i] = QuoteValueFor(kind, row[i])
		}
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s);",
		QuoteIdent(kind, table), strings.Join(quoted, ", "), strings.Join(values, ", "))
}

func hasControl(b []byte) bool {
	for _, c := range b {
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
			return true
		}
	}
	return false
}

// exportText 是导出用的文本：文本字节为原文，二进制给 base64。
func exportText(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		if utf8.Valid(t) && !hasControl(t) {
			return string(t)
		}
		return "base64:" + base64.StdEncoding.EncodeToString(t)
	case string:
		return t
	case time.Time:
		return t.Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(t)
	}
}

// jsonValue 把单元格转成 JSON 友好的值。
func jsonValue(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		if utf8.Valid(t) && !hasControl(t) {
			return string(t)
		}
		return "base64:" + base64.StdEncoding.EncodeToString(t)
	case time.Time:
		return t.Format(time.RFC3339Nano)
	default:
		return t
	}
}

// ExportWriters 是一组流式写出器：先 Start 列名，再逐行 Row，最后 Close。
type ExportWriters interface {
	Start(cols []string) error
	Row(row []any) error
	Close() error
}

// NewExportWriter 按格式创建写出器（csv/json/jsonl/insert）。
func NewExportWriter(w io.Writer, format, kind, table string, opt ExportOptions) ExportWriters {
	opt = NormalizeExportOptions(opt)
	bw := bufio.NewWriter(w)
	switch format {
	case "json":
		return &jsonWriter{w: bw}
	case "jsonl":
		return &jsonlWriter{w: bw}
	case "insert":
		return &insertWriter{w: bw, kind: kind, table: table}
	default:
		return &csvWriter{w: bw, delimiter: opt.Delimiter, quote: opt.Quote, header: opt.Header}
	}
}

// csvWriter 自己写 CSV，因为 encoding/csv 不支持自定义引用符。
type csvWriter struct {
	w         *bufio.Writer
	delimiter rune
	quote     rune
	header    bool
}

func (c *csvWriter) Start(cols []string) error {
	if !c.header {
		return nil
	}
	return c.writeRecord(cols)
}

func (c *csvWriter) Row(row []any) error {
	rec := make([]string, len(row))
	for i, v := range row {
		rec[i] = exportText(v)
	}
	return c.writeRecord(rec)
}

func (c *csvWriter) writeRecord(rec []string) error {
	for i, field := range rec {
		if i > 0 {
			if _, err := c.w.WriteRune(c.delimiter); err != nil {
				return err
			}
		}
		if err := c.writeField(field); err != nil {
			return err
		}
	}
	return c.w.WriteByte('\n')
}

func (c *csvWriter) writeField(field string) error {
	if !csvFieldNeedsQuotes(field, c.delimiter, c.quote) {
		_, err := c.w.WriteString(field)
		return err
	}
	if _, err := c.w.WriteRune(c.quote); err != nil {
		return err
	}
	for _, r := range field {
		if r == c.quote {
			if _, err := c.w.WriteRune(c.quote); err != nil {
				return err
			}
		}
		if _, err := c.w.WriteRune(r); err != nil {
			return err
		}
	}
	_, err := c.w.WriteRune(c.quote)
	return err
}

// csvFieldNeedsQuotes 与 encoding/csv 的规则一致，只是引用符可配置。
func csvFieldNeedsQuotes(field string, delimiter, quote rune) bool {
	if field == "" {
		return false
	}
	if field == `\.` {
		return true
	}
	for _, r := range field {
		if r == delimiter || r == quote || r == '\r' || r == '\n' {
			return true
		}
	}
	first, _ := utf8.DecodeRuneInString(field)
	return unicode.IsSpace(first)
}

func (c *csvWriter) Close() error { return c.w.Flush() }

type jsonWriter struct {
	w     *bufio.Writer
	cols  []string
	first bool
	init  bool
}

func (j *jsonWriter) Start(cols []string) error {
	j.cols, j.first = cols, true
	_, err := j.w.WriteString("[\n")
	return err
}
func (j *jsonWriter) Row(row []any) error {
	m := make(map[string]any, len(j.cols))
	for i, c := range j.cols {
		if i < len(row) {
			m[c] = jsonValue(row[i])
		} else {
			m[c] = nil
		}
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if !j.first {
		if _, err := j.w.WriteString(",\n"); err != nil {
			return err
		}
	}
	j.first = false
	_, err = j.w.Write(data)
	return err
}
func (j *jsonWriter) Close() error {
	if _, err := j.w.WriteString("\n]\n"); err != nil {
		return err
	}
	return j.w.Flush()
}

// jsonlWriter 每行一个 JSON 对象，适合大结果集的流式消费。
type jsonlWriter struct {
	w    *bufio.Writer
	cols []string
}

func (j *jsonlWriter) Start(cols []string) error { j.cols = cols; return nil }
func (j *jsonlWriter) Row(row []any) error {
	m := make(map[string]any, len(j.cols))
	for i, c := range j.cols {
		if i < len(row) {
			m[c] = jsonValue(row[i])
		} else {
			m[c] = nil
		}
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if _, err := j.w.Write(data); err != nil {
		return err
	}
	return j.w.WriteByte('\n')
}
func (j *jsonlWriter) Close() error { return j.w.Flush() }

type insertWriter struct {
	w     *bufio.Writer
	kind  string
	table string
	cols  []string
}

func (i *insertWriter) Start(cols []string) error { i.cols = cols; return nil }
func (i *insertWriter) Row(row []any) error {
	_, err := i.w.WriteString(InsertStatement(i.kind, i.table, i.cols, row) + "\n")
	return err
}
func (i *insertWriter) Close() error { return i.w.Flush() }

// ExportRows 把已加载的结果写到文件（format: csv/json/jsonl/insert）。
func ExportRows(path, format, kind, table string, cols []string, rows [][]any, opt ExportOptions) (int, error) {
	opt = NormalizeExportOptions(opt)
	if opt.Limit > 0 && len(rows) > opt.Limit {
		rows = rows[:opt.Limit]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	w := NewExportWriter(f, format, kind, table, opt)
	if err := w.Start(cols); err != nil {
		return 0, err
	}
	for _, row := range rows {
		if err := w.Row(row); err != nil {
			return 0, err
		}
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// StreamFn 是 RowStreamer 的调用形态（便于测试注入）。
type StreamFn func(onColumns func([]string) error, onRow func([]any) error) error

// errExportLimit 让流式导出在达到行数上限时停止读取；对调用方不可见。
var errExportLimit = errors.New("export row limit reached")

// ExportStream 全量流式导出：边读边写，内存只留当前行。
func ExportStream(path, format, kind, table string, opt ExportOptions, stream StreamFn) (int, error) {
	opt = NormalizeExportOptions(opt)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	w := NewExportWriter(f, format, kind, table, opt)
	n := 0
	err = stream(func(cols []string) error { return w.Start(cols) }, func(row []any) error {
		if opt.Limit > 0 && n >= opt.Limit {
			return errExportLimit
		}
		n++
		return w.Row(row)
	})
	if errors.Is(err, errExportLimit) {
		err = nil
	}
	if err != nil {
		return n, err
	}
	return n, w.Close()
}
