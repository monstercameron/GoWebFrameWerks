//go:build js && wasm

package device

import (
	"strings"
	"syscall/js"
)

// openRequestType is the event that asks the page's router to open an address.
// package router listens for it; web/device may not import router.
const openRequestType = "fw-navigate"

// resolveNotificationURL returns the absolute address of raw, or
// ErrInvalidNotificationURL when it is not one of this origin. A page can move
// between showing the notification and the press, so the address is fixed here.
func resolveNotificationURL(raw string) (string, error) {
	loc, err := safeGetJS(nil, "location")
	if err != nil || loc.Type() != js.TypeObject {
		return "", ErrUnavailable
	}
	urlCtor, err := safeGetJS(nil, "URL")
	if err != nil || urlCtor.Type() != js.TypeFunction {
		return "", ErrUnavailable
	}
	href, basePath := notificationBase(loc)
	u, err := safeNewDeviceJS(urlCtor, raw, href)
	if err != nil {
		return "", ErrInvalidNotificationURL
	}
	origin := u.Get("origin").String()
	// A blob: address reports the origin that made it, so check the scheme too.
	if origin != loc.Get("origin").String() || u.Get("protocol").String() != loc.Get("protocol").String() {
		return "", ErrInvalidNotificationURL
	}
	path := u.Get("pathname").String()
	if raw[0] == '/' && !strings.HasPrefix(path+"/", basePath) {
		path = basePath + path[1:]
	}
	return origin + path + u.Get("search").String() + u.Get("hash").String(), nil
}

// notificationBase returns what an address is resolved against and the base path
// of the app: the directory of the page's <base href>, or "/" without one.
func notificationBase(loc js.Value) (href, basePath string) {
	href, basePath = loc.Get("href").String(), "/"
	doc, err := safeGetJS(nil, "document")
	if err != nil || !hasJSFunction(doc, "querySelector") {
		return href, basePath // a worker has no document
	}
	base, err := safeCallDeviceJS(doc, "querySelector", "base[href]")
	if err != nil || base.Type() != js.TypeObject {
		return href, basePath
	}
	baseHref := base.Get("href").String()
	dir, err := safeNewDeviceJS(js.Global().Get("URL"), "./", baseHref)
	if err != nil || dir.Get("origin").String() != loc.Get("origin").String() {
		return href, basePath // a base on another host serves files, not the app
	}
	return baseHref, dir.Get("pathname").String()
}

// openNotificationURL brings this window to the front and opens url in it:
// through the router when there is one that has the route, and with a full load
// otherwise.
func openNotificationURL(url string) {
	win := js.Global()
	if hasJSFunction(win, "focus") {
		_, _ = safeCallDeviceJS(win, "focus")
	}
	if eventCtor := win.Get("CustomEvent"); eventCtor.Type() == js.TypeFunction && hasJSFunction(win, "dispatchEvent") {
		detail := win.Get("Object").New()
		detail.Set("url", url)
		init := win.Get("Object").New()
		init.Set("detail", detail)
		init.Set("cancelable", true)
		ev := eventCtor.New(openRequestType, init)
		if notHandled, err := safeCallDeviceJS(win, "dispatchEvent", ev); err == nil && !notHandled.Bool() {
			return
		}
	}
	loc := win.Get("location")
	if loc.Get("href").String() != url {
		_, _ = safeCallDeviceJS(loc, "assign", url)
	}
}
