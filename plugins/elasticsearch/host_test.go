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

// TestHostToElasticsearchPlugin 走完整链路：宿主扫描 manifest、启动真实插件进程、
// 按 caps 组装资源/记录/健康包装器并访问假 ES 服务。
func TestHostToElasticsearchPlugin(t *testing.T) {
	srv, _ := newFakeES(t)
	raw, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m plugin.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	exe := "db-g-plugin-elasticsearch"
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
	defer engine.RemoveExternal("elasticsearch")
	defer engine.RemoveExternal("opensearch")

	meta, ok := engine.Meta("elasticsearch")
	if !ok || meta.Console != engine.SyntaxRequests || len(meta.Fields) != 6 || meta.Icon == nil {
		t.Fatalf("meta = %+v ok=%v", meta, ok)
	}
	if _, ok := engine.Meta("opensearch"); !ok {
		t.Fatal("opensearch kind not registered")
	}

	sess, err := engine.Open(engine.Profile{
		Kind: "elasticsearch", Name: "es-test",
		Options: map[string]string{"endpoints": srv.URL, "indexPattern": "logs"},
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
	if !sess.Caps().Has(engine.CapResources) || !sess.Caps().Has(engine.CapRecords) || !sess.Caps().Has(engine.CapHealth) {
		t.Fatalf("caps = %v", sess.Caps())
	}
	browser, ok := sess.(engine.ResourceBrowser)
	if !ok {
		t.Fatal("ResourceBrowser missing")
	}
	roots, err := browser.ResourceRoots(ctx)
	if err != nil || len(roots) == 0 {
		t.Fatalf("roots = %+v err=%v", roots, err)
	}
	children, err := browser.ResourceChildren(ctx, roots[0].ID, "", "logs", 50)
	if err != nil || len(children.Resources) != 1 || len(children.Resources[0].Actions) == 0 {
		t.Fatalf("children = %+v err=%v", children, err)
	}
	actor, ok := sess.(engine.ResourceActioner)
	if !ok {
		t.Fatal("ResourceActioner missing")
	}
	act, err := actor.RunResourceAction(ctx, children.Resources[0].ID, "meta")
	if err != nil || len(act.Properties) == 0 || len(act.Body) == 0 {
		t.Fatalf("meta action = %+v err=%v", act, err)
	}
	defined, err := actor.RunResourceAction(ctx, children.Resources[0].ID, "mapping")
	if err != nil || len(defined.Properties) == 0 || len(defined.Body) == 0 {
		t.Fatalf("mapping action = %+v err=%v", defined, err)
	}
	reader, ok := sess.(engine.RecordReader)
	if !ok {
		t.Fatal("RecordReader missing")
	}
	page, err := reader.RecordPage(ctx, "index:idx", "", 2)
	if err != nil || len(page.Rows) != 2 || page.Cursor == "" {
		t.Fatalf("page = %+v err=%v", page, err)
	}
	detail, err := reader.RecordDetail(ctx, "index:idx", page.IDs[0])
	if err != nil || string(detail.Body) != `{"a":"one"}` {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}
	res, err := sess.RunStatement(ctx, `{"index":"logs"}`)
	if err != nil || !res.IsQuery || len(res.Rows) != 3 || !res.HasMore {
		t.Fatalf("run = %+v err=%v", res, err)
	}
	reqRes, err := sess.RunStatement(ctx, "GET /_cluster/health")
	if err != nil || !reqRes.IsQuery || len(reqRes.Rows) != 1 || reqRes.Columns[0] != "active_shards" {
		t.Fatalf("request run = %+v err=%v", reqRes, err)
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
	if got, err := info.ServerInfo(ctx); err != nil || got.Version != "8.12.0" {
		t.Fatalf("server info = %+v err=%v", got, err)
	}
}
