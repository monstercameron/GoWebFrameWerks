//go:build js && wasm

package rx

// On single-threaded js/wasm, plain scalar operations avoid atomic instruction overhead.

type atomicUint64 struct {
	v uint64
}

func (a *atomicUint64) Load() uint64   { return a.v }
func (a *atomicUint64) Store(v uint64) { a.v = v }
func (a *atomicUint64) Add(delta uint64) uint64 {
	a.v += delta
	return a.v
}

type atomicInt64 struct {
	v int64
}

func (a *atomicInt64) Load() int64   { return a.v }
func (a *atomicInt64) Store(v int64) { a.v = v }
func (a *atomicInt64) Add(delta int64) int64 {
	a.v += delta
	return a.v
}

type atomicInt32 struct {
	v int32
}

func (a *atomicInt32) Load() int32   { return a.v }
func (a *atomicInt32) Store(v int32) { a.v = v }
func (a *atomicInt32) Add(delta int32) int32 {
	a.v += delta
	return a.v
}

type atomicBool struct {
	v bool
}

func (a *atomicBool) Load() bool   { return a.v }
func (a *atomicBool) Store(v bool) { a.v = v }
func (a *atomicBool) CompareAndSwap(old, next bool) bool {
	if a.v != old {
		return false
	}
	a.v = next
	return true
}

type atomicPointer[T any] struct {
	v *T
}

func (a *atomicPointer[T]) Load() *T   { return a.v }
func (a *atomicPointer[T]) Store(v *T) { a.v = v }
func (a *atomicPointer[T]) Swap(v *T) *T {
	old := a.v
	a.v = v
	return old
}
