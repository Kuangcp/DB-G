package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk/httpx"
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

func openSession(ctx context.Context, p protocol.Profile) (*etcdSession, error) {
	raw := strings.TrimSpace(p.Options["endpoints"])
	if raw == "" {
		return nil, errors.New("endpoints is required")
	}
	client, err := httpx.NewHTTPClient(p.TLS, p.TLSCA, p.TLSInsecure)
	if err != nil {
		return nil, err
	}
	endpoints := httpx.ParseEndpoints(raw, p.TLS)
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
		loginCtx, cancel := httpx.WithTimeout(ctx, 5*time.Second)
		token, err := s.authenticate(loginCtx)
		cancel()
		if err != nil {
			return nil, err
		}
		s.setToken(token)
	default:
		return nil, fmt.Errorf("unknown auth mode %q", auth)
	}
	pingCtx, cancel := httpx.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status, err := s.status(pingCtx)
	if err != nil {
		return nil, err
	}
	s.version = status.Version
	return s, nil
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
	loginCtx, cancel := httpx.WithTimeout(ctx, 5*time.Second)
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
