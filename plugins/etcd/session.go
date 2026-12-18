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
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"db-g/plugin/protocol"
)

const (
	maxResourcePage  = 500
	maxRecordPage    = 200
	maxRecordBody    = 1 << 20
	maxRecordPreview = 8 << 10
	maxResponseBody  = 64 << 20
	maxChildBatches  = 20
	maxConsoleRows   = 1000
	defaultBudget    = 8 << 20
	exportPageLimit  = 200
	maxExportChunk   = 512 << 10
)

type etcdSession struct {
	endpoints []string
	client    *http.Client
	token     string
	prefix    string
	version   string

	authUser string
	authPass string
	authMu   sync.RWMutex
}

type etcdAPIError struct {
	Status  int
	Code    int64
	Message string
}

func (e *etcdAPIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("HTTP %d %s", e.Status, http.StatusText(e.Status))
}

func rpcError(code, msg string) error {
	return &protocol.RPCError{Code: code, Message: msg}
}

type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*f = flexInt64(n)
	return nil
}

type flexUint64 uint64

func (f *flexUint64) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return err
	}
	*f = flexUint64(n)
	return nil
}

type etcdHeader struct {
	Revision flexInt64 `json:"revision"`
}

type etcdKV struct {
	Key            string    `json:"key"`
	CreateRevision flexInt64 `json:"create_revision"`
	ModRevision    flexInt64 `json:"mod_revision"`
	Version        flexInt64 `json:"version"`
	Value          string    `json:"value"`
	Lease          flexInt64 `json:"lease"`
}

type rangeRequest struct {
	Key        string `json:"key"`
	RangeEnd   string `json:"range_end,omitempty"`
	Limit      string `json:"limit,omitempty"`
	Revision   string `json:"revision,omitempty"`
	SortOrder  string `json:"sort_order,omitempty"`
	SortTarget string `json:"sort_target,omitempty"`
	KeysOnly   bool   `json:"keys_only,omitempty"`
}

type rangeResponse struct {
	Header etcdHeader `json:"header"`
	Kvs    []etcdKV   `json:"kvs"`
	Count  flexInt64  `json:"count"`
	More   bool       `json:"more"`
}

type statusResponse struct {
	Header    etcdHeader `json:"header"`
	Version   string     `json:"version"`
	DbSize    flexInt64  `json:"dbSize"`
	Leader    flexUint64 `json:"leader"`
	RaftIndex flexUint64 `json:"raftIndex"`
	RaftTerm  flexUint64 `json:"raftTerm"`
}

type pageCursor struct {
	Rev   int64  `json:"rev"`
	After string `json:"after"`
}

func openSession(ctx context.Context, p protocol.Profile) (*etcdSession, error) {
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
	s := &etcdSession{
		endpoints: endpoints,
		client:    client,
		prefix:    normalizePrefix(p.Options["prefix"]),
	}
	auth := strings.TrimSpace(p.Options["auth"])
	username := p.Options["username"]
	password := p.Options["password"]
	if username == "" && password == "" && p.User != "" {
		username, password = p.User, p.Password
	}
	if auth == "" {
		if username != "" || password != "" {
			auth = "userPass"
		} else {
			auth = "none"
		}
	}
	switch auth {
	case "none":
	case "userPass":
		if strings.TrimSpace(username) == "" {
			return nil, errors.New("username is required")
		}
		s.authUser, s.authPass = username, password
		loginCtx, cancel := withTimeout(ctx, 5*time.Second)
		token, err := s.authenticate(loginCtx)
		cancel()
		if err != nil {
			return nil, err
		}
		s.setToken(token)
	default:
		return nil, fmt.Errorf("unknown auth mode %q", auth)
	}
	pingCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()
	status, err := s.status(pingCtx)
	if err != nil {
		return nil, err
	}
	s.version = status.Version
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

func normalizePrefix(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		p = "/"
	}
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

func (s *etcdSession) Close() error {
	if tr, ok := s.client.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
	return nil
}

func (s *etcdSession) getToken() string {
	s.authMu.RLock()
	token := s.token
	s.authMu.RUnlock()
	return token
}

func (s *etcdSession) setToken(token string) {
	s.authMu.Lock()
	s.token = token
	s.authMu.Unlock()
}

// authenticate 走 /v3/auth/authenticate 换取新 token；调用方负责超时与锁。
func (s *etcdSession) authenticate(ctx context.Context) (string, error) {
	var authResp struct {
		Token string `json:"token"`
	}
	if err := s.postOnce(ctx, "/v3/auth/authenticate", map[string]string{
		"name": s.authUser, "password": s.authPass,
	}, &authResp, ""); err != nil {
		return "", err
	}
	if authResp.Token == "" {
		return "", errors.New("etcd authenticate returned no token")
	}
	return authResp.Token, nil
}

// refreshAuth 在 401/无效 token 后用同一账号重新认证一次；并发刷新只做一次。
func (s *etcdSession) refreshAuth(ctx context.Context, stale string) (string, error) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	if s.authUser == "" {
		return "", errors.New("authentication required")
	}
	if s.token != "" && s.token != stale {
		return s.token, nil
	}
	loginCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()
	token, err := s.authenticate(loginCtx)
	if err != nil {
		return "", err
	}
	s.token = token
	return token, nil
}

func isAuthError(err error) bool {
	var apiErr *etcdAPIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.Status == http.StatusUnauthorized || apiErr.Code == 16 {
		return true
	}
	msg := strings.ToLower(apiErr.Message)
	return strings.Contains(msg, "invalid auth token") || strings.Contains(msg, "authentication required")
}

func (s *etcdSession) post(ctx context.Context, path string, in any, out any) error {
	token := s.getToken()
	err := s.postOnce(ctx, path, in, out, token)
	if err == nil || path == "/v3/auth/authenticate" || !isAuthError(err) {
		return err
	}
	fresh, authErr := s.refreshAuth(ctx, token)
	if authErr != nil {
		return authErr
	}
	return s.postOnce(ctx, path, in, out, fresh)
}

// postOnce 用固定 token 发一次请求；5xx/429 会切换下一个 endpoint，其余 HTTP
// 错误直接返回（401 由 post 统一重新认证后重试）。
func (s *etcdSession) postOnce(ctx context.Context, path string, in any, out any, token string) error {
	var payload []byte
	if in != nil {
		var err error
		payload, err = json.Marshal(in)
		if err != nil {
			return err
		}
	}
	var lastErr error
	for _, endpoint := range s.endpoints {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+path, bytes.NewReader(payload))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if token != "" {
			req.Header.Set("Authorization", token)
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
			return errors.New("response exceeds 64 MiB limit")
		}
		if resp.StatusCode >= 400 {
			var apiErr struct {
				Code    flexInt64 `json:"code"`
				Message string    `json:"message"`
				Error   string    `json:"error"`
			}
			_ = json.Unmarshal(data, &apiErr)
			msg := strings.TrimSpace(apiErr.Message)
			if msg == "" {
				msg = strings.TrimSpace(apiErr.Error)
			}
			if msg == "" {
				msg = strings.TrimSpace(string(data))
				if len(msg) > 512 {
					msg = msg[:512] + "…"
				}
			}
			err := &etcdAPIError{Status: resp.StatusCode, Code: int64(apiErr.Code), Message: msg}
			if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
				lastErr = err
				continue
			}
			return err
		}
		if out != nil && len(data) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return err
			}
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("no endpoint available")
	}
	return lastErr
}

func (s *etcdSession) status(ctx context.Context) (*statusResponse, error) {
	var out statusResponse
	if err := s.post(ctx, "/v3/maintenance/status", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *etcdSession) rangeKV(ctx context.Context, key, rangeEnd []byte, limit int, rev int64, keysOnly bool) (*rangeResponse, error) {
	req := rangeRequest{
		Key:        base64.StdEncoding.EncodeToString(key),
		SortOrder:  "ASCEND",
		SortTarget: "KEY",
		KeysOnly:   keysOnly,
	}
	if len(rangeEnd) > 0 {
		req.RangeEnd = base64.StdEncoding.EncodeToString(rangeEnd)
	}
	if limit > 0 {
		req.Limit = strconv.Itoa(limit)
	}
	if rev > 0 {
		req.Revision = strconv.FormatInt(rev, 10)
	}
	var out rangeResponse
	if err := s.post(ctx, "/v3/kv/range", req, &out); err != nil {
		if rev > 0 && strings.Contains(strings.ToLower(err.Error()), "compacted") {
			return nil, rpcError(protocol.CodeStaleCursor, err.Error())
		}
		return nil, err
	}
	return &out, nil
}

func prefixEnd(prefix string) []byte {
	p := []byte(prefix)
	if len(p) == 0 {
		return []byte{0}
	}
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] < 0xff {
			out := append([]byte(nil), p[:i+1]...)
			out[i]++
			return out
		}
	}
	return []byte{0}
}

func (s *etcdSession) ServerInfo(context.Context) (*protocol.ServerInfoResult, error) {
	return &protocol.ServerInfoResult{Database: s.prefix, Version: s.version}, nil
}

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
