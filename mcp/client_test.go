package mcp

import (
	"context"
	"testing"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
)

func TestClientSetExposesOnlyReadOnlyTools(t *testing.T) {
	connect := func(ctx context.Context, _ app.MCPClientServer) (*mcpgo.ClientSession, error) {
		server := mcpgo.NewServer(&mcpgo.Implementation{Name: "test", Version: "1"}, nil)
		server.AddTool(&mcpgo.Tool{
			Name: "read", Description: "read a thing", InputSchema: map[string]any{"type": "object"},
			Annotations: &mcpgo.ToolAnnotations{ReadOnlyHint: true},
		}, func(context.Context, *mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
			return &mcpgo.CallToolResult{Content: []mcpgo.Content{&mcpgo.TextContent{Text: "read-ok"}}}, nil
		})
		server.AddTool(&mcpgo.Tool{
			Name: "write", Description: "write a thing", InputSchema: map[string]any{"type": "object"},
		}, func(context.Context, *mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
			return &mcpgo.CallToolResult{Content: []mcpgo.Content{&mcpgo.TextContent{Text: "write-ok"}}}, nil
		})
		ct, st := mcpgo.NewInMemoryTransports()
		go func() { _ = server.Run(ctx, st) }()
		client := mcpgo.NewClient(&mcpgo.Implementation{Name: "db-g-test", Version: "1"}, nil)
		return client.Connect(ctx, ct, nil)
	}

	set := newClientSet(context.Background(), []app.MCPClientServer{{
		Name: "fs", Command: "test", AllowTools: []string{"read"},
	}}, connect)
	if set == nil {
		t.Fatal("client set is nil")
	}
	defer set.Close()
	specs := set.Specs()
	if len(specs) != 1 || specs[0].Name != "mcp_fs_read" {
		t.Fatalf("specs: %+v", specs)
	}
	if set.Handles("mcp_fs_write") {
		t.Fatal("write tool must not be exposed")
	}
	got, err := set.Execute(context.Background(), app.ToolCall{Name: "mcp_fs_read", Arguments: `{}`})
	if err != nil || got != "read-ok" {
		t.Fatalf("execute = %q err=%v", got, err)
	}
}
