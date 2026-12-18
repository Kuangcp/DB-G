// Package integration centralizes the opt-in gate for tests that need a real
// database or a plugin shared library.
package integration

import (
	"fmt"
	"os"
	"testing"
)

// RequireEnv makes environment-dependent tests fail instead of skip.
// CI's nightly integration job sets it to 1; normal runs leave it unset.
const RequireEnv = "DBG_REQUIRE_INTEGRATION"

// Required reports whether missing integration prerequisites must fail the run.
func Required() bool { return os.Getenv(RequireEnv) != "" }

// SkipOrFail skips in normal runs; with DBG_REQUIRE_INTEGRATION=1 it fails so a
// missing service cannot silently turn the integration job green.
func SkipOrFail(t testing.TB, msg string) {
	t.Helper()
	if Required() {
		t.Fatalf("%s (required by %s=1)", msg, RequireEnv)
	}
	t.Skip(msg)
}

// SkipOrFailf is SkipOrFail with formatting.
func SkipOrFailf(t testing.TB, format string, args ...any) {
	t.Helper()
	if Required() {
		t.Fatalf("%s (required by %s=1)", fmt.Sprintf(format, args...), RequireEnv)
	}
	t.Skipf(format, args...)
}
