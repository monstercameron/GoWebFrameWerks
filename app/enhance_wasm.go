//go:build js && wasm

package app

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func enhanceImpl(ctx context.Context, selector string, fn func(elCtx context.Context, el *h.ElRef), cfg enhanceConfig) (int, func()) {
	doc := safeGetJS(js.Global(), "document")
	if jsNil(doc) {
		return 0, func() {}
	}
	parentOwner, _ := rx.OwnerFromContext(ctx)
	margin := parseRootMargin(cfg.rootMargin)
	var (
		disposers []func()
		closed    bool
		// seen holds every element a live Enhance has already handled, so a
		// rescan never enhances the same element twice. A WeakSet lets
		// removed nodes be collected.
		seen js.Value
	)
	if cfg.live {
		seen = js.Global().Get("WeakSet").New()
	}

	enhanceOne := func(el js.Value) {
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
		ref.Bind(wasmel.New(el))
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

		switch {
		case len(cfg.interactionEvents) == 0 && !cfg.onViewport:
			activate()
		case cfg.onViewport && elementInViewport(doc, el, margin):
			// Already on screen: enhance now, in this task, rather than after
			// the observer's first callback.
			activate()
		default:
			attachEnhanceTriggers(el, cfg, activate, addLazy)
		}

		disposers = append(disposers, func() {
			disposed.Store(true)
			clearLazy()
			childOwner.Dispose()
		})
	}

	// scan enhances each matched element not handled yet and reports how many
	// it handled. A failing selector matches nothing rather than panicking.
	scan := func() int {
		if closed {
			return 0
		}
		var nodeList js.Value
		ok := false
		func() {
			defer func() {
				if recover() != nil {
					ok = false
				}
			}()
			nodeList = doc.Call("querySelectorAll", selector)
			ok = !jsNil(nodeList)
		}()
		if !ok {
			return 0
		}
		n := jsInt(nodeList.Get("length"))
		count := 0
		for i := 0; i < n; i++ {
			el := nodeList.Index(i)
			if jsNil(el) {
				continue
			}
			if cfg.live {
				if jsBool(seen.Call("has", el)) {
					continue
				}
				seen.Call("add", el)
			}
			enhanceOne(el)
			count++
		}
		return count
	}

	count := scan()
	if cfg.live {
		disposers = append(disposers, observeDocumentForLive(doc, func() {
			defer func() { _ = recover() }()
			scan()
		}))
	}

	var disposeOnce sync.Once
	dispose := func() {
		disposeOnce.Do(func() {
			closed = true
			for _, d := range disposers {
				d()
			}
		})
	}
	return count, dispose
}

// observeDocumentForLive watches the document for DOM changes and calls rescan
// after each batch. It returns the function that disconnects the observer. When
// MutationObserver is unavailable, nothing is observed and the function does
// nothing.
func observeDocumentForLive(doc js.Value, rescan func()) func() {
	ctor := safeGetJS(js.Global(), "MutationObserver")
	if ctor.Type() != js.TypeFunction {
		return func() {}
	}
	var (
		mo   js.Value
		cb   js.Func
		once sync.Once
	)
	stop := func() {
		once.Do(func() {
			defer func() { _ = recover() }()
			if !jsNil(mo) {
				mo.Call("disconnect")
			}
			cb.Release()
		})
	}
	cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		rescan()
		return nil
	})
	opts := js.Global().Get("Object").New()
	opts.Set("childList", true)
	opts.Set("subtree", true)
	created := false
	func() {
		defer func() {
			if recover() != nil {
				created = false
			}
		}()
		mo = ctor.New(cb)
		mo.Call("observe", doc, opts)
		created = true
	}()
	if !created {
		stop()
		return func() {}
	}
	return stop
}

// elementInViewport reports whether el overlaps the viewport grown by margin,
// using its current layout. A failed layout read counts as not in view, so the
// observer still decides.
func elementInViewport(doc js.Value, el js.Value, margin viewportMargin) bool {
	inView := false
	func() {
		defer func() { _ = recover() }()
		docEl := doc.Get("documentElement")
		rect := el.Call("getBoundingClientRect")
		r := viewportRect{
			top:    jsFloat(rect.Get("top")),
			right:  jsFloat(rect.Get("right")),
			bottom: jsFloat(rect.Get("bottom")),
			left:   jsFloat(rect.Get("left")),
		}
		inView = intersectsViewport(r, jsFloat(docEl.Get("clientWidth")), jsFloat(docEl.Get("clientHeight")), margin)
	}()
	return inView
}

// attachEnhanceTriggers wires the interaction events and the viewport observer
// that eventually call activate. Each listener and observer is registered
// through addLazy so disposing the element removes it. When nothing can be
// attached, it activates at once so the element is never left unenhanced.
func attachEnhanceTriggers(el js.Value, cfg enhanceConfig, activate func(), addLazy func(func())) {
	attachedAny := false
	for _, evName := range cfg.interactionEvents {
		name := evName
		var cb js.Func
		var once sync.Once
		opts := js.Global().Get("Object").New()
		opts.Set("once", true)
		opts.Set("passive", true)
		cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			activate()
			return nil
		})
		remove := func() {
			once.Do(func() {
				defer func() { _ = recover() }()
				el.Call("removeEventListener", name, cb, opts)
				cb.Release()
			})
		}
		el.Call("addEventListener", name, cb, opts)
		addLazy(remove)
		attachedAny = true
	}
	if cfg.onViewport {
		ctor := safeGetJS(js.Global(), "IntersectionObserver")
		if ctor.Type() == js.TypeFunction {
			var (
				obsOnce sync.Once
				obs     js.Value
				obsCB   js.Func
			)
			cleanupObs := func() {
				obsOnce.Do(func() {
					defer func() { _ = recover() }()
					if !jsNil(obs) {
						obs.Call("disconnect")
					}
					obsCB.Release()
				})
			}
			obsCB = js.FuncOf(func(_ js.Value, args []js.Value) any {
				defer func() { _ = recover() }()
				if len(args) == 0 {
					return nil
				}
				entries := args[0]
				cnt := jsInt(entries.Get("length"))
				for j := 0; j < cnt; j++ {
					entry := entries.Index(j)
					if jsBool(entry.Get("isIntersecting")) || jsFloat(entry.Get("intersectionRatio")) > 0 {
						cleanupObs()
						activate()
						return nil
					}
				}
				return nil
			})
			obsOpts := js.Global().Get("Object").New()
			if cfg.rootMargin != "" {
				obsOpts.Set("rootMargin", cfg.rootMargin)
			}
			created := false
			func() {
				defer func() {
					if recover() != nil {
						created = false
					}
				}()
				obs = ctor.New(obsCB, obsOpts)
				obs.Call("observe", el)
				created = true
			}()
			if created {
				addLazy(cleanupObs)
				attachedAny = true
			} else {
				cleanupObs()
			}
		}
	}
	if !attachedAny {
		activate()
	}
}
