package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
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
	"sync"
	"time"

	"db-g/plugin/protocol"
)

//go:embed action_labels.json
var actionLabelsJSON []byte

var actionLabels = func() map[string]map[string]string {
	var out map[string]map[string]string
	if err := json.Unmarshal(actionLabelsJSON, &out); err != nil {
		return nil
	}
	return out
}()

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

	catalogMu sync.Mutex
	catalogAt time.Time
	catalog   []esCatalogEntry
}

type esCatalogEntry struct {
	ID     string
	Kind   string
	Name   string
	Health string
	Status string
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
			req.Header.Set("Content-Type", requestContentType(path))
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

func requestContentType(path string) string {
	p, _, _ := strings.Cut(path, "?")
	p = strings.TrimRight(p, "/")
	if strings.HasSuffix(p, "/_msearch") || strings.HasSuffix(p, "/_msearch/template") {
		return "application/x-ndjson"
	}
	return "application/json"
}

func (s *esSession) ServerInfo(context.Context) (*protocol.ServerInfoResult, error) {
	db := s.cluster
	if db == "" {
		db = s.indexPattern
	}
	return &protocol.ServerInfoResult{Database: db, Version: s.version}, nil
}

// Roots 只返回一个容器节点，不在这里拉索引列表，避免打开连接就产生 _cat 请求。
func (s *esSession) Roots(ctx context.Context) ([]protocol.Resource, error) {
	return []protocol.Resource{{
		ID: "root", Kind: "group", Name: "Indices", Label: "Indices", HasChildren: true,
	}}, nil
}

func (s *esSession) Children(ctx context.Context, id, cursor, filter string, limit int) (*protocol.ResourcePage, error) {
	if id != "root" {
		return nil, rpcError(protocol.CodeResourceNotFound, id)
	}
	if limit <= 0 || limit > maxResourcePage {
		limit = maxResourcePage
	}
	offset := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 {
			return nil, rpcError(protocol.CodeStaleCursor, "invalid pagination cursor")
		}
		offset = n
	}
	rawFilter := strings.TrimSpace(filter)
	forceRefresh := cursor == "" && rawFilter == ""
	entries, err := s.catalogEntries(ctx, forceRefresh)
	if err != nil {
		return nil, err
	}
	filtered := filterCatalogEntries(entries, rawFilter)
	// 缓存可能早于索引创建/缓存内容不完整：带搜索但一条都不匹配时强制重拉一次。
	if rawFilter != "" && len(filtered) == 0 {
		entries, err = s.catalogEntries(ctx, true)
		if err != nil {
			return nil, err
		}
		filtered = filterCatalogEntries(entries, rawFilter)
	}
	if offset > len(filtered) {
		offset = len(filtered)
	}
	end := offset + limit
	if end > len(filtered) {
		end = len(filtered)
	}
	page := &protocol.ResourcePage{Done: end >= len(filtered)}
	for _, e := range filtered[offset:end] {
		res := protocol.Resource{
			ID: e.ID, Parent: id, Kind: e.Kind, Name: e.Name, Badge: e.Health,
		}
		if e.Kind == "alias" {
			res.Badge = "alias"
		}
		if e.Kind == "index" && e.Status != "" {
			res.Actions = indexActions(e.Status)
		}
		if e.Kind == "alias" {
			res.Actions = actionSet("meta", "mapping", "stats", "refresh")
		}
		page.Resources = append(page.Resources, res)
	}
	if !page.Done {
		page.Cursor = strconv.Itoa(end)
	}
	return page, nil
}

func filterCatalogEntries(entries []esCatalogEntry, filter string) []esCatalogEntry {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(filter)))
	if len(tokens) == 0 {
		return append([]esCatalogEntry(nil), entries...)
	}
	out := make([]esCatalogEntry, 0, len(entries))
	for _, e := range entries {
		name := strings.ToLower(e.Name)
		matched := true
		for _, token := range tokens {
			if !strings.Contains(name, token) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, e)
		}
	}
	return out
}

func indexActions(status string) []protocol.ResourceAction {
	ids := []string{"meta", "mapping", "stats", "refresh"}
	if status == "open" {
		ids = append(ids, "close")
	} else if status == "close" || status == "closed" {
		ids = append(ids, "open")
	}
	return actionSet(ids...)
}

func actionSet(ids ...string) []protocol.ResourceAction {
	out := make([]protocol.ResourceAction, 0, len(ids))
	for _, id := range ids {
		labels := actionLabels[id]
		label := labels["en"]
		if label == "" {
			label = id
		}
		localized := make(map[string]string, len(labels))
		for locale, text := range labels {
			if locale == "en" {
				continue
			}
			localized[locale] = text
		}
		if len(localized) == 0 {
			localized = nil
		}
		out = append(out, protocol.ResourceAction{
			ID: id, Label: label, Labels: localized,
		})
	}
	return out
}

// catalogEntries 以轻量字段（index/health/status）拉取索引与别名，并做 10s 缓存：
// 翻页与搜索都走缓存，避免每次点击/输入都打服务器；首屏/清空筛选/刷新时强制重拉。
func (s *esSession) catalogEntries(ctx context.Context, force bool) ([]esCatalogEntry, error) {
	s.catalogMu.Lock()
	if !force && len(s.catalog) > 0 && time.Since(s.catalogAt) < 10*time.Second {
		out := append([]esCatalogEntry(nil), s.catalog...)
		s.catalogMu.Unlock()
		return out, nil
	}
	s.catalogMu.Unlock()
	idx, err := s.catIndexList(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]esCatalogEntry, 0, len(idx))
	for _, row := range idx {
		name := row["index"]
		if name == "" {
			continue
		}
		entries = append(entries, esCatalogEntry{
			ID: "index:" + name, Kind: "index", Name: name,
			Health: row["health"], Status: row["status"],
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	if aliases, aerr := s.catAliases(ctx); aerr == nil {
		seen := map[string]bool{}
		var aliasEntries []esCatalogEntry
		for _, row := range aliases {
			name := row["alias"]
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			aliasEntries = append(aliasEntries, esCatalogEntry{ID: "alias:" + name, Kind: "alias", Name: name})
		}
		sort.Slice(aliasEntries, func(i, j int) bool { return aliasEntries[i].Name < aliasEntries[j].Name })
		entries = append(entries, aliasEntries...)
	}
	s.catalogMu.Lock()
	s.catalog = entries
	s.catalogAt = time.Now()
	s.catalogMu.Unlock()
	return append([]esCatalogEntry(nil), entries...), nil
}

func (s *esSession) catIndexList(ctx context.Context) ([]map[string]string, error) {
	q := url.Values{
		"format": {"json"},
		"h":      {"index,health,status"},
		"s":      {"index:asc"},
	}
	body, err := s.do(ctx, http.MethodGet, "/_cat/indices", q, nil)
	if err != nil {
		return nil, err
	}
	return decodeObjectRows(body), nil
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
		for _, key := range []string{"index", "health", "status", "uuid", "docs.count", "store.size", "pri", "rep", "sc", "cd"} {
			if v := row[key]; v != "" {
				props = append(props, protocol.Property{Key: key, Label: catLabel(key), Value: v})
			}
		}
		if info, err := s.fetchIndexInfo(ctx, name); err == nil {
			props = append(props, indexInfoProperties(info)...)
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

// RunResourceAction 实现索引右键菜单的只读/可逆操作：元信息、定义、统计、刷新、开/关。
func (s *esSession) RunResourceAction(ctx context.Context, resourceID, action string) (*protocol.ResourceActionResult, error) {
	kind, name, err := splitResourceID(resourceID)
	if err != nil {
		return nil, rpcError(protocol.CodeResourceNotFound, resourceID)
	}
	switch action {
	case "meta":
		body, err := s.do(ctx, http.MethodGet, "/"+escapePath(name), nil, nil)
		if err != nil {
			return nil, err
		}
		var info map[string]json.RawMessage
		_ = json.Unmarshal(body, &info)
		props := []protocol.Property{
			{Key: "kind", Label: "Kind", Value: kind},
			{Key: "name", Label: "Name", Value: name},
		}
		props = append(props, indexInfoProperties(info)...)
		return s.actionBody("", props, body), nil
	case "mapping":
		body, err := s.do(ctx, http.MethodGet, "/"+escapePath(name)+"/_mapping", nil, nil)
		if err != nil {
			return nil, err
		}
		var payload map[string]json.RawMessage
		_ = json.Unmarshal(body, &payload)
		props := mappingProperties(kind, name, payload)
		return s.actionBody("", props, body), nil
	case "stats":
		body, err := s.do(ctx, http.MethodGet, "/"+escapePath(name)+"/_stats", nil, nil)
		if err != nil {
			return nil, err
		}
		var stats map[string]json.RawMessage
		_ = json.Unmarshal(body, &stats)
		props := indexStatsProperties(stats)
		return s.actionBody("", props, body), nil
	case "refresh":
		body, err := s.do(ctx, http.MethodPost, "/"+escapePath(name)+"/_refresh", nil, []byte(`{}`))
		if err != nil {
			return nil, err
		}
		return &protocol.ResourceActionResult{
			Properties: []protocol.Property{
				{Key: "index", Label: "Index", Value: name},
				{Key: "result", Label: "Result", Value: rawString(bytes.TrimSpace(body))},
			},
		}, nil
	case "close":
		body, err := s.do(ctx, http.MethodPost, "/"+escapePath(name)+"/_close", nil, []byte(`{}`))
		if err != nil {
			return nil, err
		}
		s.invalidateCatalog()
		return &protocol.ResourceActionResult{
			Refresh: true,
			Properties: []protocol.Property{
				{Key: "index", Label: "Index", Value: name},
				{Key: "result", Label: "Result", Value: rawString(bytes.TrimSpace(body))},
			},
		}, nil
	case "open":
		body, err := s.do(ctx, http.MethodPost, "/"+escapePath(name)+"/_open", nil, []byte(`{}`))
		if err != nil {
			return nil, err
		}
		s.invalidateCatalog()
		return &protocol.ResourceActionResult{
			Refresh: true,
			Properties: []protocol.Property{
				{Key: "index", Label: "Index", Value: name},
				{Key: "result", Label: "Result", Value: rawString(bytes.TrimSpace(body))},
			},
		}, nil
	default:
		return nil, rpcError(protocol.CodeUnsupported, action)
	}
}

func (s *esSession) invalidateCatalog() {
	s.catalogMu.Lock()
	s.catalogAt = time.Time{}
	s.catalogMu.Unlock()
}

func (s *esSession) actionBody(title string, props []protocol.Property, raw []byte) *protocol.ResourceActionResult {
	body := raw
	truncated := false
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err == nil {
		body = pretty.Bytes()
	}
	if len(body) > maxRecordBody {
		body = body[:maxRecordBody]
		truncated = true
	}
	return &protocol.ResourceActionResult{
		Title: title, Properties: props, Body: append([]byte(nil), body...), Truncated: truncated,
	}
}

func (s *esSession) fetchIndexInfo(ctx context.Context, name string) (map[string]json.RawMessage, error) {
	body, err := s.do(ctx, http.MethodGet, "/"+escapePath(name), nil, nil)
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func indexInfoProperties(info map[string]json.RawMessage) []protocol.Property {
	if len(info) == 0 {
		return nil
	}
	// GET /<index> 的顶层是 index 名 -> {aliases,mappings,settings}
	names := make([]string, 0, len(info))
	for name, raw := range info {
		var entry map[string]json.RawMessage
		if json.Unmarshal(raw, &entry) != nil || entry == nil {
			continue
		}
		if _, ok := entry["settings"]; !ok {
			if _, ok := entry["mappings"]; !ok {
				continue
			}
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil
	}
	var props []protocol.Property
	if len(names) > 1 {
		props = append(props, protocol.Property{Key: "indices", Label: "Indices", Value: strings.Join(names, ", ")})
	}
	aliasSet := map[string]bool{}
	fieldCount := 0
	seen := map[string]bool{}
	for _, name := range names {
		var entry map[string]json.RawMessage
		if json.Unmarshal(info[name], &entry) != nil {
			continue
		}
		if rawAliases, ok := entry["aliases"]; ok {
			var aliases map[string]json.RawMessage
			if json.Unmarshal(rawAliases, &aliases) == nil {
				for alias := range aliases {
					aliasSet[alias] = true
				}
			}
		}
		if rawMappings, ok := entry["mappings"]; ok {
			var mappings map[string]json.RawMessage
			if json.Unmarshal(rawMappings, &mappings) == nil {
				fields := mappingFieldPaths(mappings)
				fieldCount += len(fields)
				for _, field := range fields {
					seen[field] = true
				}
			}
		}
		if rawSettings, ok := entry["settings"]; ok {
			var settings map[string]json.RawMessage
			if json.Unmarshal(rawSettings, &settings) == nil {
				if rawIndex, ok := settings["index"]; ok {
					var idx map[string]json.RawMessage
					if json.Unmarshal(rawIndex, &idx) == nil {
						for _, key := range []string{"number_of_shards", "number_of_replicas", "refresh_interval", "creation_date", "uuid"} {
							if v := rawString(idx[key]); v != "" {
								props = appendUniqueProp(props, protocol.Property{Key: key, Label: catLabel(key), Value: v})
							}
						}
					}
				}
			}
		}
	}
	if len(aliasSet) > 0 {
		aliases := make([]string, 0, len(aliasSet))
		for alias := range aliasSet {
			aliases = append(aliases, alias)
		}
		sort.Strings(aliases)
		props = appendUniqueProp(props, protocol.Property{Key: "aliases", Label: "Aliases", Value: strings.Join(aliases, ", ")})
	}
	if fieldCount > 0 {
		props = appendUniqueProp(props, protocol.Property{Key: "mapping_fields", Label: "Mapping fields", Value: strconv.Itoa(len(seen))})
	}
	return props
}

func appendUniqueProp(props []protocol.Property, prop protocol.Property) []protocol.Property {
	for i := range props {
		if props[i].Key == prop.Key {
			return props
		}
	}
	return append(props, prop)
}

func mappingProperties(kind, name string, payload map[string]json.RawMessage) []protocol.Property {
	props := []protocol.Property{
		{Key: "kind", Label: "Kind", Value: kind},
		{Key: "name", Label: "Name", Value: name},
	}
	indices := make([]string, 0, len(payload))
	fieldSet := map[string]bool{}
	for index, raw := range payload {
		var entry struct {
			Mappings map[string]json.RawMessage `json:"mappings"`
		}
		if json.Unmarshal(raw, &entry) != nil {
			continue
		}
		indices = append(indices, index)
		for _, field := range mappingFieldPaths(entry.Mappings) {
			fieldSet[field] = true
		}
	}
	sort.Strings(indices)
	if len(indices) > 0 {
		props = append(props, protocol.Property{Key: "indices", Label: "Indices", Value: strings.Join(indices, ", ")})
	}
	props = append(props, protocol.Property{Key: "mapping_fields", Label: "Mapping fields", Value: strconv.Itoa(len(fieldSet))})
	if len(fieldSet) > 0 {
		fields := make([]string, 0, len(fieldSet))
		for f := range fieldSet {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		const maxListedFields = 80
		text := strings.Join(fields, ", ")
		if len(fields) > maxListedFields {
			text = strings.Join(fields[:maxListedFields], ", ") + " …"
		}
		props = append(props, protocol.Property{Key: "fields", Label: "Fields", Value: text})
	}
	return props
}

func mappingFieldPaths(mappings map[string]json.RawMessage) []string {
	if len(mappings) == 0 {
		return nil
	}
	rawProps, ok := mappings["properties"]
	if !ok {
		return nil
	}
	var props map[string]json.RawMessage
	if json.Unmarshal(rawProps, &props) != nil {
		return nil
	}
	out := make([]string, 0, len(props))
	for name, raw := range props {
		field := map[string]json.RawMessage{}
		_ = json.Unmarshal(raw, &field)
		out = append(out, name)
		if nested, ok := field["properties"]; ok {
			var nestedMap map[string]json.RawMessage
			if json.Unmarshal(nested, &nestedMap) == nil {
				for _, child := range mappingFieldPaths(map[string]json.RawMessage{"properties": nested}) {
					out = append(out, name+"."+child)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func indexStatsProperties(stats map[string]json.RawMessage) []protocol.Property {
	var props []protocol.Property
	rawIndices, ok := stats["indices"]
	if !ok {
		return props
	}
	var indices map[string]json.RawMessage
	if err := json.Unmarshal(rawIndices, &indices); err != nil {
		return props
	}
	for name, raw := range indices {
		props = append(props, protocol.Property{Key: "index", Label: "Index", Value: name})
		var entry struct {
			Total struct {
				Docs struct {
					Count int64 `json:"count"`
				} `json:"docs"`
				Store struct {
					SizeInBytes int64 `json:"size_in_bytes"`
				} `json:"store"`
				Segments struct {
					Count int64 `json:"count"`
				} `json:"segments"`
			} `json:"total"`
			Primaries struct {
				Docs struct {
					Count int64 `json:"count"`
				} `json:"docs"`
				Store struct {
					SizeInBytes int64 `json:"size_in_bytes"`
				} `json:"store"`
				Segments struct {
					Count int64 `json:"count"`
				} `json:"segments"`
			} `json:"primaries"`
		}
		if json.Unmarshal(raw, &entry) == nil {
			props = append(props,
				protocol.Property{Key: "docs", Label: "Documents", Value: strconv.FormatInt(entry.Total.Docs.Count, 10)},
				protocol.Property{Key: "store_bytes", Label: "Store bytes", Value: strconv.FormatInt(entry.Total.Store.SizeInBytes, 10)},
				protocol.Property{Key: "segments", Label: "Segments", Value: strconv.FormatInt(entry.Total.Segments.Count, 10)},
				protocol.Property{Key: "primary_docs", Label: "Primary docs", Value: strconv.FormatInt(entry.Primaries.Docs.Count, 10)},
			)
		}
		break
	}
	return props
}

func (s *esSession) catIndices(ctx context.Context, target string) ([]map[string]string, error) {
	path := "/_cat/indices"
	if target != "" {
		path += "/" + escapePath(target)
	}
	q := url.Values{
		"format": {"json"},
		"h":      {"index,health,status,uuid,pri,rep,sc,cd,docs.count,store.size"},
		"bytes":  {"b"},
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
	case "uuid":
		return "UUID"
	case "sc":
		return "Segments"
	case "cd":
		return "Created"
	case "number_of_shards":
		return "Primary shards"
	case "number_of_replicas":
		return "Replicas"
	case "refresh_interval":
		return "Refresh interval"
	case "creation_date":
		return "Created"
	case "fields":
		return "Fields"
	case "mapping_fields":
		return "Mapping fields"
	case "indices":
		return "Indices"
	case "aliases":
		return "Aliases"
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

func rawString(raw []byte) string {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.Trim(string(raw), `"`)
}

func rawInt64(raw []byte) int64 {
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
