package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"db-g/app"
)

const (
	bridgeSessionHeader  = "Mcp-Session-Id"
	bridgeProtocolHeader = "MCP-Protocol-Version"
	bridgeMaxLine        = 16 << 20
	bridgeMaxEvent       = 32 << 20
	bridgeDeleteTimeout  = 2 * time.Second
)

// BridgeOptions 配置一个 stdio ↔ Streamable HTTP 的 MCP 转发进程。
type BridgeOptions struct {
	URL     string
	Token   string
	Version string
}

// BridgeURL 返回本地 MCP 服务的默认 endpoint。
func BridgeURL(port int) string {
	if port <= 0 {
		port = app.DefaultMCPPort
	}
	return fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
}

// RunBridge 在 stdin/stdout 上提供完整的 JSON-RPC 转发：stdio 客户端发出的
// 请求、通知和响应原样 POST 到本地 Streamable HTTP MCP；上游的 JSON/SSE
// 响应、通知和服务端主动请求原样写回 stdout。
func RunBridge(ctx context.Context, opts BridgeOptions, in io.Reader, out io.Writer) error {
	u, err := url.Parse(strings.TrimSpace(opts.URL))
	if err != nil || u.Scheme == "" || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("mcp bridge: invalid URL %q", opts.URL)
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return fmt.Errorf("mcp bridge: URL must point to loopback, got %q", u.Hostname())
	}
	token := strings.TrimSpace(opts.Token)
	if token == "" {
		return errors.New("mcp bridge: token is empty")
	}
	if in == nil {
		return errors.New("mcp bridge: stdin is nil")
	}
	if out == nil {
		return errors.New("mcp bridge: stdout is nil")
	}
	runCtx, cancel := context.WithCancel(ctx)
	b := &bridgeProxy{
		ctx:       runCtx,
		cancel:    cancel,
		endpoint:  u.String(),
		client:    bridgeHTTPClient(token),
		out:       out,
		initReady: make(chan struct{}),
		sseDone:   make(chan struct{}),
	}
	defer func() {
		cancel()
		b.wg.Wait()
		b.waitSSE()
		b.deleteSession()
	}()

	reader := bufio.NewReaderSize(in, 64<<10)
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			if len(line) > bridgeMaxLine {
				return fmt.Errorf("mcp bridge: input message exceeds %d bytes", bridgeMaxLine)
			}
			b.dispatch(line)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return b.initError()
			}
			if errors.Is(readErr, context.Canceled) {
				return nil
			}
			return readErr
		}
	}
}

type bridgeProxy struct {
	ctx      context.Context
	cancel   context.CancelFunc
	endpoint string
	client   *http.Client
	out      io.Writer

	writeMu sync.Mutex
	wg      sync.WaitGroup

	stateMu  sync.Mutex
	session  string
	protocol string

	initOnce  sync.Once
	initReady chan struct{}
	initErr   error

	sseOnce  sync.Once
	sseDone  chan struct{}
	sseStart bool
}

type bridgeEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func (b *bridgeProxy) dispatch(raw string) {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return
	}
	var env bridgeEnvelope
	if err := json.Unmarshal([]byte(msg), &env); err != nil {
		log.Printf("mcp bridge: invalid JSON-RPC message: %v", err)
		return
	}
	if env.Method == "initialize" {
		b.captureProtocolFromParams(env.Params)
	}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		b.forward([]byte(msg), env)
	}()
}

func (b *bridgeProxy) forward(raw []byte, env bridgeEnvelope) {
	isInit := env.Method == "initialize" && hasRPCID(env.ID)
	resp, err := b.post(raw)
	if err != nil {
		b.failHTTP(env, err)
		if isInit {
			b.finishInit(err)
		}
		return
	}
	if sid := strings.TrimSpace(resp.Header.Get(bridgeSessionHeader)); sid != "" {
		b.setState(&b.session, sid)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b.handleHTTPError(resp, env)
		if isInit {
			b.finishInit(fmt.Errorf("initialize returned HTTP %d", resp.StatusCode))
		}
		return
	}
	if env.Method == "" || !hasRPCID(env.ID) {
		// notifications and responses to server-initiated requests have no
		// JSON-RPC response of their own.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		return
	}
	contentType := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	switch {
	case strings.HasPrefix(contentType, "application/json"):
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, bridgeMaxEvent))
		_ = resp.Body.Close()
		if rerr != nil {
			if isInit {
				b.finishInit(rerr)
			}
			return
		}
		if err := b.writeLine(body); err != nil {
			return
		}
		if isInit {
			b.finishInitFromResponse(body, env.ID)
		}
	case strings.HasPrefix(contentType, "text/event-stream"):
		found, rerr := b.consumeSSE(resp.Body, env.ID, isInit)
		_ = resp.Body.Close()
		if isInit {
			if rerr != nil {
				b.finishInit(rerr)
			} else if !found {
				err := errors.New("initialize stream ended without a response")
				_ = b.writeRPCError(env.ID, -32603, err.Error())
				b.finishInit(err)
			}
		} else if rerr != nil {
			log.Printf("mcp bridge: response stream failed: %v", rerr)
		}
	default:
		_ = resp.Body.Close()
		if isInit {
			b.finishInit(fmt.Errorf("initialize returned unexpected content type %q", contentType))
		} else {
			log.Printf("mcp bridge: upstream returned unexpected content type %q", contentType)
		}
	}
}

func (b *bridgeProxy) post(raw []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(b.ctx, http.MethodPost, b.endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	b.setHeaders(req)
	return b.client.Do(req)
}

func (b *bridgeProxy) setHeaders(req *http.Request) {
	b.stateMu.Lock()
	session, protocol := b.session, b.protocol
	b.stateMu.Unlock()
	if session != "" {
		req.Header.Set(bridgeSessionHeader, session)
	}
	if protocol != "" {
		req.Header.Set(bridgeProtocolHeader, protocol)
	}
}

func (b *bridgeProxy) captureProtocolFromParams(raw json.RawMessage) {
	var p struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Meta            map[string]any `json:"_meta"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	version := strings.TrimSpace(p.ProtocolVersion)
	if version == "" {
		if v, ok := p.Meta["io.modelcontextprotocol/protocolVersion"].(string); ok {
			version = strings.TrimSpace(v)
		}
	}
	if version != "" {
		b.setState(&b.protocol, version)
	}
}

func (b *bridgeProxy) setState(dst *string, value string) {
	b.stateMu.Lock()
	*dst = value
	b.stateMu.Unlock()
}

func (b *bridgeProxy) finishInit(err error) {
	b.initOnce.Do(func() {
		b.initErr = err
		close(b.initReady)
		if err == nil {
			b.startSSE()
		}
	})
}

func (b *bridgeProxy) initError() error {
	select {
	case <-b.initReady:
		return b.initErr
	default:
		return nil
	}
}

func (b *bridgeProxy) finishInitFromResponse(body []byte, id json.RawMessage) {
	var env bridgeEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		b.finishInit(err)
		return
	}
	if !rpcIDEqual(env.ID, id) {
		b.finishInit(errors.New("initialize response id mismatch"))
		return
	}
	if hasRPCError(env.Error) {
		b.finishInit(fmt.Errorf("initialize failed: %s", strings.TrimSpace(string(env.Error))))
		return
	}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(env.Result) > 0 {
		_ = json.Unmarshal(env.Result, &result)
	}
	if strings.TrimSpace(result.ProtocolVersion) != "" {
		b.setState(&b.protocol, strings.TrimSpace(result.ProtocolVersion))
	}
	b.finishInit(nil)
}

func (b *bridgeProxy) consumeSSE(r io.Reader, stopID json.RawMessage, init bool) (bool, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var data []string
	size := 0
	flush := func() (bool, error) {
		if len(data) == 0 {
			return false, nil
		}
		payload := strings.TrimSpace(strings.Join(data, "\n"))
		data, size = nil, 0
		if payload == "" {
			return false, nil
		}
		if err := b.writeLine([]byte(payload)); err != nil {
			return false, err
		}
		if init {
			var env bridgeEnvelope
			if json.Unmarshal([]byte(payload), &env) == nil && env.Method == "" && rpcIDEqual(env.ID, stopID) {
				b.finishInitFromResponse([]byte(payload), stopID)
				return true, nil
			}
			return false, nil
		}
		if len(stopID) > 0 {
			var env bridgeEnvelope
			if json.Unmarshal([]byte(payload), &env) == nil && env.Method == "" && rpcIDEqual(env.ID, stopID) {
				return true, nil
			}
		}
		return false, nil
	}
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				found, ferr := flush()
				if found || ferr != nil {
					return found, ferr
				}
			} else if strings.HasPrefix(line, "data:") {
				part := strings.TrimPrefix(line, "data:")
				part = strings.TrimPrefix(part, " ")
				size += len(part) + 1
				if size > bridgeMaxEvent {
					return false, fmt.Errorf("mcp bridge: SSE event exceeds %d bytes", bridgeMaxEvent)
				}
				data = append(data, part)
			}
		}
		if err != nil {
			if len(data) > 0 {
				found, ferr := flush()
				if ferr != nil {
					return found, ferr
				}
				if found {
					return true, nil
				}
			}
			if errors.Is(err, io.EOF) {
				return false, nil
			}
			return false, err
		}
	}
}

func (b *bridgeProxy) startSSE() {
	b.sseOnce.Do(func() {
		b.stateMu.Lock()
		b.sseStart = true
		b.stateMu.Unlock()
		go func() {
			defer close(b.sseDone)
			b.runSSE()
		}()
	})
}

func (b *bridgeProxy) runSSE() {
	req, err := http.NewRequestWithContext(b.ctx, http.MethodGet, b.endpoint, nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "text/event-stream")
	b.setHeaders(req)
	resp, err := b.client.Do(req)
	if err != nil {
		if b.ctx.Err() == nil {
			log.Printf("mcp bridge: standalone SSE failed: %v", err)
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusMethodNotAllowed {
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if b.ctx.Err() == nil {
			log.Printf("mcp bridge: standalone SSE returned HTTP %d", resp.StatusCode)
		}
		return
	}
	if !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		return
	}
	if _, err := b.consumeSSE(resp.Body, nil, false); err != nil && b.ctx.Err() == nil {
		log.Printf("mcp bridge: standalone SSE read failed: %v", err)
	}
}

func (b *bridgeProxy) waitSSE() {
	b.stateMu.Lock()
	started := b.sseStart
	b.stateMu.Unlock()
	if started {
		<-b.sseDone
	}
}

func (b *bridgeProxy) deleteSession() {
	b.stateMu.Lock()
	session := b.session
	b.stateMu.Unlock()
	if session == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), bridgeDeleteTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, b.endpoint, nil)
	if err != nil {
		return
	}
	req.Header.Set(bridgeSessionHeader, session)
	_, _ = b.client.Do(req)
}

func (b *bridgeProxy) handleHTTPError(resp *http.Response, env bridgeEnvelope) {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if hasRPCID(env.ID) {
		if len(body) > 0 && json.Valid(body) {
			_ = b.writeLine(body)
			return
		}
		err := fmt.Errorf("MCP upstream HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		_ = b.writeRPCError(env.ID, -32603, err.Error())
		return
	}
	if env.Method != "" {
		log.Printf("mcp bridge: notification failed with HTTP %d", resp.StatusCode)
	}
}

func (b *bridgeProxy) failHTTP(env bridgeEnvelope, err error) {
	if hasRPCID(env.ID) {
		_ = b.writeRPCError(env.ID, -32603, err.Error())
		return
	}
	log.Printf("mcp bridge: upstream request failed: %v", err)
}

func (b *bridgeProxy) writeRPCError(id json.RawMessage, code int, message string) error {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
	if err != nil {
		return err
	}
	return b.writeLine(payload)
}

func (b *bridgeProxy) writeLine(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil
	}
	if json.Valid(data) {
		var compact bytes.Buffer
		if json.Compact(&compact, data) == nil {
			data = compact.Bytes()
		}
	}
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if _, err := b.out.Write(append(data, '\n')); err != nil {
		b.cancel()
		return err
	}
	return nil
}

func hasRPCID(id json.RawMessage) bool {
	id = bytes.TrimSpace(id)
	return len(id) > 0 && string(id) != "null"
}

func hasRPCError(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && string(raw) != "null"
}

func rpcIDEqual(a, b json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b))
}

func bridgeHTTPClient(token string) *http.Client {
	var base http.RoundTripper = http.DefaultTransport
	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		// 令牌只发给本机服务，绝不经过环境变量里的 HTTP 代理。
		cloned := transport.Clone()
		cloned.Proxy = nil
		base = cloned
	}
	return &http.Client{Transport: &bearerRoundTripper{base: base, token: token}}
}

type bearerRoundTripper struct {
	base  http.RoundTripper
	token string
}

func (t *bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}
