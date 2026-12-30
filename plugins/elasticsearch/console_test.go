package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"db-g/plugin/protocol"
)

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
