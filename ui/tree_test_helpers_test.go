package ui

import (
	"testing"

	"db-g/app"
	"db-g/engine"
)

// openTreeConnForTest 模拟用户展开数据源：置展开态并通过事件入口装载第一层。
func openTreeConnForTest(t *testing.T, a *root, p app.ConnProfile) {
	t.Helper()
	a.tree.setConnExpanded(p.ID, true)
	a.ensureConnTree(p)
}

// openTreeKindForTest 模拟用户展开对象类型分组。
func openTreeKindForTest(t *testing.T, a *root, p app.ConnProfile, schema string, kind engine.ObjectKind) {
	t.Helper()
	a.tree.setOpen(objectGroupKey(objectTreeKey(p.ID, schema), kind), true)
	a.ensureKindGroup(p, schema, kind)
}

// openTreeSchemaForTest 模拟用户展开 schema/库节点。
func openTreeSchemaForTest(t *testing.T, a *root, p app.ConnProfile, schema string) {
	t.Helper()
	a.tree.setOpen(schemaNodeKey(p.ID, schema), true)
	a.ensureSchemaTree(p, schema)
}
