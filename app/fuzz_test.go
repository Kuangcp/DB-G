package app

import "testing"

// FuzzSplitStatements 保证任意输入都不会让切分器 panic，并检查返回的区间有序、
// 落在原文内且非空。种子同时也作为普通单元测试执行。
func FuzzSplitStatements(f *testing.F) {
	for _, seed := range []string{
		"",
		"select 1;",
		"select ';' as s; select 2",
		"select \"a;b\"; select `c;d`",
		"-- ;\nselect 1",
		"/* ; */ select 1; /* ; */",
		"create trigger t before insert on x begin select 1; end;",
		"select $$a;b$$; select 2",
		"select '未闭合;",
		"select 1; ; ;select 2;",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		stmts := SplitStatements(text)
		prev := 0
		for i, st := range stmts {
			if st.Start < prev || st.Start < 0 || st.End > len(text) || st.Start >= st.End {
				t.Fatalf("statement %d has invalid range [%d,%d) for len=%d", i, st.Start, st.End, len(text))
			}
			prev = st.End
		}
	})
}
