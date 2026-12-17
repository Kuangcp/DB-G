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

func integrationOracleProfile(t *testing.T) protocol.Profile {
	t.Helper()
	host := os.Getenv("DBG_ORACLE_HOST")
	if host == "" {
		if os.Getenv("DBG_REQUIRE_INTEGRATION") == "1" {
			t.Fatal("DBG_ORACLE_HOST is required for Oracle integration test")
		}
		t.Skip("set DBG_ORACLE_HOST to run Oracle integration test")
	}
	port := 1521
	if raw := os.Getenv("DBG_ORACLE_PORT"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("DBG_ORACLE_PORT: %v", err)
		}
		port = v
	}
	service := os.Getenv("DBG_ORACLE_SERVICE")
	if service == "" {
		service = os.Getenv("DBG_ORACLE_DB")
	}
	if service == "" {
		t.Fatal("DBG_ORACLE_SERVICE (or DBG_ORACLE_DB) is required")
	}
	p := protocol.Profile{
		Host: host, Port: port,
		User: os.Getenv("DBG_ORACLE_USER"), Password: os.Getenv("DBG_ORACLE_PASSWORD"),
		Database:    service,
		Options:     map[string]string{"connect_mode": os.Getenv("DBG_ORACLE_CONNECT_MODE")},
		TLS:         os.Getenv("DBG_ORACLE_TLS") == "1",
		TLSInsecure: os.Getenv("DBG_ORACLE_TLS_INSECURE") == "1",
		TLSCA:       os.Getenv("DBG_ORACLE_TLS_CA"),
	}
	if strings.TrimSpace(p.Options["connect_mode"]) == "" {
		p.Options["connect_mode"] = "service"
	}
	return p
}

func TestOracleIntegration(t *testing.T) {
	p := integrationOracleProfile(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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
	active, err := s.ActiveSchema(ctx)
	if err != nil || active == "" {
		t.Fatalf("active schema = %q err=%v", active, err)
	}
	if err := s.UseSchema(ctx, active); err != nil {
		t.Fatalf("UseSchema(%q): %v", active, err)
	}
	suffix := time.Now().UnixNano() % 1_000_000_000
	table := fmt.Sprintf("DBG_IT_T_%d", suffix)
	child := fmt.Sprintf("DBG_IT_C_%d", suffix)
	seq := fmt.Sprintf("DBG_IT_S_%d", suffix)
	view := fmt.Sprintf("DBG_IT_V_%d", suffix)
	qt := quoteIdent(active) + "." + quoteIdent(table)
	qc := quoteIdent(active) + "." + quoteIdent(child)
	qseq := quoteIdent(active) + "." + quoteIdent(seq)
	qview := quoteIdent(active) + "." + quoteIdent(view)
	cleanup := func() {
		for _, stmt := range []string{
			"DROP VIEW " + qview,
			"DROP TABLE " + qc + " PURGE",
			"DROP TABLE " + qt + " PURGE",
			"DROP SEQUENCE " + qseq,
		} {
			_, _ = s.db.ExecContext(context.Background(), stmt)
		}
	}
	defer cleanup()
	for _, stmt := range []string{
		"CREATE TABLE " + qt + ` (
			id NUMBER(10) NOT NULL,
			name VARCHAR2(50),
			amount NUMBER(10,2),
			created_at TIMESTAMP(6) DEFAULT SYSTIMESTAMP NOT NULL,
			CONSTRAINT ` + quoteIdent("PK_DBG_IT_"+strconv.FormatInt(suffix, 10)) + ` PRIMARY KEY (id)
		)`,
		"CREATE TABLE " + qc + ` (
			id NUMBER(10) NOT NULL PRIMARY KEY,
			parent_id NUMBER(10) NOT NULL,
			CONSTRAINT ` + quoteIdent("FK_DBG_IT_"+strconv.FormatInt(suffix, 10)) + ` FOREIGN KEY (parent_id) REFERENCES ` + qt + ` (id)
		)`,
		"CREATE SEQUENCE " + qseq + " START WITH 10 INCREMENT BY 2",
		"CREATE OR REPLACE VIEW " + qview + " AS SELECT id, name FROM " + qt,
		`INSERT INTO ` + qt + ` (id, name, amount) VALUES (1, 'alice', 10.50)`,
		`INSERT INTO ` + qt + ` (id, name, amount) VALUES (2, 'bob', 20.25)`,
		`INSERT INTO ` + qt + ` (id, name, amount) VALUES (3, 'carol', 30.00)`,
		`INSERT INTO ` + qc + ` (id, parent_id) VALUES (10, 1)`,
	} {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed DDL/DML failed: %v\n%s", err, stmt)
		}
	}

	// Query + paging + budget/truncation + exec path.
	res, err := s.Run(ctx, protocol.RunParams{SQL: "SELECT id, name, amount FROM " + qt + " ORDER BY id", PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 3 || len(res.Rows) != 2 || !res.HasMore {
		t.Fatalf("paged result cols=%v rows=%d more=%v", res.Columns, len(res.Rows), res.HasMore)
	}
	if res.Columns[1] != "NAME" || res.ColumnTypes[2] != "NUMBER" {
		t.Fatalf("columns/types = %v / %v", res.Columns, res.ColumnTypes)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "SELECT id, name FROM " + qt + "", PageSize: 10, BudgetBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || !res.Truncated {
		t.Fatalf("tiny budget rows=%d truncated=%v", len(res.Rows), res.Truncated)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "UPDATE " + qt + " SET name = name WHERE id = 1"})
	if err != nil || res.IsQuery {
		t.Fatalf("exec result = %+v err=%v", res, err)
	}

	// Stream all rows.
	var streamCols, streamRows int
	if err := s.Stream(ctx, "SELECT id, name FROM "+qt+" ORDER BY id", func(c []string) error {
		streamCols = len(c)
		return nil
	}, func([]any) error {
		streamRows++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if streamCols != 2 || streamRows != 3 {
		t.Fatalf("stream cols=%d rows=%d", streamCols, streamRows)
	}

	// Objects/counts/page.
	counts, err := s.ObjectCounts(ctx, active)
	if err != nil || counts["table"] < 2 || counts["view"] < 1 || counts["sequence"] < 1 || counts["index"] < 1 {
		t.Fatalf("counts = %v err=%v", counts, err)
	}
	objs, err := s.ObjectsPage(ctx, active, "table", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	foundTable := false
	for _, o := range objs {
		if o.Name == table && o.Schema == active {
			foundTable = true
		}
	}
	if !foundTable {
		t.Fatalf("table %s not found in objects page", table)
	}
	if _, err := s.ObjectsPage(ctx, active, "invalid", 0, 10); err == nil {
		t.Fatal("invalid object kind must fail")
	}

	// Columns/indexes/FKs/DDL/stats/sequences.
	cols, err := s.Columns(ctx, active, table)
	if err != nil || len(cols) != 4 {
		t.Fatalf("columns = %+v err=%v", cols, err)
	}
	if !cols[0].PrimaryKey || cols[0].Type != "number(10)" || cols[2].Type != "number(10,2)" || !strings.HasPrefix(cols[1].Type, "varchar2(") {
		t.Fatalf("columns = %+v", cols)
	}
	indexes, err := s.Indexes(ctx, active, table)
	if err != nil || len(indexes) == 0 || !indexes[0].Primary {
		t.Fatalf("indexes = %+v err=%v", indexes, err)
	}
	fks, err := s.ForeignKeys(ctx, active, child)
	if err != nil || len(fks) != 1 || fks[0].RefTable != table || fks[0].RefColumn != "ID" && fks[0].RefColumn != "id" {
		t.Fatalf("fks = %+v err=%v", fks, err)
	}
	ddl, err := s.ObjectDDL(ctx, active, protocol.Object{Kind: "table", Name: table})
	if err != nil || !strings.Contains(strings.ToUpper(ddl), "CREATE TABLE") {
		t.Fatalf("table ddl err=%v ddl=%s", err, ddl)
	}
	viewDDL, err := s.ObjectDDL(ctx, active, protocol.Object{Kind: "view", Name: view})
	if err != nil || !strings.Contains(strings.ToUpper(viewDDL), "VIEW") {
		t.Fatalf("view ddl err=%v ddl=%s", err, viewDDL)
	}
	stats, err := s.ObjectStats(ctx, active, "table", table)
	if err != nil || stats.Columns == nil || *stats.Columns != 4 {
		t.Fatalf("stats = %+v err=%v", stats, err)
	}
	seqs, err := s.SequenceValues(ctx, active)
	if err != nil {
		t.Fatal(err)
	}
	foundSeq := false
	for _, q := range seqs {
		if q.Name == seq && q.Increment == 2 {
			foundSeq = true
		}
	}
	if !foundSeq {
		t.Fatalf("sequence %s not found in %+v", seq, seqs)
	}

	// Transaction rollback/commit.
	tx, err := s.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO `+qt+` (id, name, amount) VALUES (4, 'rolled', 40)`, nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+qt+` WHERE id = 4`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled row count=%d err=%v", count, err)
	}
	tx, err = s.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO `+qt+` (id, name, amount) VALUES (4, 'committed', 40)`, nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+qt+` WHERE id = 4`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("committed row count=%d err=%v", count, err)
	}
	// Invalid object stats error path.
	if _, err := s.ObjectStats(ctx, active, "table", "DBG_IT_MISSING_"+strconv.FormatInt(suffix, 10)); err == nil {
		t.Fatal("missing object stats must fail")
	}
	// Explain estimate and actual plan.
	for _, analyze := range []bool{false, true} {
		planRes, err := s.Explain(ctx, "SELECT id, name FROM "+qt+" ORDER BY id", sdk.ExplainOptions{Analyze: analyze})
		if err != nil {
			t.Fatalf("explain analyze=%v: %v", analyze, err)
		}
		if planRes == nil || len(planRes.Rows) == 0 {
			t.Fatalf("explain analyze=%v result = %+v", analyze, planRes)
		}
		val, _ := protocol.DecodeValue(planRes.Rows[0][0])
		if txt := fmt.Sprint(val); !strings.Contains(txt, "Plan hash value") && !strings.Contains(txt, "SELECT STATEMENT") {
			t.Fatalf("explain analyze=%v missing plan text: %.200s", analyze, txt)
		}
	}

}
