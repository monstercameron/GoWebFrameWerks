//go:build !js || !wasm

package a11y

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type platformState struct{}

func (platformState) dispose() {}

func platformAnnounce(_ context.Context, _ string, _ Politeness) {}

func platformFocusTrap(ctx context.Context, ref *h.ElRef, opts FocusTrapOpts) func() {
	s := getState(ctx)
	var rec *trapRecord
	if s != nil {
		s.mu.Lock()
		s.nextTrapID++
		rec = &trapRecord{
			id:   s.nextTrapID,
			ref:  ref,
			opts: opts,
		}
		if s.activeTraps == nil {
			s.activeTraps = make(map[uint64]*trapRecord)
		}
		s.activeTraps[rec.id] = rec
		s.mu.Unlock()
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			if s == nil || rec == nil {
				return
			}
			s.mu.Lock()
			rec.released = true
			if rec.opts.RestoreFocus {
				rec.restored = true
			}
			delete(s.activeTraps, rec.id)
			s.mu.Unlock()
		})
	}

	if o, ok := rx.OwnerFromContext(ctx); ok {
		o.OnCleanup(release)
	}
	return release
}

func platformMoveFocusOnRoute(ctx context.Context, targetSelector string) {
	sel := targetSelector
	if sel == "" {
		sel = "main, [role='main'], h1"
	}
	if s := getState(ctx); s != nil {
		s.mu.Lock()
		s.routeFocusMoves = append(s.routeFocusMoves, sel)
		s.mu.Unlock()
	}
}
