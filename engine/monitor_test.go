package engine

import "testing"

func TestDriverMetaKeepsMonitorFlag(t *testing.T) {
	m := DriverMeta{Kind: "x", Monitor: true}.Normalized()
	if !m.Monitor {
		t.Fatal("Normalized dropped Monitor")
	}
}

func TestDriverMetaMonitorDefaultsOff(t *testing.T) {
	if (DriverMeta{Kind: "x"}).Normalized().Monitor {
		t.Fatal("Monitor must default off")
	}
}

func TestQueryGoneErrorCode(t *testing.T) {
	err := NewUserError(ErrQueryGone, "")
	ue, ok := AsUserError(err)
	if !ok || ue.Code != ErrQueryGone {
		t.Fatalf("ErrQueryGone round trip = %+v, %v", ue, ok)
	}
}
