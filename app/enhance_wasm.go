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
		return 0, func() {}
	}
	n := jsInt(nodeList.Get("length"))
	if n == 0 {
		return 0, func() {}
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	disposers := make([]func(), 0, n)

	for i := 0; i < n; i++ {
		el := nodeList.Index(i)
		if jsNil(el) {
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

		if len(cfg.interactionEvents) == 0 && !cfg.onViewport {
			activate()
		} else {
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
