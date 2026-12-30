package httpx

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestParseEndpointsNormalizes(t *testing.T) {
	got := ParseEndpoints(" host:9200/ ,https://secure:9243/base/?q=1#frag, ,bad://, ", false)
	want := []string{"http://host:9200", "https://secure:9243/base"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	got = ParseEndpoints("host:9200", true)
	if !slices.Equal(got, []string{"https://host:9200"}) {
		t.Fatalf("tls default scheme: %v", got)
	}
}

func TestNewHTTPClientConfig(t *testing.T) {
	c, err := NewHTTPClient(false, "", false)
	if err != nil {
		t.Fatal(err)
	}
	tr := c.Transport.(*http.Transport)
	if tr.TLSClientConfig != nil && tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("plain client must not skip TLS verification: %+v", tr.TLSClientConfig)
	}

	c, err = NewHTTPClient(true, "", true)
	if err != nil {
		t.Fatal(err)
	}
	tr = c.Transport.(*http.Transport)
	if tr.TLSClientConfig == nil || !tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("insecure client missing TLS config: %+v", tr.TLSClientConfig)
	}

	if _, err := NewHTTPClient(true, filepath.Join(t.TempDir(), "missing.pem"), false); err == nil {
		t.Fatal("missing CA file should fail")
	}
	badCA := filepath.Join(t.TempDir(), "bad.pem")
	if err := os.WriteFile(badCA, []byte("not a cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHTTPClient(true, badCA, false); err == nil {
		t.Fatal("invalid CA file should fail")
	}
}

func TestWithTimeoutRespectsExistingDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before, _ := ctx.Deadline()
	got, cancel2 := WithTimeout(ctx, time.Second)
	defer cancel2()
	after, ok := got.Deadline()
	if !ok || !after.Equal(before) {
		t.Fatalf("existing deadline changed: before=%v after=%v ok=%v", before, after, ok)
	}

	got, cancel3 := WithTimeout(context.Background(), time.Second)
	defer cancel3()
	if _, ok := got.Deadline(); !ok {
		t.Fatal("expected a deadline")
	}

	got, cancel4 := WithTimeout(context.Background(), 0)
	defer cancel4()
	if _, ok := got.Deadline(); ok {
		t.Fatal("zero timeout should not add deadline")
	}
}
