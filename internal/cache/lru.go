// Package cache is a tiny thread-safe LRU used by the API layer to absorb
// repeated reads without touching SQLite. Values are opaque []byte (typically
// pre-serialized JSON).
package cache

import (
	"container/list"
	"sync"
)

type entry struct {
	key string
	val []byte
}

type LRU struct {
	mu    sync.Mutex
	cap   int
	items map[string]*list.Element
	order *list.List
}

func New(capacity int) *LRU {
	if capacity <= 0 {
		capacity = 256
	}
	return &LRU{cap: capacity, items: map[string]*list.Element{}, order: list.New()}
}

func (c *LRU) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*entry).val, true
	}
	return nil, false
}

func (c *LRU) Put(key string, val []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		el.Value.(*entry).val = val
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(&entry{key: key, val: val})
	c.items[key] = el
	if c.order.Len() > c.cap {
		oldest := c.order.Back()
		if oldest != nil {
			c.order.Remove(oldest)
			delete(c.items, oldest.Value.(*entry).key)
		}
	}
}

// Invalidate drops all entries (used after a sync completes).
func (c *LRU) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = map[string]*list.Element{}
	c.order = list.New()
}
