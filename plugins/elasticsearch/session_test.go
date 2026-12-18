package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"db-g/engine"
	"db-g/plugin"
	"db-g/plugin/protocol"
)

type fakeES struct {
	mu          sync.Mutex
	searchBody  map[string]any
	queryPath   string
	authHeaders []string
	bigPayload  []byte
}

func newFakeES(t *testing.T) (*httptest.Server, *fakeES) {
	t.Helper()
	f := &fakeES{bigPayload: []byte(`{"_index":"idx","_id":"big","found":true,"_source":{"pad":"` + strings.Repeat("x", maxRecordBody+100) + `"}}`)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if h := r.Header.Get("Authorization"); h != "" {
			f.authHeaders = append(f.authHeaders, h)
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			_, _ = io.WriteString(w, `{"cluster_name":"test-cluster","version":{"number":"8.12.0"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/_cluster/health":
			_, _ = io.WriteString(w, `{"status":"green","number_of_nodes":3,"active_shards":10,"unassigned_shards":0}`)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/_cat/indices"):
			idx := strings.TrimPrefix(r.URL.Path, "/_cat/indices")
			idx = strings.TrimPrefix(idx, "/")
			switch idx {
			case "":
				_, _ = io.WriteString(w, `[{"index":"idx","health":"green","status":"open","docs.count":"3","store.size":"1kb","pri":"1","rep":"0"},{"index":"logs","health":"yellow","status":"open","docs.count":"2","store.size":"2kb","pri":"1","rep":"0"}]`)
			case "idx", "idx-alias", "logs":
				_, _ = io.WriteString(w, `[{"index":"idx","health":"green","status":"open","docs.count":"3","store.size":"1kb","pri":"1","rep":"0"}]`)
			default:
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":"index_not_found_exception"}`)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/_cat/aliases":
			_, _ = io.WriteString(w, `[{"alias":"idx-alias","index":"idx"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/plain":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "hello plain")
		case r.Method == http.MethodPost && r.URL.Path == "/idx/_search":
			body, _ := io.ReadAll(r.Body)
			var req map[string]any
			_ = json.Unmarshal(body, &req)
			f.mu.Lock()
			f.searchBody = req
			f.mu.Unlock()
			if _, hasAfter := req["search_after"]; !hasAfter {
				_, _ = io.WriteString(w, `{"took":2,"hits":{"total":{"value":3,"relation":"eq"},"hits":[
					{"_index":"idx","_id":"doc1","_score":1.5,"_source":{"a":"one"},"sort":["doc1"]},
					{"_index":"idx","_id":"doc2","_score":1.0,"_source":{"a":"two"},"sort":["doc2"]}
				]}}`)
				return
			}
			_, _ = io.WriteString(w, `{"took":1,"hits":{"total":{"value":3,"relation":"eq"},"hits":[
				{"_index":"idx","_id":"doc3","_score":0.5,"_source":{"a":"three"},"sort":["doc3"]}
			]}}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/_search"):
			body, _ := io.ReadAll(r.Body)
			var req map[string]any
			_ = json.Unmarshal(body, &req)
			f.mu.Lock()
			f.queryPath = r.URL.Path
			f.searchBody = req
			f.mu.Unlock()
			_, _ = io.WriteString(w, `{"took":3,"hits":{"total":{"value":4,"relation":"eq"},"hits":[
				{"_index":"logs","_id":"d1","_score":1.0,"_source":{"msg":"a"}},
				{"_index":"logs","_id":"d2","_score":0.9,"_source":{"msg":"b"}},
				{"_index":"logs","_id":"d3","_score":0.8,"_source":{"msg":"c"}}
			]}}`)
		case r.Method == http.MethodGet && (r.URL.Path == "/idx" || r.URL.Path == "/logs"):
			name := strings.TrimPrefix(r.URL.Path, "/")
			_, _ = io.WriteString(w, `{"`+name+`":{"aliases":{"`+name+`-alias":{}},"mappings":{"properties":{"a":{"type":"keyword"},"b":{"type":"long"},"obj":{"properties":{"x":{"type":"text"}}}}},"settings":{"index":{"number_of_shards":"1","number_of_replicas":"0","refresh_interval":"1s","creation_date":"1700000000000","uuid":"abc"}}}}`)
		case r.Method == http.MethodGet && (r.URL.Path == "/idx/_mapping" || r.URL.Path == "/logs/_mapping"):
			name := strings.Trim(strings.TrimSuffix(r.URL.Path, "/_mapping"), "/")
			_, _ = io.WriteString(w, `{"`+name+`":{"mappings":{"properties":{"a":{"type":"keyword"},"b":{"type":"long"},"obj":{"properties":{"x":{"type":"text"}}}}}}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/idx/_stats":
			_, _ = io.WriteString(w, `{"indices":{"idx":{"primaries":{"docs":{"count":3},"store":{"size_in_bytes":100},"segments":{"count":2}},"total":{"docs":{"count":3},"store":{"size_in_bytes":200},"segments":{"count":4}}}}}`)
		case r.Method == http.MethodPost && (r.URL.Path == "/idx/_refresh" || r.URL.Path == "/idx/_close" || r.URL.Path == "/idx/_open"):
			_, _ = io.WriteString(w, `{"acknowledged":true}`)
		case r.Method == http.MethodGet && r.URL.Path == "/idx/_doc/doc1":
			_, _ = io.WriteString(w, `{"_index":"idx","_id":"doc1","_version":2,"_seq_no":7,"found":true,"_source":{"a":"one"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/idx/_doc/big":
			_, _ = w.Write(f.bigPayload)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/idx/_doc/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"_index":"idx","_id":"missing","found":false}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"not found"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, f
}

func openESForTest(t *testing.T, srv *httptest.Server, extra map[string]string) *esSession {
	t.Helper()
	opts := map[string]string{"endpoints": srv.URL, "index_pattern": "*"}
	for k, v := range extra {
		opts[k] = v
	}
	s, err := openSession(context.Background(), protocol.Profile{Kind: "elasticsearch", Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestElasticsearchResourcesAndDetail(t *testing.T) {
	srv, _ := newFakeES(t)
	s := openESForTest(t, srv, nil)
	ctx := context.Background()
	roots, err := s.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || roots[0].ID != "root" || !roots[0].HasChildren || roots[0].Kind != "group" {
		t.Fatalf("roots = %+v", roots)
	}
	page1, err := s.Children(ctx, "root", "", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page1.Resources) != 1 || page1.Resources[0].ID != "index:idx" || page1.Done || page1.Cursor == "" {
		t.Fatalf("children page1 = %+v", page1)
	}
	idx := page1.Resources[0]
	if idx.Badge != "green" || len(idx.Actions) == 0 {
		t.Fatalf("index resource = %+v", idx)
	}
	hasAction := false
	for _, act := range idx.Actions {
		if act.ID == "meta" && act.Labels["zh-Hans"] == "查看索引元信息" {
			hasAction = true
		}
	}
	if !hasAction {
		t.Fatalf("index actions = %+v", idx.Actions)
	}
	filtered, err := s.Children(ctx, "root", "", "LOG", 50)
	if err != nil || len(filtered.Resources) != 1 || filtered.Resources[0].ID != "index:logs" || !filtered.Done {
		t.Fatalf("filtered children = %+v err=%v", filtered, err)
	}
	page2, err := s.Children(ctx, "root", page1.Cursor, "", 2)
	if err != nil || len(page2.Resources) != 2 || !page2.Done {
		t.Fatalf("children page2 = %+v err=%v", page2, err)
	}
	if page2.Resources[1].ID != "alias:idx-alias" || page2.Resources[1].Kind != "alias" {
		t.Fatalf("alias resource = %+v", page2.Resources[1])
	}
	detail, err := s.ResourceDetail(ctx, "index:idx")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Properties) == 0 {
		t.Fatal("detail properties empty")
	}
	foundAliases := false
	for _, p := range detail.Properties {
		if p.Key == "aliases" && strings.Contains(p.Value, "idx-alias") {
			foundAliases = true
		}
	}
	if !foundAliases {
		t.Fatalf("detail missing aliases: %+v", detail.Properties)
	}
	if _, err := s.ResourceDetail(ctx, "index:missing"); !isRPC(err, protocol.CodeResourceNotFound) {
		t.Fatalf("missing detail err = %v", err)
	}
}

func TestElasticsearchFilterRefreshesStaleCatalog(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, `{"version":{"number":"8.12.0"}}`)
		case "/_cluster/health":
			_, _ = io.WriteString(w, `{"status":"yellow"}`)
		case "/_cat/indices":
			calls++
			if calls == 1 {
				_, _ = io.WriteString(w, `[{"index":"other-index","health":"green","status":"open"}]`)
				return
			}
			_, _ = io.WriteString(w, `[{"index":"dify_dataset_doctor_disease_test","health":"yellow","status":"open"}]`)
		case "/_cat/aliases":
			_, _ = io.WriteString(w, `[]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	s := openESForTest(t, srv, nil)
	ctx := context.Background()
	if _, err := s.Children(ctx, "root", "", "", 50); err != nil {
		t.Fatal(err)
	}
	page, err := s.Children(ctx, "root", "", "dify_dataset_doctor", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Resources) != 1 || page.Resources[0].Name != "dify_dataset_doctor_disease_test" {
		t.Fatalf("filtered resources = %+v (cat calls=%d)", page.Resources, calls)
	}
	if calls != 2 {
		t.Fatalf("expected stale catalog refresh, calls=%d", calls)
	}
}

func TestElasticsearchIndexActions(t *testing.T) {
	srv, _ := newFakeES(t)
	s := openESForTest(t, srv, nil)
	ctx := context.Background()
	meta, err := s.RunResourceAction(ctx, "index:idx", "meta")
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Properties) == 0 || len(meta.Body) == 0 || meta.Refresh {
		t.Fatalf("meta action = %+v", meta)
	}
	if !strings.Contains(string(meta.Body), "number_of_shards") {
		t.Fatalf("meta body = %q", meta.Body)
	}
	foundUUID := false
	for _, prop := range meta.Properties {
		if prop.Key == "uuid" && prop.Value == "abc" {
			foundUUID = true
		}
	}
	if !foundUUID {
		t.Fatalf("meta properties missing uuid: %+v", meta.Properties)
	}
	mapping, err := s.RunResourceAction(ctx, "index:idx", "mapping")
	if err != nil {
		t.Fatal(err)
	}
	if len(mapping.Properties) == 0 || len(mapping.Body) == 0 || mapping.Refresh {
		t.Fatalf("mapping action = %+v", mapping)
	}
	foundFields := false
	for _, prop := range mapping.Properties {
		if prop.Key == "fields" && strings.Contains(prop.Value, "obj.x") {
			foundFields = true
		}
	}
	if !foundFields {
		t.Fatalf("mapping properties missing nested field: %+v", mapping.Properties)
	}
	stats, err := s.RunResourceAction(ctx, "index:idx", "stats")
	if err != nil || len(stats.Properties) == 0 {
		t.Fatalf("stats action = %+v err=%v", stats, err)
	}
	refresh, err := s.RunResourceAction(ctx, "index:idx", "refresh")
	if err != nil || refresh.Refresh {
		t.Fatalf("refresh action = %+v err=%v", refresh, err)
	}
	closed, err := s.RunResourceAction(ctx, "index:idx", "close")
	if err != nil || !closed.Refresh {
		t.Fatalf("close action = %+v err=%v", closed, err)
	}
	opened, err := s.RunResourceAction(ctx, "index:idx", "open")
	if err != nil || !opened.Refresh {
		t.Fatalf("open action = %+v err=%v", opened, err)
	}
	if _, err := s.RunResourceAction(ctx, "index:idx", "bogus"); !isRPC(err, protocol.CodeUnsupported) {
		t.Fatalf("unknown action err = %v", err)
	}
}

func TestElasticsearchRecordPagingAndDetail(t *testing.T) {
	srv, fake := newFakeES(t)
	s := openESForTest(t, srv, nil)
	ctx := context.Background()
	page, err := s.RecordPage(ctx, "index:idx", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Rows) != 2 || page.Total != 3 || page.Done || page.Cursor == "" {
		t.Fatalf("page1 = %+v", page)
	}
	if got := protocolString(t, page.Rows[0], 0); got != "idx" {
		t.Fatalf("_index = %q", got)
	}
	if got := protocolString(t, page.Rows[0], 3); got != `{"a":"one"}` {
		t.Fatalf("_source = %q", got)
	}
	fake.mu.Lock()
	body := fake.searchBody
	fake.mu.Unlock()
	if body["size"] != float64(2) || body["search_after"] != nil {
		t.Fatalf("first search body = %+v", body)
	}
	page2, err := s.RecordPage(ctx, "index:idx", page.Cursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Rows) != 1 || !page2.Done || page2.Cursor != "" {
		t.Fatalf("page2 = %+v", page2)
	}
	fake.mu.Lock()
	body = fake.searchBody
	fake.mu.Unlock()
	if body["search_after"] == nil {
		t.Fatalf("second search body missing search_after: %+v", body)
	}
	detail, err := s.RecordDetail(ctx, "index:idx", page.IDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(detail.Body) != `{"a":"one"}` || detail.Truncated {
		t.Fatalf("detail = %+v body=%q", detail, detail.Body)
	}
	if _, err := s.RecordDetail(ctx, "index:idx", encodeRecordID("idx", "missing")); !isRPC(err, protocol.CodeRecordNotFound) {
		t.Fatalf("missing record err = %v", err)
	}
	big, err := s.RecordDetail(ctx, "index:idx", encodeRecordID("idx", "big"))
	if err != nil {
		t.Fatal(err)
	}
	if !big.Truncated || len(big.Body) != maxRecordBody {
		t.Fatalf("big detail truncated=%v len=%d", big.Truncated, len(big.Body))
	}
}

func TestElasticsearchDocumentQueryAndBudget(t *testing.T) {
	srv, fake := newFakeES(t)
	s := openESForTest(t, srv, nil)
	ctx := context.Background()
	res, err := s.Run(ctx, protocol.RunParams{
		SQL:      `{"index":"logs","query":{"match_all":{}},"size":10}`,
		PageSize: 500, BudgetBytes: 8 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || len(res.Rows) != 3 || !res.HasMore || res.Truncated {
		t.Fatalf("result = %+v", res)
	}
	fake.mu.Lock()
	path, body := fake.queryPath, fake.searchBody
	fake.mu.Unlock()
	if path != "/logs/_search" {
		t.Fatalf("query path = %q", path)
	}
	if _, ok := body["index"]; ok {
		t.Fatalf("index must be stripped from body: %+v", body)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: `{`}); err == nil {
		t.Fatal("invalid JSON must fail")
	}
	tiny, err := s.Run(ctx, protocol.RunParams{
		SQL: `{"index":"logs"}`, PageSize: 500, BudgetBytes: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tiny.Rows) != 1 || !tiny.Truncated || !tiny.HasMore {
		t.Fatalf("budget result = %+v", tiny)
	}
}

func TestElasticsearchConsoleRequestMode(t *testing.T) {
	srv, fake := newFakeES(t)
	s := openESForTest(t, srv, nil)
	ctx := context.Background()

	// 裸路径默认 GET；普通对象投影成一行属性表。
	res, err := s.Run(ctx, protocol.RunParams{SQL: "/_cluster/health"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || strings.Join(res.Columns, ",") != "active_shards,number_of_nodes,status,unassigned_shards" || len(res.Rows) != 1 {
		t.Fatalf("health result = %+v", res)
	}
	row, err := protocol.DecodeRow(res.Rows[0])
	if err != nil || row[2] != "green" || row[1] != int64(3) {
		t.Fatalf("health row = %#v err=%v", row, err)
	}

	// 嵌套 JSON 单元格保留成可展开的 JSON 文本。
	res, err = s.Run(ctx, protocol.RunParams{SQL: "GET /idx/_mapping"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Columns, ",") != "idx" || len(res.Rows) != 1 {
		t.Fatalf("mapping result = %+v", res)
	}
	row, err = protocol.DecodeRow(res.Rows[0])
	if err != nil {
		t.Fatal(err)
	}
	cell, ok := row[0].(string)
	if !ok || !strings.Contains(cell, `"properties"`) || !strings.Contains(cell, `"obj"`) {
		t.Fatalf("mapping cell = %#v", row[0])
	}

	// 对象数组按全部键的并集建列，并遵守 PageSize。
	res, err = s.Run(ctx, protocol.RunParams{SQL: "GET /_cat/indices?format=json", PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Columns, ",") != "docs.count,health,index,pri,rep,status,store.size" || len(res.Rows) != 1 || !res.HasMore {
		t.Fatalf("cat indices result = %+v", res)
	}
	row, err = protocol.DecodeRow(res.Rows[0])
	if err != nil || row[2] != "idx" {
		t.Fatalf("cat indices row = %#v err=%v", row, err)
	}

	// POST + JSON body 打到任意只读查询端点；_search 响应继续用 hits 表格。
	fake.mu.Lock()
	fake.searchBody = nil
	fake.mu.Unlock()
	res, err = s.Run(ctx, protocol.RunParams{
		SQL:      "post /logs/_search?size=2\n{\n  \"query\": {\"match_all\": {}}\n}",
		PageSize: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Columns, ",") != "_index,_id,_score,_source" || len(res.Rows) != 2 || !res.HasMore || res.Truncated {
		t.Fatalf("search result = %+v", res)
	}
	fake.mu.Lock()
	path, body := fake.queryPath, fake.searchBody
	fake.mu.Unlock()
	if path != "/logs/_search" {
		t.Fatalf("query path = %q", path)
	}
	if _, ok := body["query"]; !ok {
		t.Fatalf("query body = %+v", body)
	}
	if _, ok := body["index"]; ok {
		t.Fatalf("request body must not invent index: %+v", body)
	}

	// 非 JSON 响应按文本单元格展示。
	res, err = s.Run(ctx, protocol.RunParams{SQL: "GET /plain"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Columns, ",") != "response" || len(res.Rows) != 1 {
		t.Fatalf("plain result = %+v", res)
	}
	row, err = protocol.DecodeRow(res.Rows[0])
	if err != nil || row[0] != "hello plain" {
		t.Fatalf("plain row = %#v err=%v", row, err)
	}

	// 写请求一律拒绝，不发网络请求。
	for _, sql := range []string{
		"DELETE /idx/_doc/1",
		"PUT /idx",
		"PATCH /idx/_doc/1\n{\"doc\":{}}",
		"POST /idx/_doc\n{\"a\":1}",
		"POST /_delete_by_query\n{\"query\":{\"match_all\":{}}}",
		"POST /_reindex\n{}",
		"POST /idx/_close",
	} {
		if _, err := s.Run(ctx, protocol.RunParams{SQL: sql}); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Fatalf("write request %q err = %v", sql, err)
		}
	}

	// _msearch 接受 NDJSON（每行一个 JSON），普通端点仍是单个 JSON。
	if req, err := parseConsoleRequest("POST /_msearch\n{\"index\":\"logs\"}\n{\"query\":{\"match_all\":{}}}\n"); err != nil || len(req.body) == 0 {
		t.Fatalf("msearch request = %+v err=%v", req, err)
	}
	if _, err := parseConsoleRequest("POST /_msearch\n{\"index\":\"logs\"}\n{"); err == nil {
		t.Fatal("invalid NDJSON msearch body must fail")
	}

	// 请求行 / 路径 / body 校验。
	for _, sql := range []string{
		"",
		"GET http://evil/_search",
		"GET //evil/_search",
		"GET /a/../b/_search",
		"GET /_search extra",
		"GET /_search?x=1#frag",
		"POST /_search\n{",
	} {
		if _, err := s.Run(ctx, protocol.RunParams{SQL: sql}); err == nil {
			t.Fatalf("invalid request %q must fail", sql)
		}
	}
}

func TestElasticsearchReadOnlyConsoleWhitelist(t *testing.T) {
	for _, path := range []string{
		"/_search", "/logs/_search", "/logs-*/_count", "/_mget", "/_msearch",
		"/_search/template", "/_msearch/template", "/_search_shards",
		"/_validate/query", "/idx/_validate/query", "/_field_caps", "/idx/_explain/1",
		"/_analyze", "/_terms_enum", "/_render/template", "/_rank_eval",
		"/_knn_search", "/idx/_termvectors/1", "/_mtermvectors", "/_simulate",
		"/idx/_search/",
	} {
		if err := validateReadOnlyConsoleRequest(http.MethodPost, path); err != nil {
			t.Fatalf("POST %s should be allowed: %v", path, err)
		}
	}
	for _, path := range []string{
		"/", "/idx/_doc", "/idx/_update/1", "/_bulk", "/_delete_by_query",
		"/idx/_delete_by_query", "/_reindex", "/idx/_close", "/idx/_refresh",
		"/_search/scroll", "/idx/_doc/_searchx",
	} {
		if err := validateReadOnlyConsoleRequest(http.MethodPost, path); err == nil {
			t.Fatalf("POST %s must be rejected", path)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if err := validateReadOnlyConsoleRequest(method, "/anything"); err != nil {
			t.Fatalf("%s should be allowed: %v", method, err)
		}
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
		if err := validateReadOnlyConsoleRequest(method, "/_search"); err == nil {
			t.Fatalf("%s must be rejected", method)
		}
	}
}

func TestElasticsearchConsoleJSONArrayAndScalar(t *testing.T) {
	// 纯标量 / 标量数组走单列 value；空数组仍返回查询结果。
	res := projectConsoleResponse([]byte(`[1,"two",{"a":true}]`), protocol.RunParams{}, time.Now())
	if strings.Join(res.Columns, ",") != "value" || len(res.Rows) != 3 {
		t.Fatalf("scalar array result = %+v", res)
	}
	for i, want := range []string{"1", "two", `{"a":true}`} {
		row, err := protocol.DecodeRow(res.Rows[i])
		if err != nil || fmt.Sprint(row[0]) != want {
			t.Fatalf("scalar row %d = %#v err=%v", i, row, err)
		}
	}
	res = projectConsoleResponse([]byte(`[]`), protocol.RunParams{}, time.Now())
	if !res.IsQuery || len(res.Rows) != 0 {
		t.Fatalf("empty array result = %+v", res)
	}
	res = projectConsoleResponse([]byte(`42`), protocol.RunParams{}, time.Now())
	if strings.Join(res.Columns, ",") != "value" || len(res.Rows) != 1 {
		t.Fatalf("scalar result = %+v", res)
	}
	// 大单元格被截断并标记 Truncated。
	huge := strings.Repeat("x", maxCellPreview+10)
	res = projectConsoleResponse([]byte(`{"v":"`+huge+`"}`), protocol.RunParams{}, time.Now())
	if !res.Truncated || len(res.Rows) != 1 {
		t.Fatalf("huge result truncated=%v rows=%d", res.Truncated, len(res.Rows))
	}
}

func TestElasticsearchHealthAuthAndManifest(t *testing.T) {
	srv, fake := newFakeES(t)
	s := openESForTest(t, srv, map[string]string{"auth": "apiKey", "api_key": "id:secret"})
	h, err := s.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.Status != "ok" || h.Version != "8.12.0" || h.Message != "" {
		t.Fatalf("health = %+v", h)
	}
	info, err := s.ServerInfo(context.Background())
	if err != nil || info.Version != "8.12.0" || info.Database != "test-cluster" {
		t.Fatalf("server info = %+v err=%v", info, err)
	}
	fake.mu.Lock()
	headers := append([]string(nil), fake.authHeaders...)
	fake.mu.Unlock()
	want := "ApiKey " + base64.StdEncoding.EncodeToString([]byte("id:secret"))
	if len(headers) == 0 || headers[0] != want {
		t.Fatalf("auth headers = %v want %q", headers, want)
	}

	data, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m plugin.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	if len(m.Kinds) != 2 {
		t.Fatalf("kinds = %+v", m.Kinds)
	}
	for _, k := range m.Kinds {
		meta, err := k.Meta()
		if err != nil {
			t.Fatal(err)
		}
		if meta.Console != engine.SyntaxRequests || meta.QueryLabel != "REST request" {
			t.Fatalf("%s meta console=%v label=%q", k.Kind, meta.Console, meta.QueryLabel)
		}
		if !meta.Caps.Has(engine.CapResources) || !meta.Caps.Has(engine.CapRecords) || !meta.Caps.Has(engine.CapHealth) {
			t.Fatalf("%s caps = %v", k.Kind, meta.Caps)
		}
		if len(meta.Fields) != 6 {
			t.Fatalf("%s fields = %+v", k.Kind, meta.Fields)
		}
	}
}

func TestElasticsearchOpenRejectsMissingEndpoint(t *testing.T) {
	if _, err := openSession(context.Background(), protocol.Profile{Kind: "elasticsearch"}); err == nil {
		t.Fatal("missing endpoints must fail")
	}
}

func protocolString(t *testing.T, raw []protocol.Value, index int) string {
	t.Helper()
	v, err := protocol.DecodeValue(raw[index])
	if err != nil {
		t.Fatal(err)
	}
	s, _ := v.(string)
	return s
}

func isRPC(err error, code string) bool {
	var rpc *protocol.RPCError
	if err == nil || !asRPC(err, &rpc) {
		return false
	}
	return rpc.Code == code
}

func asRPC(err error, target **protocol.RPCError) bool {
	for err != nil {
		if r, ok := err.(*protocol.RPCError); ok {
			*target = r
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
