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

	"db-g/plugin"
	"db-g/plugin/protocol"
	"db-g/toolui"
)

// TestHostRun 把当前插件真的编成 sidecar，再通过宿主 Manager 跑一次 tool.run。
// 单元测试覆盖变换语义；这里覆盖 manifest、握手与 JSONL 往返。
func TestHostRun(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the sidecar")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "bin", "db-g-plugin-string")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-trimpath", "-o", exe, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build plugin: %v\n%s", err, out)
	}
	raw, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var mf plugin.Manifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		t.Fatal(err)
	}
	mf.Dir = dir
	if err := mf.Validate(dir); err != nil {
		t.Fatal(err)
	}

	m := plugin.NewManager(plugin.Options{CoreVersion: "1.0.0", IdleTimeout: time.Minute})
	defer m.Close()
	m.SetManifests([]plugin.Manifest{mf})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := m.RunTool(ctx, "io.db-g.string", "string", protocol.ToolRunParams{
		ActionID: "convert",
		Values: map[string]any{
			"input": "b\na\nb\n", "dedupe": true, "sort": true,
			"quote": "single", "join": true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Values["output"] != "in ('a','b')" {
		t.Fatalf("output = %#v", out.Values)
	}

	out, err = m.RunTool(ctx, "io.db-g.string", "string", protocol.ToolRunParams{
		ActionID: "diff",
		Values:   map[string]any{"before": "a\nb", "after": "a\nc", "collapse": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	segs, err := toolui.DecodeDiff(out.Values["diff_out"])
	if err != nil {
		t.Fatal(err)
	}
	var inserted string
	for _, s := range segs {
		if s.Op == toolui.DiffInsert {
			inserted = s.Text
		}
	}
	if inserted != "c" {
		t.Fatalf("diff segments = %#v", segs)
	}

	out, err = m.RunTool(ctx, "io.db-g.string", "string", protocol.ToolRunParams{
		ActionID: "quote_json",
		Values:   map[string]any{"esc_input": `{"name":12}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Values["esc_output"] != `"{\"name\":12}"` {
		t.Fatalf("escaped = %#v", out.Values)
	}

	out, err = m.RunTool(ctx, "io.db-g.string", "string", protocol.ToolRunParams{
		ActionID: "unquote_json",
		Values:   map[string]any{"esc_input": `"{\"name\":12}"`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Values["esc_output"] != `{"name":12}` {
		t.Fatalf("unquoted = %#v", out.Values)
	}

	out, err = m.RunTool(ctx, "io.db-g.string", "string", protocol.ToolRunParams{
		ActionID: "json",
		Values:   map[string]any{"json_input": `{"name":12}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Values["json_tree"] != `{"name":12}` {
		t.Fatalf("json tree input = %#v", out.Values)
	}
}
