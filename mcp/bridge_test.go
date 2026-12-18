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
	clientInfo := make(chan string, 1)
	upstream := mcpgo.NewServer(&mcpgo.Implementation{Name: "upstream"}, &mcpgo.ServerOptions{
		Instructions: "upstream instructions",
		InitializedHandler: func(_ context.Context, req *mcpgo.InitializedRequest) {
			if req != nil && req.ClientInfo() != nil {
				clientInfo <- req.ClientInfo().Name
			}
		},
	})
	upstream.AddResource(&mcpgo.Resource{
		URI: "memo://hello", Name: "hello", MIMEType: "text/plain",
	}, func(context.Context, *mcpgo.ReadResourceRequest) (*mcpgo.ReadResourceResult, error) {
		return &mcpgo.ReadResourceResult{Contents: []*mcpgo.ResourceContents{{
			URI: "memo://hello", MIMEType: "text/plain", Text: "resource body",
		}}}, nil
	})
	upstream.AddPrompt(&mcpgo.Prompt{Name: "greet", Description: "Greeting prompt."}, func(context.Context, *mcpgo.GetPromptRequest) (*mcpgo.GetPromptResult, error) {
		return &mcpgo.GetPromptResult{Messages: []*mcpgo.PromptMessage{{
			Role: mcpgo.Role("user"), Content: &mcpgo.TextContent{Text: "hello prompt"},
		}}}, nil
	})
	upstream.AddTool(&mcpgo.Tool{
		Name: "ping", Description: "Send a server-initiated ping request.",
		InputSchema: map[string]any{"type": "object"},
	}, func(ctx context.Context, req *mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		if err := req.Session.Ping(ctx, &mcpgo.PingParams{}); err != nil {
			return nil, err
		}
		return &mcpgo.CallToolResult{Content: []mcpgo.Content{&mcpgo.TextContent{Text: "pong"}}}, nil
	})
	upstream.AddTool(&mcpgo.Tool{
		Name: "progress", Description: "Emit progress.",
		InputSchema: map[string]any{"type": "object"},
	}, func(ctx context.Context, req *mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		if token := req.Params.GetProgressToken(); token != nil {
			if err := req.Session.NotifyProgress(ctx, &mcpgo.ProgressNotificationParams{
				ProgressToken: token, Progress: 1, Total: 2, Message: "halfway",
			}); err != nil {
				return nil, err
			}
		}
		return &mcpgo.CallToolResult{Content: []mcpgo.Content{&mcpgo.TextContent{Text: "done"}}}, nil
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

	progress := make(chan string, 1)
	client := mcpgo.NewClient(&mcpgo.Implementation{Name: "test-client"}, &mcpgo.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcpgo.ProgressNotificationClientRequest) {
			if req != nil && req.Params != nil {
				progress <- req.Params.Message
			}
		},
	})
	session, err := client.Connect(ctx, &mcpgo.IOTransport{Reader: bridgeToClient, Writer: clientToBridge}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if info := session.InitializeResult(); info == nil || info.Instructions != "upstream instructions" {
		t.Fatalf("initialize: %+v", info)
	}
	select {
	case name := <-clientInfo:
		if name != "test-client" {
			t.Fatalf("upstream clientInfo = %q", name)
		}
	case <-time.After(time.Second):
		t.Fatal("upstream did not receive initialized notification")
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 3 {
		t.Fatalf("tools: %+v", tools.Tools)
	}
	foundEcho := false
	for _, tool := range tools.Tools {
		if tool.Name == "echo" {
			foundEcho = true
		}
	}
	if !foundEcho {
		t.Fatalf("echo tool missing: %+v", tools.Tools)
	}
	resources, err := session.ListResources(ctx, nil)
	if err != nil || len(resources.Resources) != 1 || resources.Resources[0].URI != "memo://hello" {
		t.Fatalf("resources: %+v err=%v", resources, err)
	}
	resource, err := session.ReadResource(ctx, &mcpgo.ReadResourceParams{URI: "memo://hello"})
	if err != nil || len(resource.Contents) != 1 || resource.Contents[0].Text != "resource body" {
		t.Fatalf("resource: %+v err=%v", resource, err)
	}
	prompts, err := session.ListPrompts(ctx, nil)
	if err != nil || len(prompts.Prompts) != 1 || prompts.Prompts[0].Name != "greet" {
		t.Fatalf("prompts: %+v err=%v", prompts, err)
	}
	prompt, err := session.GetPrompt(ctx, &mcpgo.GetPromptParams{Name: "greet"})
	if err != nil || len(prompt.Messages) != 1 {
		t.Fatalf("prompt: %+v err=%v", prompt, err)
	}
	ping, err := session.CallTool(ctx, &mcpgo.CallToolParams{Name: "ping", Arguments: map[string]any{}})
	if err != nil || len(ping.Content) != 1 || ping.Content[0].(*mcpgo.TextContent).Text != "pong" {
		t.Fatalf("server request result: %+v err=%v", ping, err)
	}
	progressArgs := &mcpgo.CallToolParams{Name: "progress", Arguments: map[string]any{}}
	progressArgs.SetProgressToken("progress-1")
	if _, err := session.CallTool(ctx, progressArgs); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-progress:
		if got != "halfway" {
			t.Fatalf("progress message = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("progress notification was not proxied")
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
