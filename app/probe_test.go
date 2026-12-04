package app

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestProbeConnTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	p := ConnProfile{Kind: "postgres", Host: "127.0.0.1", Port: addr.Port}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if res := ProbeConn(ctx, p); !res.OK {
		t.Fatalf("probe open port failed: %s", res.Err)
	}
	_ = ln.Close()
	if res := ProbeConn(ctx, p); res.OK || res.Err == "" {
		t.Fatalf("probe closed port must fail, got %+v", res)
	}
}

func TestProbeConnSQLite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.db")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if res := ProbeConn(ctx, ConnProfile{Kind: "sqlite", Path: path}); !res.OK {
		t.Fatalf("probe existing file failed: %s", res.Err)
	}
	if res := ProbeConn(ctx, ConnProfile{Kind: "sqlite", Path: filepath.Join(dir, "nope.db")}); res.OK {
		t.Fatal("probe missing file must fail")
	}
	if res := ProbeConn(ctx, ConnProfile{Kind: "sqlite"}); res.OK {
		t.Fatal("probe empty path must fail")
	}
}

func TestProbeConnUnknownPort(t *testing.T) {
	res := ProbeConn(context.Background(), ConnProfile{Kind: "postgres", Host: "127.0.0.1"})
	if res.OK {
		t.Fatal("probe without port must fail")
	}
	if !strings.Contains(res.Err, "port") {
		t.Fatalf("err = %q", res.Err)
	}
	_ = strconv.Itoa(0)
}
