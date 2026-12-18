package sql

import "testing"

// FuzzStatementScope 保证任意文本/偏移都不会让作用域计算 panic，且返回的
// 光标偏移落在返回文本范围内。种子同时也作为普通单元测试执行。
func FuzzStatementScope(f *testing.F) {
	for _, seed := range []struct {
		text   string
		offset int
	}{
		{"", 0},
		{"select 1", 3},
		{"select (select 1 from t) from x", 9},
		{"select ';' as s", 8},
		{"-- 注释\nselect 1", 10},
		{"/* 注释 */ select 1", 12},
		{"select $tag$ a;b $tag$", 12},
		{"select 1; select 2", 10},
		{"select '未闭合", 8},
	} {
		f.Add(seed.text, seed.offset)
	}
	f.Fuzz(func(t *testing.T, text string, offset int) {
		scope, at := StatementScope(text, offset)
		if at < 0 || at > len(scope) {
			t.Fatalf("offset %d outside scope len %d", at, len(scope))
		}
	})
}
