package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"db-g/engine"
	"db-g/locales"
)

// valueClass 是写值转换的目标类别。它只看表列的声明类型，不看用户输入的样子：
// 同一个 "123" 进 TEXT 列是字符串，进 INTEGER 列是数字。这是结果区编辑生成
// INSERT/UPDATE 时类型正确的关键。
type valueClass int

const (
	valueFree valueClass = iota // 未识别的类型：原样交给驱动
	valueText
	valueInteger
	valueFloat
	valueBool
	valueTime
	valueBytes
)

// CoerceValue 把用户输入的值转成目标列类型能接受的 Go 值。
//
// 规则（按列声明类型）：
//   - 文本类（TEXT/VARCHAR/CHAR/CLOB/JSON/UUID/ENUM/…）：任何值都写成字符串，
//     数字 123 变 "123"，时间按列类型的格式写成文本。
//   - 整数类（INT/INTEGER/BIGINT/…/ClickHouse Int32）：接受数字或数字字符串；
//     小数/非数字返回错误。
//   - 小数类（REAL/DOUBLE/DECIMAL/NUMERIC/…）：接受数字或数字字符串。
//   - 布尔类（BOOL/BOOLEAN）：接受 bool、0/1、true/false/yes/no/on/off。
//   - 时间类（DATE/TIME/DATETIME/TIMESTAMP）：接受时间值、常见时间字符串
//     （空格或 T 分隔、可带时区），以及 Unix 秒/毫秒/微秒/纳秒时间戳（按位数判断）。
//     输出统一规范化为该列形态的文本，SQLite/MySQL/PG/ClickHouse 都能直接绑定。
//   - 二进制类（BLOB/BYTEA/…）：保持原值。
//
// 空字符串在数字/布尔/时间列上视为“清空”（nil）；文本列保留空串。
func CoerceValue(kind, dbType string, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch classifyColumnFor(kind, dbType) {
	case valueText:
		return coerceText(kind, dbType, v)
	case valueInteger:
		return coerceInteger(v)
	case valueFloat:
		return coerceFloat(v)
	case valueBool:
		return coerceBool(v)
	case valueTime:
		return coerceTime(kind, dbType, v)
	}
	return v, nil
}

// InputValue 把编辑框里的文本按列类型解析成一个值。
// 它只做“看起来就对”的解析：数字列里的 "123" 变数字、文本列里的 "123" 保持
// 字符串，bool 列认 true/false/0/1，其余（含时间）保留原文交给 CoerceValue 规范化。
// 解析不了时保留原字符串，让 CoerceValue 在提交前给出带列名的错误。
func InputValue(dbType, text string) any { return InputValueFor("", dbType, text) }

// InputValueFor 按数据源方言和列类型解析编辑框文本。
func InputValueFor(kind, dbType, text string) any {
	switch classifyColumnFor(kind, dbType) {
	case valueInteger:
		if n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64); err == nil {
			return n
		}
	case valueFloat:
		if f, err := strconv.ParseFloat(strings.TrimSpace(text), 64); err == nil {
			return f
		}
	case valueBool:
		if b, err := coerceBool(text); err == nil && b != nil {
			return b
		}
	}
	return text
}

// ColumnIsTextual 报告某声明类型是否按文本存储（含 JSON/UUID/枚举）。
func ColumnIsTextual(dbType string) bool { return classifyColumn(dbType) == valueText }

// CoerceColumnValue 是 CoerceValue 的按列包装：转换失败时给出「列 + 类型 + 值」
// 的错误，编辑预览与提交都直接展示。
func CoerceColumnValue(kind, dbType, col string, v any) (any, error) {
	out, err := CoerceValue(kind, dbType, v)
	if err != nil {
		return nil, fmt.Errorf("%s", editBadValueText(col, dbType, v))
	}
	return out, nil
}

// CoerceOperand 是写操作里一个参数的目标类型；Col 用于报错提示。
type CoerceOperand struct {
	Col    string
	DBType string
}

func classifyColumn(dbType string) valueClass { return classifyColumnFor("", dbType) }

func classifyColumnFor(kind, dbType string) valueClass {
	s := strings.ToUpper(strings.TrimSpace(dbType))
	if s == "" {
		return valueFree
	}
	// 去掉 ClickHouse 的 Nullable(...) / LowCardinality(...) 包装。
	for {
		lower := strings.ToLower(s)
		open := strings.IndexByte(s, '(')
		if open > 0 && strings.HasSuffix(s, ")") &&
			(strings.HasPrefix(lower, "nullable(") || strings.HasPrefix(lower, "lowcardinality(")) {
			s = strings.TrimSpace(s[open+1 : len(s)-1])
			continue
		}
		break
	}
	base, params := columnBase(s)
	// MySQL 的 BOOLEAN 是 TINYINT(1) 的别名。
	if base == "TINYINT" && params == "1" {
		return valueBool
	}
	family := engine.Family(kind)
	if family == "sqlserver" {
		switch base {
		case "BIT":
			return valueBool
		case "UNIQUEIDENTIFIER", "NTEXT", "IMAGE", "HIERARCHYID":
			if base == "IMAGE" {
				return valueBytes
			}
			return valueText
		}
	}
	if family == "oracle" {
		switch base {
		case "NUMBER":
			if params == "" {
				return valueFloat
			}
			if !strings.Contains(params, ",") || strings.HasSuffix(params, ",0") {
				return valueInteger
			}
			return valueFloat
		case "BINARY_FLOAT", "BINARY_DOUBLE":
			return valueFloat
		case "RAW", "LONG RAW":
			return valueBytes
		case "ROWID", "UROWID", "XMLTYPE":
			return valueText
		}
	}
	switch {
	case isBoolType(base):
		return valueBool
	case TimeShapeOf(s) != TimeShapeNone:
		return valueTime
	case isIntType(base):
		return valueInteger
	case isFloatType(base):
		return valueFloat
	case isBytesType(base):
		return valueBytes
	case isTextType(base):
		return valueText
	}
	return valueFree
}

// columnBase 从声明类型里取出类型名与括号参数：去掉长度/精度、以及
// SQLite 这类库附带的约束后缀（"TEXT NOT NULL"）。
func columnBase(s string) (base, params string) {
	if i := strings.IndexByte(s, '('); i > 0 {
		params = strings.TrimSpace(strings.TrimSuffix(s[i+1:], ")"))
		s = strings.TrimSpace(s[:i])
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return "", params
	}
	base = fields[0]
	// 两词类型名：DOUBLE PRECISION、CHARACTER VARYING、TIMESTAMP WITH TIME ZONE。
	if len(fields) > 1 {
		switch fields[1] {
		case "PRECISION", "VARYING":
			base += " " + fields[1]
		case "WITH":
			base += " " + strings.Join(fields[1:], " ")
		}
	}
	return base, params
}

func isBoolType(base string) bool {
	switch base {
	case "BOOL", "BOOLEAN", "TINYINT1", "BIT1":
		return true
	}
	return false
}

func isIntType(base string) bool {
	if strings.HasPrefix(base, "INTERVAL") {
		return false // PG 的 INTERVAL 以文本传输
	}
	switch base {
	case "INT", "INTEGER", "INT2", "INT4", "INT8", "INT16", "INT32", "INT64", "INT128", "INT256",
		"TINYINT", "SMALLINT", "MEDIUMINT", "BIGINT",
		"UINT8", "UINT16", "UINT32", "UINT64", "UINT128", "UINT256",
		"SERIAL", "SERIAL2", "SERIAL4", "SERIAL8", "SMALLSERIAL", "BIGSERIAL",
		"YEAR", "OID":
		return true
	}
	return strings.HasPrefix(base, "INT") || strings.HasPrefix(base, "UINT") ||
		strings.HasPrefix(base, "BIGINT") || strings.HasPrefix(base, "TINYINT") ||
		strings.HasPrefix(base, "SMALLINT") || strings.HasPrefix(base, "MEDIUMINT")
}

func isFloatType(base string) bool {
	switch base {
	case "REAL", "FLOAT", "FLOAT4", "FLOAT8", "FLOAT32", "FLOAT64",
		"DOUBLE", "DOUBLE PRECISION", "DECIMAL", "NUMERIC", "MONEY", "SMALLMONEY":
		return true
	}
	return strings.HasPrefix(base, "DECIMAL") || strings.HasPrefix(base, "NUMERIC") ||
		strings.HasPrefix(base, "FLOAT") || strings.HasPrefix(base, "REAL") ||
		strings.HasPrefix(base, "DOUBLE")
}

func isTextType(base string) bool {
	switch base {
	case "TEXT", "TINYTEXT", "MEDIUMTEXT", "LONGTEXT", "NTEXT", "CLOB", "NCLOB",
		"CHAR", "NCHAR", "VARCHAR", "NVARCHAR", "CHARACTER", "CHARACTER VARYING",
		"NAME", "UUID", "JSON", "JSONB", "XML", "INET", "CIDR", "MACADDR",
		"ENUM", "SET", "STRING", "FIXEDSTRING", "INTERVAL", "ARRAY", "MAP", "TUPLE":
		return true
	}
	return strings.HasPrefix(base, "VARCHAR") || strings.HasPrefix(base, "NVARCHAR") ||
		strings.HasPrefix(base, "CHAR") || strings.HasPrefix(base, "NCHAR") ||
		strings.HasPrefix(base, "STRING") || strings.HasPrefix(base, "FIXEDSTRING") ||
		strings.HasPrefix(base, "ENUM") || strings.HasPrefix(base, "SET") ||
		strings.HasPrefix(base, "JSON")
}

func isBytesType(base string) bool {
	switch base {
	case "BLOB", "TINYBLOB", "MEDIUMBLOB", "LONGBLOB", "BYTEA", "BINARY", "VARBINARY", "BIT", "GEOMETRY", "IMAGE":
		return true
	}
	return strings.HasPrefix(base, "BLOB") || strings.HasPrefix(base, "VARBINARY")
}

func coerceText(kind, dbType string, v any) (any, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case []byte:
		if utf8.Valid(t) {
			return string(t), nil
		}
		return t, nil
	case time.Time:
		if s, ok := TimeTextFor(kind, dbType, t); ok {
			return s, nil
		}
		return t, nil
	case bool:
		if t {
			return "true", nil
		}
		return "false", nil
	default:
		return fmt.Sprint(t), nil
	}
}

func coerceInteger(v any) (any, error) {
	if s, ok := stringOf(v); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, nil
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && f == math.Trunc(f) {
			return int64(f), nil
		}
		return nil, errBadValue
	}
	switch t := v.(type) {
	case float64:
		if t != math.Trunc(t) || math.IsInf(t, 0) || math.IsNaN(t) {
			return nil, errBadValue
		}
		return int64(t), nil
	case float32:
		return coerceInteger(float64(t))
	case bool:
		if t {
			return int64(1), nil
		}
		return int64(0), nil
	}
	if n, ok := numericOf(v); ok {
		return int64(n), nil
	}
	return nil, errBadValue
}

func coerceFloat(v any) (any, error) {
	if s, ok := stringOf(v); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, errBadValue
		}
		return f, nil
	}
	switch t := v.(type) {
	case bool:
		if t {
			return float64(1), nil
		}
		return float64(0), nil
	}
	if n, ok := numericOf(v); ok {
		return n, nil
	}
	return nil, errBadValue
}

func coerceBool(v any) (any, error) {
	switch t := v.(type) {
	case bool:
		return t, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "":
			return nil, nil
		case "1", "t", "true", "y", "yes", "on":
			return true, nil
		case "0", "f", "false", "n", "no", "off":
			return false, nil
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return f != 0, nil
		}
		return nil, errBadValue
	case []byte:
		return coerceBool(string(t))
	}
	if n, ok := numericOf(v); ok {
		return n != 0, nil
	}
	return nil, errBadValue
}

func coerceTime(kind, dbType string, v any) (any, error) {
	if t, ok := v.(time.Time); ok {
		if s, ok := TimeTextFor(kind, dbType, t); ok {
			return s, nil
		}
		return nil, errBadValue
	}
	if s, ok := stringOf(v); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, nil
		}
		if text, ok := TimeTextFor(kind, dbType, s); ok {
			return text, nil
		}
		// 紧凑写法：20261205（日期）、20261205115559（日期时间）。
		if t, ok := parseCompactTime(s, TimeShapeOf(dbType)); ok {
			if text, ok := TimeTextFor(kind, dbType, t); ok {
				return text, nil
			}
		}
		return nil, errBadValue
	}
	if n, ok := numericOf(v); ok {
		if t, ok := epochTime(n); ok {
			if text, ok := TimeTextFor(kind, dbType, t); ok {
				return text, nil
			}
		}
	}
	return nil, errBadValue
}

// parseCompactTime 解析不带分隔符的常见写法：8 位 YYYYMMDD、14 位 YYYYMMDDHHMMSS，
// 以及 6 位 HHMMSS（仅时间列）。
func parseCompactTime(s string, shape TimeShape) (time.Time, bool) {
	digits := true
	for _, r := range s {
		if r < '0' || r > '9' {
			digits = false
			break
		}
	}
	if !digits {
		return time.Time{}, false
	}
	parse := func(layout string) (time.Time, bool) {
		t, err := time.ParseInLocation(layout, s, time.Local)
		return t, err == nil
	}
	switch len(s) {
	case 14:
		return parse("20060102150405")
	case 8:
		if shape == TimeShapeDate {
			return parse("20060102")
		}
		// 日期时间列也接受 YYYYMMDD，按当天 0 点写入。
		if t, ok := parse("20060102"); ok {
			return t, true
		}
	case 6:
		if shape == TimeShapeTime {
			return parse("150405")
		}
	}
	return time.Time{}, false
}

// epoch 的合理区间：1973-03-03 到 5138 年，覆盖秒/毫秒/微秒/纳秒四种量级，
// 也挡掉“把 20261205 当成秒”这类误读。
var epochRanges = []struct {
	div float64 // 一秒有多少个单位
	min float64
	max float64
}{
	{1, 1e8, 1e11},    // 秒
	{1e3, 1e11, 1e14}, // 毫秒
	{1e6, 1e14, 1e17}, // 微秒
	{1e9, 1e17, 1e20}, // 纳秒
}

// epochTime 把数字时间戳换成时间：按量级判断秒/毫秒/微秒/纳秒。
// 本地时区，与编辑器里看到的墙钟时间一致；超出合理区间返回 false。
func epochTime(n float64) (time.Time, bool) {
	abs := math.Abs(n)
	for _, r := range epochRanges {
		if abs >= r.min && abs < r.max {
			sec := math.Trunc(n / r.div)
			nanos := math.Round((n - sec*r.div) / r.div * 1e9)
			return time.Unix(int64(sec), int64(nanos)).In(time.Local), true
		}
	}
	return time.Time{}, false
}

// numericOf 把各种整数/浮点类型统一成 float64；不是数字时 ok=false。
func numericOf(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

func stringOf(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case []byte:
		if utf8.Valid(t) {
			return string(t), true
		}
	}
	return "", false
}

// errBadValue 是内部哨兵：具体错误文案由 CoerceColumnValue 按列补齐。
var errBadValue = fmt.Errorf("bad value")

// editBadValueText 把「列无法接受该值」写成当前语言的一句话，值截断以免刷屏。
func editBadValueText(col, dbType string, v any) string {
	text := fmt.Sprint(v)
	if len(text) > 40 {
		text = text[:40] + "…"
	}
	return locales.AppEditBadValue(col, dbType, text)
}
