//go:build js && wasm

package parallel

import (
	"runtime"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// SharedRing is a SharedArrayBuffer + Atomics bounded byte ring buffer on js/wasm.
// NewSharedRing returns ErrCOIRequired when crossOriginIsolated is false.
type SharedRing struct {
	sab     js.Value
	ctrl    js.Value
	data    js.Value
	atomics js.Value
	cap     int
}

const (
	ringHeadIdx  = 0
	ringTailIdx  = 1
	ringCountIdx = 2
	ringLockIdx  = 3
	ringHeaderSz = 16
)

// NewSharedRing allocates a SharedArrayBuffer-backed ring buffer of capacity bytes.
// Returns ErrCOIRequired if !self.crossOriginIsolated or SharedArrayBuffer is unavailable.
func NewSharedRing(capacity int) (*SharedRing, error) {
	if capacity <= 0 {
		return nil, errcode.New(errcode.ParallelCOIRequired, "parallel: ring capacity must be positive", nil)
	}
	if !js.Global().Get("crossOriginIsolated").Truthy() {
		return nil, ErrCOIRequired
	}
	sabCtor := js.Global().Get("SharedArrayBuffer")
	atomics := js.Global().Get("Atomics")
	if sabCtor.IsUndefined() || sabCtor.IsNull() || atomics.IsUndefined() || atomics.IsNull() {
		return nil, ErrCOIRequired
	}

	sab := sabCtor.New(ringHeaderSz + capacity)
	ctrl := js.Global().Get("Int32Array").New(sab, 0, 4)
	data := js.Global().Get("Uint8Array").New(sab, ringHeaderSz, capacity)
	return &SharedRing{
		sab:     sab,
		ctrl:    ctrl,
		data:    data,
		atomics: atomics,
		cap:     capacity,
	}, nil
}

func (r *SharedRing) lock() {
	for r.atomics.Call("compareExchange", r.ctrl, ringLockIdx, 0, 1).Int() != 0 {
		runtime.Gosched()
	}
}

func (r *SharedRing) unlock() {
	r.atomics.Call("store", r.ctrl, ringLockIdx, 0)
}

// Capacity returns the total byte capacity of the ring buffer.
func (r *SharedRing) Capacity() int {
	if r == nil {
		return 0
	}
	return r.cap
}

// Len returns the number of unread bytes currently stored in the ring buffer.
func (r *SharedRing) Len() int {
	if r == nil {
		return 0
	}
	return r.atomics.Call("load", r.ctrl, ringCountIdx).Int()
}

// Write copies up to len(p) bytes into the ring buffer.
func (r *SharedRing) Write(p []byte) (int, error) {
	if r == nil {
		return 0, ErrRejected
	}
	if len(p) == 0 {
		return 0, nil
	}
	r.lock()
	defer r.unlock()

	count := r.atomics.Call("load", r.ctrl, ringCountIdx).Int()
	avail := r.cap - count
	if avail <= 0 {
		return 0, ErrRejected
	}
	n := len(p)
	if n > avail {
		n = avail
	}
	tail := r.atomics.Call("load", r.ctrl, ringTailIdx).Int()
	for i := 0; i < n; i++ {
		r.data.SetIndex((tail+i)%r.cap, p[i])
	}
	r.atomics.Call("store", r.ctrl, ringTailIdx, (tail+n)%r.cap)
	r.atomics.Call("add", r.ctrl, ringCountIdx, n)
	r.atomics.Call("notify", r.ctrl, ringCountIdx, 1)
	return n, nil
}

// Read copies up to len(p) unread bytes from the ring buffer.
func (r *SharedRing) Read(p []byte) (int, error) {
	if r == nil {
		return 0, ErrRejected
	}
	if len(p) == 0 {
		return 0, nil
	}
	r.lock()
	defer r.unlock()

	count := r.atomics.Call("load", r.ctrl, ringCountIdx).Int()
	if count <= 0 {
		return 0, nil
	}
	n := len(p)
	if n > count {
		n = count
	}
	head := r.atomics.Call("load", r.ctrl, ringHeadIdx).Int()
	for i := 0; i < n; i++ {
		p[i] = byte(r.data.Index((head + i) % r.cap).Int())
	}
	r.atomics.Call("store", r.ctrl, ringHeadIdx, (head+n)%r.cap)
	r.atomics.Call("sub", r.ctrl, ringCountIdx, n)
	return n, nil
}

// Reset empties the ring buffer.
func (r *SharedRing) Reset() {
	if r == nil {
		return
	}
	r.lock()
	defer r.unlock()
	r.atomics.Call("store", r.ctrl, ringHeadIdx, 0)
	r.atomics.Call("store", r.ctrl, ringTailIdx, 0)
	r.atomics.Call("store", r.ctrl, ringCountIdx, 0)
}
