package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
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

// RunBridge 在 stdin/stdout 上提供 stdio MCP，并把工具调用转发到本地 HTTP MCP。
// 工具列表在启动时从上游读取一次；上游仍由 GUI 进程托管。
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
	client := mcpgo.NewClient(&mcpgo.Implementation{
		Name: "db-g-mcp-bridge", Version: opts.Version,
	}, nil)
	transport := &mcpgo.StreamableClientTransport{
		Endpoint:             u.String(),
		HTTPClient:           bridgeHTTPClient(token),
		DisableStandaloneSSE: true,
	}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return fmt.Errorf("mcp bridge: connect %s: %w", u.Redacted(), err)
	}
	defer session.Close()

	instructions := ""
	if init := session.InitializeResult(); init != nil {
		instructions = init.Instructions
	}
	server := mcpgo.NewServer(&mcpgo.Implementation{
		Name: "db-g", Version: opts.Version,
	}, &mcpgo.ServerOptions{Instructions: instructions})
	upstream := session
	for tool, err := range upstream.Tools(ctx, nil) {
		if err != nil {
			return fmt.Errorf("mcp bridge: list tools: %w", err)
		}
		if tool == nil || strings.TrimSpace(tool.Name) == "" {
			continue
		}
		if tool.InputSchema == nil {
			tool.InputSchema = map[string]any{"type": "object"}
		}
		name := tool.Name
		server.AddTool(tool, func(ctx context.Context, req *mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
			params := &mcpgo.CallToolParams{Name: name}
			if req != nil && req.Params != nil {
				params.Arguments = req.Params.Arguments
				params.InputResponses = req.Params.InputResponses
				params.RequestState = req.Params.RequestState
			}
			return upstream.CallTool(ctx, params)
		})
	}

	return bridgeRun(ctx, server, in, out)
}

func bridgeRun(ctx context.Context, server *mcpgo.Server, in io.Reader, out io.Writer) error {
	err := server.Run(ctx, &mcpgo.IOTransport{
		Reader: asReadCloser(in), Writer: asWriteCloser(out),
	})
	if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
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

type readCloser struct{ io.Reader }

func (readCloser) Close() error { return nil }

type writeCloser struct{ io.Writer }

func (writeCloser) Close() error { return nil }

func asReadCloser(r io.Reader) io.ReadCloser {
	if rc, ok := r.(io.ReadCloser); ok {
		return rc
	}
	return readCloser{r}
}

func asWriteCloser(w io.Writer) io.WriteCloser {
	if wc, ok := w.(io.WriteCloser); ok {
		return wc
	}
	return writeCloser{w}
}
