//go:build !js || !wasm

package rx

import "sync/atomic"

type atomicUint64 = atomic.Uint64
type atomicInt64 = atomic.Int64
type atomicInt32 = atomic.Int32
type atomicBool = atomic.Bool
type atomicPointer[T any] = atomic.Pointer[T]
