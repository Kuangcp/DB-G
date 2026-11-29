package clickhouse

import (
	"testing"

	"db-g/engine"
)

func TestOpenSessionTLS(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "clickhouse", Host: "db", Port: 9000, TLS: true, TLSInsecure: true})
	if err != nil {
		t.Fatal(err)
	}
	opts := s.(*session).opts
	if opts == nil || opts.TLS == nil || !opts.TLS.InsecureSkipVerify || opts.TLS.ServerName != "db" {
		t.Fatalf("TLS not applied: %+v", opts)
	}
}
