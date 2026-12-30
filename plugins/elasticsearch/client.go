package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk/httpx"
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
	client, err := httpx.NewHTTPClient(p.TLS, p.TLSCA, p.TLSInsecure)
	if err != nil {
		return nil, err
	}
	endpoints := httpx.ParseEndpoints(raw, p.TLS)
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
	pingCtx, cancel := httpx.WithTimeout(ctx, 5*time.Second)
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
