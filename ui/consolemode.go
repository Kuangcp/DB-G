package ui

import "db-g/engine"

// consoleSyntax 返回当前控制台的语法。控制台绑定数据源，方言由数据源元数据
// 决定，而不是按 kind 散落 switch。
func (a *root) consoleSyntax() engine.ConsoleSyntax {
	return a.consoleSyntaxForConn(a.activeConnID())
}

func (a *root) consoleSyntaxForConn(connID string) engine.ConsoleSyntax {
	kind := a.connKindOf(connID)
	if kind == "" {
		return engine.SyntaxSQL
	}
	return kindMeta(kind).Console
}

// commandConsole 报告当前控制台是否是一行一条命令的方言。
func (a *root) commandConsole() bool {
	return a.consoleSyntax() == engine.SyntaxCommands
}
