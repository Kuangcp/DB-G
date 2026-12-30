package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"db-g/plugin/protocol"
)

func (s *etcdSession) Roots(ctx context.Context) ([]protocol.Resource, error) {
	return []protocol.Resource{{
		ID: prefixResourceID(s.prefix), Kind: "prefix", Name: s.prefix, Label: s.prefix, HasChildren: true,
	}}, nil
}

// withinRoot 报告 key 是否落在该数据源配置的根前缀下；所有读取路径都以它为边界。
func (s *etcdSession) withinRoot(key string) bool {
	return strings.HasPrefix(key, s.prefix)
}

func (s *etcdSession) requireRootResource(id string) (string, string, error) {
	kind, raw, err := parseResourceID(id)
	if err != nil || !s.withinRoot(raw) {
		return "", "", rpcError(protocol.CodeResourceNotFound, id)
	}
	return kind, raw, nil
}

func (s *etcdSession) Children(ctx context.Context, id, cursor, filter string, limit int) (*protocol.ResourcePage, error) {
	kind, prefix, err := s.requireRootResource(id)
	if err != nil || kind != "prefix" {
		return nil, rpcError(protocol.CodeResourceNotFound, id)
	}
	if limit <= 0 || limit > maxResourcePage {
		limit = maxResourcePage
	}
	start := []byte(prefix)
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
	end := prefixEnd(prefix)
	batch := limit * 2
	if batch < 100 {
		batch = 100
	}
	if batch > maxResourcePage {
		batch = maxResourcePage
	}
	lowerFilter := strings.ToLower(strings.TrimSpace(filter))
	seen := map[string]bool{}
	var out []protocol.Resource
	var lastProcessed []byte
	done := false
	stop := false
	batches := 0
	for !stop {
		batches++
		resp, err := s.rangeKV(ctx, start, end, batch, rev, true)
		if err != nil {
			return nil, err
		}
		if rev == 0 && resp.Header.Revision > 0 {
			rev = int64(resp.Header.Revision)
		}
		if len(resp.Kvs) == 0 {
			done = true
			break
		}
		for _, kv := range resp.Kvs {
			key, err := decodeKVBytes(kv.Key)
			if err != nil {
				return nil, err
			}
			if !bytes.HasPrefix(key, []byte(prefix)) {
				lastProcessed = key
				continue
			}
			rest := string(key[len(prefix):])
			if rest == "" {
				lastProcessed = key
				continue
			}
			idx := strings.IndexByte(rest, '/')
			if idx == 0 {
				lastProcessed = key
				continue
			}
			var rid, kindName, name, label string
			hasChildren := false
			if idx < 0 {
				rid = keyResourceID(string(key))
				kindName, name, label = "key", rest, rest
			} else {
				seg := rest[:idx]
				full := prefix + seg + "/"
				rid = prefixResourceID(full)
				kindName, name, label, hasChildren = "prefix", seg, seg+"/", true
			}
			if seen[rid] {
				lastProcessed = key
				continue
			}
			if lowerFilter != "" && !strings.Contains(strings.ToLower(name), lowerFilter) {
				lastProcessed = key
				continue
			}
			if len(out) >= limit {
				stop = true
				break
			}
			seen[rid] = true
			lastProcessed = key
			out = append(out, protocol.Resource{
				ID: rid, Parent: id, Kind: kindName, Name: name, Label: label, HasChildren: hasChildren,
			})
		}
		if stop {
			break
		}
		if !resp.More {
			done = true
			break
		}
		lastKV, err := decodeKVBytes(resp.Kvs[len(resp.Kvs)-1].Key)
		if err != nil {
			return nil, err
		}
		start = append(lastKV, 0)
		if batches >= maxChildBatches {
			break
		}
	}
	page := &protocol.ResourcePage{Resources: out, Done: done}
	if !done {
		// 未扫完：游标放在最后消费的 key 之后；若因 limit 停止，当前 key 尚未消费。
		page.Cursor = encodePageCursor(rev, lastProcessed)
	}
	return page, nil
}

func (s *etcdSession) ResourceDetail(ctx context.Context, id string) (*protocol.ResourceDetail, error) {
	kind, raw, err := s.requireRootResource(id)
	if err != nil {
		return nil, err
	}
	if kind == "key" {
		resp, err := s.rangeKV(ctx, []byte(raw), nil, 1, 0, false)
		if err != nil {
			return nil, err
		}
		if len(resp.Kvs) == 0 {
			return nil, rpcError(protocol.CodeResourceNotFound, id)
		}
		kv := resp.Kvs[0]
		value, err := decodeKVBytes(kv.Value)
		if err != nil {
			return nil, err
		}
		props := []protocol.Property{
			{Key: "key", Label: "Key", Value: raw},
			{Key: "size", Label: "Size", Value: strconv.Itoa(len(value))},
			{Key: "version", Label: "Version", Value: strconv.FormatInt(int64(kv.Version), 10)},
			{Key: "create_revision", Label: "Create revision", Value: strconv.FormatInt(int64(kv.CreateRevision), 10)},
			{Key: "mod_revision", Label: "Mod revision", Value: strconv.FormatInt(int64(kv.ModRevision), 10)},
			{Key: "lease", Label: "Lease", Value: strconv.FormatInt(int64(kv.Lease), 10)},
		}
		if utf8.Valid(value) && len(value) > 0 {
			preview := string(value)
			if len(preview) > 256 {
				preview = preview[:256] + "…"
			}
			props = append(props, protocol.Property{Key: "value", Label: "Value preview", Value: preview})
		}
		return &protocol.ResourceDetail{Properties: props}, nil
	}
	resp, err := s.rangeKV(ctx, []byte(raw), prefixEnd(raw), 1, 0, true)
	if err != nil {
		return nil, err
	}
	count := int64(resp.Count)
	if count == 0 && len(resp.Kvs) == 0 {
		count = 0
	}
	props := []protocol.Property{
		{Key: "prefix", Label: "Prefix", Value: raw},
		{Key: "keys", Label: "Keys", Value: strconv.FormatInt(count, 10)},
	}
	if rev := int64(resp.Header.Revision); rev > 0 {
		props = append(props, protocol.Property{Key: "revision", Label: "Revision", Value: strconv.FormatInt(rev, 10)})
	}
	return &protocol.ResourceDetail{Properties: props}, nil
}

func (s *etcdSession) Health(ctx context.Context) (*protocol.Health, error) {
	start := time.Now()
	resp, err := s.status(ctx)
	if err != nil {
		return &protocol.Health{
			Status:   "error",
			Message:  err.Error(),
			Duration: time.Since(start).Milliseconds(),
		}, nil
	}
	h := &protocol.Health{
		Status:   "ok",
		Version:  resp.Version,
		Duration: time.Since(start).Milliseconds(),
	}
	if resp.Header.Revision > 0 {
		h.Extras = append(h.Extras, protocol.Property{Key: "revision", Label: "Revision", Value: strconv.FormatInt(int64(resp.Header.Revision), 10)})
	}
	if resp.Leader > 0 {
		h.Extras = append(h.Extras, protocol.Property{Key: "leader", Label: "Leader", Value: strconv.FormatUint(uint64(resp.Leader), 10)})
	}
	if resp.DbSize > 0 {
		h.Extras = append(h.Extras, protocol.Property{Key: "dbSize", Label: "DB size", Value: strconv.FormatInt(int64(resp.DbSize), 10)})
	}
	if resp.RaftTerm > 0 {
		h.Extras = append(h.Extras, protocol.Property{Key: "raftTerm", Label: "Raft term", Value: strconv.FormatUint(uint64(resp.RaftTerm), 10)})
	}
	return h, nil
}

// ===== 配置导出 =====
