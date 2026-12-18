package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
)

func TestBuildDSN(t *testing.T) {
	p := protocol.Profile{
		Host: "db.example", Port: 1433, User: "sa", Password: "p@ss word", Database: "app",
		Options: map[string]string{"instance": "SQLEXPRESS"},
	}
	dsn, err := buildDSN(p)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "sqlserver" || u.Host != "db.example" || u.Path != "/SQLEXPRESS" {
		t.Fatalf("dsn url = %q host=%q path=%q", dsn, u.Host, u.Path)
	}
	if got := u.User.Username(); got != "sa" {
		t.Fatalf("user = %q", got)
	}
	if pw, _ := u.User.Password(); pw != "p@ss word" {
		t.Fatalf("password = %q", pw)
	}
	q := u.Query()
	if q.Get("database") != "app" || q.Get("encrypt") != "disable" || q.Get("app name") != "db-g" {
		t.Fatalf("query = %#v", q)
	}

	p.Port = 1435
	p.TLS = true
	p.TLSInsecure = true
	p.TLSCA = "/etc/ssl/sql-ca.pem"
	p.Params = "encrypt=strict&applicationintent=ReadOnly"
	dsn, err = buildDSN(p)
	if err != nil {
		t.Fatal(err)
	}
	u, _ = url.Parse(dsn)
	if u.Host != "db.example:1435" {
		t.Fatalf("host with custom port = %q", u.Host)
	}
	q = u.Query()
	if q.Get("encrypt") != "strict" || q.Get("trustservercertificate") != "true" ||
		q.Get("certificate") != "/etc/ssl/sql-ca.pem" || q.Get("applicationintent") != "ReadOnly" {
		t.Fatalf("tls query = %#v", q)
	}
	if _, err := buildDSN(protocol.Profile{}); err == nil {
		t.Fatal("missing host must fail")
	}
	if _, err := buildDSN(protocol.Profile{Host: "h", Params: "broken"}); err == nil {
		t.Fatal("invalid params must fail")
	}
}

func TestFormatSQLType(t *testing.T) {
	cases := []struct {
		name                string
		maxLen, prec, scale int64
		want                string
	}{
		{"nvarchar", 100, 0, 0, "nvarchar(50)"},
		{"nvarchar", -1, 0, 0, "nvarchar(max)"},
		{"varchar", -1, 0, 0, "varchar(max)"},
		{"decimal", 9, 18, 2, "decimal(18,2)"},
		{"datetime2", 8, 0, 7, "datetime2(7)"},
		{"uniqueidentifier", 16, 0, 0, "uniqueidentifier"},
	}
	for _, tc := range cases {
		if got := formatSQLType(tc.name, tc.maxLen, tc.prec, tc.scale); got != tc.want {
			t.Errorf("formatSQLType(%q,%d,%d,%d) = %q, want %q", tc.name, tc.maxLen, tc.prec, tc.scale, got, tc.want)
		}
	}
}

func TestNormalizeCell(t *testing.T) {
	guid := []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	got, _, _ := normalizeCell(guid, "UNIQUEIDENTIFIER", maxCellBytes)
	if got != "01234567-89AB-CDEF-0123-456789ABCDEF" {
		t.Fatalf("guid = %v", got)
	}
	got, _, _ = normalizeCell([]byte("12.50"), "DECIMAL", maxCellBytes)
	if got != "12.50" {
		t.Fatalf("decimal = %#v", got)
	}
	got, _, _ = normalizeCell([]byte{0, 0xff}, "VARBINARY", maxCellBytes)
	if b, ok := got.([]byte); !ok || len(b) != 2 {
		t.Fatalf("varbinary = %#v", got)
	}
	got, _, trimmed := normalizeCell(strings.Repeat("汉", 10), "", 7)
	if !trimmed || len(got.(string)) > 7 {
		t.Fatalf("trimmed text = %q trimmed=%v", got, trimmed)
	}
	got, _, trimmed = normalizeCell([]byte(strings.Repeat("汉", 10)), "NVARCHAR", 7)
	if s, ok := got.(string); !ok || !trimmed || len(s) > 7 {
		t.Fatalf("trimmed nvarchar bytes = %#v trimmed=%v", got, trimmed)
	}
}

func TestIsQueryLike(t *testing.T) {
	for _, tc := range []struct {
		sql  string
		want bool
	}{
		{"SELECT 1", true},
		{"  -- comment\nWITH x AS (SELECT 1) SELECT * FROM x", true},
		{"/* a */ EXEC dbo.p", true},
		{"INSERT INTO t VALUES (1)", false},
		{"UPDATE t SET a=1", false},
		{"CREATE TABLE t (id int)", false},
		{"", false},
	} {
		if got := isQueryLike(tc.sql); got != tc.want {
			t.Errorf("isQueryLike(%q) = %v, want %v", tc.sql, got, tc.want)
		}
	}
}

// ---- fake database/sql driver: 覆盖 Run/Stream/Tx 的本地运行时路径 ----

var registerFakeOnce sync.Once

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) { return &fakeConn{}, nil }

type fakeConn struct{}

func (c *fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare not supported in fake")
}
func (c *fakeConn) Close() error              { return nil }
func (c *fakeConn) Begin() (driver.Tx, error) { return fakeTx{}, nil }
func (c *fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return fakeTx{}, nil
}
func (c *fakeConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if strings.Contains(query, "FAIL") {
		return nil, errors.New("exec boom")
	}
	return driver.RowsAffected(3), nil
}
func (c *fakeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "FAIL") {
		return nil, errors.New("query boom")
	}
	if strings.Contains(strings.ToLower(query), "explainme") {
		return &fakeRows{
			cols: []string{"Microsoft SQL Server 2005 XML Showplan"},
			rows: [][]driver.Value{{`<ShowPlanXML xmlns="http://schemas.microsoft.com/sqlserver/2004/07/showplan"><BatchSequence><Batch><Statements><StmtSimple><QueryPlan><RelOp PhysicalOp="Clustered Index Scan" LogicalOp="Clustered Index Scan" EstimateRows="10" TotalSubtreeCost="0.5"><IndexScan><Object Schema="[dbo]" Table="[users]" Index="[PK_users]"/></IndexScan></RelOp></QueryPlan></StmtSimple></Statements></Batch></BatchSequence></ShowPlanXML>`}},
		}, nil
	}
	return &fakeRows{
		cols: []string{"id", "name", "ok", "blob", "at"},
		rows: [][]driver.Value{
			{int64(1), "a", true, []byte{1, 2}, time.Unix(10, 0).UTC()},
			{int64(2), "b", false, []byte{3}, time.Unix(20, 0).UTC()},
			{int64(3), "c", true, nil, nil},
		},
	}, nil
}

type fakeRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

type fakeTx struct{}

func (fakeTx) Commit() error   { return nil }
func (fakeTx) Rollback() error { return nil }

func newFakeSession(t *testing.T) *session {
	t.Helper()
	registerFakeOnce.Do(func() { sql.Register("fake-sqlserver-test", fakeDriver{}) })
	db, err := sql.Open("fake-sqlserver-test", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &session{db: db, schema: "dbo"}
}

func TestRunQueryPagingBudgetExecAndStreamTx(t *testing.T) {
	s := newFakeSession(t)
	ctx := context.Background()

	res, err := s.Run(ctx, protocol.RunParams{SQL: "SELECT 1", PageSize: 2, BudgetBytes: defaultBudget})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || len(res.Rows) != 2 || !res.HasMore || len(res.Columns) != 5 {
		t.Fatalf("paged result = %+v", res)
	}
	if got := res.Rows[0][1].V; got != "a" {
		t.Fatalf("row0 name = %q", got)
	}
	if got := res.Rows[0][2].B; !got {
		t.Fatal("row0 bool should be true")
	}

	res, err = s.Run(ctx, protocol.RunParams{SQL: "SELECT 1", PageSize: 10, BudgetBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Rows) != 1 {
		t.Fatalf("budget result = %+v", res)
	}

	res, err = s.Run(ctx, protocol.RunParams{SQL: "DELETE FROM t"})
	if err != nil || res.IsQuery || res.Affected != 3 {
		t.Fatalf("exec result = %+v err=%v", res, err)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: "SELECT FAIL"}); err == nil {
		t.Fatal("query failure not returned")
	}

	var cols []string
	var rows []string
	if err := s.Stream(ctx, "SELECT 1", func(c []string) error {
		cols = c
		return nil
	}, func(row []any) error {
		rows = append(rows, row[1].(string))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(cols) != 5 || strings.Join(rows, ",") != "a,b,c" {
		t.Fatalf("stream cols=%v rows=%v", cols, rows)
	}

	tx, err := s.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, err := tx.Exec(ctx, "UPDATE t SET a=1", []any{int64(1)})
	if err != nil || n != 3 {
		t.Fatalf("tx exec n=%d err=%v", n, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: "SELECT 1"}); err == nil {
		t.Fatal("closed session must fail")
	}
}

func TestExplainSQLServerEstimate(t *testing.T) {
	s := newFakeSession(t)
	res, err := s.Explain(context.Background(), "SELECT * FROM explainme", sdk.ExplainOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 1 || res.Columns[0] != "Query Plan" || len(res.Rows) != 1 {
		t.Fatalf("result = %+v", res)
	}
	got, _ := protocol.DecodeValue(res.Rows[0][0])
	if !strings.Contains(planValueText(got), "<ShowPlanXML") {
		t.Fatalf("plan value = %v", res.Rows[0][0])
	}
}
