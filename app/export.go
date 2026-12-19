package app

import (
	"bufio"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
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

// TimeShape 是按列类型归类的时间形态：日期、时间、日期时间。
type TimeShape int

const (
	TimeShapeNone TimeShape = iota
	TimeShapeDate
	TimeShapeTime
	TimeShapeDateTime
)

// TimeShapeOf 从 DatabaseTypeName 判断时间类型；兼容 MySQL、PostgreSQL、
// ClickHouse 与 SQLite 的常见声明（DATETIME(3)、TIMESTAMPTZ、DateTime64(3) 等）。
func TimeShapeOf(dbType string) TimeShape {
	s := strings.ToUpper(strings.TrimSpace(dbType))
	if s == "" {
		return TimeShapeNone
	}
	// ClickHouse 可能返回 Nullable(DateTime64(3)) 这类包装。
	for {
		lower := strings.ToLower(s)
		open := strings.IndexByte(s, '(')
		switch {
		case open > 0 && strings.HasSuffix(s, ")") &&
			(strings.HasPrefix(lower, "nullable(") || strings.HasPrefix(lower, "lowcardinality(")):
			s = strings.TrimSpace(s[open+1 : len(s)-1])
			continue
		}
		break
	}
	if i := strings.IndexByte(s, '('); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	switch {
	case strings.Contains(s, "TIMESTAMP"), strings.Contains(s, "DATETIME"):
		return TimeShapeDateTime
	case s == "DATE" || s == "DATE32":
		return TimeShapeDate
	case strings.HasPrefix(s, "TIME"):
		return TimeShapeTime
	}
	return TimeShapeNone
}

// formatTimeShape 输出 SQL 友好的时间文本：日期 2006-01-02、时间 15:04:05[.mmm]、
// 日期时间 2006-01-02 15:04:05[.mmm]。有毫秒才带三位小数，不带时区。
func formatTimeShape(shape TimeShape, t time.Time) string {
	millis := t.Nanosecond() / int(time.Millisecond)
	fraction := ""
	if millis != 0 {
		fraction = fmt.Sprintf(".%03d", millis)
	}
	switch shape {
	case TimeShapeDate:
		return t.Format("2006-01-02")
	case TimeShapeTime:
		return t.Format("15:04:05") + fraction
	default:
		return t.Format("2006-01-02 15:04:05") + fraction
	}
}

// parseTimeShape 解析驱动可能返回的时间字符串；日期/时间/日期时间都接受常见的
// 空格、T 分隔与带时区写法，输出时统一丢掉时区。
func parseTimeShape(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	layouts := []string{
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02",
		"15:04:05.999999999",
		"15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// TimeTextFor 把时间列的值渲染成可直接粘进 SQL 的文本。
// dbType 为空但值是 time.Time 时按日期时间处理；字符串只在类型明确时解析。
func TimeTextFor(kind, dbType string, v any) (string, bool) {
	return TimeTextForShape(kind, TimeShapeOf(dbType), v)
}

// TimeTextForShape 同 TimeTextFor，但列类型已经由调用方预解析成 TimeShape：
// 结果表格每格都会渲染，避免逐格重复 TrimSpace/ToUpper 列类型名。
func TimeTextForShape(kind string, shape TimeShape, v any) (string, bool) {
	switch t := v.(type) {
	case time.Time:
		if shape == TimeShapeNone {
			shape = TimeShapeDateTime
		}
		if engine.Family(kind) == "mysql" && shape == TimeShapeDateTime && t.IsZero() {
			return "0000-00-00 00:00:00", true
		}
		return formatTimeShape(shape, t), true
	case string:
		if shape == TimeShapeNone {
			return "", false
		}
		parsed, ok := parseTimeShape(t)
		if !ok {
			return "", false
		}
		return formatTimeShape(shape, parsed), true
	case []byte:
		if shape == TimeShapeNone || !utf8.Valid(t) {
			return "", false
		}
		parsed, ok := parseTimeShape(string(t))
		if !ok {
			return "", false
		}
		return formatTimeShape(shape, parsed), true
	}
	return "", false
}

// timeTypeHasZone 报告列类型本身是否保留时区信息。
// MySQL TIMESTAMP 只存 UTC 瞬时、不保存原时区，因此不算。
func timeTypeHasZone(kind, dbType string) bool {
	s := strings.ToUpper(strings.TrimSpace(dbType))
	if strings.Contains(s, "TIMESTAMPTZ") || strings.Contains(s, "TIMETZ") ||
		strings.Contains(s, "WITH TIME ZONE") {
		return true
	}
	return kind == "clickhouse" && strings.Contains(s, "DATETIME")
}

// stringHasTimeZone 判断时间字符串是否显式带 Z / ±HH:MM / ±HHMM。
func stringHasTimeZone(s string) bool {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "Z") {
		return true
	}
	allDigits := func(v string) bool {
		if v == "" {
			return false
		}
		for _, r := range v {
			if r < '0' || r > '9' {
				return false
			}
		}
		return true
	}
	if n := len(s); n >= 6 {
		tail := s[n-6:]
		if (tail[0] == '+' || tail[0] == '-') && tail[3] == ':' &&
			allDigits(tail[1:3]) && allDigits(tail[4:6]) {
			return true
		}
	}
	if n := len(s); n >= 5 {
		tail := s[n-5:]
		if (tail[0] == '+' || tail[0] == '-') && allDigits(tail[1:5]) {
			return true
		}
	}
	return false
}

// formatTimeZone 输出 UTC 偏移；有命名时区时附带名称（如 Asia/Shanghai）。
func formatTimeZone(t time.Time, withName bool) string {
	name, offset := t.Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	base := "UTC"
	if offset != 0 {
		base = fmt.Sprintf("UTC%s%02d:%02d", sign, offset/3600, (offset%3600)/60)
	}
	loc := t.Location().String()
	if !withName {
		return base
	}
	if loc != "" && loc != "UTC" && loc != "Local" && loc != base {
		return base + " (" + loc + ")"
	}
	if name != "" && name != "UTC" && name != "Local" {
		return base + " (" + name + ")"
	}
	return base
}

// TimeZoneHint 返回时间值所属的 UTC 偏移提示；列类型或字符串本身不带时区时
// 返回 false。只用于查看器提示，不参与复制文本。
func TimeZoneHint(kind, dbType string, v any) (string, bool) {
	aware := timeTypeHasZone(kind, dbType)
	switch t := v.(type) {
	case time.Time:
		if !aware {
			return "", false
		}
		return formatTimeZone(t, true), true
	case string:
		if !stringHasTimeZone(t) {
			return "", false
		}
		parsed, ok := parseTimeShape(t)
		if !ok {
			return "", false
		}
		return formatTimeZone(parsed, false), true
	case []byte:
		if !utf8.Valid(t) || !stringHasTimeZone(string(t)) {
			return "", false
		}
		parsed, ok := parseTimeShape(string(t))
		if !ok {
			return "", false
		}
		return formatTimeZone(parsed, false), true
	}
	return "", false
}

// QuoteValueForType 在 QuoteValueFor 基础上带列类型：时间列用 SQL 友好字面量，
// 二进制列用可重放的十六进制字面量。
func QuoteValueForType(kind, dbType string, v any) string {
	return QuoteDumpValue(kind, dbType, v)
}

// QuoteDumpValue 按列类型和方言生成可重放的 SQL 字面量，供整库导出使用。
// 与 QuoteValueFor 的区别是二进制 []byte 不再变成 NULL，而是按方言写十六进制。
func QuoteDumpValue(kind, dbType string, v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case string:
		return quoteSQLString(kind, t)
	case []byte:
		if !isBinaryColumn(dbType) && utf8.Valid(t) && !hasControl(t) {
			return quoteSQLString(kind, string(t))
		}
		return binaryLiteral(kind, t)
	case bool:
		if engine.Family(kind) == "postgres" {
			if t {
				return "TRUE"
			}
			return "FALSE"
		}
		if t {
			return "1"
		}
		return "0"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(t)
	case float32:
		return dumpFloat(kind, 32, float64(t))
	case float64:
		return dumpFloat(kind, 64, t)
	case time.Time:
		if s, ok := dumpTimeText(kind, dbType, t); ok {
			return quoteSQLString(kind, s)
		}
		return quoteSQLString(kind, t.Format("2006-01-02 15:04:05.999999"))
	default:
		return quoteSQLString(kind, fmt.Sprint(t))
	}
}

// isBinaryColumn 报告声明类型是否二进制列（BLOB/BYTEA/VARBINARY/...）。
func isBinaryColumn(dbType string) bool {
	up := strings.ToUpper(strings.TrimSpace(dbType))
	for _, p := range []string{"BLOB", "BYTEA", "BINARY", "VARBINARY", "RAW", "BYTES"} {
		if strings.Contains(up, p) {
			return true
		}
	}
	return false
}

// binaryLiteral 把字节串写成各方言可重放的十六进制字面量。
func binaryLiteral(kind string, b []byte) string {
	hexText := hex.EncodeToString(b)
	switch engine.Family(kind) {
	case "postgres":
		return `'\x` + hexText + `'::bytea`
	case "sqlserver":
		return "0x" + hexText
	case "oracle":
		return "HEXTORAW('" + hexText + "')"
	default:
		return "X'" + hexText + "'"
	}
}

// dumpFloat 保留有限浮点的精确表示；NaN/Inf 在 PostgreSQL 用带类型字面量，
// 其他方言保持原样让数据库报错，而不是静默写成 NULL。
func dumpFloat(kind string, bits int, v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		text := "NaN"
		switch {
		case math.IsInf(v, 1):
			text = "Infinity"
		case math.IsInf(v, -1):
			text = "-Infinity"
		}
		if engine.Family(kind) == "postgres" {
			typ := "float8"
			if bits == 32 {
				typ = "float4"
			}
			return quoteSQLString(kind, text) + "::" + typ
		}
		if engine.Family(kind) == "duckdb" {
			typ := "DOUBLE"
			if bits == 32 {
				typ = "FLOAT"
			}
			return quoteSQLString(kind, text) + "::" + typ
		}
		return text
	}
	return strconv.FormatFloat(v, 'g', -1, bits)
}

// dumpTimeText 输出 SQL 友好的时间文本；timestamptz 保留偏移，避免重放改变时刻。
func dumpTimeText(kind, dbType string, t time.Time) (string, bool) {
	up := strings.ToUpper(dbType)
	if strings.Contains(up, "TIMESTAMPTZ") || strings.Contains(up, "WITH TIME ZONE") {
		return t.Format("2006-01-02 15:04:05.999999-07:00"), true
	}
	if s, ok := TimeTextFor(kind, dbType, t); ok {
		return s, true
	}
	return "", false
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

// ParseTimeText 把时间列里的文本解析成 time.Time：按列类型的形态解析常见写法
// （空格或 T 分隔、可带时区），也接受紧凑的 YYYYMMDD / YYYYMMDDHHMMSS，以及
// TIME 列的 HH:MM:SS。它只服务界面里的时间选择器；不认识的写法返回 false，
// 调用方应保留原文本，绝不改写用户输入。
func ParseTimeText(dbType, text string) (time.Time, bool) {
	shape := TimeShapeOf(dbType)
	s := strings.TrimSpace(text)
	if s == "" {
		return time.Time{}, false
	}
	if t, ok := parseTimeShape(s); ok {
		return t, true
	}
	if shape != TimeShapeNone {
		if t, ok := parseCompactTime(s, shape); ok {
			return t, true
		}
	}
	return time.Time{}, false
}
