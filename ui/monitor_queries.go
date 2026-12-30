package ui

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func (a *root) monitorVisibleQueries(t *monitorTab) []engine.QueryStat {
	return t.visibleQueries()
}

// visibleQueries 从 Store 取快照行，再按过滤信号筛选/排序。
func (t *monitorTab) visibleQueries() []engine.QueryStat {
	all := t.procRows.Items().Get()
	filter := strings.ToLower(strings.TrimSpace(t.processSig.Get()))
	running := t.runningSig.Get()
	out := make([]engine.QueryStat, 0, len(all))
	for _, q := range all {
		if running && !q.Running {
			continue
		}
		if filter != "" {
			text := strings.ToLower(strings.Join([]string{
				q.PID, q.User, q.Database, q.State, q.Wait, q.Command, q.Client, q.SQL,
			}, " "))
			if !strings.Contains(text, filter) {
				continue
			}
		}
		out = append(out, q)
	}
	monitorSortQueries(out, nil)
	return out
}
func monitorIntervalLabel(d time.Duration) string {
	if d <= 0 {
		return locales.MonitorIntervalOff()
	}
	return locales.MonitorIntervalSeconds(int(d / time.Second))
}

func monitorSortQueries(rows []engine.QueryStat, order *ui.SortOrder) {
	if order == nil || len(rows) < 2 {
		return
	}
	compare := func(a, b engine.QueryStat) int {
		switch order.Column {
		case locales.MonitorPID():
			ai, aerr := strconv.Atoi(a.PID)
			bi, berr := strconv.Atoi(b.PID)
			if aerr == nil && berr == nil {
				switch {
				case ai < bi:
					return -1
				case ai > bi:
					return 1
				}
				return 0
			}
			return strings.Compare(a.PID, b.PID)
		case locales.MonitorUser():
			return strings.Compare(a.User, b.User)
		case locales.MonitorDatabase():
			return strings.Compare(a.Database, b.Database)
		case locales.MonitorState():
			return strings.Compare(a.State, b.State)
		case locales.MonitorWait():
			return strings.Compare(a.Wait, b.Wait)
		case locales.MonitorCommand():
			return strings.Compare(a.Command, b.Command)
		case locales.MonitorElapsed():
			switch {
			case a.Elapsed < b.Elapsed:
				return -1
			case a.Elapsed > b.Elapsed:
				return 1
			}
			return 0
		case locales.MonitorClient():
			return strings.Compare(a.Client, b.Client)
		}
		return 0
	}
	sort.SliceStable(rows, func(i, j int) bool {
		cmp := compare(rows[i], rows[j])
		if order.Descending {
			return cmp > 0
		}
		return cmp < 0
	})
}

func (a *root) requestMonitorKill(t *monitorTab, q engine.QueryStat) {
	if t == nil || q.ID == "" || !q.Killable {
		return
	}
	t.killTarget = q
	a.setDialogFlag(&t.killOpen, true)
}

func (a *root) confirmMonitorKill(t *monitorTab) {
	if t == nil || t.killing {
		return
	}
	a.setDialogFlag(&t.killOpen, false)
	killer, ok := t.session.(engine.QueryKiller)
	if !ok {
		a.toastError(locales.MonitorUnsupported())
		return
	}
	target := t.killTarget
	t.killing = true
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = killer.KillQuery(ctx, target.ID)
	}, func() {
		if a.monitorByID(monitorTabID(t.connID)) != t {
			return
		}
		t.killing = false
		if err != nil {
			if ue, ok := engine.AsUserError(err); ok && ue.Code == engine.ErrQueryGone {
				a.toastInfo(locales.MonitorAlreadyFinished())
			} else {
				a.toastError(app.ErrorText(err))
			}
		} else {
			a.toastInfo(locales.MonitorKillSent())
		}
		a.startMonitorRefresh(t)
	})
}

func (a *root) monitorKillModal(t *monitorTab) {

	target := t.killTarget
	ui.Dialog(a.dialogFlag(&t.killOpen), func(panel ui.Element) {
		ui.Text(locales.MonitorKillConfirmTitle()).Style(style.FontWeight(style.Bold))
		ui.Text(locales.MonitorKillConfirmBody()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		ui.Textf("%s: %s   %s@%s", locales.MonitorPID(), target.PID, target.User, target.Database).
			Style(style.FontSize(12), style.SingleLine(true))
		sqlText := target.SQL
		if sqlText == "" {
			sqlText = "—"
		}
		ui.Text(sqlText).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(sqlText)
		ui.Spacer()
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.setDialogFlag(&t.killOpen, false)
			})
			ui.PrimaryButton(locales.MonitorKill()).OnClick(func() {
				a.confirmMonitorKill(t)
			})
		})
	})
}

func (a *root) monitorSQLModal(t *monitorTab) {
	c := ui.Current()
	ui.Dialog(a.dialogFlag(&t.sqlOpen), func(panel ui.Element) {
		ui.Text(locales.MonitorSQLTitle() + " — " + t.sqlTitle).Style(style.FontWeight(style.Bold))
		ui.ScrollView().Style(style.Height(260)).Children(func() {
			ui.Text(t.sqlText).Style(style.Font("monospace"), style.FontSize(12))
		})
		ui.Spacer()
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button(locales.MonitorCopySQL()).OnClick(func() {
				c.WriteClipboard(t.sqlText)
				a.toastInfo(locales.ViewerCopied())
			})
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				a.setDialogFlag(&t.sqlOpen, false)
			})
		})
	})
}
