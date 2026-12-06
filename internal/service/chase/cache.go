package chase

import (
	"sync"
	"time"
)

// ttlCache keeps loaded values for a while. Two callers missing the same key
// at once both load it; the squads and league profiles kept here are cheap
// enough that this is simpler than making one wait.
type ttlCache[V any] struct {
	mu    sync.Mutex
	ttl   time.Duration
	now   func() time.Time
	items map[string]cacheItem[V]
}

type cacheItem[V any] struct {
	value   V
	expires time.Time
}

func newTTLCache[V any](ttl time.Duration, now func() time.Time) *ttlCache[V] {
	return &ttlCache[V]{ttl: ttl, now: now, items: make(map[string]cacheItem[V])}
}

func (c *ttlCache[V]) get(key string, load func() (V, error)) (V, error) {
	c.mu.Lock()
	item, ok := c.items[key]
	c.mu.Unlock()
	if ok && c.now().Before(item.expires) {
		return item.value, nil
	}

	value, err := load()
	if err != nil {
		return value, err
	}

	c.mu.Lock()
	c.items[key] = cacheItem[V]{value: value, expires: c.now().Add(c.ttl)}
	c.mu.Unlock()
	return value, nil
}
