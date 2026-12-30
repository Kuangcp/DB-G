package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"db-g/plugin/protocol"
)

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
