package main

import (
	"context"
	"testing"

	"db-g/plugin/protocol"
)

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
