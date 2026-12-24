package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"db-g/engine"
	"db-g/toolui"
)

func validManifest(id, version string) Manifest {
	return Manifest{
		ManifestVersion: ManifestVersion,
		ID:              id,
		Name:            "Test " + id,
		Version:         version,
		Protocol:        2,
		Entrypoint:      "bin/plugin",
		Target:          Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Kinds: []KindSpec{{
			Kind:        id,
			Label:       "Test",
			Order:       900,
			Quote:       "double",
			LocalFile:   true,
			ObjectTypes: []string{"table", "view", "sequence"},
			Caps:        []string{"fetch-more", "server-info"},
		}},
	}
}

func writePlugin(t *testing.T, root, id, version string, m Manifest) string {
	t.Helper()
	dir := filepath.Join(root, id, version)
	entry := filepath.Join(dir, m.Entrypoint)
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestManifestValidateAndMeta(t *testing.T) {
	root := t.TempDir()
	m := validManifest("testkind", "1.2.3")
	dir := writePlugin(t, root, m.ID, m.Version, m)
	got := m
	got.Dir = dir
	if err := got.Validate(dir); err != nil {
		t.Fatal(err)
	}
	meta, err := got.Kinds[0].Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.Kind != "testkind" || meta.Label != "Test" || !meta.LocalFile {
		t.Fatalf("meta = %+v", meta)
	}
	if len(meta.ObjectTypes) != 3 || meta.ObjectTypes[2].Kind != engine.ObjectSequence {
		t.Fatalf("object types = %+v", meta.ObjectTypes)
	}
	if meta.QuoteIdent("a\"b") != `"a""b"` {
		t.Fatalf("quote = %q", meta.QuoteIdent("a\"b"))
	}
	caps, serverInfo, stream, err := got.Kinds[0].Capabilities()
	if err != nil {
		t.Fatal(err)
	}
	if caps != engine.CapFetchMore || !serverInfo || stream {
		t.Fatalf("caps = %v serverInfo=%v stream=%v", caps, serverInfo, stream)
	}
}

func TestManifestRejectsUnsupportedAndUnsafe(t *testing.T) {
	m := validManifest("k", "1.0.0")
	m.Entrypoint = "../escape"
	if err := m.Validate(m.Dir); err == nil {
		t.Fatal("escaping entrypoint must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Caps = []string{"keys"}
	if err := m.Validate(""); err == nil {
		t.Fatal("unsupported capability must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Caps = []string{"editable-result"}
	if err := m.Validate(""); err == nil {
		t.Fatal("editable-result without stream must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Caps = []string{"resources", "objects"}
	if err := m.Validate(""); err == nil {
		t.Fatal("mixing resource and relational caps must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Caps = []string{"records"}
	if err := m.Validate(""); err == nil {
		t.Fatal("records without resources must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Caps = []string{"bogus"}
	if err := m.Validate(""); err == nil {
		t.Fatal("unknown capability must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Protocol = 1
	if err := m.Validate(""); err == nil {
		t.Fatal("protocol mismatch must fail")
	}
}

func TestManifestEntrypointSymlinkRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink setup is not portable on Windows")
	}
	root := t.TempDir()
	m := validManifest("k", "1.0.0")
	dir := filepath.Join(root, m.ID, m.Version)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "real")
	if err := os.WriteFile(target, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "bin", "plugin")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	m.Dir = dir
	if err := m.Validate(dir); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err = %v", err)
	}
}

func TestStoreSelectsVersion(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "p1", "1.0.0", validManifest("p1", "1.0.0"))
	writePlugin(t, root, "p1", "1.10.0", validManifest("p1", "1.10.0"))
	if err := os.WriteFile(filepath.Join(root, "p1", "active.json"), []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	list, warnings := NewStore(root).Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(list) != 1 || list[0].Version != "1.0.0" {
		t.Fatalf("active version = %+v", list)
	}
	if err := os.Remove(filepath.Join(root, "p1", "active.json")); err != nil {
		t.Fatal(err)
	}
	list, warnings = NewStore(root).Load()
	if len(warnings) != 0 || len(list) != 1 || list[0].Version != "1.10.0" {
		t.Fatalf("highest version = %+v, warnings=%v", list, warnings)
	}
}

func TestStoreSkipsBrokenPlugin(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "good", "1.0.0", validManifest("good", "1.0.0"))
	bad := filepath.Join(root, "bad", "1.0.0")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "manifest.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, warnings := NewStore(root).Load()
	if len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("list = %+v", list)
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestManifestCoreVersion(t *testing.T) {
	m := validManifest("k", "1.0.0")
	m.Engines.DBG = ">=1.2.0"
	if err := m.CheckCoreVersion("1.1.9"); err == nil {
		t.Fatal("old core must fail")
	}
	if err := m.CheckCoreVersion("1.2.0"); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckCoreVersion("dev"); err != nil {
		t.Fatalf("dev build must skip version gate: %v", err)
	}
	if err := m.CheckCoreVersion("dev-abc123"); err != nil {
		t.Fatalf("dev-revision build must skip version gate: %v", err)
	}
	m.Engines.DBG = "^1.2"
	if err := m.CheckCoreVersion("1.3.0"); err == nil {
		t.Fatal("unsupported range syntax must fail")
	}
}

func validV2Manifest(id string) Manifest {
	m := validManifest(id, "2.0.0")
	m.Kinds = []KindSpec{{
		Kind:        id,
		Label:       "V2",
		Order:       920,
		Console:     "document",
		QueryLabel:  "JSON query",
		QuerySyntax: "json",
		Caps:        []string{"server-info", "resources", "records", "health"},
		Fields: []engine.ConnField{
			{Key: "endpoint", Label: "Endpoint", Type: engine.FieldText, Required: true},
			{Key: "auth", Label: "Auth", Type: engine.FieldSelect, Options: []engine.ConnFieldOption{{Value: "none", Label: "None"}}},
			{Key: "token", Label: "Token", Type: engine.FieldSecret, VisibleWhen: &engine.ConnFieldCondition{Key: "auth", Equals: "token"}},
		},
		Icon:       &engine.IconSpec{ViewBox: "0 0 24 24", Path: "M4 4h16v16H4z", Stroke: 0.5},
		BrandColor: "#FEC514",
	}}
	return m
}

func TestManifestV2FieldsAndMeta(t *testing.T) {
	m := validV2Manifest("v2kind")
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	meta, err := m.Kinds[0].Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.Console != engine.SyntaxDocument || meta.QueryLabel != "JSON query" || meta.QuerySyntax != "json" {
		t.Fatalf("console meta = %+v", meta)
	}
	if len(meta.Fields) != 3 || meta.Fields[0].Key != "endpoint" || !meta.Fields[0].Required {
		t.Fatalf("fields = %+v", meta.Fields)
	}
	if meta.Caps&(engine.CapResources|engine.CapRecords|engine.CapHealth) != engine.CapResources|engine.CapRecords|engine.CapHealth {
		t.Fatalf("caps = %v", meta.Caps)
	}
	if meta.Icon == nil || meta.BrandColor != "#FEC514" {
		t.Fatalf("icon meta = %+v color=%q", meta.Icon, meta.BrandColor)
	}
}

func TestManifestRequestsConsoleMeta(t *testing.T) {
	m := validV2Manifest("v2requests")
	m.Kinds[0].Console = "requests"
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	meta, err := m.Kinds[0].Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.Console != engine.SyntaxRequests {
		t.Fatalf("requests console meta = %v", meta.Console)
	}
}

func TestManifestV2RejectsInvalid(t *testing.T) {
	m := validV2Manifest("v2kind")
	m.Kinds[0].Caps = []string{"records"}
	if err := m.Validate(""); err == nil || !strings.Contains(err.Error(), "requires resources") {
		t.Fatalf("records without resources: %v", err)
	}

	m = validV2Manifest("v2kind")
	m.Kinds[0].Fields[0].Key = "Bad-Key"
	if err := m.Validate(""); err == nil {
		t.Fatal("invalid field key must fail")
	}

	m = validV2Manifest("v2kind")
	m.Kinds[0].Fields[1].Options = nil
	if err := m.Validate(""); err == nil {
		t.Fatal("select without options must fail")
	}

	m = validV2Manifest("v2kind")
	m.Kinds[0].Fields[2].VisibleWhen = &engine.ConnFieldCondition{Key: "missing", Equals: "x"}
	if err := m.Validate(""); err == nil {
		t.Fatal("dangling visibleWhen must fail")
	}

	m = validV2Manifest("v2kind")
	m.Kinds[0].Icon.Path = "<script>"
	if err := m.Validate(""); err == nil {
		t.Fatal("unsafe icon path must fail")
	}

	m = validV2Manifest("v2kind")
	m.Kinds[0].BrandColor = "red"
	if err := m.Validate(""); err == nil {
		t.Fatal("invalid brand color must fail")
	}

}

func TestManifestResourceExport(t *testing.T) {
	m := validV2Manifest("v2export")
	m.Kinds[0].ResourceExport = true
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	meta, err := m.Kinds[0].Meta()
	if err != nil || !meta.ResourceExport {
		t.Fatalf("meta = %+v err=%v", meta, err)
	}
	m.Kinds[0].Caps = []string{"server-info"}
	if err := m.Validate(""); err == nil {
		t.Fatal("resourceExport without resources must fail")
	}
}

func TestManifestExtraFields(t *testing.T) {
	m := validV2Manifest("v2extra")
	m.Kinds[0].ExtraFields = []engine.ConnField{
		{Key: "instance", Label: "Instance", Type: engine.FieldText},
		{Key: "auth_mode", Label: "Auth", Type: engine.FieldSelect, Options: []engine.ConnFieldOption{{Value: "sql", Label: "SQL"}}},
	}
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	meta, err := m.Kinds[0].Meta()
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Fields) != 3 || len(meta.ExtraFields) != 2 || len(meta.AllFields()) != 5 {
		t.Fatalf("meta fields = %+v extra=%+v", meta.Fields, meta.ExtraFields)
	}
	m.Kinds[0].ExtraFields[0].Key = m.Kinds[0].Fields[0].Key
	if err := m.Validate(""); err == nil || !strings.Contains(err.Error(), "duplicate field key") {
		t.Fatalf("duplicate across fields: %v", err)
	}
}

func TestSQLServerPluginManifest(t *testing.T) {
	raw, err := os.ReadFile("../plugins/sqlserver/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	if len(m.Kinds) != 1 || m.Kinds[0].Kind != "sqlserver" {
		t.Fatalf("kinds = %+v", m.Kinds)
	}
	meta, err := m.Kinds[0].Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.DefaultPort != 1433 || !meta.Caps.Has(engine.CapObjects) || !meta.Caps.Has(engine.CapColumns) ||
		!meta.Caps.Has(engine.CapExplain) || !meta.Caps.Has(engine.CapExplainAnalyze) || !meta.Caps.Has(engine.CapEditableResult) || len(meta.ExtraFields) != 1 || meta.ExtraFields[0].Key != "instance" {
		t.Fatalf("meta = %+v", meta)
	}
	if got := meta.QuoteIdent("a]b"); got != "[a]]b]" {
		t.Fatalf("quoteIdent = %q", got)
	}
}

func validToolManifest(id string) Manifest {
	return Manifest{
		ManifestVersion: ManifestVersion,
		ID:              id,
		Name:            "Tool " + id,
		Version:         "1.0.0",
		Protocol:        2,
		Entrypoint:      "bin/plugin",
		Tools: []toolui.Tool{{
			ID:      "string",
			Label:   "String",
			AutoRun: "convert",
			UI: toolui.Widget{
				Type: toolui.TypeColumn,
				Children: []toolui.Widget{
					{Type: toolui.TypeEditor, ID: "input"},
					{Type: toolui.TypeButton, Action: "convert", Label: "Convert"},
				},
			},
		}},
	}
}

func TestManifestV3ToolsOnly(t *testing.T) {
	m := validToolManifest("tools-only")
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	if len(m.Kinds) != 0 || len(m.Tools) != 1 || m.Tools[0].ID != "string" {
		t.Fatalf("manifest = %+v", m)
	}
}

func TestManifestV2StillValid(t *testing.T) {
	m := validManifest("v2kind", "1.0.0")
	m.ManifestVersion = 2
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	m.Tools = validToolManifest("x").Tools
	if err := m.Validate(""); err == nil || !strings.Contains(err.Error(), "manifestVersion 3") {
		t.Fatalf("v2 with tools err = %v", err)
	}
}

func TestManifestToolValidation(t *testing.T) {
	m := validToolManifest("tools")
	m.Tools = append(m.Tools, m.Tools[0])
	if err := m.Validate(""); err == nil || !strings.Contains(err.Error(), "duplicate tool") {
		t.Fatalf("duplicate tool err = %v", err)
	}

	m = validToolManifest("tools")
	m.Tools[0].UI.Children = nil
	if err := m.Validate(""); err == nil || !strings.Contains(err.Error(), "no children") {
		t.Fatalf("bad ui err = %v", err)
	}

	m = validToolManifest("tools")
	m.Kinds, m.Tools = nil, nil
	if err := m.Validate(""); err == nil || !strings.Contains(err.Error(), "no kinds or tools") {
		t.Fatalf("empty manifest err = %v", err)
	}

	m = validToolManifest("tools")
	m.ManifestVersion = 4
	if err := m.Validate(""); err == nil || !strings.Contains(err.Error(), "manifestVersion") {
		t.Fatalf("version err = %v", err)
	}
}

func TestOraclePluginManifest(t *testing.T) {
	raw, err := os.ReadFile("../plugins/oracle/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	if len(m.Kinds) != 1 || m.Kinds[0].Kind != "oracle" {
		t.Fatalf("kinds = %+v", m.Kinds)
	}
	meta, err := m.Kinds[0].Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.DefaultPort != 1521 || !meta.Caps.Has(engine.CapObjects) || !meta.Caps.Has(engine.CapEditableResult) || !meta.Caps.Has(engine.CapExplain) || !meta.Caps.Has(engine.CapExplainAnalyze) ||
		len(meta.ExtraFields) != 1 || meta.ExtraFields[0].Key != "connect_mode" || meta.ExtraFields[0].Type != engine.FieldSelect {
		t.Fatalf("meta = %+v", meta)
	}
	if got := meta.QuoteIdent("a"); got != `"a"` {
		t.Fatalf("quoteIdent = %q", got)
	}
	hasMatView := false
	for _, ot := range meta.ObjectTypes {
		if ot.Kind == engine.ObjectMaterializedView {
			hasMatView = true
		}
	}
	if !hasMatView {
		t.Fatalf("objectTypes = %+v", meta.ObjectTypes)
	}
}

func TestStringPluginManifest(t *testing.T) {
	raw, err := os.ReadFile("../plugins/string/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(""); err != nil {
		t.Fatal(err)
	}
	if len(m.Kinds) != 0 || len(m.Tools) != 1 || m.Tools[0].ID != "string" {
		t.Fatalf("manifest = %+v", m)
	}
	tl := m.Tools[0]
	for _, action := range []string{"convert", "diff", "unescape_lines", "escape_lines", "unquote_json", "quote_json", "json"} {
		if !tl.HasAction(action) {
			t.Fatalf("missing action %q in %v", action, tl.Actions())
		}
	}
	tabs := tl.UI.Children[0]
	if tabs.Type != toolui.TypeTabs || len(tabs.Children) != 4 {
		t.Fatalf("tabs = %+v", tabs)
	}
	if tabs.Children[0].AutoRun != "convert" || tabs.Children[1].AutoRun != "diff" ||
		tabs.Children[2].AutoRun != "" || tabs.Children[3].AutoRun != "json" {
		t.Fatalf("page autoRun = %q, %q, %q, %q", tabs.Children[0].AutoRun, tabs.Children[1].AutoRun,
			tabs.Children[2].AutoRun, tabs.Children[3].AutoRun)
	}
}
