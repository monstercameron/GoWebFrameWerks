package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func BenchmarkTransitionSingle(b *testing.B) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sig := rx.New(0)
	done := make(chan struct{}, 1)
	i := 0
	fn := func() {
		i++
		sig.Set(i)
		done <- struct{}{}
	}

	b.ReportAllocs()
	for b.Loop() {
		rx.Transition(ctx, fn)
		<-done
	}
}

func BenchmarkTransitionCancellableSingle(b *testing.B) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sig := rx.New(0)
	done := make(chan struct{}, 1)
	i := 0
	fn := func(stale func() bool) {
		if stale() {
			return
		}
		i++
		sig.Set(i)
		done <- struct{}{}
	}

	b.ReportAllocs()
	for b.Loop() {
		rx.TransitionCancellable(ctx, fn)
		<-done
	}
}
