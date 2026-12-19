//go:build js && wasm

package router

import (
	"context"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

const (
	isWasmRuntime = true

	errSessionStorageUnavailable routerConstError = "router: window.sessionStorage unavailable"
	errSessionStorageWriteFailed routerConstError = "router: window.sessionStorage write failed"
)

var (
	prefetchMu     sync.Mutex
	prefetchedURLs map[string]struct{}
)

type sessionStorageHandoffStore struct{}

func defaultHandoffStore() HandoffStore {
	return sessionStorageHandoffStore{}
}

func browserSessionStorage() (js.Value, bool) {
	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() {
		return js.Undefined(), false
	}
	ss, panicVal := jsutil.SafeGet(win, "sessionStorage")
	if panicVal != nil || ss.IsUndefined() || ss.IsNull() {
		return js.Undefined(), false
	}
	return ss, true
}

func (sessionStorageHandoffStore) Get(key string) (val string, ok bool) {
	defer func() {
		if recover() != nil {
			val = ""
			ok = false
		}
	}()
	ss, avail := browserSessionStorage()
	if !avail {
		return "", false
	}
	v := ss.Call("getItem", key)
	if v.IsUndefined() || v.IsNull() {
		return "", false
	}
	return v.String(), true
}

func (sessionStorageHandoffStore) Set(key, value string) (err error) {
	defer func() {
		if recover() != nil {
			err = errSessionStorageWriteFailed
		}
	}()
	ss, avail := browserSessionStorage()
	if !avail {
		return errSessionStorageUnavailable
	}
	ss.Call("setItem", key, value)
	return nil
}

func (sessionStorageHandoffStore) Delete(key string) {
	defer func() { _ = recover() }()
	ss, avail := browserSessionStorage()
	if !avail {
		return
	}
	ss.Call("removeItem", key)
}

func prefetchBinaryPlatform(safeURL string) (err error) {
	defer func() { _ = recover() }()

	prefetchMu.Lock()
	if _, exists := prefetchedURLs[safeURL]; exists {
		prefetchMu.Unlock()
		return nil
	}
	prefetchMu.Unlock()

	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return nil
	}
	head := doc.Get("head")
	if head.IsUndefined() || head.IsNull() {
		return nil
	}

	existing := doc.Call("querySelectorAll", `link[rel="preload"]`)
	if !existing.IsUndefined() && !existing.IsNull() {
		count := existing.Get("length").Int()
		for i := 0; i < count; i++ {
			el := existing.Index(i)
			if el.IsUndefined() || el.IsNull() {
				continue
			}
			href := el.Call("getAttribute", "href")
			if href.Type() == js.TypeString && href.String() == safeURL {
				prefetchMu.Lock()
				if prefetchedURLs == nil {
					prefetchedURLs = make(map[string]struct{})
				}
				prefetchedURLs[safeURL] = struct{}{}
				prefetchMu.Unlock()
				return nil
			}
		}
	}

	link := doc.Call("createElement", "link")
	link.Call("setAttribute", "rel", "preload")
	link.Call("setAttribute", "as", "fetch")
	link.Call("setAttribute", "crossorigin", "anonymous")
	link.Call("setAttribute", "href", safeURL)
	link.Call("setAttribute", "data-fw-prefetch", "1")
	head.Call("appendChild", link)

	prefetchMu.Lock()
	if prefetchedURLs == nil {
		prefetchedURLs = make(map[string]struct{})
	}
	prefetchedURLs[safeURL] = struct{}{}
	prefetchMu.Unlock()
	return nil
}

func defaultLazyNavigate(_ context.Context, targetURL string) {
	defer func() { _ = recover() }()
	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() {
		return
	}
	loc := win.Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return
	}
	loc.Call("assign", targetURL)
}
