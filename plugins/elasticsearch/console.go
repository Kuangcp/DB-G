package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"db-g/plugin/protocol"
)

// readOnlyPostSuffixes 是只读控制台允许 POST 的只读端点后缀。Elasticsearch 的
// 查询类接口不少同时接受 GET/POST；写接口（_doc/_update/_bulk/_delete_by_query…）
// 不在其中，避免控制台绕过插件的只读约束。
var readOnlyPostSuffixes = []string{
	"/_search",
	"/_count",
	"/_mget",
	"/_msearch",
	"/_search/template",
	"/_msearch/template",
	"/_search_shards",
	"/_validate/query",
	"/_field_caps",
	"/_explain",
	"/_analyze",
	"/_terms_enum",
	"/_render/template",
	"/_rank_eval",
	"/_knn_search",
	"/_termvectors",
	"/_mtermvectors",
	"/_simulate",
}

// esConsoleRequest 是一段控制台正文解析后的请求；legacySearch 表示旧的
// 纯 JSON 查询文档（等价于对默认索引 POST _search）。
type esConsoleRequest struct {
	method       string
	path         string
	body         []byte
	legacySearch bool
}

// Run 执行文档控制台请求。支持两种写法：
//   - 旧写法：整段是 JSON 查询对象，按默认 index_pattern（或顶层 index）执行 _search；
//   - 请求写法：首行 `[METHOD] /path?query`，后续为可选 JSON body（默认 GET）。
func (s *esSession) Run(ctx context.Context, p protocol.RunParams) (*protocol.QueryResult, error) {
	start := time.Now()
	text := strings.TrimSpace(p.SQL)
	req, err := parseConsoleRequest(text)
	if err != nil {
		return nil, err
	}
	if req.legacySearch {
		return s.runLegacySearch(ctx, p, text, start)
	}
	if err := validateReadOnlyConsoleRequest(req.method, req.path); err != nil {
		return nil, err
	}
	raw, err := s.do(ctx, req.method, req.path, nil, req.body)
	if err != nil {
		return nil, err
	}
	return projectConsoleResponse(raw, p, start), nil
}

func parseConsoleRequest(text string) (esConsoleRequest, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return esConsoleRequest{}, errors.New("query is empty")
	}
	if strings.HasPrefix(trimmed, "{") {
		return esConsoleRequest{legacySearch: true}, nil
	}
	first, rest, _ := strings.Cut(trimmed, "\n")
	first = strings.TrimSpace(strings.TrimSuffix(first, "\r"))
	fields := strings.Fields(first)
	var method, path string
	switch len(fields) {
	case 1:
		method, path = http.MethodGet, fields[0]
	case 2:
		method, path = strings.ToUpper(fields[0]), fields[1]
	default:
		return esConsoleRequest{}, errors.New("invalid request line: expected [METHOD] /path")
	}
	if !strings.HasPrefix(path, "/") {
		return esConsoleRequest{}, errors.New("invalid request line: expected [METHOD] /path")
	}
	if err := validateConsolePath(path); err != nil {
		return esConsoleRequest{}, err
	}
	var body []byte
	if bodyText := strings.TrimSpace(rest); bodyText != "" {
		if err := validateConsoleBody(path, bodyText); err != nil {
			return esConsoleRequest{}, err
		}
		body = []byte(bodyText)
	}
	return esConsoleRequest{method: method, path: path, body: body}, nil
}

func validateConsoleBody(path, bodyText string) error {
	if requestContentType(path) == "application/x-ndjson" {
		for i, line := range strings.Split(bodyText, "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !json.Valid([]byte(line)) {
				return fmt.Errorf("invalid NDJSON body at line %d", i+1)
			}
		}
		return nil
	}
	var tmp any
	if err := json.Unmarshal([]byte(bodyText), &tmp); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func validateConsolePath(path string) error {
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return fmt.Errorf("invalid request path %q: must start with a single /", path)
	}
	if strings.ContainsAny(path, "#\\") {
		return fmt.Errorf("invalid request path %q", path)
	}
	for _, r := range path {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("invalid request path %q: whitespace is not allowed", path)
		}
	}
	u, err := url.Parse(path)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil {
		return fmt.Errorf("invalid request path %q", path)
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("invalid request path %q: dot segments are not allowed", path)
		}
	}
	return nil
}

func validateReadOnlyConsoleRequest(method, path string) error {
	switch method {
	case http.MethodGet, http.MethodHead:
		return nil
	case http.MethodPost:
		p, _, _ := strings.Cut(path, "?")
		p = strings.TrimRight(p, "/")
		for _, suffix := range readOnlyPostSuffixes {
			if strings.HasSuffix(p, suffix) {
				return nil
			}
		}
		// 文档级只读端点允许在端点后跟 id：/idx/_explain/1、/idx/_termvectors/1。
		for _, marker := range []string{"/_explain/", "/_termvectors/"} {
			if strings.Contains(p, marker) {
				return nil
			}
		}
		return fmt.Errorf("read-only console: POST %s is not allowed", path)
	default:
		return fmt.Errorf("read-only console only supports GET, HEAD and POST, got %s", method)
	}
}

func (s *esSession) runLegacySearch(ctx context.Context, p protocol.RunParams, text string, start time.Time) (*protocol.QueryResult, error) {
	var req map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &req); err != nil {
		return nil, fmt.Errorf("invalid JSON query: %w", err)
	}
	target := s.indexPattern
	if raw, ok := req["index"]; ok {
		names, err := parseIndexList(raw)
		if err != nil {
			return nil, err
		}
		delete(req, "index")
		if len(names) > 0 {
			target = strings.Join(names, ",")
		}
	}
	if target == "" {
		target = "*"
	}
	maxRows := p.PageSize
	if maxRows <= 0 {
		maxRows = 500
	}
	bodyMap := make(map[string]any, len(req)+1)
	for k, raw := range req {
		bodyMap[k] = raw
	}
	size := maxRows
	if rawSize, ok := req["size"]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(string(rawSize))); err == nil && n > 0 {
			if n < size {
				size = n
			}
		}
	}
	bodyMap["size"] = size
	payload, err := json.Marshal(bodyMap)
	if err != nil {
		return nil, err
	}
	raw, err := s.do(ctx, http.MethodPost, "/"+escapePath(target)+"/_search", nil, payload)
	if err != nil {
		return nil, err
	}
	var resp searchResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	budget := p.BudgetBytes
	if budget <= 0 {
		budget = defaultBudget
	}
	return searchResultFromResp(&resp, size, budget, start), nil
}

func searchResultFromResp(resp *searchResponse, size, budget int, start time.Time) *protocol.QueryResult {
	if size <= 0 {
		size = 500
	}
	if budget <= 0 {
		budget = defaultBudget
	}
	result := &protocol.QueryResult{
		Columns: []string{"_index", "_id", "_score", "_source"},
		IsQuery: true,
	}
	total := parseTotal(resp.Hits.Total)
	cost := 0
	for _, hit := range resp.Hits.Hits {
		if len(result.Rows) >= size {
			result.HasMore = true
			break
		}
		src := compactSource(hit.Source)
		if len(src) > maxCellPreview {
			src = src[:maxCellPreview] + "…"
			result.Truncated = true
		}
		row := protocol.EncodeRow([]any{
			hit.Index, hit.ID, scoreValue(hit.Score), src,
		})
		rowCost := encodedRowCost(row) + 64
		if len(result.Rows) > 0 && cost+rowCost > budget {
			result.Truncated = true
			result.HasMore = true
			break
		}
		cost += rowCost
		result.Rows = append(result.Rows, row)
	}
	if total >= 0 && int64(len(result.Rows)) < total {
		result.HasMore = true
	}
	result.ExecDurationMS = time.Since(start).Milliseconds()
	return result
}

func asSearchResponse(raw []byte) *searchResponse {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}
	hitsRaw, ok := top["hits"]
	if !ok {
		return nil
	}
	var hits map[string]json.RawMessage
	if err := json.Unmarshal(hitsRaw, &hits); err != nil {
		return nil
	}
	arr, ok := hits["hits"]
	if !ok || !bytes.HasPrefix(bytes.TrimSpace(arr), []byte("[")) {
		return nil
	}
	var resp searchResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil
	}
	return &resp
}

func projectConsoleResponse(raw []byte, p protocol.RunParams, start time.Time) *protocol.QueryResult {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return &protocol.QueryResult{
			IsQuery: true, Columns: []string{"response"},
			ExecDurationMS: time.Since(start).Milliseconds(),
		}
	}
	if resp := asSearchResponse(trimmed); resp != nil {
		size := p.PageSize
		if size <= 0 {
			size = 500
		}
		budget := p.BudgetBytes
		if budget <= 0 {
			budget = defaultBudget
		}
		return searchResultFromResp(resp, size, budget, start)
	}
	size := p.PageSize
	if size <= 0 {
		size = 500
	}
	budget := p.BudgetBytes
	if budget <= 0 {
		budget = defaultBudget
	}
	result := &protocol.QueryResult{IsQuery: true}
	if !json.Valid(trimmed) {
		text, truncated := previewCell(string(trimmed))
		result.Columns = []string{"response"}
		result.Rows = [][]protocol.Value{protocol.EncodeRow([]any{text})}
		result.Truncated = truncated
		result.ExecDurationMS = time.Since(start).Milliseconds()
		return result
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		text, truncated := previewCell(string(trimmed))
		result.Columns = []string{"response"}
		result.Rows = [][]protocol.Value{protocol.EncodeRow([]any{text})}
		result.Truncated = truncated
		result.ExecDurationMS = time.Since(start).Milliseconds()
		return result
	}
	switch t := value.(type) {
	case map[string]any:
		projectJSONObject(result, t, budget)
	case []any:
		projectJSONArray(result, t, size, budget)
	default:
		cell, truncated := plainJSONValue(t)
		result.Columns = []string{"value"}
		result.Rows = [][]protocol.Value{protocol.EncodeRow([]any{cell})}
		result.Truncated = truncated
	}
	result.ExecDurationMS = time.Since(start).Milliseconds()
	return result
}

func projectJSONObject(result *protocol.QueryResult, obj map[string]any, budget int) {
	if len(obj) == 0 {
		result.Columns = []string{"response"}
		result.Rows = [][]protocol.Value{protocol.EncodeRow([]any{"{}"})}
		return
	}
	cols := make([]string, 0, len(obj))
	for k := range obj {
		cols = append(cols, k)
	}
	sort.Strings(cols)
	result.Columns = cols
	row := make([]any, len(cols))
	for i, col := range cols {
		cell, truncated := plainJSONValue(obj[col])
		row[i] = cell
		if truncated {
			result.Truncated = true
		}
	}
	encoded := protocol.EncodeRow(row)
	if encodedRowCost(encoded)+64 > budget {
		result.Truncated = true
	}
	result.Rows = [][]protocol.Value{encoded}
}

func projectJSONArray(result *protocol.QueryResult, items []any, size, budget int) {
	if len(items) == 0 {
		result.Columns = []string{"value"}
		return
	}
	allObjects := true
	for _, item := range items {
		if _, ok := item.(map[string]any); !ok {
			allObjects = false
			break
		}
	}
	if allObjects {
		keySet := map[string]struct{}{}
		for _, item := range items {
			for k := range item.(map[string]any) {
				keySet[k] = struct{}{}
			}
		}
		if len(keySet) == 0 {
			result.Columns = []string{"response"}
			result.Rows = [][]protocol.Value{protocol.EncodeRow([]any{"{}"})}
			return
		}
		cols := make([]string, 0, len(keySet))
		for k := range keySet {
			cols = append(cols, k)
		}
		sort.Strings(cols)
		result.Columns = cols
		cost := 0
		for _, item := range items {
			if len(result.Rows) >= size {
				break
			}
			obj := item.(map[string]any)
			row := make([]any, len(cols))
			for j, col := range cols {
				cell, truncated := plainJSONValue(obj[col])
				row[j] = cell
				if truncated {
					result.Truncated = true
				}
			}
			encoded := protocol.EncodeRow(row)
			rowCost := encodedRowCost(encoded) + 64
			if len(result.Rows) > 0 && cost+rowCost > budget {
				result.Truncated = true
				break
			}
			cost += rowCost
			result.Rows = append(result.Rows, encoded)
		}
		if len(items) > len(result.Rows) {
			result.HasMore = true
		}
		return
	}
	result.Columns = []string{"value"}
	cost := 0
	for _, item := range items {
		if len(result.Rows) >= size {
			break
		}
		cell, truncated := plainJSONValue(item)
		if truncated {
			result.Truncated = true
		}
		encoded := protocol.EncodeRow([]any{cell})
		rowCost := encodedRowCost(encoded) + 64
		if len(result.Rows) > 0 && cost+rowCost > budget {
			result.Truncated = true
			break
		}
		cost += rowCost
		result.Rows = append(result.Rows, encoded)
	}
	if len(items) > len(result.Rows) {
		result.HasMore = true
	}
}

func plainJSONValue(v any) (any, bool) {
	switch t := v.(type) {
	case nil:
		return nil, false
	case string:
		return previewCell(t)
	case bool:
		return t, false
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n, false
		}
		if f, err := t.Float64(); err == nil {
			return f, false
		}
		return t.String(), false
	case map[string]any, []any:
		raw, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t), false
		}
		return previewCell(string(raw))
	default:
		return fmt.Sprint(t), false
	}
}

func previewCell(text string) (string, bool) {
	if len(text) <= maxCellPreview {
		return text, false
	}
	return text[:maxCellPreview] + "…", true
}

func parseIndexList(raw json.RawMessage) ([]string, error) {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		if strings.TrimSpace(one) != "" {
			return []string{strings.TrimSpace(one)}, nil
		}
		return nil, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		return many, nil
	}
	return nil, errors.New("index must be a string or array of strings")
}

type searchResponse struct {
	Took int64 `json:"took"`
	Hits struct {
		Total json.RawMessage `json:"total"`
		Hits  []searchHit     `json:"hits"`
	} `json:"hits"`
}

type searchHit struct {
	Index  string            `json:"_index"`
	ID     string            `json:"_id"`
	Score  *float64          `json:"_score"`
	Source json.RawMessage   `json:"_source"`
	Sort   []json.RawMessage `json:"sort"`
}

func parseTotal(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return -1
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n
	}
	var obj struct {
		Value int64 `json:"value"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Value
	}
	return -1
}

func scoreValue(score *float64) any {
	if score == nil {
		return nil
	}
	return *score
}

func compactSource(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}
