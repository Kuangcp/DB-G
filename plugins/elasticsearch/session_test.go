package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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

func TestElasticsearchOpenRejectsMissingEndpoint(t *testing.T) {
	if _, err := openSession(context.Background(), protocol.Profile{Kind: "elasticsearch"}); err == nil {
		t.Fatal("missing endpoints must fail")
	}
}
