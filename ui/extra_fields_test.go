package ui

import (
	"testing"

	"db-g/engine"
	"db-g/locales"

	"github.com/egoist/mygo/ui"
)

func TestConnFormExtraFieldsKeepStandardFields(t *testing.T) {
	a := newSidebarRoot(t)
	kind := "test-extra-fields-ui"
	if err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "SQL Extra", DefaultPort: 1433, QuoteIdent: engine.QuoteIdentFunc("sqlserver"),
		Caps: engine.CapObjects,
		ExtraFields: []engine.ConnField{
			{Key: "instance", Label: "Instance", Type: engine.FieldText, Required: true},
			{Key: "auth", Label: "Auth", Type: engine.FieldSelect, Default: "sql",
				Options: []engine.ConnFieldOption{{Value: "sql", Label: "SQL"}, {Value: "token", Label: "Token"}}},
			{Key: "token", Label: "Token", Type: engine.FieldSecret,
				VisibleWhen: &engine.ConnFieldCondition{Key: "auth", Equals: "token"}},
		},
	}, func(engine.Profile) (engine.Session, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal(kind) })
	a.openNewConnForm("")
	a.switchConnKind(kind)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	for _, label := range []string{locales.ConnFormHost(), locales.ConnFormPort(), locales.ConnFormUser(), locales.ConnFormDatabase()} {
		if _, ok := tt.AccessByRole(ui.RoleTextField, label); !ok {
			t.Fatalf("standard field %q missing with extraFields: %v", label, tt.Texts())
		}
	}
	if !tt.HasText(locales.ConnFormSSLSection()) {
		t.Fatalf("TLS section missing with extraFields: %v", tt.Texts())
	}
	if !tt.HasText("Instance") || !tt.HasText("Auth") {
		t.Fatalf("extra fields missing: %v", tt.Texts())
	}
	if tt.HasText("Token") {
		t.Fatalf("conditional field should be hidden: %v", tt.Texts())
	}
	a.connForm.Fields["auth"].Set("token")
	a.bumpConnForm()
	tt.Frame()
	if !tt.HasText("Token") {
		t.Fatalf("conditional field should appear: %v", tt.Texts())
	}
	a.connForm.Name.Set("SQL 库")
	a.connForm.Host.Set("db.example")
	a.connForm.Port.Set("1433")
	a.connForm.User.Set("sa")
	a.connForm.Pass.Set("pw")
	a.connForm.DB.Set("app")
	a.connForm.Fields["instance"].Set("SQLEXPRESS")
	a.connForm.Fields["auth"].Set("token")
	a.connForm.Fields["token"].Set("top-secret")
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.Host != "db.example" || p.Port != 1433 || p.User != "sa" || p.Password != "pw" || p.Database != "app" {
		t.Fatalf("standard profile fields = %+v", p)
	}
	if p.Options["instance"] != "SQLEXPRESS" || p.Options["auth"] != "token" || p.Secrets["token"] != "top-secret" {
		t.Fatalf("extra options = %+v secrets=%+v", p.Options, p.Secrets)
	}
	if err := a.store.Add(p); err != nil {
		t.Fatalf("valid profile with extraFields rejected: %v", err)
	}
	bad := p
	bad.ID = ""
	bad.Options = map[string]string{"auth": "sql"}
	if err := a.store.Add(bad); err == nil {
		t.Fatal("missing required extra field must be rejected")
	}
}

func TestMetadataSchemaPrefersObjectSchema(t *testing.T) {
	if got := metadataSchema("appdb", engine.DBObject{}); got != "appdb" {
		t.Fatalf("empty object schema = %q", got)
	}
	if got := metadataSchema("appdb", engine.DBObject{Schema: "sales"}); got != "sales" {
		t.Fatalf("object schema = %q", got)
	}
}
