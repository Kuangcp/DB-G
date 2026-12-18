package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
)

func TestSQLServerIntegration(t *testing.T) {
	host := os.Getenv("DBG_SQLSERVER_HOST")
	if host == "" {
		if os.Getenv("DBG_REQUIRE_INTEGRATION") == "1" {
			t.Fatal("DBG_SQLSERVER_HOST is required when DBG_REQUIRE_INTEGRATION=1")
		}
		t.Skip("set DBG_SQLSERVER_HOST/PORT/USER/PASSWORD/DB to run SQL Server integration")
	}
	port := 1433
	if raw := os.Getenv("DBG_SQLSERVER_PORT"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatal(err)
		}
		port = n
	}
	p := protocol.Profile{
		Kind: "sqlserver", Host: host, Port: port,
		User: os.Getenv("DBG_SQLSERVER_USER"), Password: os.Getenv("DBG_SQLSERVER_PASSWORD"),
		Database: os.Getenv("DBG_SQLSERVER_DB"),
		Options:  map[string]string{"instance": os.Getenv("DBG_SQLSERVER_INSTANCE")},
		TLS:      os.Getenv("DBG_SQLSERVER_TLS") == "1",
	}
	if os.Getenv("DBG_SQLSERVER_TLS_INSECURE") == "1" {
		p.TLS = true
		p.TLSInsecure = true
	}
	if ca := os.Getenv("DBG_SQLSERVER_TLS_CA"); ca != "" {
		p.TLS = true
		p.TLSCA = ca
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := openSession(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	info, err := s.ServerInfo(ctx)
	if err != nil || info.Version == "" || info.Database == "" {
		t.Fatalf("server info = %+v err=%v", info, err)
	}
	schemas, err := s.Schemas(ctx)
	if err != nil || len(schemas) == 0 {
		t.Fatalf("schemas = %v err=%v", schemas, err)
	}
	schema := "dbo"
	if _, ok := findString(schemas, "dbo"); !ok {
		schema = schemas[0]
	}
	if err := s.UseSchema(ctx, schema); err != nil {
		t.Fatal(err)
	}
	if active, err := s.ActiveSchema(ctx); err != nil || active != schema {
		t.Fatalf("active schema = %q err=%v", active, err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	parent := "dbg_it_parent_" + suffix
	child := "dbg_it_child_" + suffix
	seq := "dbg_it_seq_" + suffix
	cleanup := func() {
		for _, q := range []string{
			"DROP TABLE IF EXISTS " + quoteObject(schema, child),
			"DROP TABLE IF EXISTS " + quoteObject(schema, parent),
			"DROP SEQUENCE IF EXISTS " + quoteObject(schema, seq),
		} {
			_, _ = s.Run(context.Background(), protocol.RunParams{SQL: q})
		}
	}
	defer cleanup()
	if _, err := s.Run(ctx, protocol.RunParams{SQL: fmt.Sprintf(`CREATE TABLE %s (
		id int NOT NULL PRIMARY KEY,
		name nvarchar(50) NULL,
		amount decimal(10,2) NOT NULL DEFAULT 0,
		guid uniqueidentifier NULL DEFAULT NEWID(),
		created datetime2(3) NOT NULL DEFAULT SYSUTCDATETIME()
	)`, quoteObject(schema, parent))}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: fmt.Sprintf(`CREATE TABLE %s (
		id int NOT NULL PRIMARY KEY,
		parent_id int NOT NULL CONSTRAINT FK_%s FOREIGN KEY REFERENCES %s(id),
		note varchar(max) NULL
	)`, quoteObject(schema, child), child, quoteObject(schema, parent))}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: "CREATE SEQUENCE " + quoteObject(schema, seq) + " AS bigint START WITH 10 INCREMENT BY 2"}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if _, err := s.Run(ctx, protocol.RunParams{SQL: fmt.Sprintf(
			"INSERT INTO %s (id, name, amount) VALUES (%d, N'name-%d', %d.50)",
			quoteObject(schema, parent), i, i, i)}); err != nil {
			t.Fatal(err)
		}
	}

	res, err := s.Run(ctx, protocol.RunParams{SQL: "SELECT id, name, amount, guid, created FROM " + quoteObject(schema, parent) + " ORDER BY id", PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || len(res.Rows) != 2 || !res.HasMore || len(res.Columns) != 5 {
		t.Fatalf("query result = %+v", res)
	}
	if got := res.Rows[0][1].V; got != "name-1" {
		t.Fatalf("name = %q", got)
	}
	if res.Rows[0][3].T != protocol.TypeString || len(res.Rows[0][3].V) != 36 {
		t.Fatalf("guid cell = %+v", res.Rows[0][3])
	}

	cols, err := s.Columns(ctx, schema, parent)
	if err != nil || len(cols) != 5 {
		t.Fatalf("columns = %+v err=%v", cols, err)
	}
	if !cols[0].PrimaryKey || cols[2].Generated || cols[2].Type != "decimal(10,2)" {
		t.Fatalf("columns = %+v", cols)
	}
	idxs, err := s.Indexes(ctx, schema, parent)
	if err != nil || len(idxs) == 0 || !idxs[0].Primary {
		t.Fatalf("indexes = %+v err=%v", idxs, err)
	}
	fks, err := s.ForeignKeys(ctx, schema, child)
	if err != nil || len(fks) != 1 || fks[0].RefTable != parent {
		t.Fatalf("foreign keys = %+v err=%v", fks, err)
	}
	ddl, err := s.ObjectDDL(ctx, schema, protocol.Object{Kind: "table", Name: parent})
	if err != nil || !strings.Contains(ddl, "CREATE TABLE") || !strings.Contains(ddl, "PRIMARY KEY") {
		t.Fatalf("table ddl = %q err=%v", ddl, err)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: "SELECT NEXT VALUE FOR " + quoteObject(schema, seq)}); err != nil {
		t.Fatal(err)
	}
	seqVals, err := s.SequenceValues(ctx, schema)
	if err != nil {
		t.Fatal(err)
	}
	foundSeq := false
	for _, sv := range seqVals {
		if sv.Name == seq {
			foundSeq = true
			if sv.Increment != 2 || sv.RestoreSQL == "" {
				t.Fatalf("sequence value = %+v", sv)
			}
		}
	}
	if !foundSeq {
		t.Fatalf("sequence %q not in %+v", seq, seqVals)
	}
	seqDDL, err := s.ObjectDDL(ctx, schema, protocol.Object{Kind: "sequence", Name: seq})
	if err != nil || !strings.Contains(seqDDL, "CREATE SEQUENCE") {
		t.Fatalf("sequence ddl = %q err=%v", seqDDL, err)
	}
	stats, err := s.ObjectStats(ctx, schema, "table", parent)
	if err != nil || stats.Rows == nil || stats.Columns == nil || *stats.Columns != 5 {
		t.Fatalf("stats = %+v err=%v", stats, err)
	}

	streamRows := 0
	if err := s.Stream(ctx, "SELECT id, note FROM "+quoteObject(schema, parent)+" ORDER BY id", func([]string) error {
		return nil
	}, func([]any) error {
		streamRows++
		return nil
	}); err != nil || streamRows != 3 {
		t.Fatalf("stream rows=%d err=%v", streamRows, err)
	}

	tx, err := s.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO "+quoteObject(schema, parent)+" (id, name) VALUES (@p1, @p2)", []any{int64(9), "tx"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "SELECT COUNT(*) FROM " + quoteObject(schema, parent)})
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0].V != "3" {
		t.Fatalf("count after rollback = %+v err=%v", res, err)
	}
	// Explain estimate and actual plan.
	for _, analyze := range []bool{false, true} {
		planRes, err := s.Explain(ctx, "SELECT id, name FROM "+quoteObject(schema, parent), sdk.ExplainOptions{Analyze: analyze})
		if err != nil {
			t.Fatalf("explain analyze=%v: %v", analyze, err)
		}
		if planRes == nil || len(planRes.Rows) != 1 {
			t.Fatalf("explain analyze=%v result = %+v", analyze, planRes)
		}
		val, _ := protocol.DecodeValue(planRes.Rows[0][0])
		if txt := planValueText(val); !strings.Contains(txt, "<ShowPlanXML") {
			t.Fatalf("explain analyze=%v missing ShowPlanXML: %.200s", analyze, txt)
		}
	}
}

func quoteObject(schema, name string) string {
	return quoteIdent(schema) + "." + quoteIdent(name)
}

func findString(xs []string, want string) (int, bool) {
	for i, x := range xs {
		if strings.EqualFold(x, want) {
			return i, true
		}
	}
	return -1, false
}
