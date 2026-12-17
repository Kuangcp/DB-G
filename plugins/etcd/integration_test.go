package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"db-g/internal/integration"
	"db-g/plugin/protocol"
)

// 真实 etcd 集成测试默认跳过。手动执行：
//
//	DBG_ETCD_ENDPOINT=http://127.0.0.1:2379 CGO_ENABLED=0 go -C plugins/etcd test \
//	  -run '^TestEtcdIntegration$' -count=1 -v
//
// 可选 DBG_ETCD_USER / DBG_ETCD_PASSWORD。测试只操作 dbg-it-<timestamp>/ 前缀。
func TestEtcdIntegration(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("DBG_ETCD_ENDPOINT"))
	if endpoint == "" {
		integration.SkipOrFail(t, "DBG_ETCD_ENDPOINT 未设置")
	}
	prefix := fmt.Sprintf("/dbg-it-%d/", time.Now().UnixNano())
	client := &http.Client{Timeout: 10 * time.Second}
	token := ""
	post := func(path string, body any, out any) error {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		req, err := http.NewRequest(http.MethodPost, strings.TrimRight(endpoint, "/")+path, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
		}
		if out != nil {
			return json.Unmarshal(data, out)
		}
		return nil
	}
	user := strings.TrimSpace(os.Getenv("DBG_ETCD_USER"))
	if user != "" {
		var auth struct {
			Token string `json:"token"`
		}
		if err := post("/v3/auth/authenticate", map[string]string{"name": user, "password": os.Getenv("DBG_ETCD_PASSWORD")}, &auth); err != nil {
			t.Fatalf("authenticate: %v", err)
		}
		token = auth.Token
	}
	seed := map[string]string{
		"a": "1", "b": "2", "sub/x": "x", "sub/y": "y", "z": "3",
	}
	for k, v := range seed {
		if err := post("/v3/kv/put", map[string]string{
			"key":   base64.StdEncoding.EncodeToString([]byte(prefix + k)),
			"value": base64.StdEncoding.EncodeToString([]byte(v)),
		}, nil); err != nil {
			integration.SkipOrFailf(t, "etcd 不可用: %v", err)
		}
	}
	t.Cleanup(func() {
		end := prefixEnd(prefix)
		_ = post("/v3/kv/deleterange", map[string]string{
			"key":       base64.StdEncoding.EncodeToString([]byte(prefix)),
			"range_end": base64.StdEncoding.EncodeToString(end),
		}, nil)
	})
	opts := map[string]string{"endpoints": endpoint, "prefix": prefix}
	if user != "" {
		opts["auth"] = "userPass"
		opts["username"] = user
		opts["password"] = os.Getenv("DBG_ETCD_PASSWORD")
	}
	s, err := openSession(context.Background(), protocol.Profile{Kind: "etcd", Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	roots, err := s.Roots(ctx)
	if err != nil || len(roots) != 1 {
		t.Fatalf("roots = %+v err=%v", roots, err)
	}
	rootID := roots[0].ID
	children, err := s.Children(ctx, rootID, "", "", 2)
	if err != nil || len(children.Resources) != 2 || children.Done {
		t.Fatalf("children page1 = %+v err=%v", children, err)
	}
	children2, err := s.Children(ctx, rootID, children.Cursor, "", 2)
	if err != nil || len(children2.Resources) != 2 || !children2.Done {
		t.Fatalf("children page2 = %+v err=%v", children2, err)
	}
	page, err := s.RecordPage(ctx, rootID, "", 2)
	if err != nil || len(page.Rows) != 2 || page.Done || page.Total != 5 {
		t.Fatalf("records page1 = %+v err=%v", page, err)
	}
	detail, err := s.RecordDetail(ctx, rootID, prefix+"a")
	if err != nil || string(detail.Body) != "1" {
		t.Fatalf("record detail = %+v err=%v", detail, err)
	}
	h, err := s.Health(ctx)
	if err != nil || h.Status != "ok" || h.Version == "" {
		t.Fatalf("health = %+v err=%v", h, err)
	}
	getRes, err := s.Run(ctx, protocol.RunParams{SQL: "GET " + prefix + "a"})
	if err != nil || !getRes.IsQuery || len(getRes.Rows) != 1 {
		t.Fatalf("console GET = %+v err=%v", getRes, err)
	}
	rangeRes, err := s.Run(ctx, protocol.RunParams{SQL: "RANGE " + prefix + " keys-only", PageSize: 10})
	if err != nil || !rangeRes.IsQuery || len(rangeRes.Rows) != len(seed) {
		t.Fatalf("console RANGE = %+v err=%v", rangeRes, err)
	}
	statusRes, err := s.Run(ctx, protocol.RunParams{SQL: "STATUS"})
	if err != nil || !statusRes.IsQuery || len(statusRes.Rows) == 0 {
		t.Fatalf("console STATUS = %+v err=%v", statusRes, err)
	}
	if _, err := s.Run(ctx, protocol.RunParams{SQL: "PUT " + prefix + "x 1"}); err == nil {
		t.Fatal("console write must be rejected")
	}
	var exportData []byte
	exportCursor := ""
	for i := 0; ; i++ {
		if i > 10 {
			t.Fatal("export did not finish")
		}
		exportPage, err := s.ExportResource(ctx, "", exportCursor, "json")
		if err != nil {
			t.Fatalf("export: %v", err)
		}
		exportData = append(exportData, exportPage.Data...)
		if exportPage.Done {
			break
		}
		exportCursor = exportPage.Next
	}
	var exported struct {
		Format string `json:"format"`
		Count  int    `json:"count"`
		Items  []struct {
			Key string `json:"key"`
		} `json:"items"`
	}
	if err := json.Unmarshal(exportData, &exported); err != nil {
		t.Fatalf("export JSON: %v\n%s", err, exportData)
	}
	if exported.Format != "db-g.etcd.config" || exported.Count != len(seed) || len(exported.Items) != len(seed) {
		t.Fatalf("exported = %+v", exported)
	}
}
