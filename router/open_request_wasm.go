//go:build js && wasm

package router

import (
	"strings"
	"syscall/js"
)

// openRequestType names the request to open an address of the app. The service
// worker of web/pwa posts it as a message when a notification is pressed, and
// web/device dispatches it as an event on window. Neither may import router.
const openRequestType = "fw-navigate"

// listenOpenRequests answers open requests until dispose. Without an answer the
// sender loads the address in full, so a page that cannot listen still works.
func (hc *historyController) listenOpenRequests() {
	hc.openFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			hc.handleOpenRequest(args[0])
		}
		return nil
	})
	hc.hasOpenFn = true
	hc.window.Call("addEventListener", openRequestType, hc.openFn)
	hc.workers = serviceWorkerContainer()
	if hc.workers.Type() == js.TypeObject {
		hc.workers.Call("addEventListener", "message", hc.openFn)
	}
}

// serviceWorkerContainer returns navigator.serviceWorker, or undefined where it
// is missing. Reading it throws in a sandboxed frame.
func serviceWorkerContainer() (sw js.Value) {
	defer func() {
		if recover() != nil {
			sw = js.Undefined()
		}
	}()
	nav := js.Global().Get("navigator")
	if nav.Type() != js.TypeObject {
		return js.Undefined()
	}
	sw = nav.Get("serviceWorker")
	if sw.Type() != js.TypeObject || sw.Get("addEventListener").Type() != js.TypeFunction {
		return js.Undefined()
	}
	return sw
}

func (hc *historyController) handleOpenRequest(ev js.Value) {
	isMessage := ev.Get("type").String() == "message"
	req := ev.Get("detail")
	if isMessage {
		req = ev.Get("data")
		if req.Type() != js.TypeObject {
			return
		}
		if typ := req.Get("type"); typ.Type() != js.TypeString || typ.String() != openRequestType {
			return
		}
	}
	if req.Type() != js.TypeObject {
		return
	}
	hc.mu.Lock()
	disposed := hc.disposed
	hc.mu.Unlock()
	if disposed {
		return
	}
	to, ok := "", false
	if raw := req.Get("url"); raw.Type() == js.TypeString {
		to, ok = hc.routeForURL(raw.String())
	}
	if isMessage {
		answerOpenRequest(ev, ok)
	}
	if !ok {
		return
	}
	// One router per page answers. The event's sender reads preventDefault.
	ev.Call("stopImmediatePropagation")
	if !isMessage {
		ev.Call("preventDefault")
	}
	cur := hc.rc.locSig.Peek()
	path, query, hash := parseRawURL(to)
	if formatURL(path, query, hash) == formatURL(cur.Path, cur.RawQuery, cur.Hash) {
		return
	}
	go hc.rc.navigateWithConfig(to, navConfig{scroll: true})
}

// answerOpenRequest tells the service worker whether the router took the address.
func answerOpenRequest(ev js.Value, ok bool) {
	ports := ev.Get("ports")
	if ports.Type() != js.TypeObject || ports.Length() == 0 {
		return
	}
	answer := js.Global().Get("Object").New()
	answer.Set("ok", ok)
	ports.Index(0).Call("postMessage", answer)
}

// routeForURL returns what Navigate takes for the absolute address raw. It
// reports false for another origin and for an address this router has no route
// for, such as a file the server sends.
func (hc *historyController) routeForURL(raw string) (to string, ok bool) {
	defer func() {
		// new URL throws on an address it cannot parse.
		if recover() != nil {
			to, ok = "", false
		}
	}()
	loc := hc.window.Get("location")
	u := js.Global().Get("URL").New(raw)
	// A blob: address reports the origin that made it, so check the scheme too.
	if u.Get("origin").String() != loc.Get("origin").String() || u.Get("protocol").String() != loc.Get("protocol").String() {
		return "", false
	}
	path, search, hash := u.Get("pathname").String(), u.Get("search").String(), u.Get("hash").String()
	if hc.mux != nil && hc.mux.HashMode() {
		// The route is in the fragment, and only of the document that is open.
		if path != loc.Get("pathname").String() || (search != "" && search != loc.Get("search").String()) {
			return "", false
		}
		to = strings.TrimPrefix(hash, "#")
		if to == "" {
			to = "/"
		}
	} else {
		// The router would read "//host/x" as an address of another site.
		if strings.HasPrefix(path, "//") {
			return "", false
		}
		to = path + search + hash
	}
	if hc.mux != nil {
		target, _, _ := parseRawURL(to)
		if route, _ := hc.mux.root.match(target); route == nil {
			return "", false
		}
	}
	return to, true
}
