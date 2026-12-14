package app

import (
	"errors"
	"strings"
	"testing"
)

func TestExportConnProfileRoundTrip(t *testing.T) {
	p := ConnProfile{
		ID: "local-id", Name: "远程库", Kind: "postgres", Host: "db.example", Port: 5433,
		User: "u", Password: "p@ss", Database: "app", Params: "sslmode=require",
		TLS: true, TLSCA: "/etc/ca.pem", TLSInsecure: true,
		QueryTimeout: 12, GuardBlock: true, AIContextStrict: true,
		AIMaskColumns: []string{"email", "phone"},
		FolderID:      "folder-1", LastUsedAt: 1700000000123,
		Tags: []ConnTag{{Label: "prod", Color: "red"}},
	}
	raw := ExportConnProfile(p)
	for _, local := range []string{`"id"`, `"folderID"`, `"lastUsedAt"`, "local-id", "folder-1"} {
		if strings.Contains(raw, local) {
			t.Fatalf("导出不应包含本机字段 %q:\n%s", local, raw)
		}
	}
	got, err := ParseConnProfileExport(raw)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.FolderID, p.LastUsedAt = "", "", 0
	if got.Name != p.Name || got.Kind != p.Kind || got.Host != p.Host || got.Port != p.Port ||
		got.User != p.User || got.Password != p.Password || got.Database != p.Database ||
		got.Params != p.Params || got.TLS != p.TLS || got.TLSCA != p.TLSCA ||
		got.TLSInsecure != p.TLSInsecure || got.QueryTimeout != p.QueryTimeout ||
		got.GuardBlock != p.GuardBlock || got.AIContextStrict != p.AIContextStrict ||
		len(got.AIMaskColumns) != 2 || got.AIMaskColumns[0] != "email" || got.AIMaskColumns[1] != "phone" {
		t.Fatalf("往返后字段不一致:\n got=%+v\nwant=%+v", got, p)
	}
	if len(got.Tags) != 1 || got.Tags[0].Label != "prod" || got.Tags[0].Color != "red" {
		t.Fatalf("标签未还原: %+v", got.Tags)
	}
}

func TestParseConnProfileExportRejectsInvalid(t *testing.T) {
	cases := []string{
		"",
		"hello",
		`{"db-g":"other","version":1,"connection":{"kind":"postgres"}}`,
		`{"db-g":"db-g.connection","version":99,"connection":{"kind":"postgres"}}`,
		`{"db-g":"db-g.connection","version":1,"connection":{"kind":""}}`,
	}
	for _, raw := range cases {
		if _, err := ParseConnProfileExport(raw); !errors.Is(err, ErrConnShareInvalid) {
			t.Fatalf("%q: err=%v, want ErrConnShareInvalid", raw, err)
		}
	}
}
