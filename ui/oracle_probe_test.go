package ui

import (
	"testing"

	"db-g/engine"
)

func TestConnTestProbeOracle(t *testing.T) {
	const kind = "oracle"
	old, had := engine.Meta(kind)
	_ = had
	if err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "Oracle", DefaultPort: 1521, Console: engine.SyntaxSQL,
	}, func(engine.Profile) (engine.Session, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		engine.RemoveExternal(kind)
		if had {
			engine.Register(kind, old, nil)
		}
	})
	if got := connTestProbe(kind); got != "SELECT 1 FROM dual" {
		t.Fatalf("probe = %q", got)
	}
}
