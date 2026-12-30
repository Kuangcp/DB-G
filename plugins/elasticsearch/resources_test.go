package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"db-g/plugin/protocol"
)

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
