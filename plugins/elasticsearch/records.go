package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"db-g/plugin/protocol"
)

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
