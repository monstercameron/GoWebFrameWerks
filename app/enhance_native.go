//go:build !js || !wasm

package app

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func enhanceImpl(ctx context.Context, selector string, fn func(elCtx context.Context, el *h.ElRef), cfg enhanceConfig) (int, func()) {
	root, ok := enhanceRootFromContext(ctx)
	if !ok {
		return 0, func() {}
	}
	handles := root.QueryAllHandles(selector)
	if len(handles) == 0 {
		return 0, func() {}
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	disposers := make([]func(), 0, len(handles))

	for _, handle := range handles {
		if handle == nil {
			continue
		}
		var (
			childOwner *rx.Owner
			elCtx      context.Context
		)
		if parentOwner != nil {
			childOwner = parentOwner.NewChild()
			elCtx = rx.WithOwner(ctx, childOwner)
		} else {
			elCtx, childOwner = rx.NewRootContext(ctx)
		}

		ref := &h.ElRef{}
		ref.Bind(handle)
		childOwner.OnCleanup(func() {
			ref.Bind(nil)
		})

		var (
			disposed atomic.Bool
			actOnce  sync.Once
			lazyMu   sync.Mutex
			lazyOff  []func()
		)
		clearLazy := func() {
			lazyMu.Lock()
			list := lazyOff
			lazyOff = nil
			lazyMu.Unlock()
			for _, off := range list {
				if off != nil {
					off()
				}
			}
		}
		addLazy := func(off func()) {
			if off == nil {
				return
			}
			lazyMu.Lock()
			if disposed.Load() {
				lazyMu.Unlock()
				off()
				return
			}
			lazyOff = append(lazyOff, off)
			lazyMu.Unlock()
		}
		childOwner.OnCleanup(func() {
			disposed.Store(true)
			clearLazy()
		})

		activate := func() {
			if disposed.Load() {
				return
			}
			actOnce.Do(func() {
				clearLazy()
				if disposed.Load() {
					return
				}
				fn(elCtx, ref)
			})
		}

		if len(cfg.interactionEvents) == 0 {
			// No interaction deferral: run immediately (on native hosts without a
			// browser viewport, EnhanceOnViewport falls back gracefully to eager activation).
			activate()
		} else if qh, ok := handle.(view.DOMQueryHandle); ok && qh != nil {
			for _, evName := range cfg.interactionEvents {
				off := qh.AddListener(evName, func(_ view.EventData) {
					activate()
				}, false)
				addLazy(off)
			}
		} else {
			activate()
		}

		disposers = append(disposers, func() {
			disposed.Store(true)
			clearLazy()
			childOwner.Dispose()
		})
	}

	var disposeOnce sync.Once
	dispose := func() {
		disposeOnce.Do(func() {
			for _, d := range disposers {
				d()
			}
		})
	}
	return len(disposers), dispose
}
