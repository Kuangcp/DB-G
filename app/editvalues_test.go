package app

import (
	"strings"
	"testing"
	"time"
)

func TestCoerceTextColumnKeepsNumbersAsText(t *testing.T) {
	// 核心 bug：TEXT 列里输入 123，必须写成字符串而不是数字。
	for _, dbType := range []string{"TEXT", "VARCHAR(20)", "CHAR(3)", "TEXT NOT NULL", "LowCardinality(String)", "JSONB", "UUID"} {
		got, err := CoerceValue("sqlite", dbType, int64(123))
		if err != nil {
			t.Fatalf("%s: %v", dbType, err)
		}
		if s, ok := got.(string); !ok || s != "123" {
			t.Fatalf("%s: got %#v (%T), want %q", dbType, got, got, "123")
		}
	}
	got, _ := CoerceValue("sqlite", "TEXT", 1.5)
	if got != "1.5" {
		t.Fatalf("float into TEXT = %#v", got)
	}
	if got, _ := CoerceValue("sqlite", "TEXT", true); got != "true" {
		t.Fatalf("bool into TEXT = %#v", got)
	}
}

func TestCoerceNumericColumns(t *testing.T) {
	for _, dbType := range []string{"INTEGER", "INT", "BIGINT", "INT32", "Nullable(Int64)", "SMALLINT"} {
		got, err := CoerceValue("sqlite", dbType, "123")
		if err != nil || got != int64(123) {
			t.Fatalf("%s: got %#v err=%v", dbType, got, err)
		}
	}
	// 整数列里的 "12.0" 可以；"12.5" 不行。
	if got, err := CoerceValue("sqlite", "INTEGER", "12.0"); err != nil || got != int64(12) {
		t.Fatalf("12.0 -> %#v err=%v", got, err)
	}
	if _, err := CoerceValue("sqlite", "INTEGER", "12.5"); err == nil {
		t.Fatal("12.5 must not become an integer")
	}
	if _, err := CoerceValue("sqlite", "INTEGER", "abc"); err == nil {
		t.Fatal("abc must not become an integer")
	}
	// 数字列的空串表示清空。
	if got, err := CoerceValue("sqlite", "INTEGER", ""); err != nil || got != nil {
		t.Fatalf("empty -> %#v err=%v", got, err)
	}
	for _, dbType := range []string{"REAL", "DOUBLE", "FLOAT64", "DECIMAL(10,2)", "NUMERIC"} {
		got, err := CoerceValue("sqlite", dbType, "3.5")
		if err != nil || got != 3.5 {
			t.Fatalf("%s: got %#v err=%v", dbType, got, err)
		}
	}
}

func TestCoerceBoolColumns(t *testing.T) {
	cases := map[string]bool{"1": true, "0": false, "true": true, "off": false, "yes": true, "n": false}
	for in, want := range cases {
		got, err := CoerceValue("mysql", "TINYINT(1)", in)
		if err != nil || got != want {
			t.Fatalf("%q -> %#v err=%v", in, got, err)
		}
	}
	if got, err := CoerceValue("postgres", "BOOLEAN", true); err != nil || got != true {
		t.Fatalf("bool -> %#v err=%v", got, err)
	}
	if _, err := CoerceValue("postgres", "BOOLEAN", "maybe"); err == nil {
		t.Fatal("maybe must not become a bool")
	}
	if got, err := CoerceValue("sqlite", "BOOLEAN", "TRUE"); err != nil || got != true {
		t.Fatalf("TRUE -> %#v err=%v", got, err)
	}
}

func TestCoerceTimeColumns(t *testing.T) {
	// 字符串时间原样规范化。
	for _, c := range []struct {
		dbType, in, want string
	}{
		{"DATETIME", "2026-12-04 12:02:34", "2026-12-04 12:02:34"},
		{"TIMESTAMP", "2026-12-04T12:02:34", "2026-12-04 12:02:34"},
		{"DATE", "2026-12-04", "2026-12-04"},
		{"TIME", "12:02:34", "12:02:34"},
		{"DATETIME", "20261204120234", "2026-12-04 12:02:34"},
		{"DATE", "20261204", "2026-12-04"},
		{"TIMESTAMP WITH TIME ZONE", "2026-12-04 12:02:34+00:00", "2026-12-04 12:02:34"},
	} {
		got, err := CoerceValue("sqlite", c.dbType, c.in)
		if err != nil || got != c.want {
			t.Fatalf("%s %q -> %#v err=%v want %q", c.dbType, c.in, got, err, c.want)
		}
	}
	// Unix 时间戳：秒/毫秒/微秒/纳秒。
	loc := time.Local
	for _, ts := range []int64{
		time.Date(2026, 12, 4, 12, 2, 34, 0, loc).Unix(),
		time.Date(2026, 12, 4, 12, 2, 34, 0, loc).UnixMilli(),
		time.Date(2026, 12, 4, 12, 2, 34, 0, loc).UnixMicro(),
		time.Date(2026, 12, 4, 12, 2, 34, 0, loc).UnixNano(),
	} {
		got, err := CoerceValue("mysql", "DATETIME", ts)
		if err != nil || got != "2026-12-04 12:02:34" {
			t.Fatalf("epoch %d -> %#v err=%v", ts, got, err)
		}
	}
	// 明显不是时间戳的数字（20261205 会被当成“秒”？不会：它落在秒区间…
	// 20261205 秒 = 1970-08-23，属于合理区间，因此按秒处理是可接受的）。
	if _, err := CoerceValue("mysql", "DATETIME", "not a time"); err == nil {
		t.Fatal("garbage must not become a time")
	}
	// time.Time 值按列形态格式化。
	ts := time.Date(2026, 12, 4, 12, 2, 34, 0, loc)
	if got, _ := CoerceValue("mysql", "DATETIME", ts); got != "2026-12-04 12:02:34" {
		t.Fatalf("time.Time -> %#v", got)
	}
	if got, _ := CoerceValue("mysql", "DATE", ts); got != "2026-12-04" {
		t.Fatalf("date -> %#v", got)
	}
}

func TestCoerceFreeAndBytesColumns(t *testing.T) {
	if got, err := CoerceValue("sqlite", "", int64(5)); err != nil || got != int64(5) {
		t.Fatalf("unknown type must pass through: %#v err=%v", got, err)
	}
	raw := []byte{0xff, 0x00}
	if got, err := CoerceValue("postgres", "BYTEA", raw); err != nil || string(got.([]byte)) != string(raw) {
		t.Fatalf("bytes must pass through: %#v err=%v", got, err)
	}
}

func TestCoerceColumnValueNamesTheColumn(t *testing.T) {
	_, err := CoerceColumnValue("sqlite", "INTEGER", "age", "abc")
	if err == nil || !strings.Contains(err.Error(), "age") || !strings.Contains(err.Error(), "INTEGER") {
		t.Fatalf("err = %v", err)
	}
}
