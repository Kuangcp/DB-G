package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"database/sql/driver"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
)

func TestBuildDSN(t *testing.T) {
	dsn, err := buildDSN(protocol.Profile{
		Host: "db.example", Port: 1521, User: "scott", Password: "tiger@x", Database: "ORCLPDB1",
	})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "oracle" || u.Host != "db.example:1521" || u.Path != "/ORCLPDB1" {
		t.Fatalf("dsn = %s", dsn)
	}
	if u.User.Username() != "scott" {
		t.Fatalf("user = %q", u.User.Username())
	}
	if pw, _ := u.User.Password(); pw != "tiger@x" {
		t.Fatalf("password = %q", pw)
	}
	if got := u.Query().Get("program"); got != "db-g" {
		t.Fatalf("program = %q", got)
	}

	dsn, err = buildDSN(protocol.Profile{
		Host: "db.example", Port: 1522, User: "u", Password: "p", Database: "XE",
		Options: map[string]string{"connect_mode": "sid"},
		TLS:     true, TLSInsecure: true,
		Params: "ssl verify=true&lob fetch=post",
	})
	if err != nil {
		t.Fatal(err)
	}
	u, err = url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Path != "" || q.Get("SID") != "XE" || q.Get("ssl") != "true" || q.Get("ssl verify") != "true" || q.Get("lob fetch") != "post" {
		t.Fatalf("dsn = %s query=%v", dsn, q)
	}
	for _, p := range []protocol.Profile{
		{Database: "ORCL"},
		{Host: "db", Database: ""},
		{Host: "db", Database: "ORCL", Options: map[string]string{"connect_mode": "bogus"}},
		{Host: "db", Database: "ORCL", Port: 70000},
		{Host: "db", Database: "ORCL", Params: "bad"},
	} {
		if _, err := buildDSN(p); err == nil {
			t.Fatalf("buildDSN(%+v) must fail", p)
		}
	}
}

func TestBuildTLSConfig(t *testing.T) {
	if cfg, err := buildTLSConfig(protocol.Profile{}); cfg != nil || err != nil {
		t.Fatalf("non-TLS config = %v err=%v", cfg, err)
	}
	dir := t.TempDir()
	_, err := buildTLSConfig(protocol.Profile{TLS: true, TLSCA: filepath.Join(dir, "missing.pem"), TLSInsecure: true})
	if err == nil {
		t.Fatal("missing CA must fail")
	}
	caFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caFile, selfSignedPEM(t), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := buildTLSConfig(protocol.Profile{TLS: true, TLSCA: caFile})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RootCAs == nil || cfg.InsecureSkipVerify {
		t.Fatalf("tls config = %+v", cfg)
	}
	badFile := filepath.Join(dir, "bad.pem")
	_ = os.WriteFile(badFile, []byte("not a pem"), 0600)
	if _, err := buildTLSConfig(protocol.Profile{TLS: true, TLSCA: badFile}); err == nil {
		t.Fatal("invalid CA PEM must fail")
	}
}

func selfSignedPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "dbg-test-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestFormatOracleType(t *testing.T) {
	ni := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	for _, tc := range []struct {
		name            string
		typ             sql.NullString
		len, char, p, s sql.NullInt64
		want            string
	}{
		{"", sql.NullString{String: "VARCHAR2", Valid: true}, ni(100), ni(25), sql.NullInt64{}, sql.NullInt64{}, "varchar2(25)"},
		{"", sql.NullString{String: "NVARCHAR2", Valid: true}, ni(100), ni(50), sql.NullInt64{}, sql.NullInt64{}, "nvarchar2(50)"},
		{"", sql.NullString{String: "CHAR", Valid: true}, ni(10), ni(5), sql.NullInt64{}, sql.NullInt64{}, "char(5)"},
		{"", sql.NullString{String: "RAW", Valid: true}, ni(16), sql.NullInt64{}, sql.NullInt64{}, sql.NullInt64{}, "raw(16)"},
		{"", sql.NullString{String: "NUMBER", Valid: true}, ni(22), sql.NullInt64{}, ni(10), ni(2), "number(10,2)"},
		{"", sql.NullString{String: "NUMBER", Valid: true}, ni(22), sql.NullInt64{}, sql.NullInt64{}, sql.NullInt64{}, "number"},
		{"", sql.NullString{String: "TIMESTAMP", Valid: true}, ni(11), sql.NullInt64{}, sql.NullInt64{}, ni(6), "timestamp(6)"},
		{"", sql.NullString{String: "TIMESTAMP(6) WITH TIME ZONE", Valid: true}, ni(11), sql.NullInt64{}, sql.NullInt64{}, ni(6), "timestamp(6) with time zone"},
		{"", sql.NullString{String: "CLOB", Valid: true}, ni(4000), sql.NullInt64{}, sql.NullInt64{}, sql.NullInt64{}, "clob"},
	} {
		if got := formatOracleType(tc.typ.String, tc.len, tc.char, tc.p, tc.s); got != tc.want {
			t.Errorf("formatOracleType(%q) = %q want %q", tc.typ.String, got, tc.want)
		}
	}
}

func TestNormalizeCellOracle(t *testing.T) {
	got, _, trimmed := normalizeCell(strings.Repeat("汉", 10), "VARCHAR2", 7)
	if !trimmed || len(got.(string)) > 7 {
		t.Fatalf("string trim = %#v trimmed=%v", got, trimmed)
	}
	got, _, _ = normalizeCell([]byte("123.45"), "NUMBER", 0)
	if got != "123.45" {
		t.Fatalf("number bytes = %#v", got)
	}
	got, _, trimmed = normalizeCell([]byte(strings.Repeat("汉", 10)), "CLOB", 7)
	if s, ok := got.(string); !ok || !trimmed || len(s) > 7 {
		t.Fatalf("clob bytes = %#v trimmed=%v", got, trimmed)
	}
	raw := []byte{0xde, 0xad}
	got, n, trimmed := normalizeCell(raw, "BLOB", 0)
	if b, ok := got.([]byte); !ok || len(b) != 2 || n != 2 || trimmed {
		t.Fatalf("blob = %#v n=%d trimmed=%v", got, n, trimmed)
	}
}

func TestIsQueryLikeOracle(t *testing.T) {
	for sqlText, want := range map[string]bool{
		"SELECT 1 FROM dual": true,
		"  -- c\n/* x */ WITH q AS (SELECT 1 FROM dual) SELECT * FROM q": true,
		"(SELECT 1 FROM dual)":                true,
		"INSERT INTO t VALUES (1)":            false,
		"BEGIN NULL; END;":                    false,
		"EXPLAIN PLAN FOR SELECT 1 FROM dual": false,
	} {
		if got := isQueryLike(sqlText); got != want {
			t.Errorf("isQueryLike(%q) = %v want %v", sqlText, got, want)
		}
	}
}

func TestParseOracleParams(t *testing.T) {
	got, err := parseOracleParams("ssl verify=false&lob fetch=post;timeout=30")
	if err != nil {
		t.Fatal(err)
	}
	if got["ssl verify"] != "false" || got["lob fetch"] != "post" || got["timeout"] != "30" {
		t.Fatalf("params = %v", got)
	}
	if _, err := parseOracleParams("ssl verify=false&bad"); err == nil {
		t.Fatal("missing '=' must fail")
	}
}

// ---- 假 database/sql 驱动：验证查询预算、流式读取与事务 ----

var registerFakeOnce sync.Once

func initFakeDriver() {
	registerFakeOnce.Do(func() { sql.Register("oracle-fake-test", fakeDriver{}) })
}

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) { return &fakeConn{}, nil }

type fakeConn struct{}

func (fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare unsupported")
}
func (fakeConn) Close() error              { return nil }
func (fakeConn) Begin() (driver.Tx, error) { return fakeTx{}, nil }
func (fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return fakeTx{}, nil
}
func (fakeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "BOOM") {
		return nil, errors.New("boom")
	}
	if strings.Contains(query, "PLAN_TABLE_OUTPUT") {
		return &fakeRows{
			cols: []string{"PLAN_TABLE_OUTPUT"},
			rows: [][]driver.Value{
				{"Plan hash value: 12345"},
				{"-------------------------------------------------------------------"},
				{"| Id  | Operation         | Name | E-Rows | Cost (%CPU)| A-Rows | A-Time     |"},
				{"-------------------------------------------------------------------"},
				{"|   0 | SELECT STATEMENT  |      |      1 |     3   (0)|      1 | 00:00:00.01 |"},
				{"|   1 |  TABLE ACCESS FULL| EMP  |     10 |     3   (0)|     10 | 00:00:00.02 |"},
				{"-------------------------------------------------------------------"},
			},
		}, nil
	}
	return &fakeRows{
		cols: []string{"ID", "NAME", "AMOUNT", "RAWCOL"},
		rows: [][]driver.Value{
			{int64(1), "alice", "10.50", []byte{1, 2}},
			{int64(2), "bob", "20.25", []byte{3, 4}},
			{int64(3), "carol", "30.00", []byte{5, 6}},
		},
	}, nil
}
func (fakeConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if strings.Contains(query, "FAIL") {
		return nil, errors.New("exec fail")
	}
	return driver.RowsAffected(3), nil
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
	initFakeDriver()
	db, err := sql.Open("oracle-fake-test", "fake")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &session{db: db, schema: "SCOTT"}
}

func TestRunQueryPagingBudgetAndStream(t *testing.T) {
	s := newFakeSession(t)
	ctx := context.Background()
	res, err := s.Run(ctx, protocol.RunParams{SQL: "SELECT * FROM t", PageSize: 2, BudgetBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || len(res.Rows) != 2 || !res.HasMore || res.Truncated {
		t.Fatalf("result = %+v", res)
	}
	if res.Columns[0] != "ID" || len(res.ColumnTypes) != 4 {
		t.Fatalf("columns = %v types=%v", res.Columns, res.ColumnTypes)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "SELECT * FROM t", PageSize: 10, BudgetBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || !res.Truncated || res.HasMore {
		t.Fatalf("budget result rows=%d truncated=%v more=%v", len(res.Rows), res.Truncated, res.HasMore)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "INSERT INTO t VALUES (1)"})
	if err != nil || res.Affected != 3 || res.IsQuery {
		t.Fatalf("exec result = %+v err=%v", res, err)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: "SELECT BOOM"}); err == nil {
		t.Fatal("query error must propagate")
	}
	cols := 0
	rowCount := 0
	var first any
	if err := s.Stream(ctx, "SELECT * FROM t", func(c []string) error {
		cols = len(c)
		return nil
	}, func(row []any) error {
		if rowCount == 0 {
			first = row[1]
		}
		rowCount++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if cols != 4 || rowCount != 3 || first != "alice" {
		t.Fatalf("stream cols=%d rows=%d first=%v", cols, rowCount, first)
	}
}

func TestTxOracle(t *testing.T) {
	s := newFakeSession(t)
	tx, err := s.BeginTx(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	affected, err := tx.Exec(context.Background(), "INSERT INTO t VALUES (:1)", []any{1})
	if err != nil || affected != 3 {
		t.Fatalf("tx exec affected=%d err=%v", affected, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx, err = s.BeginTx(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
}

func TestQuoteAndFormatHelpers(t *testing.T) {
	if got := quoteIdent(`a"b`); got != `"a""b"` {
		t.Fatalf("quoteIdent = %s", got)
	}
	if got := quoteLiteral("a'b"); got != "'a''b'" {
		t.Fatalf("quoteLiteral = %s", got)
	}
	if got := ensureDDLSemicolon("CREATE TABLE x (a NUMBER)\n"); got != "CREATE TABLE x (a NUMBER);" {
		t.Fatalf("ensureDDLSemicolon = %q", got)
	}
	if got := ensureDDLSemicolon("END;"); got != "END;" {
		t.Fatalf("ensureDDLSemicolon = %q", got)
	}
}

func TestExplainOracleFake(t *testing.T) {
	s := newFakeSession(t)
	res, err := s.Explain(context.Background(), "SELECT * FROM emp;", sdk.ExplainOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 1 || res.Columns[0] != "PLAN_TABLE_OUTPUT" || len(res.Rows) < 2 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(planLineText(res.Rows[0][0]), "Plan hash value") {
		t.Fatalf("plan first line = %q", planLineText(res.Rows[0][0]))
	}
	if _, err := s.Explain(context.Background(), "SELECT * FROM emp", sdk.ExplainOptions{Analyze: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Explain(context.Background(), "UPDATE emp SET x = 1", sdk.ExplainOptions{Analyze: true}); err == nil {
		t.Fatal("explain analyze must reject non-query")
	}
}

func TestInjectOracleGatherHint(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"SELECT * FROM emp", "SELECT /*+ GATHER_PLAN_STATISTICS */ * FROM emp"},
		{"WITH q AS (SELECT 1 FROM dual) SELECT * FROM q", "WITH q AS (SELECT 1 FROM dual) SELECT /*+ GATHER_PLAN_STATISTICS */ * FROM q"},
		{"SELECT 'select' FROM dual", "SELECT /*+ GATHER_PLAN_STATISTICS */ 'select' FROM dual"},
	} {
		if got := injectOracleGatherHint(tc.in); got != tc.want {
			t.Errorf("hint(%q) = %q want %q", tc.in, got, tc.want)
		}
	}
}

func planLineText(v protocol.Value) string {
	got, _ := protocol.DecodeValue(v)
	return fmt.Sprint(got)
}
