package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"db-g/plugin/protocol"
)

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
