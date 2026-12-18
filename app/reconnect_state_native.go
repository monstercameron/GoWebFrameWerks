//go:build !js || !wasm

package app

import "sync"

var (
	nativeReconnectMu    sync.RWMutex
	nativeReconnectStore = make(map[string]string)
)

func writeReconnectRaw(key, val string) error {
	nativeReconnectMu.Lock()
	if nativeReconnectStore == nil {
		nativeReconnectStore = make(map[string]string)
	}
	nativeReconnectStore[key] = val
	nativeReconnectMu.Unlock()
	return nil
}

func readReconnectRaw(key string) (string, bool) {
	nativeReconnectMu.RLock()
	val, ok := nativeReconnectStore[key]
	nativeReconnectMu.RUnlock()
	return val, ok
}

func deleteReconnectRaw(key string) {
	nativeReconnectMu.Lock()
	delete(nativeReconnectStore, key)
	nativeReconnectMu.Unlock()
}
