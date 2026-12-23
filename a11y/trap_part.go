package a11y

import (
	"context"
	"slices"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// trapPart is one TrapPart registration. It is a pointer in the list, so two
// registrations of one element are told apart.
type trapPart struct {
	ref *h.ElRef
}

// TrapPart makes the element of ref a part of every focus trap that is open or
// opens later in the same app, including those of Dialog and Drawer. While a
// trap is open, Tab goes from its last focusable element to those of the parts
// and then round to its first one, and the parts stay out of the inert
// background. Without an open trap TrapPart changes nothing.
//
// It is meant for things that appear over a dialog without belonging to it,
// such as a message with an Undo button. ToastManager.Region uses it, so call
// it only for elements of your own:
//
//	h.OnMount(func(ctx context.Context, el *h.ElRef) { a11y.TrapPart(ctx, el) })
//
// The registration ends with the Owner of ctx, or when release is called.
func TrapPart(ctx context.Context, ref *h.ElRef) (release func()) {
	s := getState(ctx)
	if s == nil || ref == nil {
		return func() {}
	}
	part := &trapPart{ref: ref}
	s.mu.Lock()
	s.trapParts = append(s.trapParts, part)
	s.mu.Unlock()
	s.refreshTraps()

	release = sync.OnceFunc(func() {
		s.mu.Lock()
		s.trapParts = slices.DeleteFunc(s.trapParts, func(p *trapPart) bool { return p == part })
		s.mu.Unlock()
		s.refreshTraps()
	})
	if o, ok := rx.OwnerFromContext(ctx); ok {
		o.OnCleanup(release)
	}
	return release
}

// partRefs returns the elements that belong to a trap besides its own: those of
// also, then the registered ones in the order they came.
func (s *runtimeState) partRefs(also []*h.ElRef) []*h.ElRef {
	refs := slices.Clone(also)
	if s == nil {
		return refs
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.trapParts {
		refs = append(refs, p.ref)
	}
	return refs
}

// watchTrapParts calls fn whenever a part is added or removed, until stop is
// called.
func (s *runtimeState) watchTrapParts(fn func()) (stop func()) {
	if s == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextTrapID++
	id := s.nextTrapID
	if s.trapRefresh == nil {
		s.trapRefresh = make(map[uint64]func())
	}
	s.trapRefresh[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.trapRefresh, id)
		s.mu.Unlock()
	}
}

func (s *runtimeState) refreshTraps() {
	s.mu.Lock()
	fns := make([]func(), 0, len(s.trapRefresh))
	for _, fn := range s.trapRefresh {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// nextTrapStop decides where Tab goes in a trap made of several parts, given
// how many focusable elements each part has. at is the part that holds the
// focus, or -1 when the focus is outside of the trap. It returns the part whose
// first element (last with back) gets the focus, or -1 when no part has any.
func nextTrapStop(counts []int, at int, back bool) int {
	n := len(counts)
	step, start := 1, at
	if back {
		step = n - 1
		if at < 0 {
			start = 0
		}
	}
	for i := 1; i <= n; i++ {
		k := (start + i*step + n) % n
		if counts[k] > 0 {
			return k
		}
	}
	return -1
}
