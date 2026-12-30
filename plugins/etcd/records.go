package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"db-g/plugin/protocol"
)

type pageCursor struct {
	Rev   int64  `json:"rev"`
	After string `json:"after"`
}

func (s *etcdSession) RecordPage(ctx context.Context, resourceID, cursor string, limit int) (*protocol.RecordPage, error) {
	kind, raw, err := s.requireRootResource(resourceID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > maxRecordPage {
		limit = maxRecordPage
	}
	if kind == "key" {
		resp, err := s.rangeKV(ctx, []byte(raw), nil, 1, 0, false)
		if err != nil {
			return nil, err
		}
		if len(resp.Kvs) == 0 {
			return nil, rpcError(protocol.CodeResourceNotFound, resourceID)
		}
		kv := resp.Kvs[0]
		key, err := decodeKVBytes(kv.Key)
		if err != nil {
			return nil, err
		}
		value, err := decodeKVBytes(kv.Value)
		if err != nil {
			return nil, err
		}
		return &protocol.RecordPage{
			Columns: []string{"key", "value"},
			Rows: [][]protocol.Value{protocol.EncodeRow([]any{
				displayKey(key), displayValue(value, maxRecordPreview),
			})},
			IDs:   []string{recordIDForKey(key)},
			Done:  true,
			Total: 1,
		}, nil
	}
	start := []byte(raw)
	var rev int64
	if cursor != "" {
		cur, err := decodePageCursor(cursor)
		if err != nil {
			return nil, rpcError(protocol.CodeStaleCursor, err.Error())
		}
		last, err := base64.StdEncoding.DecodeString(cur.After)
		if err != nil {
			return nil, rpcError(protocol.CodeStaleCursor, "invalid pagination cursor")
		}
		rev = cur.Rev
		start = append(last, 0)
	}
	resp, err := s.rangeKV(ctx, start, prefixEnd(raw), limit, rev, false)
	if err != nil {
		return nil, err
	}
	if rev == 0 {
		rev = int64(resp.Header.Revision)
	}
	page := &protocol.RecordPage{
		Columns: []string{"key", "value"},
		Total:   int64(resp.Count),
	}
	if page.Total == 0 && len(resp.Kvs) > 0 {
		page.Total = -1
	}
	for _, kv := range resp.Kvs {
		key, err := decodeKVBytes(kv.Key)
		if err != nil {
			return nil, err
		}
		value, err := decodeKVBytes(kv.Value)
		if err != nil {
			return nil, err
		}
		page.Rows = append(page.Rows, protocol.EncodeRow([]any{
			displayKey(key), displayValue(value, maxRecordPreview),
		}))
		page.IDs = append(page.IDs, recordIDForKey(key))
	}
	page.Done = !resp.More || len(resp.Kvs) < limit
	if !page.Done {
		lastKey, err := decodeKVBytes(resp.Kvs[len(resp.Kvs)-1].Key)
		if err != nil {
			return nil, err
		}
		page.Cursor = encodePageCursor(rev, lastKey)
	}
	return page, nil
}

func (s *etcdSession) RecordDetail(ctx context.Context, resourceID, recordID string) (*protocol.RecordDetail, error) {
	kind, raw, err := s.requireRootResource(resourceID)
	if err != nil {
		return nil, err
	}
	key := decodeRecordID(recordID)
	if key == "" {
		key = raw
	}
	if !s.withinRoot(key) {
		return nil, rpcError(protocol.CodeRecordNotFound, recordID)
	}
	if kind == "prefix" && !strings.HasPrefix(key, raw) {
		return nil, rpcError(protocol.CodeRecordNotFound, recordID)
	}
	if kind == "key" && key != raw {
		return nil, rpcError(protocol.CodeRecordNotFound, recordID)
	}
	resp, err := s.rangeKV(ctx, []byte(key), nil, 1, 0, false)
	if err != nil {
		return nil, err
	}
	if len(resp.Kvs) == 0 {
		return nil, rpcError(protocol.CodeRecordNotFound, recordID)
	}
	kv := resp.Kvs[0]
	storedKey, err := decodeKVBytes(kv.Key)
	if err != nil {
		return nil, err
	}
	value, err := decodeKVBytes(kv.Value)
	if err != nil {
		return nil, err
	}
	truncated := false
	var body []byte
	if utf8.Valid(value) {
		if len(value) > maxRecordBody {
			value = value[:maxRecordBody]
			truncated = true
		}
		body = append([]byte(nil), value...)
	} else {
		rawLimit := maxRecordBody * 3 / 4
		if len(value) > rawLimit {
			value = value[:rawLimit]
			truncated = true
		}
		body = []byte("base64:" + base64.StdEncoding.EncodeToString(value))
	}
	row := []any{
		displayKey(storedKey),
		displayValue(value, maxRecordPreview),
		int64(kv.Version),
		int64(kv.Lease),
		int64(kv.ModRevision),
	}
	return &protocol.RecordDetail{
		Columns:   []string{"key", "value", "version", "lease", "mod_revision"},
		Row:       protocol.EncodeRow(row),
		Body:      body,
		Truncated: truncated,
	}, nil
}

func prefixResourceID(prefix string) string {
	return "p:" + base64.RawURLEncoding.EncodeToString([]byte(prefix))
}

func keyResourceID(key string) string {
	return "k:" + base64.RawURLEncoding.EncodeToString([]byte(key))
}

func parseResourceID(id string) (string, string, error) {
	if len(id) < 2 || id[1] != ':' {
		return "", "", errors.New("invalid resource id")
	}
	raw, err := base64.RawURLEncoding.DecodeString(id[2:])
	if err != nil {
		return "", "", err
	}
	switch id[:1] {
	case "p":
		return "prefix", string(raw), nil
	case "k":
		return "key", string(raw), nil
	default:
		return "", "", errors.New("invalid resource id")
	}
}

func encodePageCursor(rev int64, after []byte) string {
	raw, err := json.Marshal(pageCursor{Rev: rev, After: base64.StdEncoding.EncodeToString(after)})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodePageCursor(cursor string) (pageCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return pageCursor{}, errors.New("invalid pagination cursor")
	}
	var cur pageCursor
	if err := json.Unmarshal(raw, &cur); err != nil {
		return pageCursor{}, errors.New("invalid pagination cursor")
	}
	return cur, nil
}

func decodeKVBytes(v string) ([]byte, error) {
	if v == "" {
		return nil, nil
	}
	out, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, fmt.Errorf("invalid base64 value: %w", err)
	}
	return out, nil
}

func recordIDForKey(key []byte) string {
	if utf8.Valid(key) {
		return string(key)
	}
	return "b64:" + base64.StdEncoding.EncodeToString(key)
}

func decodeRecordID(id string) string {
	if strings.HasPrefix(id, "b64:") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(id, "b64:"))
		if err == nil {
			return string(raw)
		}
	}
	return id
}

func displayKey(key []byte) string {
	if utf8.Valid(key) {
		return string(key)
	}
	return "base64:" + base64.StdEncoding.EncodeToString(key)
}

func displayValue(value []byte, limit int) string {
	if utf8.Valid(value) {
		if len(value) > limit {
			return string(value[:limit]) + "…"
		}
		return string(value)
	}
	rawLimit := limit
	if rawLimit > len(value) {
		rawLimit = len(value)
	}
	txt := "base64:" + base64.StdEncoding.EncodeToString(value[:rawLimit])
	if rawLimit < len(value) {
		txt += "…"
	}
	return txt
}
