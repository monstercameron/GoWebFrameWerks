package rx

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Getter is the canonical reactive prop type accepting Signal.Get, Memo.Get, or closures.
type Getter[T any] = func(t *Track) T

// Read is a read-only reactive value source.
type Read[T any] interface {
	Get(t *Track) T
	Peek() T
}

// Row is a concrete read-only wrapper around a reactive getter.
type Row[T any] struct {
	source Getter[T]
}

// RowOf returns a concrete row wrapper for src. Pass a read value's Get method
// to preserve tracking. A nil getter reads as the zero value.
func RowOf[T any](src Getter[T]) *Row[T] {
	return &Row[T]{source: src}
}

// Get reads r and subscribes t when the source is reactive.
func (r *Row[T]) Get(t *Track) T {
	if r == nil || r.source == nil {
		var zero T
		return zero
	}
	return r.source(t)
}

// Peek reads r without subscribing.
func (r *Row[T]) Peek() T {
	if r == nil || r.source == nil {
		var zero T
		return zero
	}
	return r.source(Untracked())
}

// Codec is the minimal zero-reflection serialization interface shared across rx, rpc, and parallel.
type Codec interface {
	Marshal(v any) ([]byte, error)
	Unmarshal(data []byte, dst any) error
}

// TypedCodec is a type-safe generic codec interface.
type TypedCodec[T any] interface {
	Encode(v T) ([]byte, error)
	Decode(data []byte) (T, error)
}

// Const returns a getter that always yields v and never subscribes.
func Const[T any](v T) Getter[T] {
	return func(*Track) T { return v }
}

var untrackedSentinel = Track{untracked: true}

// Untracked returns a zero-allocation sentinel *Track for untracked or SSR reads.
func Untracked() *Track {
	return &untrackedSentinel
}

// Peek reads g without subscribing the current computation, the Getter form of
// Signal.Peek. It is equivalent to g(Untracked()) and exists so callers do not
// spell out the sentinel track at every untracked read.
func Peek[T any](g Getter[T]) T {
	return g(Untracked())
}

// Track is a generation-stamped dependency tracking token passed into reactive closures.
type Track struct {
	node      *compNode
	owner     *Owner
	rt        *Runtime
	gen       uint32
	untracked bool
}

// OnCleanup registers fn to run before the next re-execution of this computation
// and when its owning scope is disposed.
func (t *Track) OnCleanup(fn func()) {
	if fn == nil || t == nil || t == &untrackedSentinel || t.untracked || t.node == nil {
		return
	}
	if !isProduction && t.node.gen != t.gen {
		panic(errcode.New(errcode.RXStaleTrack, "", nil))
	}
	t.node.cleanups = append(t.node.cleanups, fn)
}

// Owner returns the *Owner associated with this Track, if any.
func (t *Track) Owner() *Owner {
	if t == nil {
		return nil
	}
	return t.owner
}

// Runtime returns the *Runtime associated with this Track, if any.
func (t *Track) Runtime() *Runtime {
	if t == nil {
		return nil
	}
	return t.rt
}
