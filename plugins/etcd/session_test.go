package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"db-g/engine"
	"db-g/plugin"
	"db-g/plugin/protocol"
)

type fakeEtcd struct {
	mu           sync.Mutex
	keys         map[string][]byte
	revision     int64
	compacted    int64
	user         string
	password     string
	token        string
	authHeaders  []string
	rangeBodies  []map[string]any
	requireToken bool
}

func newFakeEtcd(t *testing.T, keys map[string][]byte) (*httptest.Server, *fakeEtcd) {
	t.Helper()
	if keys == nil {
		keys = map[string][]byte{
			"/app/config/a":     []byte("1"),
			"/app/config/b":     []byte("2"),
			"/app/config/sub/x": []byte("x"),
			"/app/config/sub/y": []byte("y"),
			"/app/config/z":     []byte("3"),
		}
	}
	f := &fakeEtcd{keys: keys, revision: 42, token: "tok", user: "u", password: "p"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/auth/authenticate" {
			f.mu.Lock()
			if h := r.Header.Get("Authorization"); h != "" {
				f.authHeaders = append(f.authHeaders, h)
			}
			f.mu.Unlock()
			if f.requireToken && r.Header.Get("Authorization") != f.token {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"code":16,"message":"etcdserver: invalid auth token"}`)
				return
			}
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v3/auth/authenticate":
			var req struct {
				Name     string `json:"name"`
				Password string `json:"password"`
			}
			_ = json.Unmarshal(body, &req)
			if req.Name != f.user || req.Password != f.password {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"code":2,"message":"etcdserver: authentication failed"}`)
				return
			}
			_, _ = io.WriteString(w, `{"token":"`+f.token+`"}`)
		case "/v3/maintenance/status":
			_, _ = io.WriteString(w, `{"header":{"cluster_id":"1","member_id":"2","revision":"`+strconv.FormatInt(f.revision, 10)+`","raft_term":"7"},"version":"3.5.17","dbSize":"4096","leader":"99","raftIndex":"10","raftTerm":"7"}`)
		case "/v3/kv/range":
			var req struct {
				Key        string `json:"key"`
				RangeEnd   string `json:"range_end"`
				Limit      string `json:"limit"`
				Revision   string `json:"revision"`
				SortOrder  string `json:"sort_order"`
				SortTarget string `json:"sort_target"`
				KeysOnly   bool   `json:"keys_only"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"message":"bad request"}`)
				return
			}
			var raw map[string]any
			_ = json.Unmarshal(body, &raw)
			f.mu.Lock()
			f.rangeBodies = append(f.rangeBodies, raw)
			keys := f.keys
			rev := f.revision
			compacted := f.compacted
			f.mu.Unlock()
			if req.Revision != "" {
				if n, err := strconv.ParseInt(req.Revision, 10, 64); err == nil && n > 0 {
					if compacted > 0 && n < compacted {
						w.WriteHeader(http.StatusBadRequest)
						_, _ = io.WriteString(w, `{"code":11,"message":"etcdserver: mvcc: required revision has been compacted"}`)
						return
					}
					rev = n
				}
			}
			start, _ := base64.StdEncoding.DecodeString(req.Key)
			var end []byte
			if req.RangeEnd != "" {
				end, _ = base64.StdEncoding.DecodeString(req.RangeEnd)
			}
			var matched []string
			for k := range keys {
				kb := []byte(k)
				if len(end) > 0 {
					if bytes.Compare(kb, start) >= 0 && bytes.Compare(kb, end) < 0 {
						matched = append(matched, k)
					}
				} else if bytes.Equal(kb, start) {
					matched = append(matched, k)
				}
			}
			sort.Strings(matched)
			total := len(matched)
			limit := 0
			if req.Limit != "" {
				limit, _ = strconv.Atoi(req.Limit)
			}
			more := false
			if limit > 0 && len(matched) > limit {
				matched = matched[:limit]
				more = true
			}
			resp := map[string]any{
				"header": map[string]any{"revision": strconv.FormatInt(rev, 10)},
				"count":  strconv.Itoa(total),
				"more":   more,
			}
			if len(matched) > 0 {
				kvs := make([]map[string]any, 0, len(matched))
				for i, k := range matched {
					kv := map[string]any{
						"key":             base64.StdEncoding.EncodeToString([]byte(k)),
						"create_revision": strconv.Itoa(i + 1),
						"mod_revision":    strconv.FormatInt(f.revision, 10),
						"version":         strconv.Itoa(i + 1),
						"lease":           strconv.Itoa(i * 10),
					}
					if !req.KeysOnly {
						kv["value"] = base64.StdEncoding.EncodeToString(keys[k])
					}
					kvs = append(kvs, kv)
				}
				resp["kvs"] = kvs
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"not found"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, f
}

func openEtcdForTest(t *testing.T, srv *httptest.Server, extra map[string]string) *etcdSession {
	t.Helper()
	opts := map[string]string{"endpoints": srv.URL, "prefix": "/app/config/"}
	for k, v := range extra {
		opts[k] = v
	}
	s, err := openSession(context.Background(), protocol.Profile{Kind: "etcd", Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestEtcdResourceTreeAndPagination(t *testing.T) {
	srv, _ := newFakeEtcd(t, nil)
	s := openEtcdForTest(t, srv, map[string]string{"prefix": "/app/config"})
	ctx := context.Background()
	roots, err := s.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || roots[0].Kind != "prefix" || roots[0].Name != "/app/config/" || !roots[0].HasChildren {
		t.Fatalf("roots = %+v", roots)
	}
	rootID := roots[0].ID
	p1, err := s.Children(ctx, rootID, "", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(p1.Resources) != 2 || p1.Done || p1.Cursor == "" {
		t.Fatalf("page1 = %+v", p1)
	}
	if p1.Resources[0].Name != "a" || p1.Resources[0].Kind != "key" || p1.Resources[0].HasChildren {
		t.Fatalf("first child = %+v", p1.Resources[0])
	}
	if p1.Resources[1].Name != "b" || p1.Resources[1].Kind != "key" {
		t.Fatalf("second child = %+v", p1.Resources[1])
	}
	p2, err := s.Children(ctx, rootID, p1.Cursor, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.Resources) != 2 || !p2.Done {
		t.Fatalf("page2 = %+v", p2)
	}
	if p2.Resources[0].Kind != "prefix" || p2.Resources[0].Name != "sub" || p2.Resources[0].Label != "sub/" || !p2.Resources[0].HasChildren {
		t.Fatalf("prefix child = %+v", p2.Resources[0])
	}
	if p2.Resources[1].Name != "z" || p2.Resources[1].Kind != "key" {
		t.Fatalf("last child = %+v", p2.Resources[1])
	}
	subChildren, err := s.Children(ctx, p2.Resources[0].ID, "", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(subChildren.Resources) != 1 || subChildren.Resources[0].Name != "x" || subChildren.Done || subChildren.Cursor == "" {
		t.Fatalf("sub page1 = %+v", subChildren)
	}
	subPage2, err := s.Children(ctx, p2.Resources[0].ID, subChildren.Cursor, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(subPage2.Resources) != 1 || subPage2.Resources[0].Name != "y" || !subPage2.Done {
		t.Fatalf("sub page2 = %+v", subPage2)
	}
	filtered, err := s.Children(ctx, rootID, "", "SU", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.Resources) != 1 || filtered.Resources[0].Name != "sub" || !filtered.Done {
		t.Fatalf("filtered = %+v", filtered)
	}
	if _, err := s.Children(ctx, rootID, "!!!", "", 2); !isRPCCode(err, protocol.CodeStaleCursor) {
		t.Fatalf("invalid cursor err = %v", err)
	}
}

func TestEtcdRecordsAndDetails(t *testing.T) {
	srv, fake := newFakeEtcd(t, nil)
	s := openEtcdForTest(t, srv, nil)
	ctx := context.Background()
	roots, _ := s.Roots(ctx)
	rootID := roots[0].ID
	detail, err := s.ResourceDetail(ctx, rootID)
	if err != nil {
		t.Fatal(err)
	}
	props := map[string]string{}
	for _, p := range detail.Properties {
		props[p.Key] = p.Value
	}
	if props["keys"] != "5" || props["prefix"] != "/app/config/" {
		t.Fatalf("prefix detail = %+v", detail.Properties)
	}
	page1, err := s.RecordPage(ctx, rootID, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page1.Rows) != 2 || page1.Done || page1.Total != 5 || page1.Cursor == "" {
		t.Fatalf("page1 = %+v", page1)
	}
	if page1.IDs[0] != "/app/config/a" {
		t.Fatalf("id = %q", page1.IDs[0])
	}
	if got := decodeCell(t, page1.Rows[0][1]); got != "1" {
		t.Fatalf("value = %q", got)
	}
	page2, err := s.RecordPage(ctx, rootID, page1.Cursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Rows) != 2 || page2.Done || page2.Cursor == "" {
		t.Fatalf("page2 = %+v", page2)
	}
	page3, err := s.RecordPage(ctx, rootID, page2.Cursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page3.Rows) != 1 || !page3.Done || page3.Cursor != "" {
		t.Fatalf("page3 = %+v", page3)
	}
	if got := decodeCell(t, page3.Rows[0][0]); got != "/app/config/z" {
		t.Fatalf("last key = %q", got)
	}

	keyDetail, err := s.ResourceDetail(ctx, keyResourceID("/app/config/a"))
	if err != nil {
		t.Fatal(err)
	}
	if len(keyDetail.Properties) == 0 {
		t.Fatal("key detail empty")
	}
	keyPage, err := s.RecordPage(ctx, keyResourceID("/app/config/a"), "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(keyPage.Rows) != 1 || !keyPage.Done || keyPage.IDs[0] != "/app/config/a" {
		t.Fatalf("key page = %+v", keyPage)
	}
	recDetail, err := s.RecordDetail(ctx, rootID, "/app/config/a")
	if err != nil {
		t.Fatal(err)
	}
	if string(recDetail.Body) != "1" || recDetail.Truncated {
		t.Fatalf("record detail = %+v body=%q", recDetail, recDetail.Body)
	}
	version, _ := protocol.DecodeValue(recDetail.Row[2])
	if version != int64(1) {
		t.Fatalf("version cell = %#v", version)
	}
	if _, err := s.RecordDetail(ctx, rootID, "/app/config/missing"); !isRPCCode(err, protocol.CodeRecordNotFound) {
		t.Fatalf("missing detail err = %v", err)
	}
	if _, err := s.RecordPage(ctx, rootID, "bad", 2); !isRPCCode(err, protocol.CodeStaleCursor) {
		t.Fatalf("bad cursor err = %v", err)
	}

	fake.mu.Lock()
	bodies := append([]map[string]any(nil), fake.rangeBodies...)
	fake.mu.Unlock()
	if len(bodies) == 0 || bodies[0]["sort_order"] != "ASCEND" || bodies[0]["sort_target"] != "KEY" {
		t.Fatalf("range request = %+v", bodies)
	}
}

func TestEtcdBinaryAndHugeDetails(t *testing.T) {
	keys := map[string][]byte{
		"/app/config/bin":  {0, 1, 2, 255},
		"/app/config/huge": bytes.Repeat([]byte("a"), maxRecordBody+100),
	}
	srv, _ := newFakeEtcd(t, keys)
	s := openEtcdForTest(t, srv, nil)
	ctx := context.Background()
	roots, _ := s.Roots(ctx)
	rootID := roots[0].ID
	page, err := s.RecordPage(ctx, rootID, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Rows) != 2 {
		t.Fatalf("page = %+v", page)
	}
	binDetail, err := s.RecordDetail(ctx, rootID, "/app/config/bin")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(binDetail.Body), "base64:") || binDetail.Truncated {
		t.Fatalf("binary detail = %+v body=%q", binDetail, binDetail.Body)
	}
	hugeDetail, err := s.RecordDetail(ctx, rootID, "/app/config/huge")
	if err != nil {
		t.Fatal(err)
	}
	if !hugeDetail.Truncated || len(hugeDetail.Body) != maxRecordBody {
		t.Fatalf("huge detail truncated=%v len=%d", hugeDetail.Truncated, len(hugeDetail.Body))
	}
}

func TestEtcdAuthHealthStaleCursorAndManifest(t *testing.T) {
	srv, fake := newFakeEtcd(t, nil)
	fake.requireToken = true
	s := openEtcdForTest(t, srv, map[string]string{"auth": "userPass", "username": "u", "password": "p"})
	ctx := context.Background()
	h, err := s.Health(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if h.Status != "ok" || h.Version != "3.5.17" || h.Duration < 0 {
		t.Fatalf("health = %+v", h)
	}
	info, err := s.ServerInfo(ctx)
	if err != nil || info.Version != "3.5.17" || info.Database != "/app/config/" {
		t.Fatalf("server info = %+v err=%v", info, err)
	}
	fake.mu.Lock()
	headers := append([]string(nil), fake.authHeaders...)
	fake.mu.Unlock()
	if len(headers) == 0 || headers[0] != "tok" {
		t.Fatalf("auth headers = %v", headers)
	}

	roots, _ := s.Roots(ctx)
	page1, err := s.RecordPage(ctx, roots[0].ID, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.compacted = 100
	fake.mu.Unlock()
	if _, err := s.RecordPage(ctx, roots[0].ID, page1.Cursor, 1); !isRPCCode(err, protocol.CodeStaleCursor) {
		t.Fatalf("compacted err = %v", err)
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
	if len(m.Kinds) != 1 {
		t.Fatalf("kinds = %+v", m.Kinds)
	}
	meta, err := m.Kinds[0].Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.Console != engine.SyntaxNone || meta.Label != "etcd" {
		t.Fatalf("meta = %+v", meta)
	}
	if !meta.Caps.Has(engine.CapResources) || !meta.Caps.Has(engine.CapRecords) || !meta.Caps.Has(engine.CapHealth) {
		t.Fatalf("caps = %v", meta.Caps)
	}
	if len(meta.Fields) != 5 {
		t.Fatalf("fields = %+v", meta.Fields)
	}
	for _, f := range meta.Fields {
		if !strings.Contains("abcdefghijklmnopqrstuvwxyz_", f.Key[:1]) || strings.ToLower(f.Key) != f.Key {
			t.Fatalf("field key %q is not snake_case", f.Key)
		}
	}
}

func TestEtcdOpenAuthAndEndpointErrors(t *testing.T) {
	if _, err := openSession(context.Background(), protocol.Profile{Kind: "etcd"}); err == nil {
		t.Fatal("missing endpoints must fail")
	}
	srv, _ := newFakeEtcd(t, nil)
	if _, err := openSession(context.Background(), protocol.Profile{Kind: "etcd", Options: map[string]string{
		"endpoints": srv.URL, "auth": "userPass", "username": "u", "password": "wrong",
	}}); err == nil {
		t.Fatal("wrong password must fail")
	}
}

func decodeCell(t *testing.T, raw protocol.Value) string {
	t.Helper()
	v, err := protocol.DecodeValue(raw)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := v.(string)
	return s
}

func isRPCCode(err error, code string) bool {
	var rpc *protocol.RPCError
	if err == nil || !errors.As(err, &rpc) {
		return false
	}
	return rpc.Code == code
}
