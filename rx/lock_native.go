//go:build !js || !wasm

package rx

import "sync"

const noLock = false

type rwMutex = sync.RWMutex
type mutex = sync.Mutex
