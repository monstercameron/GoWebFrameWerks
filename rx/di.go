package rx

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

var nextContextKeyID atomicUint64

type diKeyToken uint64

// Key is a type-safe scoped dependency injection key for Provide, Use, and MustUse.
type Key[T any] struct {
	id diKeyToken
}

// NewKey allocates a unique type-safe dependency injection Key[T].
func NewKey[T any]() Key[T] {
	return Key[T]{
		id: diKeyToken(nextContextKeyID.Add(1)),
	}
}

// Provide binds v to k in a derived context.Context.
func Provide[T any](ctx context.Context, k Key[T], v T) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, k.id, v)
}

// Use retrieves the value bound to k from ctx, if present.
func Use[T any](ctx context.Context, k Key[T]) (T, bool) {
	if ctx == nil {
		var zero T
		return zero, false
	}
	v, ok := ctx.Value(k.id).(T)
	return v, ok
}

// MustUse retrieves the value bound to k from ctx or panics with errcode.RXNoOwner.
func MustUse[T any](ctx context.Context, k Key[T]) T {
	v, ok := Use(ctx, k)
	if !ok {
		panic(errcode.New(errcode.RXNoOwner, "missing rx.Key in context", nil))
	}
	return v
}
