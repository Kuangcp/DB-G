package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"db-g/engine"
	"db-g/plugin"
)

// TestHostToEtcdPlugin 走完整宿主链路：manifest 字段/控制台语法、进程握手、
// 资源树/记录/健康包装器与假 etcd HTTP 网关。
func TestHostToEtcdPlugin(t *testing.T) {
	srv, _ := newFakeEtcd(t, nil)
	raw, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m plugin.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	exe := "db-g-plugin-etcd"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	m.Entrypoint = "bin/" + exe
	dir := filepath.Join(t.TempDir(), m.ID, m.Version)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "bin", exe), ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build plugin: %v\n%s", err, out)
	}
	manifestData, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifestData, 0o644); err != nil {
		t.Fatal(err)
	}
	manager := plugin.NewManager(plugin.Options{CoreVersion: "1.1.0", StartTimeout: 5 * time.Second, IdleTimeout: time.Minute, Logf: func(level, msg string, kv ...any) { t.Logf("%s %s %v", level, msg, kv) }})
	t.Cleanup(manager.Close)
	if err := manager.Load(filepath.Dir(filepath.Dir(dir))); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	defer engine.RemoveExternal("etcd")

	meta, ok := engine.Meta("etcd")
	if !ok || meta.Console != engine.SyntaxCommands || meta.QueryLabel != "etcd command" || !meta.ResourceExport || len(meta.Fields) != 5 || meta.Icon == nil {
		t.Fatalf("meta = %+v ok=%v", meta, ok)
	}
	sess, err := engine.Open(engine.Profile{
		Kind: "etcd", Name: "etcd-test",
		Options: map[string]string{"endpoints": srv.URL, "prefix": "/app/config/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sess.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	browser, ok := sess.(engine.ResourceBrowser)
	if !ok {
		t.Fatal("ResourceBrowser missing")
	}
	roots, err := browser.ResourceRoots(ctx)
	if err != nil || len(roots) != 1 || !roots[0].HasChildren {
		t.Fatalf("roots = %+v err=%v", roots, err)
	}
	children, err := browser.ResourceChildren(ctx, roots[0].ID, "", "", 2)
	if err != nil || len(children.Resources) != 2 || children.Cursor == "" {
		t.Fatalf("children = %+v err=%v", children, err)
	}
	reader, ok := sess.(engine.RecordReader)
	if !ok {
		t.Fatal("RecordReader missing")
	}
	page, err := reader.RecordPage(ctx, roots[0].ID, "", 2)
	if err != nil || len(page.Rows) != 2 || page.Total != 5 {
		t.Fatalf("page = %+v err=%v", page, err)
	}
	detail, err := reader.RecordDetail(ctx, roots[0].ID, "/app/config/a")
	if err != nil || string(detail.Body) != "1" {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}
	res, err := sess.RunStatement(ctx, "GET /app/config/a")
	if err != nil || !res.IsQuery || len(res.Columns) != 5 || len(res.Rows) != 1 {
		t.Fatalf("console GET = %+v err=%v", res, err)
	}
	ping, err := sess.RunStatement(ctx, "PING")
	if err != nil || !ping.IsQuery || len(ping.Rows) != 1 {
		t.Fatalf("console PING = %+v err=%v", ping, err)
	}
	if _, err := sess.RunStatement(ctx, "PUT /app/config/a 2"); err == nil {
		t.Fatal("console write must be rejected")
	}
	health, ok := sess.(engine.HealthReporter)
	if !ok {
		t.Fatal("HealthReporter missing")
	}
	if h, err := health.Health(ctx); err != nil || h.Status != engine.HealthOK {
		t.Fatalf("health = %+v err=%v", h, err)
	}
	info, ok := sess.(engine.ServerInfoer)
	if !ok {
		t.Fatal("ServerInfoer missing")
	}
	if got, err := info.ServerInfo(ctx); err != nil || got.Version != "3.5.17" || got.Database != "/app/config/" {
		t.Fatalf("server info = %+v err=%v", got, err)
	}
	exporter, ok := sess.(engine.ResourceExporter)
	if !ok {
		t.Fatal("ResourceExporter missing")
	}
	var exported []byte
	cursor := ""
	for i := 0; ; i++ {
		if i > 5 {
			t.Fatal("export did not finish")
		}
		part, err := exporter.ExportResource(ctx, "", cursor, engine.ResourceExportOptions{Format: "json"})
		if err != nil {
			t.Fatal(err)
		}
		exported = append(exported, part.Data...)
		if part.Done {
			break
		}
		cursor = part.Next
	}
	var doc struct {
		Format string `json:"format"`
		Count  int    `json:"count"`
		Items  []any  `json:"items"`
	}
	if err := json.Unmarshal(exported, &doc); err != nil {
		t.Fatalf("export JSON = %v\n%s", err, exported)
	}
	if doc.Format != "db-g.etcd.config" || doc.Count != 5 || len(doc.Items) != 5 {
		t.Fatalf("export = %+v", doc)
	}
}
