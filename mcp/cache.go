package mcp

import (
	"strings"
	"sync"
	"time"
)

const (
	metadataTTL      = 60 * time.Second
	metadataCacheMax = 512
)

type metadataEntry struct {
	value   any
	at      time.Time
	expires time.Time
}

// metadataCache 是 MCP 进程内的短 TTL 元数据快照，避免连续工具调用重复打目录表。
type metadataCache struct {
	mu      sync.Mutex
	entries map[string]metadataEntry
	ttl     time.Duration
	max     int
	now     func() time.Time
}

func newMetadataCache() *metadataCache {
	return &metadataCache{
		entries: map[string]metadataEntry{},
		ttl:     metadataTTL,
		max:     metadataCacheMax,
		now:     time.Now,
	}
}

func (c *metadataCache) get[T any](key string) (T, bool) {
	var zero T
	if c == nil {
		return zero, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return zero, false
	}
	now := c.now()
	if !e.expires.After(now) {
		delete(c.entries, key)
		return zero, false
	}
	v, ok := e.value.(T)
	if !ok {
		delete(c.entries, key)
		return zero, false
	}
	return v, true
}

func (c *metadataCache) put(key string, value any) {
	if c == nil || strings.TrimSpace(key) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	// 先清掉过期项；条目满时再挤掉最老的一条。
	for k, e := range c.entries {
		if !e.expires.After(now) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) >= c.max {
		var oldestKey string
		var oldest time.Time
		for k, e := range c.entries {
			if oldestKey == "" || e.at.Before(oldest) {
				oldestKey, oldest = k, e.at
			}
		}
		if oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = metadataEntry{value: value, at: now, expires: now.Add(c.ttl)}
}

// forget 让某个连接的所有元数据快照失效。
func (c *metadataCache) forget(connID string) {
	if c == nil || connID == "" {
		return
	}
	prefix := connID + "\x00"
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if strings.HasPrefix(k, prefix) {
			delete(c.entries, k)
		}
	}
}

func (c *metadataCache) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.entries = map[string]metadataEntry{}
	c.mu.Unlock()
}

func metadataKey(connID, op string, fields ...string) string {
	return connID + "\x00" + op + "\x00" + strings.Join(fields, "\x00")
}

func cacheLookup[T any](m *Manager, key string) (T, bool) {
	if m == nil {
		var zero T
		return zero, false
	}
	return m.meta.get[T](key)
}

func cacheStore[T any](m *Manager, key string, value T) {
	if m == nil {
		return
	}
	m.meta.put(key, value)
}
