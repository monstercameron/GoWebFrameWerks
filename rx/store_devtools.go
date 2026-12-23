package rx

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// SetDebugName registers this Store under name for Pinia-style timeline tracking
// and time-travel debugging in DevTools when built with -tags fwdev.
// In default/production builds it is a zero-cost no-op.
func (s *Store[T]) SetDebugName(ctx context.Context, name string) *Store[T] {
	return s.SetDebugNameWithSummary(ctx, name, nil)
}

// SetDebugNameWithSummary registers this Store under name with an optional value
// summary formatter for DevTools timeline entries when built with -tags fwdev.
// When ctx has an Owner, the store is automatically unregistered on Owner cleanup;
// otherwise if ctx is cancellable it unregisters when ctx completes.
// In default/production builds it is a zero-cost no-op.
func (s *Store[T]) SetDebugNameWithSummary(ctx context.Context, name string, summary func(T) string) *Store[T] {
	if !devhook.Enabled || s == nil || name == "" {
		return s
	}
	if ctx != nil {
		if o, ok := OwnerFromContext(ctx); ok && o.Disposed() {
			return s
		}
		if ctx.Err() != nil {
			return s
		}
	}

	s.mu.Lock()
	prevName := s.name
	s.name = name
	if s.devVal == nil {
		s.devVal = func() any { return s.val }
	}
	initial := s.val
	s.mu.Unlock()

	if prevName != "" && prevName != name {
		devhook.UnregisterStore(prevName)
	}

	var sumFn func(any) string
	if summary != nil {
		sumFn = func(v any) string {
			tv, ok := v.(T)
			if !ok {
				return ""
			}
			return summary(tv)
		}
	}

	applyFn := func(v any) bool {
		tv, ok := v.(T)
		if !ok {
			return false
		}
		s.applyTimeTravel(tv)
		return true
	}

	devhook.RegisterStore(name, applyFn, sumFn, initial)

	if ctx != nil {
		unregister := func() {
			s.mu.Lock()
			if s.name == name {
				s.name = ""
			}
			s.mu.Unlock()
			devhook.UnregisterStore(name)
		}
		if _, ok := OwnerFromContext(ctx); ok {
			OnCleanup(ctx, unregister)
		} else if ctx.Done() != nil {
			context.AfterFunc(ctx, unregister)
		}
	}
	return s
}

func (s *Store[T]) applyTimeTravel(next T) {
	if s == nil {
		return
	}
	var stackSubs [8]*compNode
	s.mu.Lock()
	subs := s.applyWholeLocked(next, stackSubs[:0])
	s.mu.Unlock()
	notifySubscribers(subs)
}
