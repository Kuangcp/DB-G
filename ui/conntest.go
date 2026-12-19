package ui

import (
	"context"
	"errors"
	"time"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// errPort 是端口填错的哨兵错误：调用方据此给中文提示。
func errPort() error { return errors.New(locales.PortMustBeNumber()) }

// errQueryTimeout 是查询超时填错的哨兵错误。
func errQueryTimeout() error { return errors.New(locales.ConnTimeoutInteger()) }

// connTestTimeout 是一次「测试连接」的上限。
const connTestTimeout = 5 * time.Second

// resetConnTest 清掉弹窗里那一行反馈（换类型、重新打开弹窗时）；递增轮次让在途结果作废。
func (a *root) resetConnTest() {
	a.connForm.TestSeq++
	a.connForm.TestMsg, a.connForm.TestErr, a.connForm.TestBusy = "", false, false
}

// cancelConnTest 取消正在进行的「测试连接」：递增轮次，在途 goroutine 的结果会被丢弃。
func (a *root) cancelConnTest() {
	defer a.bumpConnForm()
	if !a.connForm.TestBusy {
		return
	}
	a.connForm.TestSeq++
	a.connForm.TestBusy = false
	a.connForm.TestMsg, a.connForm.TestErr = locales.ConnTestCanceled(), false
}

// connTestProbe 返回「测试连接」最后那条探针语句。命令式数据源（Redis）
// 用通用的 PING；Cluster 模式不允许 SELECT，且 SELECT 会切库。
// 文档式控制台（JSON DSL 等）与无控制台的数据源没有通用探针，返回空串，
// 由 Open（插件握手/鉴权/连通性检查）完成验证。
func connTestProbe(kind string) string {
	switch kindMeta(kind).Console {
	case engine.SyntaxCommands:
		return "PING"
	case engine.SyntaxDocument, engine.SyntaxRequests, engine.SyntaxNone:
		return ""
	}
	if engine.Family(kind) == "oracle" {
		return "SELECT 1 FROM dual"
	}
	return "SELECT 1"
}

// testConnForm 用表单当前内容试连一次：先按类型建会话，Open（内含 ping）再跑
// 一条探针语句（SQL 为 SELECT 1，Redis 等命令式数据源为 PING），确认账号真能用。
// 有窗口时在后台跑，结果回投到 UI 线程。
func (a *root) testConnForm() {
	defer a.bumpConnForm()
	if a.connForm.TestBusy {
		return
	}
	p, err := a.connFormProfile()
	if err != nil {
		a.connForm.TestMsg, a.connForm.TestErr = err.Error(), true
		return
	}
	a.connForm.TestMsg, a.connForm.TestErr, a.connForm.TestBusy = locales.ConnTestRunning(), false, true
	a.connForm.TestSeq++
	seq := a.connForm.TestSeq
	probe := func() (string, bool) {
		start := time.Now()
		sess, err := engine.Open(engineProfile(p))
		if err != nil {
			return locales.ConnTestFailed(app.ErrorText(err)), true
		}
		defer sess.Close()
		ctx, cancel := context.WithTimeout(context.Background(), connTestTimeout)
		defer cancel()
		if err := sess.Open(ctx); err != nil {
			return locales.ConnTestFailed(app.ErrorText(err)), true
		}
		if probe := connTestProbe(p.Kind); probe != "" {
			if _, err := sess.RunStatement(ctx, probe); err != nil {
				return locales.ConnTestFailed(app.ErrorText(err)), true
			}
		}
		return locales.ConnTestOK(int(time.Since(start).Milliseconds())), false
	}
	done := func(msg string, failed bool) {
		if a.connForm.TestSeq != seq {
			return // 已取消或被新一轮取代
		}
		a.connForm.TestBusy = false
		a.connForm.TestMsg, a.connForm.TestErr = msg, failed
		a.bumpConnForm()
		app.LogInfo("conn", "test", "kind", p.Kind, "name", p.Name, "ok", !failed, "msg", msg)
	}
	var (
		msg    string
		failed bool
	)
	a.runBackgroundLight(func() {
		msg, failed = probe()
	}, func() {
		done(msg, failed)
	})
}
