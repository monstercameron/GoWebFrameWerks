//go:build !js || !wasm

package rx

import "sync"

type rwMutex = sync.RWMutex
type mutex = sync.Mutex
