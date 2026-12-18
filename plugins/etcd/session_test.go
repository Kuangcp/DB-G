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
	rotateAuth   bool
	authCalls    int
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
			wantToken := f.token
			f.mu.Unlock()
			if f.requireToken && r.Header.Get("Authorization") != wantToken {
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
			f.mu.Lock()
			if f.rotateAuth {
				f.authCalls++
				f.token = "tok" + strconv.Itoa(f.authCalls)
			}
			token := f.token
			f.mu.Unlock()
			_, _ = io.WriteString(w, `{"token":"`+token+`"}`)
		case "/v3/maintenance/status":
			_, _ = io.WriteString(w, `{"header":{"cluster_id":"1","member_id":"2","revision":"`+strconv.FormatInt(f.revision, 10)+`","raft_term":"7"},"version":"3.5.17","dbSize":"4096","leader":"15892246519964470560","raftIndex":"15892246519964470561","raftTerm":"15892246519964470562"}`)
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
	extras := map[string]string{}
	for _, prop := range h.Extras {
		extras[prop.Key] = prop.Value
	}
	if extras["leader"] != "15892246519964470560" || extras["dbSize"] != "4096" || extras["raftTerm"] != "15892246519964470562" {
		t.Fatalf("health extras = %+v", extras)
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
	if meta.Console != engine.SyntaxCommands || meta.Label != "etcd" || meta.QueryLabel != "etcd command" || !meta.ResourceExport {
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

func TestEtcdPrefixScopeEnforced(t *testing.T) {
	keys := map[string][]byte{
		"/app/config/a":     []byte("1"),
		"/app/config/sub/x": []byte("x"),
		"/other/secret":     []byte("s"),
	}
	srv, _ := newFakeEtcd(t, keys)
	s := openEtcdForTest(t, srv, nil)
	ctx := context.Background()
	roots, err := s.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rootID := roots[0].ID

	if _, err := s.Children(ctx, prefixResourceID("/"), "", "", 10); !isRPCCode(err, protocol.CodeResourceNotFound) {
		t.Fatalf("outside root children err = %v", err)
	}
	if _, err := s.Children(ctx, prefixResourceID("/other/"), "", "", 10); !isRPCCode(err, protocol.CodeResourceNotFound) {
		t.Fatalf("outside root prefix err = %v", err)
	}
	if _, err := s.Children(ctx, prefixResourceID("/app/config/sub/"), "", "", 10); err != nil {
		t.Fatalf("inside root prefix failed: %v", err)
	}
	if _, err := s.ResourceDetail(ctx, prefixResourceID("/other/")); !isRPCCode(err, protocol.CodeResourceNotFound) {
		t.Fatalf("outside prefix detail err = %v", err)
	}
	if _, err := s.ResourceDetail(ctx, keyResourceID("/other/secret")); !isRPCCode(err, protocol.CodeResourceNotFound) {
		t.Fatalf("outside key detail err = %v", err)
	}
	if _, err := s.RecordPage(ctx, keyResourceID("/other/secret"), "", 10); !isRPCCode(err, protocol.CodeResourceNotFound) {
		t.Fatalf("outside key page err = %v", err)
	}
	if _, err := s.RecordDetail(ctx, keyResourceID("/other/secret"), ""); !isRPCCode(err, protocol.CodeResourceNotFound) {
		t.Fatalf("outside key record detail err = %v", err)
	}
	if _, err := s.RecordDetail(ctx, rootID, "/other/secret"); !isRPCCode(err, protocol.CodeRecordNotFound) {
		t.Fatalf("outside prefix record detail err = %v", err)
	}
	if _, err := s.RecordDetail(ctx, keyResourceID("/app/config/a"), "/app/config/sub/x"); !isRPCCode(err, protocol.CodeRecordNotFound) {
		t.Fatalf("mismatched record detail err = %v", err)
	}
	if _, err := s.RecordDetail(ctx, keyResourceID("/app/config/a"), ""); err != nil {
		t.Fatalf("inside key record detail failed: %v", err)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: "GET /other/secret"}); err == nil {
		t.Fatal("console GET outside root must fail")
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: "RANGE /"}); err == nil {
		t.Fatal("console RANGE outside root must fail")
	}
}

func TestEtcdConsoleCommands(t *testing.T) {
	keys := map[string][]byte{
		"/app/config/a":     []byte("1"),
		"/app/config/a b":   []byte("space"),
		"/app/config/sub/x": []byte("x"),
		"/app/config/z":     []byte("3"),
	}
	srv, fake := newFakeEtcd(t, keys)
	s := openEtcdForTest(t, srv, nil)
	ctx := context.Background()

	res, err := s.Run(ctx, protocol.RunParams{SQL: `GET "/app/config/a b"`})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || len(res.Columns) != 5 || len(res.Rows) != 1 {
		t.Fatalf("GET result = %+v", res)
	}
	cells := decodeCells(t, res.Rows[0])
	if cells[0] != "/app/config/a b" || cells[1] != "space" || cells[2] != int64(1) {
		t.Fatalf("GET cells = %#v", cells)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "GET /app/config/missing"})
	if err != nil || len(res.Rows) != 0 || len(res.Columns) != 5 {
		t.Fatalf("GET missing = %+v err=%v", res, err)
	}

	res, err = s.Run(ctx, protocol.RunParams{SQL: "RANGE /app/config/ limit=2", PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || len(res.Rows) != 2 || !res.HasMore || res.Truncated {
		t.Fatalf("RANGE limit = %+v", res)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "RANGE /app/config/ limit=10 keys-only", PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 1 || res.Columns[0] != "key" || len(res.Rows) != len(keys) || res.HasMore {
		t.Fatalf("RANGE keys-only = %+v", res)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "RANGE /app/config/ limit=1 rev=40", PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("RANGE rev = %+v", res)
	}
	fake.mu.Lock()
	lastBody := fake.rangeBodies[len(fake.rangeBodies)-1]
	fake.mu.Unlock()
	if lastBody["revision"] != "40" || lastBody["limit"] != "1" {
		t.Fatalf("RANGE rev request = %+v", lastBody)
	}
	res, err = s.Run(ctx, protocol.RunParams{SQL: "RANGE /app/config/ limit=10", PageSize: 10, BudgetBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || !res.Truncated || !res.HasMore {
		t.Fatalf("RANGE budget cut = %+v", res)
	}

	res, err = s.Run(ctx, protocol.RunParams{SQL: "STATUS"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 2 || len(res.Rows) != 6 {
		t.Fatalf("STATUS = %+v", res)
	}
	props := map[string]string{}
	for _, row := range res.Rows {
		c := decodeCells(t, row)
		props[c[0].(string)] = c[1].(string)
	}
	if props["version"] != "3.5.17" || props["revision"] != "42" ||
		props["leader"] != "15892246519964470560" || props["db_size"] != "4096" ||
		props["raft_index"] != "15892246519964470561" || props["raft_term"] != "15892246519964470562" {
		t.Fatalf("STATUS props = %+v", props)
	}

	res, err = s.Run(ctx, protocol.RunParams{SQL: "PING"})
	if err != nil || !res.IsQuery || len(res.Columns) != 1 || len(res.Rows) != 1 {
		t.Fatalf("PING = %+v err=%v", res, err)
	}
	if got := decodeCells(t, res.Rows[0])[0]; got != "PONG" {
		t.Fatalf("PING response = %#v", got)
	}

	for _, sql := range []string{
		"PUT /app/config/a 2",
		"DELETE /app/config/a",
		"GET",
		"GET /other/key",
		"RANGE",
		"RANGE /",
		"RANGE /app/config/ limit=0",
		"RANGE /app/config/ limit=1001",
		"RANGE /app/config/ bogus",
		"STATUS extra",
		"PING extra",
		`GET "unterminated`,
		`GET foo\`,
	} {
		if _, err := s.Run(ctx, protocol.RunParams{SQL: sql}); err == nil {
			t.Fatalf("%q must fail", sql)
		}
	}
}

func TestEtcdReauthOn401(t *testing.T) {
	srv, fake := newFakeEtcd(t, nil)
	fake.requireToken = true
	fake.rotateAuth = true
	s := openEtcdForTest(t, srv, map[string]string{"auth": "userPass", "username": "u", "password": "p"})
	ctx := context.Background()
	roots, err := s.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.token = "expired"
	fake.mu.Unlock()

	page, err := s.RecordPage(ctx, roots[0].ID, "", 2)
	if err != nil || len(page.Rows) != 2 {
		t.Fatalf("page after reauth = %+v err=%v", page, err)
	}
	fake.mu.Lock()
	calls, token := fake.authCalls, fake.token
	fake.mu.Unlock()
	if calls != 2 || token != "tok2" {
		t.Fatalf("reauth calls=%d token=%q", calls, token)
	}
}

func TestEtcdEndpointFailoverOn5xx(t *testing.T) {
	good, _ := newFakeEtcd(t, nil)
	var mu sync.Mutex
	badCalls := 0
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		badCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"message":"node down"}`)
	}))
	t.Cleanup(bad.Close)
	s, err := openSession(context.Background(), protocol.Profile{Kind: "etcd", Options: map[string]string{
		"endpoints": bad.URL + "," + good.URL,
		"prefix":    "/app/config/",
	}})
	if err != nil {
		t.Fatalf("open with failing first endpoint: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	roots, err := s.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.RecordPage(ctx, roots[0].ID, "", 2)
	if err != nil || len(page.Rows) != 2 {
		t.Fatalf("page via failover = %+v err=%v", page, err)
	}
	mu.Lock()
	calls := badCalls
	mu.Unlock()
	if calls == 0 {
		t.Fatal("failing endpoint was never tried")
	}
}

func decodeCells(t *testing.T, row []protocol.Value) []any {
	t.Helper()
	out := make([]any, len(row))
	for i, raw := range row {
		v, err := protocol.DecodeValue(raw)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = v
	}
	return out
}

func TestEtcdExportJSON(t *testing.T) {
	binKey := "/app/config/\xffbin"
	keys := map[string][]byte{
		"/app/config/a": []byte(`{"uri":"/hi","num":9007199254740993}`),
		"/app/config/b": []byte("hello"),
		"/app/config/c": {0xff, 0x00},
		binKey:          []byte("x"),
	}
	srv, _ := newFakeEtcd(t, keys)
	s := openEtcdForTest(t, srv, nil)
	ctx := context.Background()
	var data []byte
	cursor := ""
	for i := 0; ; i++ {
		if i > 10 {
			t.Fatal("export did not finish")
		}
		page, err := s.ExportResource(ctx, "", cursor, "json")
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, page.Data...)
		if page.Done {
			break
		}
		if page.Next == "" {
			t.Fatal("missing next cursor")
		}
		cursor = page.Next
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc struct {
		Format     string `json:"format"`
		Version    int    `json:"version"`
		ExportedAt string `json:"exportedAt"`
		Prefix     string `json:"prefix"`
		Revision   string `json:"revision"`
		Count      int    `json:"count"`
		Items      []struct {
			Key         string `json:"key"`
			KeyEncoding string `json:"keyEncoding"`
			Value       any    `json:"value"`
			Encoding    string `json:"encoding"`
		} `json:"items"`
	}
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("invalid export JSON: %v\n%s", err, data)
	}
	if doc.Format != "db-g.etcd.config" || doc.Version != 1 || doc.Prefix != "/app/config/" ||
		doc.Revision != "42" || doc.Count != len(keys) || doc.ExportedAt == "" {
		t.Fatalf("header = %+v", doc)
	}
	if len(doc.Items) != len(keys) {
		t.Fatalf("items = %+v", doc.Items)
	}
	items := map[string]struct {
		value    any
		encoding string
		keyEnc   string
	}{}
	for _, item := range doc.Items {
		key := item.Key
		if item.KeyEncoding == "base64" {
			raw, err := base64.StdEncoding.DecodeString(item.Key)
			if err != nil {
				t.Fatal(err)
			}
			key = string(raw)
		}
		items[key] = struct {
			value    any
			encoding string
			keyEnc   string
		}{item.Value, item.Encoding, item.KeyEncoding}
	}
	if got := items["/app/config/a"]; got.encoding != "json" {
		t.Fatalf("json item = %+v", got)
	} else if m, ok := got.value.(map[string]any); !ok || m["uri"] != "/hi" || m["num"] != json.Number("9007199254740993") {
		t.Fatalf("json value = %#v", got.value)
	}
	if got := items["/app/config/b"]; got.encoding != "text" || got.value != "hello" {
		t.Fatalf("text item = %+v", got)
	}
	if got := items["/app/config/c"]; got.encoding != "base64" || got.value != base64.StdEncoding.EncodeToString([]byte{0xff, 0x00}) {
		t.Fatalf("binary value item = %+v", got)
	}
	if got := items[binKey]; got.keyEnc != "base64" || got.encoding != "text" || got.value != "x" {
		t.Fatalf("binary key item = %+v", got)
	}

	emptyPage, err := s.ExportResource(ctx, prefixResourceID("/app/config/missing/"), "", "json")
	if err != nil || !emptyPage.Done || emptyPage.Entries != 0 {
		t.Fatalf("empty export page = %+v err=%v", emptyPage, err)
	}
	var emptyDoc struct {
		Count int   `json:"count"`
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(emptyPage.Data, &emptyDoc); err != nil || emptyDoc.Count != 0 || len(emptyDoc.Items) != 0 {
		t.Fatalf("empty export JSON = %v %+v", err, emptyDoc)
	}

	for _, tc := range []struct {
		id     string
		cursor string
		format string
	}{
		{"", "", "jsonl"},
		{keyResourceID("/app/config/a"), "", "json"},
		{prefixResourceID("/other/"), "", "json"},
		{"", "bad-cursor", "json"},
	} {
		if _, err := s.ExportResource(ctx, tc.id, tc.cursor, tc.format); err == nil {
			t.Fatalf("ExportResource(%q, %q, %q) must fail", tc.id, tc.cursor, tc.format)
		}
	}
}

func TestEtcdExportPaginationAndCompaction(t *testing.T) {
	keys := map[string][]byte{}
	for i := range exportPageLimit + 5 {
		keys["/app/config/k"+strconv.Itoa(i)] = []byte(strconv.Itoa(i))
	}
	srv, fake := newFakeEtcd(t, keys)
	s := openEtcdForTest(t, srv, nil)
	ctx := context.Background()
	var data []byte
	cursor := ""
	calls := 0
	for {
		calls++
		if calls > 10 {
			t.Fatal("export did not finish")
		}
		page, err := s.ExportResource(ctx, "", cursor, "")
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, page.Data...)
		if page.Done {
			break
		}
		cursor = page.Next
	}
	if calls < 2 {
		t.Fatalf("expected multiple pages, got %d", calls)
	}
	var doc struct {
		Count int `json:"count"`
		Items []struct {
			Key string `json:"key"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("invalid paginated JSON: %v\n%s", err, data)
	}
	if doc.Count != len(keys) || len(doc.Items) != len(keys) {
		t.Fatalf("count=%d items=%d want=%d", doc.Count, len(doc.Items), len(keys))
	}
	expectedKeys := make([]string, 0, len(keys))
	for k := range keys {
		expectedKeys = append(expectedKeys, k)
	}
	sort.Strings(expectedKeys)
	for i, item := range doc.Items {
		if item.Key != expectedKeys[i] {
			t.Fatalf("item %d key = %q want %q", i, item.Key, expectedKeys[i])
		}
	}

	first, err := s.ExportResource(ctx, "", "", "json")
	if err != nil || first.Done || first.Next == "" {
		t.Fatalf("first page = %+v err=%v", first, err)
	}
	fake.mu.Lock()
	fake.compacted = 43
	fake.mu.Unlock()
	if _, err := s.ExportResource(ctx, "", first.Next, "json"); err == nil || !strings.Contains(err.Error(), "compacted") {
		t.Fatalf("compacted export err = %v", err)
	}
}
