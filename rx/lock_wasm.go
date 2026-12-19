//go:build js && wasm

package rx

// On single-threaded js/wasm, mutexes compile to zero-size no-ops.
const noLock = true

type rwMutex struct{}

func (rwMutex) Lock()    {}
func (rwMutex) Unlock()  {}
func (rwMutex) RLock()   {}
func (rwMutex) RUnlock() {}

type mutex struct{}

func (mutex) Lock()   {}
func (mutex) Unlock() {}
