package postgres

import (
	"testing"

	"db-g/engine"
)

func TestOpenSessionTLS(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "postgres", Host: "db", Port: 5432, Database: "app", User: "u", TLS: true, TLSInsecure: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := s.(*session).cfg
	if cfg == nil || cfg.TLSConfig == nil || !cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName != "db" {
		t.Fatalf("TLS not applied: %+v", cfg)
	}
}
