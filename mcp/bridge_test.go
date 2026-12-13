package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestBridgeProxiesTools(t *testing.T) {
	upstream := mcpgo.NewServer(&mcpgo.Implementation{Name: "upstream"}, &mcpgo.ServerOptions{
		Instructions: "upstream instructions",
	})
	upstream.AddTool(&mcpgo.Tool{
		Name: "echo", Description: "Echo a value.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string"},
			},
		},
	}, func(_ context.Context, req *mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		data, _ := json.Marshal(req.Params.Arguments)
		return &mcpgo.CallToolResult{
			Content:           []mcpgo.Content{&mcpgo.TextContent{Text: string(data)}},
			StructuredContent: map[string]any{"echo": true},
		}, nil
	})
	handler := mcpgo.NewStreamableHTTPHandler(func(*http.Request) *mcpgo.Server { return upstream }, nil)
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer httpSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bridgeIn, clientToBridge := io.Pipe()
	bridgeToClient, bridgeOut := io.Pipe()
	errCh := make(chan error, 1)
	go func() {
		errCh <- RunBridge(ctx, BridgeOptions{
			URL: httpSrv.URL + "/mcp", Token: "test-token", Version: "test",
		}, bridgeIn, bridgeOut)
	}()

	client := mcpgo.NewClient(&mcpgo.Implementation{Name: "test-client"}, nil)
	session, err := client.Connect(ctx, &mcpgo.IOTransport{Reader: bridgeToClient, Writer: clientToBridge}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if info := session.InitializeResult(); info == nil || info.Instructions != "upstream instructions" {
		t.Fatalf("initialize: %+v", info)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "echo" {
		t.Fatalf("tools: %+v", tools.Tools)
	}
	result, err := session.CallTool(ctx, &mcpgo.CallToolParams{
		Name: "echo", Arguments: map[string]any{"text": "hi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("content: %+v", result.Content)
	}
	text, ok := result.Content[0].(*mcpgo.TextContent)
	if !ok || !strings.Contains(text.Text, "hi") {
		t.Fatalf("content: %#v", result.Content[0])
	}
	if result.StructuredContent == nil {
		t.Fatal("structured content was not proxied")
	}
	_ = session.Close()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("bridge: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("bridge did not stop after client close")
	}
}

func TestBridgeRejectsMissingConfiguration(t *testing.T) {
	if err := RunBridge(context.Background(), BridgeOptions{URL: "http://127.0.0.1:1/mcp"}, nil, nil); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("err = %v", err)
	}
	if err := RunBridge(context.Background(), BridgeOptions{URL: "not-a-url", Token: "x"}, nil, nil); err == nil || !strings.Contains(err.Error(), "URL") {
		t.Fatalf("err = %v", err)
	}
}

func TestClientConfigStdio(t *testing.T) {
	raw, err := ClientConfigStdio("db-g", "/tmp/db-g-config")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"command": "db-g"`) ||
		!strings.Contains(raw, `"mcp-bridge"`) ||
		!strings.Contains(raw, `"--config-path"`) {
		t.Fatalf("config: %s", raw)
	}
}
