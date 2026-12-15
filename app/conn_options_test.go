package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"db-g/engine"
)

func TestConnOptionsAndSecretsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connections.json")
	s := LoadStore(path)
	p := ConnProfile{
		Name: "plugin", Kind: "postgres", Host: "127.0.0.1", Port: 5432,
		Options: map[string]string{"endpoint": "http://localhost:9200", "index": "*"},
		Secrets: map[string]string{"token": "top-secret"},
	}
	if err := s.Add(p); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "top-secret") {
		t.Fatal("secret must not be written in plain text")
	}
	reloaded := LoadStore(path)
	got, ok := reloaded.Get(s.List()[0].ID)
	if !ok {
		t.Fatal("profile missing")
	}
	if got.Options["endpoint"] != "http://localhost:9200" || got.Options["index"] != "*" {
		t.Fatalf("options = %+v", got.Options)
	}
	if got.Secrets["token"] != "top-secret" {
		t.Fatalf("secret = %q", got.Secrets["token"])
	}
	eng := EngineProfile(got, false)
	if eng.Options["endpoint"] != "http://localhost:9200" || eng.Options["token"] != "top-secret" {
		t.Fatalf("engine options = %+v", eng.Options)
	}
}

func TestConnProfileValidatesPluginFields(t *testing.T) {
	kind := "test-v2-fields"
	if err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "Test V2",
		Fields: []engine.ConnField{
			{Key: "endpoint", Label: "Endpoint", Type: engine.FieldText, Required: true},
			{Key: "auth", Label: "Auth", Type: engine.FieldSelect, Options: []engine.ConnFieldOption{{Value: "none", Label: "None"}, {Value: "token", Label: "Token"}}},
			{Key: "token", Label: "Token", Type: engine.FieldSecret, Required: true,
				VisibleWhen: &engine.ConnFieldCondition{Key: "auth", Equals: "token"}},
		},
	}, func(engine.Profile) (engine.Session, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal(kind)

	s := LoadStore(filepath.Join(t.TempDir(), "connections.json"))
	base := ConnProfile{Name: "p", Kind: kind}
	if err := s.Add(base); err == nil {
		t.Fatal("missing required endpoint must fail")
	}
	base.Options = map[string]string{"endpoint": "http://x"}
	if err := s.Add(base); err != nil {
		t.Fatalf("visible token field must not be required when auth=none: %v", err)
	}
	base.Name = "p2"
	base.Options = map[string]string{"endpoint": "http://x", "auth": "token"}
	if err := s.Add(base); err == nil {
		t.Fatal("visible required secret must fail when empty")
	}
	base.Name = "p3"
	base.Secrets = map[string]string{"token": "abc"}
	if err := s.Add(base); err != nil {
		t.Fatalf("complete profile: %v", err)
	}
}

func TestConnShareIncludesOptionsButNotSecrets(t *testing.T) {
	p := ConnProfile{
		Name: "p", Kind: "postgres", Host: "h", Port: 1,
		Options: map[string]string{"endpoint": "http://x"},
		Secrets: map[string]string{"token": "top-secret"},
	}
	doc := ExportConnProfile(p)
	if !strings.Contains(doc, "http://x") {
		t.Fatalf("options missing: %s", doc)
	}
	if strings.Contains(doc, "top-secret") {
		t.Fatalf("secrets must not be exported: %s", doc)
	}
	got, err := ParseConnProfileExport(doc)
	if err != nil {
		t.Fatal(err)
	}
	if got.Options["endpoint"] != "http://x" || len(got.Secrets) != 0 {
		t.Fatalf("parsed = %+v", got)
	}
}

func TestMetaFingerprintIncludesOptions(t *testing.T) {
	a := ConnProfile{Kind: "postgres", Options: map[string]string{"endpoint": "a"}}
	b := ConnProfile{Kind: "postgres", Options: map[string]string{"endpoint": "b"}}
	if MetaFingerprint(a) == MetaFingerprint(b) {
		t.Fatal("option change must invalidate metadata cache")
	}
}
