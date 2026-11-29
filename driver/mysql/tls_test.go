package mysql

import (
	"path/filepath"
	"testing"

	"db-g/engine"
)

func TestOpenSessionTLS(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "mysql", Host: "db", Port: 3306, TLS: true, TLSInsecure: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.(*session).cfg.TLS == nil || !s.(*session).cfg.TLS.InsecureSkipVerify {
		t.Fatalf("TLS not applied: %+v", s.(*session).cfg.TLS)
	}
	if _, err := openSession(engine.Profile{Kind: "mysql", Host: "db", Port: 3306, TLS: true, TLSCA: filepath.Join(t.TempDir(), "no.pem")}); err == nil {
		t.Fatal("missing CA must fail")
	}
}
