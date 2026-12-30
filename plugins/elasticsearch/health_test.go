package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"db-g/engine"
	"db-g/plugin"
	"db-g/plugin/protocol"
)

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
