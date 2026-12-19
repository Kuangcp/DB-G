package app

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportCSVQuoting(t *testing.T) {
	var buf bytes.Buffer
	w := NewExportWriter(&buf, "csv", "sqlite", "", DefaultExportOptions())
	if err := w.Start([]string{"id", "note"}); err != nil {
		t.Fatal(err)
	}
	rows := [][]any{
		{int64(1), "a,b"},
		{int64(2), `say "hi"`},
		{int64(3), "line1\nline2"},
		{int64(4), nil},
		{int64(5), []byte("中文")},
		{int64(6), []byte{0x00, 0xff}},
	}
	for _, r := range rows {
		if err := w.Row(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	recs, err := csv.NewReader(strings.NewReader(buf.String())).ReadAll()
	if err != nil {
		t.Fatalf("csv must round-trip: %v\n%s", err, buf.String())
	}
	if len(recs) != 7 {
		t.Fatalf("records: %d", len(recs))
	}
	if recs[1][1] != "a,b" || recs[2][1] != `say "hi"` || recs[3][1] != "line1\nline2" {
		t.Fatalf("quoting: %#v", recs)
	}
	if recs[4][1] != "NULL" || recs[5][1] != "中文" {
		t.Fatalf("values: %#v", recs[4:6])
	}
	if !strings.HasPrefix(recs[6][1], "base64:") {
		t.Fatalf("binary must be base64: %q", recs[6][1])
	}
}

func TestExportJSONTypes(t *testing.T) {
	var buf bytes.Buffer
	w := NewExportWriter(&buf, "json", "sqlite", "", DefaultExportOptions())
	if err := w.Start([]string{"id", "name", "ok", "n"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Row([]any{int64(1), "alice", true, nil}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, buf.String())
	}
	if got[0]["id"] != float64(1) || got[0]["name"] != "alice" || got[0]["ok"] != true {
		t.Fatalf("row: %#v", got[0])
	}
	if v, ok := got[0]["n"]; !ok || v != nil {
		t.Fatalf("null: %#v", got[0])
	}
}

func TestExportInsertRows(t *testing.T) {
	var buf bytes.Buffer
	w := NewExportWriter(&buf, "insert", "mysql", "users", DefaultExportOptions())
	if err := w.Start([]string{"id", "name"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Row([]any{int64(1), "O'Reilly"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	want := "INSERT INTO `users` (`id`, `name`) VALUES (1, 'O''Reilly');"
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("insert:\n%q\nwant\n%q", buf.String(), want)
	}
}

func TestExportStreamWritesAllRows(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.csv"
	n, err := ExportStream(path, "csv", "sqlite", "", DefaultExportOptions(), func(onCols func([]string) error, onRow func([]any) error) error {
		if err := onCols([]string{"id"}); err != nil {
			return err
		}
		for i := 0; i < 3; i++ {
			if err := onRow([]any{i}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || n != 3 {
		t.Fatalf("stream: n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "id\n0\n1\n2") {
		t.Fatalf("csv content: %q", data)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("perms: %v", info.Mode().Perm())
	}
}

func TestSQLStringEscapingKeepsJSON(t *testing.T) {
	jsonText := `{"name":"O'Reilly","path":"C:\\tmp","quote":"say \"hi\""}`
	if got, want := QuoteValueFor("mysql", jsonText),
		`'{"name":"O''Reilly","path":"C:\\\\tmp","quote":"say \\"hi\\""}'`; got != want {
		t.Fatalf("mysql literal:\n got %s\nwant %s", got, want)
	}
	if got, want := QuoteValueFor("sqlite", jsonText),
		`'{"name":"O''Reilly","path":"C:\\tmp","quote":"say \"hi\""}'`; got != want {
		t.Fatalf("sqlite literal:\n got %s\nwant %s", got, want)
	}
	row := []any{int64(1), jsonText}
	ins := InsertStatement("mysql", "meeting_case3", []string{"id", "payload"}, row)
	if !strings.Contains(ins, `C:\\\\tmp`) || !strings.Contains(ins, `say \\"hi\\"`) {
		t.Fatalf("insert must use mysql escaping: %s", ins)
	}
}

func TestTimeTextFor(t *testing.T) {
	zone := time.FixedZone("CST", 8*3600)
	ts := time.Date(2030, 11, 11, 18, 28, 47, 123456000, zone)
	cases := []struct {
		name   string
		kind   string
		dbType string
		in     any
		want   string
	}{
		{"mysql datetime", "mysql", "DATETIME", ts, "2030-11-11 18:28:47.123"},
		{"postgres timestamptz", "postgres", "TIMESTAMPTZ", ts, "2030-11-11 18:28:47.123"},
		{"clickhouse datetime64", "clickhouse", "DateTime64(3)", ts, "2030-11-11 18:28:47.123"},
		{"clickhouse nullable", "clickhouse", "Nullable(DateTime64(3))", ts, "2030-11-11 18:28:47.123"},
		{"date", "mysql", "DATE", ts, "2030-11-11"},
		{"time", "mysql", "TIME(3)", ts, "18:28:47.123"},
		{"no fraction", "mysql", "DATETIME", time.Date(2030, 11, 11, 18, 28, 47, 0, zone), "2030-11-11 18:28:47"},
		{"datetime string with zone", "sqlite", "DATETIME", "2030-11-11 18:28:47.123+00:00", "2030-11-11 18:28:47.123"},
		{"date string", "sqlite", "DATE", "2030-11-11", "2030-11-11"},
		{"time string", "sqlite", "TIME", "18:28:47.123", "18:28:47.123"},
		{"mysql zero time", "mysql", "DATETIME", time.Time{}, "0000-00-00 00:00:00"},
		{"mariadb zero time", "mariadb", "DATETIME", time.Time{}, "0000-00-00 00:00:00"},
		{"tidb zero time", "tidb", "DATETIME", time.Time{}, "0000-00-00 00:00:00"},
	}
	for _, c := range cases {
		got, ok := TimeTextFor(c.kind, c.dbType, c.in)
		if !ok || got != c.want {
			t.Errorf("%s: TimeTextFor = %q ok=%v want %q", c.name, got, ok, c.want)
		}
		gotShape, okShape := TimeTextForShape(c.kind, TimeShapeOf(c.dbType), c.in)
		if gotShape != got || okShape != ok {
			t.Errorf("%s: TimeTextForShape = %q ok=%v, want %q ok=%v", c.name, gotShape, okShape, got, ok)
		}
	}
	if _, ok := TimeTextFor("mysql", "VARCHAR", "hello"); ok {
		t.Fatal("non-time text must not be formatted as time")
	}
	if _, ok := TimeTextFor("sqlite", "DATETIME", "not a time"); ok {
		t.Fatal("unparsable time string must keep its original text")
	}
}

func TestTimeZoneHint(t *testing.T) {
	zone := time.FixedZone("CST", 8*3600)
	ts := time.Date(2030, 11, 11, 18, 28, 47, 123000000, zone)
	cases := []struct {
		name   string
		kind   string
		dbType string
		in     any
		want   string
		ok     bool
	}{
		{"postgres timestamptz", "postgres", "TIMESTAMPTZ", ts, "UTC+08:00 (CST)", true},
		{"postgres timestamp without zone", "postgres", "TIMESTAMP", ts, "", false},
		{"mysql timestamp has no stored zone", "mysql", "TIMESTAMP", ts, "", false},
		{"clickhouse datetime", "clickhouse", "Nullable(DateTime64(3))", ts, "UTC+08:00 (CST)", true},
		{"sqlite string with zone", "sqlite", "DATETIME", "2030-11-11 18:28:47.123+08:00", "UTC+08:00", true},
		{"sqlite string without zone", "sqlite", "DATETIME", "2030-11-11 18:28:47.123", "", false},
		{"utc value", "postgres", "TIMESTAMPTZ", time.Date(2030, 11, 11, 18, 28, 47, 0, time.UTC), "UTC", true},
	}
	for _, c := range cases {
		got, ok := TimeZoneHint(c.kind, c.dbType, c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: TimeZoneHint = %q ok=%v want %q ok=%v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestInsertStatementWithColumnTypes(t *testing.T) {
	zone := time.FixedZone("CST", 8*3600)
	ts := time.Date(2030, 11, 11, 18, 28, 47, 0, zone)
	cols := []string{"id", "created_at", "updated_at"}
	types := []string{"BIGINT", "DATETIME", "TIMESTAMP"}
	row := []any{int64(1), ts, ts}
	got := InsertStatementFor("mysql", "t", cols, types, row)
	want := "INSERT INTO `t` (`id`, `created_at`, `updated_at`) VALUES (1, '2030-11-11 18:28:47', '2030-11-11 18:28:47');"
	if got != want {
		t.Fatalf("typed insert:\n got %q\nwant %q", got, want)
	}
	// DATE 只写日期。
	got = InsertStatementFor("mysql", "t", []string{"d"}, []string{"DATE"}, []any{ts})
	if !strings.Contains(got, "'2030-11-11'") {
		t.Fatalf("DATE must use date literal: %s", got)
	}
	// 非 MySQL 数据源同样按列类型生成 SQL 友好的时间字面量。
	got = InsertStatementFor("postgres", "t", []string{"ts"}, []string{"TIMESTAMP"}, []any{ts})
	if !strings.Contains(got, "'2030-11-11 18:28:47'") {
		t.Fatalf("postgres timestamp must use datetime literal: %s", got)
	}
}

func TestExportJSONLTypes(t *testing.T) {
	var buf bytes.Buffer
	w := NewExportWriter(&buf, "jsonl", "sqlite", "", DefaultExportOptions())
	if err := w.Start([]string{"id", "name", "ok", "n"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Row([]any{int64(1), "alice", true, nil}); err != nil {
		t.Fatal(err)
	}
	if err := w.Row([]any{int64(2), "中文", false, int64(9)}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("jsonl lines = %d: %q", len(lines), buf.String())
	}
	var first, second map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("line 0 invalid: %v %q", err, lines[0])
	}
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatalf("line 1 invalid: %v %q", err, lines[1])
	}
	if first["id"] != float64(1) || first["name"] != "alice" || first["ok"] != true || first["n"] != nil {
		t.Fatalf("row 0: %#v", first)
	}
	if second["id"] != float64(2) || second["name"] != "中文" || second["ok"] != false || second["n"] != float64(9) {
		t.Fatalf("row 1: %#v", second)
	}
	if strings.Contains(buf.String(), "[\n") || strings.Contains(buf.String(), "\n]") {
		t.Fatalf("jsonl must not be a JSON array: %q", buf.String())
	}
}

func TestExportStreamJSONL(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.jsonl"
	n, err := ExportStream(path, "jsonl", "sqlite", "", DefaultExportOptions(), func(onCols func([]string) error, onRow func([]any) error) error {
		if err := onCols([]string{"id"}); err != nil {
			return err
		}
		for i := range 3 {
			if err := onRow([]any{i}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || n != 3 {
		t.Fatalf("stream: n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d: %q", len(lines), data)
	}
	for i, line := range lines {
		var got map[string]any
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("line %d: %v %q", i, err, line)
		}
		if got["id"] != float64(i) {
			t.Fatalf("line %d: %#v", i, got)
		}
	}
}

func TestExportCSVOptions(t *testing.T) {
	var buf bytes.Buffer
	opt := ExportOptions{Delimiter: ';', Quote: '\'', Header: false}
	w := NewExportWriter(&buf, "csv", "sqlite", "", opt)
	if err := w.Start([]string{"id", "name"}); err != nil {
		t.Fatal(err)
	}
	for _, row := range [][]any{{int64(1), "O'Reilly"}, {int64(2), "a;b"}, {int64(3), "plain"}} {
		if err := w.Row(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	want := "1;'O''Reilly'\n2;'a;b'\n3;plain\n"
	if got := buf.String(); got != want {
		t.Fatalf("csv options:\n got %q\nwant %q", got, want)
	}
}

func TestExportRowsRowLimit(t *testing.T) {
	path := t.TempDir() + "/out.csv"
	n, err := ExportRows(path, "csv", "sqlite", "", []string{"id"},
		[][]any{{int64(1)}, {int64(2)}, {int64(3)}}, ExportOptions{Delimiter: ',', Quote: '"', Header: true, Limit: 2})
	if err != nil || n != 2 {
		t.Fatalf("rows limit: n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "id\n1\n2\n"; got != want {
		t.Fatalf("limited csv:\n got %q\nwant %q", got, want)
	}
}

func TestExportStreamRowLimit(t *testing.T) {
	path := t.TempDir() + "/out.jsonl"
	n, err := ExportStream(path, "jsonl", "sqlite", "", ExportOptions{Delimiter: ',', Quote: '"', Header: true, Limit: 2}, func(onCols func([]string) error, onRow func([]any) error) error {
		if err := onCols([]string{"id"}); err != nil {
			return err
		}
		for i := range 5 {
			if err := onRow([]any{i}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || n != 2 {
		t.Fatalf("stream limit: n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("limited jsonl lines = %d: %q", len(lines), data)
	}
}

func TestExportPrefsRoundTripAndNormalize(t *testing.T) {
	if got := DefaultExportPrefs(); got.Format != "csv" || got.Delimiter != "," || got.Quote != `"` || !got.Header || got.RowLimit != 0 {
		t.Fatalf("default prefs: %+v", got)
	}
	bad := NormalizeExportPrefs(ExportPrefs{Format: "xml", Delimiter: "::", Quote: "x", Header: false, RowLimit: -1})
	if bad.Format != "csv" || bad.Delimiter != "," || bad.Quote != `"` || bad.RowLimit != 0 {
		t.Fatalf("normalize: %+v", bad)
	}
	path := filepath.Join(t.TempDir(), "export.json")
	want := ExportPrefs{Format: "jsonl", Delimiter: ";", Quote: "'", Header: false, RowLimit: 250}
	if err := SaveExportPrefs(path, want); err != nil {
		t.Fatal(err)
	}
	got, warn := LoadExportPrefs(path)
	if warn != "" || got != want {
		t.Fatalf("load: %+v warn=%q", got, warn)
	}
	missing, warn := LoadExportPrefs(filepath.Join(t.TempDir(), "missing.json"))
	if warn != "" || missing != DefaultExportPrefs() {
		t.Fatalf("missing: %+v warn=%q", missing, warn)
	}
}

func TestParseTimeText(t *testing.T) {
	cases := []struct {
		name   string
		dbType string
		in     string
		want   string
		ok     bool
	}{
		{"date", "DATE", "2026-01-02", "2026-01-02 00:00:00", true},
		{"compact date", "DATE", "20260102", "2026-01-02 00:00:00", true},
		{"datetime", "DATETIME", "2026-01-02 10:20:30.500", "2026-01-02 10:20:30.5", true},
		{"datetime with zone", "TIMESTAMPTZ", "2026-01-02T10:20:30+08:00", "2026-01-02 10:20:30", true},
		{"time", "TIME", "10:20:30", "0000-01-01 10:20:30", true},
		{"blank", "DATE", "  ", "", false},
		{"garbage", "DATETIME", "later", "", false},
	}
	for _, c := range cases {
		got, ok := ParseTimeText(c.dbType, c.in)
		if ok != c.ok {
			t.Errorf("%s: ok = %v, want %v", c.name, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if s := got.Format("2006-01-02 15:04:05.999999999"); s != c.want {
			t.Errorf("%s: parsed %q, want %q", c.name, s, c.want)
		}
		// 选择器写回编辑框的文本必须还能被同一条路径解析回来。
		text, ok := TimeTextFor("sqlite", c.dbType, got)
		if !ok {
			t.Errorf("%s: TimeTextFor refused a parsed value", c.name)
			continue
		}
		if again, ok := ParseTimeText(c.dbType, text); !ok || again.Format("2006-01-02 15:04:05") != got.Format("2006-01-02 15:04:05") {
			t.Errorf("%s: round trip %q -> %v (ok=%v), want %v", c.name, text, again, ok, got)
		}
	}
}
