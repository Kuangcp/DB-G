package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"db-g/plugin/protocol"
)

type etcdExportCursor struct {
	Rev   int64  `json:"rev"`
	After string `json:"after,omitempty"`
	Count int    `json:"count,omitempty"`
}

type etcdExportItem struct {
	Key         string `json:"key"`
	KeyEncoding string `json:"keyEncoding,omitempty"`
	Value       any    `json:"value"`
	Encoding    string `json:"encoding"`
}

// ExportResource 按页输出配置 JSON；resourceID 为空表示配置的根 prefix。
// 宿主只负责顺序写文件，固定 revision 的分页游标由插件维护。
func (s *etcdSession) ExportResource(ctx context.Context, resourceID, cursor, format string) (*protocol.ResourceExportResult, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format != "" && format != "json" {
		return nil, fmt.Errorf("unsupported export format %q", format)
	}
	exportPrefix := s.prefix
	if resourceID != "" {
		kind, raw, err := s.requireRootResource(resourceID)
		if err != nil {
			return nil, err
		}
		if kind != "prefix" {
			return nil, rpcError(protocol.CodeResourceNotFound, resourceID)
		}
		exportPrefix = raw
	}
	var cur etcdExportCursor
	if cursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return nil, rpcError(protocol.CodeStaleCursor, "invalid export cursor")
		}
		if err := json.Unmarshal(decoded, &cur); err != nil {
			return nil, rpcError(protocol.CodeStaleCursor, "invalid export cursor")
		}
		if cur.After == "" {
			return nil, rpcError(protocol.CodeStaleCursor, "invalid export cursor")
		}
	}
	start := []byte(exportPrefix)
	if cur.After != "" {
		last, err := base64.StdEncoding.DecodeString(cur.After)
		if err != nil {
			return nil, rpcError(protocol.CodeStaleCursor, "invalid export cursor")
		}
		start = append(last, 0)
	}
	resp, err := s.rangeKV(ctx, start, prefixEnd(exportPrefix), exportPageLimit, cur.Rev, false)
	if err != nil {
		var rpcErr *protocol.RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == protocol.CodeStaleCursor {
			return nil, errors.New("etcd export revision was compacted; retry export")
		}
		return nil, err
	}
	rev := cur.Rev
	if rev == 0 && resp.Header.Revision > 0 {
		rev = int64(resp.Header.Revision)
	}
	var buf bytes.Buffer
	if cursor == "" {
		count := int64(resp.Count)
		if count < int64(len(resp.Kvs)) {
			count = int64(len(resp.Kvs))
		}
		prefixJSON, _ := json.Marshal(exportPrefix)
		revJSON, _ := json.Marshal(strconv.FormatInt(rev, 10))
		exportedJSON, _ := json.Marshal(time.Now().Format(time.RFC3339))
		fmt.Fprintf(&buf, "{\n  \"format\": \"db-g.etcd.config\",\n  \"version\": 1,\n  \"exportedAt\": %s,\n  \"prefix\": %s,\n  \"revision\": %s,\n  \"count\": %d,\n  \"items\": [",
			exportedJSON, prefixJSON, revJSON, count)
	}
	emittedTotal := cur.Count
	emitted := 0
	var lastEmitted []byte
	stoppedEarly := false
	for _, kv := range resp.Kvs {
		keyBytes, err := decodeKVBytes(kv.Key)
		if err != nil {
			return nil, err
		}
		valueBytes, err := decodeKVBytes(kv.Value)
		if err != nil {
			return nil, err
		}
		keyText, keyEncoding := exportKeyValue(keyBytes)
		value, encoding := exportValue(valueBytes)
		rawItem, err := json.MarshalIndent(etcdExportItem{
			Key: keyText, KeyEncoding: keyEncoding, Value: value, Encoding: encoding,
		}, "", "  ")
		if err != nil {
			return nil, err
		}
		if emitted > 0 && buf.Len()+len(rawItem)+16 > maxExportChunk {
			stoppedEarly = true
			break
		}
		if emittedTotal > 0 {
			buf.WriteString(",")
		}
		buf.WriteByte('\n')
		buf.Write(indentBlock(rawItem, "    "))
		emittedTotal++
		emitted++
		lastEmitted = keyBytes
	}
	if stoppedEarly || resp.More {
		if len(lastEmitted) == 0 {
			if resp.More {
				return nil, errors.New("etcd export pagination made no progress")
			}
			buf.WriteString("\n  ]\n}\n")
			return &protocol.ResourceExportResult{Data: buf.Bytes(), Done: true, Entries: emitted}, nil
		}
		nextRaw, _ := json.Marshal(etcdExportCursor{
			Rev: rev, After: base64.StdEncoding.EncodeToString(lastEmitted), Count: emittedTotal,
		})
		return &protocol.ResourceExportResult{
			Data:    buf.Bytes(),
			Next:    base64.RawURLEncoding.EncodeToString(nextRaw),
			Entries: emitted,
		}, nil
	}
	buf.WriteString("\n  ]\n}\n")
	return &protocol.ResourceExportResult{Data: buf.Bytes(), Done: true, Entries: emitted}, nil
}

func exportKeyValue(raw []byte) (string, string) {
	if utf8.Valid(raw) {
		return string(raw), ""
	}
	return base64.StdEncoding.EncodeToString(raw), "base64"
}

func exportValue(raw []byte) (any, string) {
	if !utf8.Valid(raw) {
		return base64.StdEncoding.EncodeToString(raw), "base64"
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && json.Valid(trimmed) {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err == nil {
			return v, "json"
		}
	}
	return string(raw), "text"
}

func indentBlock(raw []byte, prefix string) []byte {
	lines := bytes.Split(raw, []byte("\n"))
	for i := range lines {
		lines[i] = append([]byte(prefix), lines[i]...)
	}
	return bytes.Join(lines, []byte("\n"))
}

// ===== 只读命令控制台 =====
