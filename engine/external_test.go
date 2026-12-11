package engine

import (
	"errors"
	"testing"
)

func TestRegisterExternalReplaceAndRemove(t *testing.T) {
	const kind = "test-external-kind"
	defer RemoveExternal(kind)

	first := Profile{Kind: kind, Name: "one"}
	var got Profile
	if err := RegisterExternal(kind, DriverMeta{Label: "Ext"}, func(p Profile) (Session, error) {
		got = p
		return stubSession{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if !ExternalRegistered(kind) || !Registered(kind) {
		t.Fatal("external kind must be registered")
	}
	s, err := Open(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(stubSession); !ok || got.Name != "one" {
		t.Fatalf("session = %T, profile = %+v", s, got)
	}

	// 同 kind 覆盖：工厂与元数据都换成新的。
	if err := RegisterExternal(kind, DriverMeta{Label: "Ext2"}, func(Profile) (Session, error) {
		return nil, errors.New("replaced")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(first); err == nil || err.Error() != "replaced" {
		t.Fatalf("factory not replaced: %v", err)
	}
	if meta, ok := Meta(kind); !ok || meta.Label != "Ext2" {
		t.Fatalf("meta = %+v", meta)
	}

	if !RemoveExternal(kind) || Registered(kind) || ExternalRegistered(kind) {
		t.Fatal("external kind must be removed")
	}
	if RemoveExternal(kind) {
		t.Fatal("second remove must report false")
	}
}

func TestRegisterExternalRejectsBuiltin(t *testing.T) {
	const kind = "test-builtin-kind"
	Register(kind, DriverMeta{Label: "Builtin"}, func(Profile) (Session, error) { return stubSession{}, nil })
	if err := RegisterExternal(kind, DriverMeta{}, func(Profile) (Session, error) { return stubSession{}, nil }); err == nil {
		t.Fatal("external registration must not shadow a builtin")
	}
}

func TestOpenUnknownIsPluginNotInstalled(t *testing.T) {
	_, err := Open(Profile{Kind: "definitely-not-a-kind"})
	ue, ok := AsUserError(err)
	if !ok || ue.Code != ErrPluginNotInstalled {
		t.Fatalf("err = %v, want plugin_not_installed", err)
	}
}

func TestCapabilityByName(t *testing.T) {
	got, ok := CapabilityByName("foreign-keys")
	if !ok || got != CapForeignKeys {
		t.Fatalf("CapabilityByName = %v, %v", got, ok)
	}
	if _, ok := CapabilityByName("bogus"); ok {
		t.Fatal("unknown capability must be false")
	}
}
