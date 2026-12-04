package engine

import "testing"

func TestFamily(t *testing.T) {
	cases := map[string]string{
		"sqlite":      "sqlite",
		"rqlite":      "sqlite",
		"mysql":       "mysql",
		"mariadb":     "mysql",
		"tidb":        "mysql",
		"postgres":    "postgres",
		"timescaledb": "postgres",
		"neon":        "postgres",
		"supabase":    "postgres",
		"clickhouse":  "clickhouse",
		"redis":       "redis",
		"oracle":      "oracle", // 未知类型原样返回，调用方走默认分支
	}
	for kind, want := range cases {
		if got := Family(kind); got != want {
			t.Errorf("Family(%q) = %q, want %q", kind, got, want)
		}
	}
}

// 同族数据源的引用规则必须与基类型一致，避免别名驱动各自维护一份转义。
func TestFamilyQuotingMatchesBase(t *testing.T) {
	aliases := map[string]string{
		"mariadb":     "mysql",
		"tidb":        "mysql",
		"rqlite":      "sqlite",
		"timescaledb": "postgres",
		"neon":        "postgres",
		"supabase":    "postgres",
	}
	name := "a`b\"c"
	value := "a\\b'c\nd"
	for alias, base := range aliases {
		if got, want := QuoteIdent(alias, name), QuoteIdent(base, name); got != want {
			t.Errorf("QuoteIdent(%q) = %q, want %q", alias, got, want)
		}
		if got, want := QuoteString(alias, value), QuoteString(base, value); got != want {
			t.Errorf("QuoteString(%q) = %q, want %q", alias, got, want)
		}
	}
}
