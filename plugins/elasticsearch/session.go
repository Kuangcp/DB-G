package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"db-g/plugin/protocol"
)

const (
	maxResourcePage = 500
	maxRecordPage   = 200
	maxRecordBody   = 1 << 20
	maxCellPreview  = 64 << 10
	defaultBudget   = 8 << 20
	maxResponseBody = 64 << 20
)

type esSession struct {
	kind         string
	endpoints    []string
	client       *http.Client
	auth         string
	username     string
	password     string
	apiKey       string
	indexPattern string

	version string
	cluster string
}

type esHTTPError struct {
	Status int
	Body   string
}

func (e *esHTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("HTTP %d %s", e.Status, http.StatusText(e.Status))
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body)
}

func rpcError(code, msg string) error {
	return &protocol.RPCError{Code: code, Message: msg}
}

func openSession(ctx context.Context, p protocol.Profile) (*esSession, error) {
	raw := strings.TrimSpace(p.Options["endpoints"])
	if raw == "" {
		return nil, errors.New("endpoints is required")
	}
	client, err := newHTTPClient(p.TLS, p.TLSCA, p.TLSInsecure)
	if err != nil {
		return nil, err
	}
	endpoints := parseEndpoints(raw, p.TLS)
	if len(endpoints) == 0 {
		return nil, errors.New("endpoints must contain at least one URL")
	}
	s := &esSession{
		kind:         p.Kind,
		endpoints:    endpoints,
		client:       client,
		auth:         strings.TrimSpace(p.Options["auth"]),
		username:     p.Options["username"],
		password:     p.Options["password"],
		apiKey:       p.Options["api_key"],
		indexPattern: strings.TrimSpace(p.Options["index_pattern"]),
	}
	if s.indexPattern == "" {
		s.indexPattern = "*"
	}
	if s.auth == "" {
		if s.apiKey != "" {
			s.auth = "apiKey"
		} else if s.username != "" || s.password != "" {
			s.auth = "basic"
		} else if p.User != "" || p.Password != "" {
			s.auth = "basic"
			s.username, s.password = p.User, p.Password
		} else {
			s.auth = "none"
		}
	}
	switch s.auth {
	case "none", "basic", "apiKey":
	default:
		return nil, fmt.Errorf("unknown auth mode %q", s.auth)
	}
	pingCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := s.do(pingCtx, http.MethodGet, "/", nil, nil)
	if err != nil {
		return nil, err
	}
	var root map[string]json.RawMessage
	_ = json.Unmarshal(body, &root)
	if ver, ok := root["version"]; ok {
		var v map[string]json.RawMessage
		_ = json.Unmarshal(ver, &v)
		s.version = rawString(v["number"])
	}
	s.cluster = rawString(root["cluster_name"])
	return s, nil
}

func parseEndpoints(raw string, tlsOn bool) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "://") {
			if tlsOn {
				part = "https://" + part
			} else {
				part = "http://" + part
			}
		}
		u, err := url.Parse(part)
		if err != nil || u.Host == "" {
			continue
		}
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawQuery = ""
		u.Fragment = ""
		out = append(out, strings.TrimRight(u.String(), "/"))
	}
	return out
}

func newHTTPClient(tlsOn bool, caPath string, insecure bool) (*http.Client, error) {
	tr, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		tr = &http.Transport{}
	}
	clone := tr.Clone()
	cfg := &tls.Config{InsecureSkipVerify: insecure} // #nosec G402 -- explicit user option
	if caPath != "" {
		pem, err := os.ReadFile(caPath)
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("invalid CA certificate %s", caPath)
		}
		cfg.RootCAs = pool
	}
	if tlsOn || caPath != "" || insecure {
		clone.TLSClientConfig = cfg
	}
	return &http.Client{Transport: clone}, nil
}

func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return context.WithCancel(ctx)
	}
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

func (s *esSession) Close() error {
	if tr, ok := s.client.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
	return nil
}

func (s *esSession) do(ctx context.Context, method, path string, query url.Values, body []byte) ([]byte, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var lastErr error
	for _, endpoint := range s.endpoints {
		u := endpoint + path
		if len(query) > 0 {
			u += "?" + query.Encode()
		}
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, reader)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		switch s.auth {
		case "basic":
			req.SetBasicAuth(s.username, s.password)
		case "apiKey":
			token := s.apiKey
			if strings.Contains(token, ":") {
				token = base64.StdEncoding.EncodeToString([]byte(token))
			}
			req.Header.Set("Authorization", "ApiKey "+token)
		}
		resp, err := s.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if len(data) > maxResponseBody {
			return nil, errors.New("response exceeds 64 MiB limit")
		}
		if resp.StatusCode >= 400 {
			msg := strings.TrimSpace(string(data))
			if len(msg) > 512 {
				msg = msg[:512] + "…"
			}
			return nil, &esHTTPError{Status: resp.StatusCode, Body: msg}
		}
		return data, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no endpoint available")
	}
	return nil, lastErr
}

func (s *esSession) ServerInfo(context.Context) (*protocol.ServerInfoResult, error) {
	db := s.cluster
	if db == "" {
		db = s.indexPattern
	}
	return &protocol.ServerInfoResult{Database: db, Version: s.version}, nil
}

func (s *esSession) Roots(ctx context.Context) ([]protocol.Resource, error) {
	idx, err := s.catIndices(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []protocol.Resource
	for _, row := range idx {
		name := row["index"]
		if name == "" {
			continue
		}
		out = append(out, protocol.Resource{
			ID: "index:" + name, Kind: "index", Name: name, Badge: row["health"],
		})
	}
	aliases, err := s.catAliases(ctx)
	if err == nil {
		seen := map[string]bool{}
		for _, row := range aliases {
			name := row["alias"]
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, protocol.Resource{
				ID: "alias:" + name, Kind: "alias", Name: name, Badge: "alias",
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == "index"
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > maxResourcePage {
		out = out[:maxResourcePage]
	}
	return out, nil
}

func (s *esSession) Children(ctx context.Context, id, cursor, filter string, limit int) (*protocol.ResourcePage, error) {
	return &protocol.ResourcePage{Done: true}, nil
}

func (s *esSession) ResourceDetail(ctx context.Context, id string) (*protocol.ResourceDetail, error) {
	kind, name, err := splitResourceID(id)
	if err != nil {
		return nil, rpcError(protocol.CodeResourceNotFound, id)
	}
	rows, err := s.catIndices(ctx, name)
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) {
			return nil, rpcError(protocol.CodeResourceNotFound, id)
		}
		return nil, err
	}
	if len(rows) == 0 {
		return nil, rpcError(protocol.CodeResourceNotFound, id)
	}
	props := []protocol.Property{
		{Key: "kind", Label: "Kind", Value: kind},
		{Key: "name", Label: "Name", Value: name},
	}
	if len(rows) == 1 {
		row := rows[0]
		for _, key := range []string{"index", "health", "status", "docs.count", "store.size", "pri", "rep"} {
			if v := row[key]; v != "" {
				props = append(props, protocol.Property{Key: key, Label: catLabel(key), Value: v})
			}
		}
	} else {
		names := make([]string, 0, len(rows))
		for _, row := range rows {
			if n := row["index"]; n != "" {
				names = append(names, n)
			}
		}
		props = append(props,
			protocol.Property{Key: "indices", Label: "Indices", Value: strings.Join(names, ", ")},
			protocol.Property{Key: "index_count", Label: "Indices", Value: strconv.Itoa(len(names))},
		)
	}
	return &protocol.ResourceDetail{Properties: props}, nil
}

func (s *esSession) catIndices(ctx context.Context, target string) ([]map[string]string, error) {
	path := "/_cat/indices"
	if target != "" {
		path += "/" + escapePath(target)
	}
	q := url.Values{
		"format": {"json"},
		"h":      {"index,health,status,docs.count,store.size,pri,rep"},
	}
	body, err := s.do(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		return nil, err
	}
	return decodeObjectRows(body), nil
}

func (s *esSession) catAliases(ctx context.Context) ([]map[string]string, error) {
	q := url.Values{"format": {"json"}, "h": {"alias,index"}}
	body, err := s.do(ctx, http.MethodGet, "/_cat/aliases", q, nil)
	if err != nil {
		return nil, err
	}
	return decodeObjectRows(body), nil
}

func catLabel(key string) string {
	switch key {
	case "docs.count":
		return "Documents"
	case "store.size":
		return "Store size"
	case "health":
		return "Health"
	case "status":
		return "Status"
	case "pri":
		return "Primary shards"
	case "rep":
		return "Replicas"
	case "index":
		return "Index"
	default:
		return key
	}
}

func decodeObjectRows(data []byte) []map[string]string {
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil
	}
	out := make([]map[string]string, 0, len(rows))
	for _, raw := range rows {
		row := make(map[string]string, len(raw))
		for k, v := range raw {
			row[k] = rawString(v)
		}
		out = append(out, row)
	}
	return out
}

func (s *esSession) RecordPage(ctx context.Context, resourceID, cursor string, limit int) (*protocol.RecordPage, error) {
	kind, name, err := splitResourceID(resourceID)
	if err != nil {
		return nil, rpcError(protocol.CodeResourceNotFound, resourceID)
	}
	if limit <= 0 || limit > maxRecordPage {
		if limit <= 0 {
			limit = maxRecordPage
		} else {
			limit = maxRecordPage
		}
	}
	sortSpec := []any{map[string]string{"_id": "asc"}}
	if kind == "alias" {
		sortSpec = []any{map[string]string{"_index": "asc"}, map[string]string{"_id": "asc"}}
	}
	req := map[string]any{
		"size":             limit,
		"sort":             sortSpec,
		"query":            map[string]any{"match_all": map[string]any{}},
		"track_total_hits": true,
	}
	if cursor != "" {
		after, perr := decodeCursor(cursor)
		if perr != nil {
			return nil, rpcError(protocol.CodeStaleCursor, perr.Error())
		}
		req["search_after"] = after
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	body, err := s.do(ctx, http.MethodPost, "/"+escapePath(name)+"/_search", nil, payload)
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) {
			return nil, rpcError(protocol.CodeResourceNotFound, resourceID)
		}
		return nil, err
	}
	var resp searchResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if len(resp.Hits.Hits) > limit {
		resp.Hits.Hits = resp.Hits.Hits[:limit]
	}
	page := &protocol.RecordPage{
		Columns: []string{"_index", "_id", "_score", "_source"},
		Total:   parseTotal(resp.Hits.Total),
	}
	if page.Total < 0 {
		page.Total = -1
	}
	page.Rows = make([][]protocol.Value, 0, len(resp.Hits.Hits))
	page.IDs = make([]string, 0, len(resp.Hits.Hits))
	var lastSort []json.RawMessage
	cost := 0
	cutByBudget := false
	for _, hit := range resp.Hits.Hits {
		src := compactSource(hit.Source)
		if len(src) > maxCellPreview {
			src = src[:maxCellPreview] + "…"
		}
		row := protocol.EncodeRow([]any{
			hit.Index, hit.ID, scoreValue(hit.Score), src,
		})
		rowCost := encodedRowCost(row) + 64
		if len(page.Rows) > 0 && cost+rowCost > defaultBudget {
			cutByBudget = true
			break
		}
		cost += rowCost
		page.Rows = append(page.Rows, row)
		page.IDs = append(page.IDs, encodeRecordID(hit.Index, hit.ID))
		if len(hit.Sort) > 0 {
			lastSort = hit.Sort
		}
	}
	page.Done = !cutByBudget && len(page.Rows) < limit
	if !page.Done && len(lastSort) > 0 {
		page.Cursor = encodeCursor(lastSort)
	} else if !page.Done && len(lastSort) == 0 {
		page.Done = true
	}
	return page, nil
}

func (s *esSession) RecordDetail(ctx context.Context, resourceID, recordID string) (*protocol.RecordDetail, error) {
	kind, name, err := splitResourceID(resourceID)
	if err != nil {
		return nil, rpcError(protocol.CodeResourceNotFound, resourceID)
	}
	index, docID := decodeRecordID(recordID)
	if index == "" {
		if kind != "index" {
			// alias 查询无法确定实际索引，回退用资源名。
			index = name
		} else {
			index = name
		}
		docID = recordID
	}
	body, err := s.do(ctx, http.MethodGet, "/"+escapePath(index)+"/_doc/"+url.PathEscape(docID), nil, nil)
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) {
			return nil, rpcError(protocol.CodeRecordNotFound, recordID)
		}
		return nil, err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if len(doc["found"]) > 0 && rawString(doc["found"]) == "false" {
		return nil, rpcError(protocol.CodeRecordNotFound, recordID)
	}
	docIndex := rawString(doc["_index"])
	if docIndex == "" {
		docIndex = index
	}
	docIDValue := rawString(doc["_id"])
	if docIDValue == "" {
		docIDValue = docID
	}
	source := doc["_source"]
	content := source
	truncated := false
	if len(content) > maxRecordBody {
		content = content[:maxRecordBody]
		truncated = true
	}
	row := []any{
		docIndex, docIDValue, rawInt64(doc["_version"]), rawInt64(doc["_seq_no"]), compactSource(source),
	}
	return &protocol.RecordDetail{
		Columns:   []string{"_index", "_id", "_version", "_seq_no", "_source"},
		Row:       protocol.EncodeRow(row),
		Body:      append([]byte(nil), content...),
		Truncated: truncated,
	}, nil
}

func (s *esSession) Run(ctx context.Context, p protocol.RunParams) (*protocol.QueryResult, error) {
	start := time.Now()
	text := strings.TrimSpace(p.SQL)
	if text == "" {
		return nil, errors.New("query is empty")
	}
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
	return result, nil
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

func (s *esSession) Health(ctx context.Context) (*protocol.Health, error) {
	start := time.Now()
	h := &protocol.Health{Duration: 0}
	root, err := s.do(ctx, http.MethodGet, "/", nil, nil)
	if err != nil {
		h.Status = "error"
		h.Message = err.Error()
		h.Duration = time.Since(start).Milliseconds()
		return h, nil
	}
	var rootObj map[string]json.RawMessage
	_ = json.Unmarshal(root, &rootObj)
	if verRaw, ok := rootObj["version"]; ok {
		var v map[string]json.RawMessage
		if json.Unmarshal(verRaw, &v) == nil {
			h.Version = rawString(v["number"])
		}
	}
	if name := rawString(rootObj["cluster_name"]); name != "" {
		h.Extras = append(h.Extras, protocol.Property{Key: "cluster", Label: "Cluster", Value: name})
	}
	body, err := s.do(ctx, http.MethodGet, "/_cluster/health", nil, nil)
	if err != nil {
		h.Status = "error"
		h.Message = err.Error()
		h.Duration = time.Since(start).Milliseconds()
		return h, nil
	}
	var health map[string]json.RawMessage
	if err := json.Unmarshal(body, &health); err != nil {
		h.Status = "error"
		h.Message = err.Error()
		h.Duration = time.Since(start).Milliseconds()
		return h, nil
	}
	status := strings.ToLower(rawString(health["status"]))
	h.Status = mapClusterHealth(status)
	for _, key := range []string{"status", "number_of_nodes", "active_shards", "unassigned_shards"} {
		if raw, ok := health[key]; ok {
			v := rawString(raw)
			if v != "" {
				h.Extras = append(h.Extras, protocol.Property{Key: key, Label: key, Value: v})
			}
		}
	}
	if h.Status != "ok" && status != "" {
		h.Message = "cluster status: " + status
	}
	h.Duration = time.Since(start).Milliseconds()
	return h, nil
}

func mapClusterHealth(status string) string {
	switch status {
	case "green":
		return "ok"
	case "yellow":
		return "degraded"
	case "red":
		return "error"
	default:
		return "unknown"
	}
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

func encodeCursor(sortValues []json.RawMessage) string {
	raw, err := json.Marshal(sortValues)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(cursor string) ([]json.RawMessage, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, errors.New("invalid pagination cursor")
	}
	var out []json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errors.New("invalid pagination cursor")
	}
	return out, nil
}

func encodeRecordID(index, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(index + "\x00" + id))
}

func decodeRecordID(recordID string) (string, string) {
	raw, err := base64.RawURLEncoding.DecodeString(recordID)
	if err != nil {
		return "", recordID
	}
	index, id, ok := strings.Cut(string(raw), "\x00")
	if !ok || index == "" {
		return "", recordID
	}
	return index, id
}

func splitResourceID(id string) (string, string, error) {
	kind, name, ok := strings.Cut(id, ":")
	if !ok || name == "" || (kind != "index" && kind != "alias") {
		return "", "", errors.New("invalid resource id")
	}
	return kind, name, nil
}

func escapePath(s string) string {
	parts := strings.Split(s, ",")
	for i, part := range parts {
		part = url.PathEscape(part)
		part = strings.ReplaceAll(part, "%2A", "*")
		parts[i] = part
	}
	return strings.Join(parts, ",")
}

func isHTTPStatus(err error, status int) bool {
	var he *esHTTPError
	return errors.As(err, &he) && he.Status == status
}

func rawString(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.Trim(string(raw), `"`)
}

func rawInt64(raw json.RawMessage) int64 {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		n, _ = strconv.ParseInt(s, 10, 64)
		return n
	}
	return 0
}

func encodedRowCost(row []protocol.Value) int {
	total := 0
	for _, v := range row {
		total += len(v.V) + 16
		for _, item := range v.A {
			total += len(item.V) + 8
		}
		for k, item := range v.M {
			total += len(k) + len(item.V) + 8
		}
	}
	return total
}
