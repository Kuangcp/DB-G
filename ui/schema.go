package ui

import (
	"context"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// schemaLabel 是下拉里给人看的目标名：MySQL/CK 是库名，PG 把库和 schema 都写出来。
func schemaLabel(kind, database, schema string) string {
	if schema == "" {
		return locales.SchemaDefault()
	}
	if engine.Family(kind) == "postgres" && database != "" {
		return database + "." + schema
	}
	return schema
}

// defaultSchemaFor 选默认 schema：连接里填的库优先，PG 族优先 public，否则第一项。
func defaultSchemaFor(p app.ConnProfile, schemas []string) string {
	if len(schemas) == 0 {
		return ""
	}
	if engine.Family(p.Kind) != "postgres" && p.Database != "" {
		for _, s := range schemas {
			if s == p.Database {
				return s
			}
		}
	}
	if engine.Family(p.Kind) == "postgres" {
		for _, s := range schemas {
			if s == "public" {
				return s
			}
		}
	}
	if p.Kind == "duckdb" {
		for _, s := range schemas {
			if s == "main" {
				return s
			}
		}
	}
	return schemas[0]
}

// ensureSchemas 惰性加载 schema/库列表；顶部下拉与对象树共用这份缓存。
func (a *root) ensureSchemas(p app.ConnProfile) {
	if len(a.tree.Schemas[p.ID]) > 0 || a.tree.SchemaLoading[p.ID] {
		return
	}
	sess := a.sessionFor(p.ID)
	if sess == nil {
		return
	}
	lister, ok := sess.(engine.SchemaLister)
	if !ok {
		return
	}
	if a.tree.SchemaLoading == nil {
		a.tree.SchemaLoading = map[string]bool{}
	}
	a.tree.SchemaLoading[p.ID] = true
	gen := a.tree.Gen
	if a.requestTreeAsync(&treeAsyncReq{Kind: "schemas", ConnID: p.ID, ConnKind: p.Kind, Session: sess, Gen: gen}) {
		return
	}
	load := func() ([]string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), schemaQueryTimeout)
		defer cancel()
		return lister.Schemas(ctx)
	}
	done := func(schemas []string, err error) {
		delete(a.tree.SchemaLoading, p.ID)
		if gen != a.tree.Gen {
			return
		}
		if err != nil {
			a.setTreeErr(p.ID, app.ErrorText(err))
			return
		}
		if len(schemas) == 0 {
			return
		}
		if a.tree.Schemas == nil {
			a.tree.Schemas = map[string][]string{}
		}
		a.tree.Schemas[p.ID] = schemas
		if a.tree.ConnSchema[p.ID] == "" {
			a.setActiveSchema(p, defaultSchemaFor(p, schemas))
		}
		a.ensureOpenSchemas(p)
		a.saveMetaCache(p)
		a.ensureSearchObjects()
	}
	var (
		schemas []string
		err     error
	)
	a.runBackground(func() {
		schemas, err = load()
	}, func() {
		done(schemas, err)
	})
}

// setActiveSchema 切换当前 schema/库：更新下拉状态、失效补全缓存、展开树里的 schema 节点，
// 并把切换应用到会话（UseSchema）。有窗口时后台执行，headless 同步便于测试。
func (a *root) setActiveSchema(p app.ConnProfile, schema string) {
	if schema == "" {
		return
	}
	if a.tree.ConnSchema == nil {
		a.tree.ConnSchema = map[string]string{}
	}
	prev := a.tree.ConnSchema[p.ID]
	a.tree.ConnSchema[p.ID] = schema
	if a.session.Catalog != nil {
		a.session.Catalog.invalidate(p.ID)
	}
	// 展开对象树里对应的 schema 节点，用户能立刻看到该库下的对象。
	a.tree.setOpen(schemaNodeKey(p.ID, schema), true)
	if a.tree.Err != nil {
		delete(a.tree.Err, p.ID)
	}
	a.ensureSchemaTree(p, schema)
	sess := a.sessionFor(p.ID)
	sw, ok := sess.(engine.SchemaSwitcher)
	if !ok {
		return
	}
	run := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
		defer cancel()
		return sw.UseSchema(ctx, schema)
	}
	done := func(err error) {
		if err != nil {
			if a.tree.ConnSchema[p.ID] == schema {
				a.tree.ConnSchema[p.ID] = prev
			}
			a.consoleErr = locales.SchemaSwitchFailed(app.ErrorText(err))
			app.LogWarn("conn", "schema switch failed", "conn", p.ID, "schema", schema, "err", err.Error())
			return
		}
		if a.session.Catalog != nil {
			a.session.Catalog.invalidate(p.ID)
		}
		app.LogInfo("conn", "schema switched", "conn", p.ID, "schema", schema)
	}
	var err error
	a.runBackground(func() {
		err = run()
	}, func() {
		done(err)
	})
}

// schemaPicker 是顶栏数据源名旁边的 schema/库下拉：只在会话支持多 schema 且能切换时显示。
func (a *root) schemaPicker() {
	c := ui.Current()
	id := a.activeConnID()
	if id == "" || a.store == nil {
		return
	}
	sess := a.sessionFor(id)
	if sess == nil {
		return
	}
	if _, ok := sess.(engine.SchemaLister); !ok {
		return
	}
	if _, ok := sess.(engine.SchemaSwitcher); !ok {
		return
	}
	p, ok := a.store.Get(id)
	if !ok {
		return
	}
	schemas := a.tree.Schemas[id]
	if len(schemas) == 0 {
		// schema 列表在连接成功/侧栏展开时装载；视图只显示加载态。
		if a.tree.SchemaLoading[id] {
			ui.Text(locales.TreeLoadingSchemas()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		}
		return
	}
	t := themeOf(c)
	cur := a.tree.ConnSchema[id]
	shown := cur
	if shown == "" {
		shown = defaultSchemaFor(p, schemas)
	}
	sel := ui.NewSignal(shown)
	parts := ui.SelectBase(sel)
	// 选择变化直接切换：视图只构建一次，不能等到下一次构建再比较。
	ui.Watch(sel.Get, func(v, prev string) {
		if v == "" || prev == "" || v == prev || v == a.tree.ConnSchema[id] {
			return
		}
		a.setActiveSchema(p, v)
		a.bumpSchema()
	})
	parts.Trigger.Style(style.Gap(4)).Style(style.Padding(4, 8)).Style(style.Radius(t.Space(1.5))).Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border)).
		Tooltip(locales.SchemaSwitchTip()).Children(func() {
		ui.Text(schemaLabel(p.Kind, p.Database, shown)).Style(style.FontSize(12), style.SingleLine(true))
		ui.Icon(iconChevronDown).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
	parts.Popup(func(panel ui.Element) {
		panel.Style(style.Padding(4)).Style(style.Radius(t.Space(1))).Style(style.Background(style.Palette.Background)).Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Width(280))
		for _, s := range schemas {
			it := parts.Item(s).Style(style.Padding(6, 10)).Style(style.Radius(t.Space(0.5)))
			it.Style(style.Hover(style.Background(style.Palette.Accent.Alpha(0.12))))
			it.Children(func() {
				label := ui.Text(schemaLabel(p.Kind, p.Database, s)).Style(style.SingleLine(true))
				if s == shown {
					label.Style(style.FontWeight(style.Bold))
				}
			})
		}
	})
}

// completionScope 返回补全缓存的键与当前 schema：不同 schema 的表/列候选不能混用。
func (a *root) completionScope(connID string) (key, schema string) {
	schema = a.tree.ConnSchema[connID]
	if schema == "" {
		return connID, ""
	}
	return connID + "|" + schema, schema
}

// schemaDisplayName 返回当前连接展示用的 schema 名（没有时为空）。
func (a *root) schemaDisplayName(connID string) string {
	schema := a.tree.ConnSchema[connID]
	if schema == "" || a.store == nil {
		return schema
	}
	p, ok := a.store.Get(connID)
	if !ok {
		return schema
	}
	return schemaLabel(p.Kind, p.Database, schema)
}
