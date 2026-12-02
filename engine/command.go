package engine

import "context"

// CommandSpec 是命令式数据源的一条命令说明，供控制台补全/帮助使用。
// 命令名与摘要不翻译（与 SQL 关键字、数据库服务端错误一致）。
type CommandSpec struct {
	Name        string
	Args        string // 语法提示，如 "key [key ...]"
	Summary     string // 官方英文摘要
	Subcommands []CommandSpec
}

// CommandLister 是可选能力接口：命令式控制台提供命令目录。
type CommandLister interface {
	Commands(ctx context.Context) []CommandSpec
}

// CommandRisk 是高危命令检查结果；Rule 由 UI 映射成本地化文案。
type CommandRisk struct {
	Rule string
	Arg  string // 触发风险的对象，如命令名
}

// CommandChecker 是可选能力接口：对一行命令做确定性的高危检查。
// 解析失败返回 nil，由执行路径报告语法错误。
type CommandChecker interface {
	CheckCommand(ctx context.Context, command string) *CommandRisk
}

// CommandRunner 是命令式数据源的可选执行原语：argv 已拆分，驱动负责协议编码。
type CommandRunner interface {
	RunCommand(ctx context.Context, argv []string) (*QueryResult, error)
}
