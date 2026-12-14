package app

import (
	"context"
	"time"

	"db-g/ai"
)

// ToolAudit 是一次未真正执行或需要统一审计的工具调用。
// 已执行的查询由 ReadOnlyToolbox 自己写 history，元数据由 AgentToolbox 写。
type ToolAudit struct {
	Call     ai.ToolCall
	Err      error
	Duration time.Duration
	Reason   string
}

// ToolAuditor 由工具执行器实现；Agent 在参数校验失败或用户拒绝时回调。
type ToolAuditor interface {
	AuditTool(ctx context.Context, audit ToolAudit)
}
