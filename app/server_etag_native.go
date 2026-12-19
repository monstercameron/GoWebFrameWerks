//go:build !js || !wasm

package app

import (
	"io/fs"
	"reflect"
	"sync"
)

const maxAssetETagCacheEntries = 4096

type assetETagKey struct {
	fsID     any
	filePath string
	size     int64
	modTime  int64
}

type assetETagCache struct {
	mu      sync.RWMutex
	entries map[assetETagKey]string
	ring    []assetETagKey
	ringPos int
}

var globalAssetETagCache = &assetETagCache{
	entries: make(map[assetETagKey]string),
}

func (c *assetETagCache) get(key assetETagKey) (string, bool) {
	c.mu.RLock()
	v, ok := c.entries[key]
	c.mu.RUnlock()
	return v, ok
}

func (c *assetETagCache) set(key assetETagKey, hashHex string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		c.entries[key] = hashHex
		return
	}
	if len(c.ring) < maxAssetETagCacheEntries {
		c.ring = append(c.ring, key)
	} else {
		evict := c.ring[c.ringPos]
		delete(c.entries, evict)
		c.ring[c.ringPos] = key
		c.ringPos = (c.ringPos + 1) % maxAssetETagCacheEntries
	}
	c.entries[key] = hashHex
}

func fsIdentityKey(fsys fs.FS) (any, bool) {
	if fsys == nil {
		return nil, false
	}
	t := reflect.TypeOf(fsys)
	if t.Comparable() {
		return fsys, true
	}
	v := reflect.ValueOf(fsys)
	switch v.Kind() {
	case reflect.Map, reflect.Chan, reflect.Func:
		return struct {
			t reflect.Type
			p uintptr
		}{t: t, p: v.Pointer()}, true
	default:
		return nil, false
	}
}

func formatAssetETag(hashHex, enc string) string {
	if enc != "" {
		return `"` + hashHex + `-` + enc + `"`
	}
	return `"` + hashHex + `"`
}
