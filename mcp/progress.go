package mcp

import (
	"context"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"
)

// notifyToolProgress 只在客户端提供 progress token 时发送进度。
// 进度消息不包含 SQL、连接串或结果内容。
func notifyToolProgress(ctx context.Context, req *mcpgo.CallToolRequest, tool string, progress, total float64, message string) {
	if req == nil || req.Session == nil || req.Params == nil {
		return
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return
	}
	_ = req.Session.NotifyProgress(ctx, &mcpgo.ProgressNotificationParams{
		ProgressToken: token,
		Progress:      progress,
		Total:         total,
		Message:       message,
	})
}
