package mcp

import (
	"testing"
	"time"
)

func TestMetadataCacheTTLAndForget(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newMetadataCache()
	c.now = func() time.Time { return now }
	c.ttl = time.Minute
	c.put("c1\x00list_tables", "tables")
	if got, ok := c.get[string]("c1\x00list_tables"); !ok || got != "tables" {
		t.Fatalf("cache hit = %q %v", got, ok)
	}
	now = now.Add(59 * time.Second)
	if _, ok := c.get[string]("c1\x00list_tables"); !ok {
		t.Fatal("cache must live for 60s")
	}
	now = now.Add(2 * time.Second)
	if _, ok := c.get[string]("c1\x00list_tables"); ok {
		t.Fatal("expired entry must be dropped")
	}
	c.put("c1\x00list_tables", "again")
	c.put("c2\x00list_tables", "other")
	c.forget("c1")
	if _, ok := c.get[string]("c1\x00list_tables"); ok {
		t.Fatal("forget must clear one connection")
	}
	if _, ok := c.get[string]("c2\x00list_tables"); !ok {
		t.Fatal("forget must not clear other connections")
	}
}

func TestMetadataCacheEvictsOldestAtLimit(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newMetadataCache()
	c.now = func() time.Time { return now }
	c.max = 2
	c.put("a", "a")
	now = now.Add(time.Second)
	c.put("b", "b")
	now = now.Add(time.Second)
	c.put("c", "c")
	if _, ok := c.get[string]("a"); ok {
		t.Fatal("oldest entry should be evicted")
	}
	if _, ok := c.get[string]("b"); !ok {
		t.Fatal("newer entry should remain")
	}
	if _, ok := c.get[string]("c"); !ok {
		t.Fatal("newest entry should remain")
	}
}
