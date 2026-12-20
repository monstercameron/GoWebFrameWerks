package rx

import (
	"context"
	"testing"
	"time"
)

// returnsWithin fails the test if fn does not return in time, which is how a
// comparator that re-enters its own signal under the lock is detected.
func returnsWithin(t *testing.T, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		fn()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("%s: got a blocked comparator, want it to return", name)
	}
}

func TestNewEqualComparatorCanReadSignal(t *testing.T) {
	var s *Signal[int]
	s = NewEqual(0, func(_, next int) bool {
		return s.Peek() == next
	})
	returnsWithin(t, "Set", func() { s.Set(1) })
	if got, want := s.Peek(), 1; got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNewEqualSkipsEqualValue(t *testing.T) {
	var s *Signal[int]
	s = NewEqual(3, func(a, b int) bool {
		return s.Peek() == b || a == b
	})
	returnsWithin(t, "Set equal", func() { s.Set(3) })
	if got, want := s.Peek(), 3; got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A Memo comparator may read other reactive values while the Memo recomputes.
// Reading the Memo itself from its comparator is a reactive cycle and panics
// with FW-RX-CYCLE rather than hanging.
func TestNewMemoEqualComparatorCanReadOtherSignal(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	defer root.Dispose()
	src := New(1)
	other := New(0)
	m := NewMemoEqual(ctx, func(a, b int) bool {
		return other.Peek() == b || a == b
	}, func(t *Track) int {
		return src.Get(t) * 2
	})
	if got, want := m.Get(Untracked()), 2; got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
	returnsWithin(t, "Memo recompute", func() { src.Set(5) })
	if got, want := m.Get(Untracked()), 10; got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}
