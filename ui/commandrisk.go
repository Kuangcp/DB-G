package ui

import (
	"context"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// commandRisks 用会话提供的命令策略检查本次要执行的命令。
func (a *root) commandRisks(ranges []app.SQLStatement, text string) []app.SQLRisk {
	sess := a.activeSession()
	checker, ok := sess.(engine.CommandChecker)
	if !ok {
		return nil
	}
	var risks []app.SQLRisk
	for _, st := range ranges {
		risk := checker.CheckCommand(context.Background(), textSlice(text, st.Start, st.End))
		if risk == nil {
			continue
		}
		risks = append(risks, app.SQLRisk{
			Level: 2, Rule: risk.Rule, Message: commandRiskMessage(risk),
		})
	}
	return risks
}

func commandRiskMessage(risk *engine.CommandRisk) string {
	switch risk.Rule {
	case "flush":
		return locales.CmdRiskFlush()
	case "keys":
		return locales.CmdRiskKeys()
	case "shutdown":
		return locales.CmdRiskShutdown()
	case "debug":
		return locales.CmdRiskDebug()
	case "config-write":
		return locales.CmdRiskConfig()
	case "acl-write":
		return locales.CmdRiskACL()
	case "script-flush":
		return locales.CmdRiskScript()
	case "eval":
		return locales.CmdRiskEval()
	case "cluster-admin":
		return locales.CmdRiskCluster()
	}
	return risk.Rule
}
