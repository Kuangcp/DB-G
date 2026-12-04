package sql

import (
	"slices"
	"testing"
)

func TestNormalizeKindAliases(t *testing.T) {
	cases := map[string]string{
		"mariadb":     "mysql",
		"tidb":        "mysql",
		"timescaledb": "postgres",
		"neon":        "postgres",
		"supabase":    "postgres",
		"rqlite":      "sqlite",
		"mysql":       "mysql",
	}
	for kind, want := range cases {
		if got := NormalizeKind(kind); got != want {
			t.Errorf("NormalizeKind(%q) = %q, want %q", kind, got, want)
		}
	}
}

// 词法与补全按 NormalizeKind 归一，别名必须与基类型拿到同一份词表。
func TestAliasDialectTerms(t *testing.T) {
	aliases := map[string]string{
		"mariadb":     "mysql",
		"tidb":        "mysql",
		"timescaledb": "postgres",
		"neon":        "postgres",
		"supabase":    "postgres",
	}
	for alias, base := range aliases {
		if got, want := DialectTerms(alias), DialectTerms(base); !slices.Equal(got, want) {
			t.Errorf("DialectTerms(%q) differs from %q", alias, base)
		}
	}
}
