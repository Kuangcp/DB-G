package rqlite

import (
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"db-g/engine"
	"db-g/internal/integration"

	rqlhttp "github.com/rqlite/rqlite-go-http"
)

// fakeNode 模拟 rqlite 的 /db/request 与 /status；results 按请求顺序返回。
func fakeNode(t *testing.T, results []string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			w.Header().Set("X-Rqlite-Version", "v10.8.1")
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"build":{"version":"10.8.1","branch":"master","commit":"abc"},"node":{"start_time":"2026-12-01T10:00:00Z","uptime":"2h"},"runtime":{"num_goroutine":17,"version":"go1.27"}}`)
		case "/db/request":
			if _, ok := r.URL.Query()["blob_array"]; !ok {
				t.Errorf("blob_array must be requested")
			}
			body := make([]byte, 1024)
			n, _ := r.Body.Read(body)
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(string(body[:n]), `"SELECT 1"`) {
				fmt.Fprint(w, `{"results":[{"columns":["1"],"types":["integer"],"values":[[1]]}]}`)
				return
			}
			fmt.Fprintf(w, `{"results":[%s]}`, strings.Join(results, ","))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func openFake(t *testing.T, srv *httptest.Server) engine.Session {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	s, err := engine.Open(engine.Profile{Kind: "rqlite", Name: "fake", Host: u.Hostname(), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestValueTypes(t *testing.T) {
	srv := fakeNode(t, []string{`{
		"columns":["id","ratio","name","empty"],
		"types":["integer","real","text","null"],
		"values":[[9007199254740993,1.5,"hi",null]]
	}`})
	s := openFake(t, srv)
	res, err := s.RunStatement(context.Background(), "SELECT ...")
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || len(res.Rows) != 1 {
		t.Fatalf("result: %+v", res)
	}
	row := res.Rows[0]
	if row[0] != int64(9007199254740993) {
		t.Fatalf("int64 precision lost: %#v", row[0])
	}
	if row[1] != 1.5 {
		t.Fatalf("real: %#v", row[1])
	}
	if row[2] != "hi" || row[3] != nil {
		t.Fatalf("row: %#v", row)
	}
}

func TestBlobArray(t *testing.T) {
	srv := fakeNode(t, []string{`{
		"columns":["data"],"types":["blob"],"values":[[[222,173,190,239]]]
	}`})
	s := openFake(t, srv)
	res, err := s.RunStatement(context.Background(), "SELECT data FROM t")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := res.Rows[0][0].([]byte)
	if !ok || string(got) != "\xde\xad\xbe\xef" {
		t.Fatalf("blob: %#v", res.Rows[0][0])
	}
}

func TestWriteAffected(t *testing.T) {
	srv := fakeNode(t, []string{`{"last_insert_id":7,"rows_affected":3}`})
	s := openFake(t, srv)
	res, err := s.RunStatement(context.Background(), "UPDATE t SET x = 1")
	if err != nil {
		t.Fatal(err)
	}
	if res.IsQuery || res.Affected != 3 {
		t.Fatalf("result: %+v", res)
	}
}

func TestStatementError(t *testing.T) {
	srv := fakeNode(t, []string{`{"error":"no such table: nope","error_v2":{"message":"no such table: nope"}}`})
	s := openFake(t, srv)
	if _, err := s.RunStatement(context.Background(), "SELECT * FROM nope"); err == nil || !strings.Contains(err.Error(), "no such table") {
		t.Fatalf("err: %v", err)
	}
}

func TestServerInfo(t *testing.T) {
	srv := fakeNode(t, []string{`{"columns":["1"],"types":["integer"],"values":[[1]]}`})
	s := openFake(t, srv)
	info, err := s.(engine.ServerInfoer).ServerInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "10.8.1" {
		t.Fatalf("version: %q", info.Version)
	}
}

func TestParams(t *testing.T) {
	lvl, _, err := parseParams("")
	if err != nil || lvl != rqlhttp.ReadConsistencyLevelStrong {
		t.Fatalf("default level = %v, err=%v", lvl, err)
	}
	if _, _, err := parseParams("level=weak&timeout=5s"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"level=nope", "timeout=5", "wat=1"} {
		if _, _, err := parseParams(raw); err == nil {
			t.Fatalf("%q must fail", raw)
		}
	}
}

func TestCaps(t *testing.T) {
	srv := fakeNode(t, []string{`{"columns":["1"],"types":["integer"],"values":[[1]]}`})
	s := openFake(t, srv)
	caps := s.Caps()
	if !caps.Has(engine.CapObjects) || !caps.Has(engine.CapColumns) || !caps.Has(engine.CapIndexes) ||
		!caps.Has(engine.CapObjectDDL) || !caps.Has(engine.CapObjectStats) || !caps.Has(engine.CapExplain) ||
		!caps.Has(engine.CapForeignKeys) || !caps.Has(engine.CapFetchMore) {
		t.Fatalf("caps: %v", caps)
	}
	if caps.Has(engine.CapEditableResult) || caps.Has(engine.CapExplainAnalyze) {
		t.Fatalf("rqlite must not allow editable results/analyze: %v", caps)
	}
	if _, ok := s.(engine.Transactional); ok {
		t.Fatal("rqlite has no interactive transactions")
	}
}

// TestIntegration 跑真实 rqlite 节点：
//
//	RQLITE_URL=http://localhost:4001 go test ./driver/rqlite -run TestIntegration -v
func TestIntegration(t *testing.T) {
	raw := os.Getenv("RQLITE_URL")
	if raw == "" {
		integration.SkipOrFail(t, "RQLITE_URL not set")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		t.Fatalf("bad RQLITE_URL: %v", err)
	}
	port := 4001
	if ps := u.Port(); ps != "" {
		port, err = strconv.Atoi(ps)
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := engine.Open(engine.Profile{Kind: "rqlite", Name: "it", Host: u.Hostname(), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	table := "zz_rqlite_it_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	must := func(q string) *engine.QueryResult {
		t.Helper()
		res, err := s.RunStatement(ctx, q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return res
	}
	must("CREATE TABLE " + table + " (id INTEGER PRIMARY KEY, ratio REAL, name TEXT, data BLOB)")
	t.Cleanup(func() { _, _ = s.RunStatement(context.Background(), "DROP TABLE IF EXISTS "+table) })
	if res := must("INSERT INTO " + table + " (ratio,name,data) VALUES (1.5,'hi',x'deadbeef')"); res.Affected != 1 {
		t.Fatalf("affected: %d", res.Affected)
	}
	res := must("SELECT id, ratio, name, data, 9007199254740993 AS big FROM " + table)
	if len(res.Rows) != 1 {
		t.Fatalf("rows: %d", len(res.Rows))
	}
	row := res.Rows[0]
	if row[0] != int64(1) || row[1] != 1.5 || row[2] != "hi" || row[4] != int64(9007199254740993) {
		t.Fatalf("row: %#v", row)
	}
	if b, ok := row[3].([]byte); !ok || string(b) != "\xde\xad\xbe\xef" {
		t.Fatalf("blob: %#v", row[3])
	}

	objs, err := s.(engine.SchemaObjectLister).ObjectsIn(ctx, "", engine.ObjectTable)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range objs {
		if o.Name == table {
			found = true
		}
	}
	if !found {
		t.Fatalf("table %q not in object list", table)
	}
	cols, err := s.(engine.SchemaColumnLister).ColumnsIn(ctx, "", table)
	if err != nil || len(cols) != 4 || cols[3].Name != "data" || cols[3].Type != "BLOB" {
		t.Fatalf("columns: %+v err=%v", cols, err)
	}
	must("CREATE INDEX idx_" + table + "_name ON " + table + "(name)")
	idx, err := s.(engine.SchemaIndexLister).IndexesIn(ctx, "", table)
	if err != nil || len(idx) != 1 || idx[0].Name != "idx_"+table+"_name" {
		t.Fatalf("indexes: %+v err=%v", idx, err)
	}
	if len(idx[0].Columns) != 1 || idx[0].Columns[0] != "name" {
		t.Fatalf("index columns: %+v", idx[0])
	}
	must("CREATE TABLE " + table + "_child (id INTEGER PRIMARY KEY, pid INTEGER REFERENCES " + table + "(id))")
	t.Cleanup(func() { _, _ = s.RunStatement(context.Background(), "DROP TABLE IF EXISTS "+table+"_child") })
	fk, err := s.(engine.ForeignKeyer).ForeignKeys(ctx, "", table+"_child")
	if err != nil || len(fk) != 1 || fk[0].Column != "pid" || fk[0].RefTable != table {
		t.Fatalf("fks: %+v err=%v", fk, err)
	}
	ddl, err := s.(engine.SchemaObjectDDLer).ObjectDDLIn(ctx, "", engine.DBObject{Kind: engine.ObjectTable, Name: table})
	if err != nil || !strings.Contains(ddl, table) {
		t.Fatalf("ddl: %q err=%v", ddl, err)
	}
	plan, err := s.(engine.PlanExplainer).Explain(ctx, "SELECT * FROM "+table, engine.ExplainOptions{})
	if err != nil || !plan.IsQuery || len(plan.Rows) == 0 {
		t.Fatalf("plan: %+v err=%v", plan, err)
	}
	stats, err := s.(engine.SchemaObjectStatter).ObjectStatsIn(ctx, "", engine.ObjectTable, table)
	if err != nil || stats.Columns == nil || *stats.Columns != 4 {
		t.Fatalf("stats: %+v err=%v", stats, err)
	}
}

func TestDriverMeta(t *testing.T) {
	m, ok := engine.Meta("rqlite")
	if !ok || m.Label != "rqlite" || m.Order != 15 || m.DefaultPort != 4001 || !m.NoDatabase {
		t.Fatalf("meta: %+v ok=%v", m, ok)
	}
	if got := m.QuoteIdent("a\"b"); got != `"a""b"` {
		t.Fatalf("quote: %q", got)
	}
}

// TLS + 自定义 CA 走完整 HTTPS 握手：httptest 的自签证书写成 PEM 当 CA。
func TestTLSWithCustomCA(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/db/request" {
			fmt.Fprint(w, `{"results":[{"columns":["1"],"types":["integer"],"values":[[1]]}]}`)
			return
		}
		w.Header().Set("X-Rqlite-Version", "v10.8.1")
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // 故意失败的握手不刷测试日志
	srv.StartTLS()
	t.Cleanup(srv.Close)
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	pemData := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caPath, pemData, 0o600); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	open := func(ca string, insecure bool) (engine.Session, error) {
		s, err := engine.Open(engine.Profile{Kind: "rqlite", Host: u.Hostname(), Port: port, TLS: true, TLSCA: ca, TLSInsecure: insecure})
		if err != nil {
			return nil, err
		}
		if err := s.Open(context.Background()); err != nil {
			_ = s.Close()
			return nil, err
		}
		return s, nil
	}
	// 系统根证书不认识自签节点，必须失败。
	if s, err := open("", false); err == nil {
		_ = s.Close()
		t.Fatal("self-signed node must fail without a CA")
	}
	// 指定 CA 后成功。
	s, err := open(caPath, false)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := s.RunStatement(context.Background(), "SELECT 1"); err != nil || len(res.Rows) != 1 {
		t.Fatalf("query over TLS: %+v err=%v", res, err)
	}
	_ = s.Close()
	// 跳过校验也成功。
	s, err = open("", true)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
}
