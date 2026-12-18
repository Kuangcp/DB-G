package main

import (
	"bytes"
	"context"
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

// 真实 Elasticsearch/OpenSearch 集成测试默认跳过。手动执行：
//
//	DBG_ELASTICSEARCH_URL=http://127.0.0.1:9200 CGO_ENABLED=0 go -C plugins/elasticsearch test \
//	  -run '^TestElasticsearchIntegration$' -count=1 -v
//
// 可选 DBG_ELASTICSEARCH_USER / DBG_ELASTICSEARCH_PASSWORD。
// 测试会创建并删除 dbg-it-<timestamp> 索引。
func TestElasticsearchIntegration(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("DBG_ELASTICSEARCH_URL"))
	if endpoint == "" {
		integration.SkipOrFail(t, "DBG_ELASTICSEARCH_URL 未设置")
	}
	index := fmt.Sprintf("dbg-it-%d", time.Now().UnixNano())
	client := &http.Client{Timeout: 10 * time.Second}
	do := func(method, path string, body any) ([]byte, int) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, strings.TrimRight(endpoint, "/")+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if user := strings.TrimSpace(os.Getenv("DBG_ELASTICSEARCH_USER")); user != "" {
			req.SetBasicAuth(user, os.Getenv("DBG_ELASTICSEARCH_PASSWORD"))
		}
		resp, err := client.Do(req)
		if err != nil {
			integration.SkipOrFailf(t, "Elasticsearch 不可用: %v", err)
		}
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return data, resp.StatusCode
	}
	if _, code := do(http.MethodPut, "/"+index, map[string]any{"settings": map[string]any{"number_of_shards": 1, "number_of_replicas": 0}}); code >= 400 {
		t.Fatalf("create index status %d", code)
	}
	t.Cleanup(func() { _, _ = do(http.MethodDelete, "/"+index, nil) })
	for i := 1; i <= 3; i++ {
		if _, code := do(http.MethodPut, fmt.Sprintf("/%s/_doc/doc%d?refresh=true", index, i), map[string]any{"n": i}); code >= 400 {
			t.Fatalf("seed doc%d status %d", i, code)
		}
	}
	opts := map[string]string{"endpoints": endpoint, "indexPattern": index}
	if user := strings.TrimSpace(os.Getenv("DBG_ELASTICSEARCH_USER")); user != "" {
		opts["auth"] = "basic"
		opts["username"] = user
		opts["password"] = os.Getenv("DBG_ELASTICSEARCH_PASSWORD")
	}
	s, err := openSession(context.Background(), protocol.Profile{Kind: "elasticsearch", Options: opts})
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
	children, err := s.Children(ctx, roots[0].ID, "", index, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range children.Resources {
		if r.ID == "index:"+index {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("index %s not in children: %+v", index, children)
	}
	page, err := s.RecordPage(ctx, "index:"+index, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Rows) != 2 || page.Cursor == "" || page.Total != 3 {
		t.Fatalf("page1 = %+v", page)
	}
	page2, err := s.RecordPage(ctx, "index:"+index, page.Cursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Rows) != 1 || !page2.Done {
		t.Fatalf("page2 = %+v", page2)
	}
	detail, err := s.RecordDetail(ctx, "index:"+index, page.IDs[0])
	if err != nil || len(detail.Body) == 0 {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}
	res, err := s.Run(ctx, protocol.RunParams{SQL: `{"index":"` + index + `","query":{"match_all":{}}}`, PageSize: 10})
	if err != nil || len(res.Rows) != 3 {
		t.Fatalf("run = %+v err=%v", res, err)
	}
	reqRes, err := s.Run(ctx, protocol.RunParams{
		SQL:      "POST /" + index + "/_search\n{\"query\":{\"match_all\":{}}}",
		PageSize: 10,
	})
	if err != nil || len(reqRes.Rows) != 3 {
		t.Fatalf("request console run = %+v err=%v", reqRes, err)
	}
	h, err := s.Health(ctx)
	if err != nil || h.Status == "error" || h.Version == "" {
		t.Fatalf("health = %+v err=%v", h, err)
	}
}
