// Package mcp hosts db-g's read-only MCP server.
//
// It runs inside the GUI process only: there is no headless/background mode.
// The HTTP listener is bound to 127.0.0.1 and every request must carry the
// configured bearer token. Sessions are opened with engine.Profile.ReadOnly.
package mcp

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
)

const (
	shutdownTimeout = 5 * time.Second
	requestTimeout  = 5 * time.Second
)

// Status 是设置页展示的运行状态。
type Status struct {
	Running bool
	URL     string
	Err     string
}

// Manager 持有 MCP server、监听器与只读会话池。
type Manager struct {
	mu      sync.Mutex
	cfg     Config
	store   *app.ConnStore
	history *app.History
	version string

	server  *mcpgo.Server
	httpSrv *http.Server
	ln      net.Listener
	pool    *sessionPool
	meta    *metadataCache
	addr    string
	running bool
	lastErr string
}

// NewManager 创建一个尚未启动的 MCP server。
func NewManager(store *app.ConnStore, history *app.History, version string) *Manager {
	return &Manager{store: store, history: history, version: version, meta: newMetadataCache()}
}

// Apply 应用配置。只改允许列表时不重启监听器；端口/令牌变化会重启。
func (m *Manager) Apply(cfg Config) error {
	cfg = NormalizeConfig(cfg)
	m.mu.Lock()
	old := m.cfg
	running := m.running
	m.cfg = cfg
	m.mu.Unlock()

	if !cfg.Enabled {
		m.Stop()
		return nil
	}
	if cfg.Token == "" {
		err := errors.New("mcp: token is empty")
		m.Stop()
		m.setError(err)
		return err
	}
	if running && old.Port == cfg.Port && old.Token == cfg.Token {
		if strings.Join(old.Allow, "\x00") != strings.Join(cfg.Allow, "\x00") {
			m.meta.clear()
		}
		return nil
	}
	m.Stop()
	return m.Start()
}

// Start 打开 loopback listener 并注册工具。重复调用是幂等的。
func (m *Manager) Start() error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}
	cfg := m.cfg
	if !cfg.Enabled {
		m.mu.Unlock()
		return nil
	}
	if cfg.Token == "" {
		m.mu.Unlock()
		return errors.New("mcp: token is empty")
	}
	server := mcpgo.NewServer(&mcpgo.Implementation{
		Name: "db-g", Version: m.version,
	}, &mcpgo.ServerOptions{
		Instructions:      "Read-only datasource access. Use list_connections, schema tools, run_query/explain_query, and fetch_more for nextCursor pages. Metadata is also available as db-g:// resources and the server offers investigation prompts.",
		CompletionHandler: m.complete,
	})
	pool := newSessionPool()
	m.server = server
	m.pool = pool
	m.mu.Unlock()

	m.registerTools(server)
	m.registerResources(server)
	m.registerPrompts(server)

	addr := fmt.Sprintf("127.0.0.1:%d", cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		pool.Close()
		m.setError(fmt.Errorf("mcp: listen %s: %w", addr, err))
		return err
	}
	url := fmt.Sprintf("http://%s/mcp", ln.Addr().String())

	handler := m.handler()
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: requestTimeout,
	}

	m.mu.Lock()
	m.ln = ln
	m.httpSrv = srv
	m.addr = url
	m.running = true
	m.lastErr = ""
	m.mu.Unlock()

	go func() {
		err := srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.setError(fmt.Errorf("mcp: serve: %w", err))
		}
	}()
	app.LogInfo("mcp", "server started", "url", url, "allow", len(cfg.Allow))
	return nil
}

// Stop 关闭 listener 与会话池；之后 GUI 关闭时 MCP 不可用。
func (m *Manager) Stop() {
	m.meta.clear()
	m.mu.Lock()
	srv := m.httpSrv
	pool := m.pool
	m.httpSrv, m.ln, m.pool = nil, nil, nil
	m.running = false
	m.addr = ""
	m.lastErr = ""
	m.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		_ = srv.Shutdown(ctx)
		cancel()
		_ = srv.Close()
	}
	if pool != nil {
		pool.Close()
	}
}

// Forget 关闭某个连接上的 MCP 会话；连接被修改或删除时调用。
func (m *Manager) Forget(connID string) {
	m.meta.forget(connID)
	m.mu.Lock()
	pool := m.pool
	m.mu.Unlock()
	if pool != nil {
		pool.forget(connID)
	}
}

// Close 停止并释放资源；可重复调用。
func (m *Manager) Close() {
	m.Stop()
}

// Status 返回设置页需要的状态。
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{Running: m.running, URL: m.addr, Err: m.lastErr}
}

func (m *Manager) setError(err error) {
	m.mu.Lock()
	m.lastErr = err.Error()
	m.running = false
	m.mu.Unlock()
	app.LogWarn("mcp", "server error", "err", err.Error())
}

func (m *Manager) handler() http.Handler {
	stream := mcpgo.NewStreamableHTTPHandler(
		func(*http.Request) *mcpgo.Server { return m.server },
		&mcpgo.StreamableHTTPOptions{SessionTimeout: 30 * time.Minute},
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if !m.originOK(r) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		if !m.authorized(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		stream.ServeHTTP(w, r)
	})
}

func (m *Manager) authorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	got = strings.TrimSpace(got)
	m.mu.Lock()
	want := m.cfg.Token
	m.mu.Unlock()
	if want == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (m *Manager) originOK(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true // CLI/desktop MCP clients normally omit Origin.
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return false
	}
	m.mu.Lock()
	port := m.cfg.Port
	m.mu.Unlock()
	if port != 0 && u.Port() != fmt.Sprint(port) {
		return false
	}
	return true
}

func (m *Manager) config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *Manager) clientName(req *mcpgo.CallToolRequest) string {
	if req == nil {
		return ""
	}
	return m.clientNameForSession(req.Session)
}

func (m *Manager) clientNameForSession(sess *mcpgo.ServerSession) string {
	if sess == nil {
		return ""
	}
	params := sess.InitializeParams()
	if params == nil || params.ClientInfo == nil {
		return ""
	}
	name := params.ClientInfo.Name
	if params.ClientInfo.Version != "" {
		name += "/" + params.ClientInfo.Version
	}
	return name
}
