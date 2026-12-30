package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"db-g/plugin/protocol"
)

func (s *etcdSession) Run(ctx context.Context, p protocol.RunParams) (*protocol.QueryResult, error) {
	start := time.Now()
	text := strings.TrimSpace(p.SQL)
	if text == "" {
		return nil, errors.New("command is empty")
	}
	tokens, err := splitEtcdCommand(text)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return nil, errors.New("command is empty")
	}
	switch strings.ToUpper(tokens[0]) {
	case "GET":
		return s.runGet(ctx, tokens[1:], start)
	case "RANGE":
		return s.runRange(ctx, tokens[1:], p, start)
	case "STATUS":
		return s.runStatus(ctx, tokens[1:], start)
	case "PING":
		return s.runPing(ctx, tokens[1:], start)
	default:
		return nil, fmt.Errorf("read-only etcd console supports GET, RANGE, STATUS, PING; got %q", tokens[0])
	}
}

func (s *etcdSession) runPing(ctx context.Context, args []string, start time.Time) (*protocol.QueryResult, error) {
	if len(args) != 0 {
		return nil, errors.New("usage: PING")
	}
	if _, err := s.status(ctx); err != nil {
		return nil, err
	}
	return &protocol.QueryResult{
		Columns:        []string{"response"},
		Rows:           [][]protocol.Value{protocol.EncodeRow([]any{"PONG"})},
		IsQuery:        true,
		ExecDurationMS: time.Since(start).Milliseconds(),
	}, nil
}

func splitEtcdCommand(text string) ([]string, error) {
	var (
		out     []string
		b       strings.Builder
		inToken bool
		quote   byte
	)
	flush := func() {
		if inToken {
			out = append(out, b.String())
			b.Reset()
			inToken = false
		}
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			if c == '\\' && quote == '"' && i+1 < len(text) {
				i++
				b.WriteByte(text[i])
				inToken = true
				continue
			}
			b.WriteByte(c)
			inToken = true
			continue
		}
		switch c {
		case ' ', '\t', '\r', '\n':
			flush()
		case '\'', '"':
			quote = c
			inToken = true
		case '\\':
			if i+1 >= len(text) {
				return nil, errors.New("dangling escape")
			}
			i++
			if text[i] == '\n' {
				continue
			}
			if text[i] == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
				continue
			}
			b.WriteByte(text[i])
			inToken = true
		default:
			b.WriteByte(c)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	flush()
	return out, nil
}

func (s *etcdSession) runGet(ctx context.Context, args []string, start time.Time) (*protocol.QueryResult, error) {
	if len(args) != 1 {
		return nil, errors.New("usage: GET <key>")
	}
	key := args[0]
	if !s.withinRoot(key) {
		return nil, errors.New("key is outside the configured root prefix")
	}
	resp, err := s.rangeKV(ctx, []byte(key), nil, 1, 0, false)
	if err != nil {
		return nil, err
	}
	res := &protocol.QueryResult{
		Columns: []string{"key", "value", "version", "lease", "mod_revision"},
		IsQuery: true,
	}
	if len(resp.Kvs) > 0 {
		row, clipped := consoleKVRow(resp.Kvs[0], false)
		res.Truncated = clipped
		res.Rows = append(res.Rows, row)
	}
	res.ExecDurationMS = time.Since(start).Milliseconds()
	return res, nil
}

func (s *etcdSession) runRange(ctx context.Context, args []string, p protocol.RunParams, start time.Time) (*protocol.QueryResult, error) {
	if len(args) < 1 {
		return nil, errors.New("usage: RANGE <prefix> [limit=N] [rev=N] [keys-only]")
	}
	prefix := args[0]
	if !s.withinRoot(prefix) {
		return nil, errors.New("prefix is outside the configured root prefix")
	}
	limit := p.PageSize
	if limit <= 0 {
		limit = 500
	}
	if limit > maxConsoleRows {
		limit = maxConsoleRows
	}
	rev := int64(0)
	keysOnly := false
	for _, opt := range args[1:] {
		switch {
		case opt == "keys-only":
			keysOnly = true
		case strings.HasPrefix(opt, "limit="):
			n, err := strconv.Atoi(strings.TrimPrefix(opt, "limit="))
			if err != nil || n <= 0 {
				return nil, errors.New("invalid limit")
			}
			if n > maxConsoleRows {
				return nil, fmt.Errorf("limit exceeds maximum %d", maxConsoleRows)
			}
			limit = n
		case strings.HasPrefix(opt, "rev=") || strings.HasPrefix(opt, "revision="):
			raw := strings.TrimPrefix(opt, "rev=")
			if strings.HasPrefix(opt, "revision=") {
				raw = strings.TrimPrefix(opt, "revision=")
			}
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n <= 0 {
				return nil, errors.New("invalid revision")
			}
			rev = n
		default:
			return nil, fmt.Errorf("unknown RANGE option %q", opt)
		}
	}
	resp, err := s.rangeKV(ctx, []byte(prefix), prefixEnd(prefix), limit, rev, keysOnly)
	if err != nil {
		return nil, err
	}
	res := &protocol.QueryResult{IsQuery: true}
	if keysOnly {
		res.Columns = []string{"key"}
	} else {
		res.Columns = []string{"key", "value", "version", "lease", "mod_revision"}
	}
	budget := p.BudgetBytes
	if budget <= 0 {
		budget = defaultBudget
	}
	cost := 0
	budgetCut := false
	for _, kv := range resp.Kvs {
		if len(res.Rows) >= limit {
			break
		}
		row, clipped := consoleKVRow(kv, keysOnly)
		rowCost := consoleRowCost(row) + 64
		if len(res.Rows) > 0 && cost+rowCost > budget {
			budgetCut = true
			res.Truncated = true
			break
		}
		cost += rowCost
		if clipped {
			res.Truncated = true
		}
		res.Rows = append(res.Rows, row)
	}
	res.HasMore = budgetCut || resp.More || int64(len(resp.Kvs)) > int64(len(res.Rows)) || int64(resp.Count) > int64(len(resp.Kvs))
	res.ExecDurationMS = time.Since(start).Milliseconds()
	return res, nil
}

func (s *etcdSession) runStatus(ctx context.Context, args []string, start time.Time) (*protocol.QueryResult, error) {
	if len(args) != 0 {
		return nil, errors.New("usage: STATUS")
	}
	st, err := s.status(ctx)
	if err != nil {
		return nil, err
	}
	res := &protocol.QueryResult{
		Columns: []string{"property", "value"},
		IsQuery: true,
	}
	add := func(name, value string) {
		res.Rows = append(res.Rows, protocol.EncodeRow([]any{name, value}))
	}
	add("version", st.Version)
	add("revision", strconv.FormatInt(int64(st.Header.Revision), 10))
	add("leader", strconv.FormatUint(uint64(st.Leader), 10))
	add("db_size", strconv.FormatInt(int64(st.DbSize), 10))
	add("raft_index", strconv.FormatUint(uint64(st.RaftIndex), 10))
	add("raft_term", strconv.FormatUint(uint64(st.RaftTerm), 10))
	res.ExecDurationMS = time.Since(start).Milliseconds()
	return res, nil
}

func consoleKVRow(kv etcdKV, keysOnly bool) ([]protocol.Value, bool) {
	key, _ := decodeKVBytes(kv.Key)
	if keysOnly {
		return protocol.EncodeRow([]any{displayKey(key)}), false
	}
	value, _ := decodeKVBytes(kv.Value)
	preview, clipped := consoleValue(value)
	row := protocol.EncodeRow([]any{
		displayKey(key), preview, int64(kv.Version), int64(kv.Lease), int64(kv.ModRevision),
	})
	return row, clipped
}

func consoleValue(value []byte) (string, bool) {
	if utf8.Valid(value) {
		if len(value) > maxRecordPreview {
			return string(value[:maxRecordPreview]) + "…", true
		}
		return string(value), false
	}
	limit := maxRecordPreview * 3 / 4
	truncated := len(value) > limit
	if truncated {
		value = value[:limit]
	}
	txt := "base64:" + base64.StdEncoding.EncodeToString(value)
	if truncated {
		txt += "…"
	}
	return txt, truncated
}

func consoleRowCost(row []protocol.Value) int {
	cost := 0
	for _, v := range row {
		cost += len(v.T) + len(v.V) + 8
	}
	return cost
}
