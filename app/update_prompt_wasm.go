//go:build js && wasm

package app

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

type platformUpdatePrompt struct {
	bannerEl  js.Value
	msgEl     js.Value
	btnEl     js.Value
	clickFunc js.Func
	hasClick  bool
}

func newPlatformUpdatePrompt(_ string) *platformUpdatePrompt {
	return &platformUpdatePrompt{}
}

func dispatchUpdateAvailableEvent(info BuildUpdateInfo) (notPrevented bool) {
	notPrevented = true
	defer func() {
		if recover() != nil {
			notPrevented = true
		}
	}()

	g := js.Global()
	if jsNil(g) {
		return true
	}
	win, p := jsutil.SafeGet(g, "window")
	if p != nil || jsNil(win) {
		win = g
	}
	dispatchFn, p := jsutil.SafeGet(win, "dispatchEvent")
	if p != nil || dispatchFn.Type() != js.TypeFunction {
		return true
	}

	objCtor, p := jsutil.SafeGet(g, "Object")
	if p != nil || objCtor.Type() != js.TypeFunction {
		return true
	}

	detail := objCtor.New()
	detail.Set("clientBuild", info.ClientBuild)
	detail.Set("serverBuild", info.ServerBuild)
	detail.Set("reloadMaxSeconds", info.ReloadMaxSeconds)
	detail.Set("required", info.Required)
	detail.Set("statusCode", info.StatusCode)

	initDict := objCtor.New()
	initDict.Set("cancelable", true)
	initDict.Set("bubbles", false)
	initDict.Set("detail", detail)

	var ev js.Value
	if ceCtor, p := jsutil.SafeGet(g, "CustomEvent"); p == nil && ceCtor.Type() == js.TypeFunction {
		ev = ceCtor.New("fw:update-available", initDict)
	} else if evCtor, p := jsutil.SafeGet(g, "Event"); p == nil && evCtor.Type() == js.TypeFunction {
		ev = evCtor.New("fw:update-available", initDict)
	} else {
		return true
	}

	res := win.Call("dispatchEvent", ev)
	if res.Type() == js.TypeBoolean {
		return res.Bool()
	}
	return true
}

func (u *platformUpdatePrompt) show(msg string, onReload func()) {
	defer func() {
		_ = recover()
	}()

	g := js.Global()
	if jsNil(g) {
		return
	}
	doc, p := jsutil.SafeGet(g, "document")
	if p != nil || jsNil(doc) {
		return
	}
	body, p := jsutil.SafeGet(doc, "body")
	if p != nil || jsNil(body) {
		return
	}

	if !jsNil(u.bannerEl) {
		if !jsNil(u.msgEl) {
			u.msgEl.Set("textContent", msg)
		}
		return
	}

	banner := doc.Call("createElement", "div")
	banner.Call("setAttribute", "role", "status")
	banner.Call("setAttribute", "aria-live", "polite")
	banner.Call("setAttribute", "aria-atomic", "true")
	banner.Call("setAttribute", "data-fw-update-banner", "1")

	st := banner.Get("style")
	if !jsNil(st) {
		st.Set("position", "fixed")
		st.Set("bottom", "16px")
		st.Set("right", "16px")
		st.Set("zIndex", "2147483647")
		st.Set("display", "flex")
		st.Set("alignItems", "center")
		st.Set("gap", "12px")
		st.Set("padding", "10px 14px")
		st.Set("borderRadius", "8px")
		st.Set("backgroundColor", "#111827")
		st.Set("color", "#f9fafb")
		st.Set("boxShadow", "0 8px 24px rgba(0, 0, 0, 0.24)")
		st.Set("fontFamily", "system-ui, -apple-system, sans-serif")
		st.Set("fontSize", "14px")
	}

	msgEl := doc.Call("createElement", "span")
	msgEl.Set("textContent", msg)

	btn := doc.Call("createElement", "button")
	btn.Call("setAttribute", "type", "button")
	btn.Set("textContent", "Reload")

	bst := btn.Get("style")
	if !jsNil(bst) {
		bst.Set("padding", "4px 10px")
		bst.Set("borderRadius", "6px")
		bst.Set("border", "1px solid rgba(255, 255, 255, 0.35)")
		bst.Set("backgroundColor", "#2563eb")
		bst.Set("color", "#ffffff")
		bst.Set("cursor", "pointer")
		bst.Set("fontSize", "13px")
		bst.Set("fontWeight", "600")
	}

	clickFunc := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		if onReload != nil {
			onReload()
		}
		return nil
	})
	btn.Call("addEventListener", "click", clickFunc)

	banner.Call("appendChild", msgEl)
	banner.Call("appendChild", btn)
	body.Call("appendChild", banner)

	u.bannerEl = banner
	u.msgEl = msgEl
	u.btnEl = btn
	u.clickFunc = clickFunc
	u.hasClick = true
}

func (u *platformUpdatePrompt) close() {
	defer func() {
		_ = recover()
	}()

	if u.hasClick {
		if !jsNil(u.btnEl) {
			u.btnEl.Call("removeEventListener", "click", u.clickFunc)
		}
		u.clickFunc.Release()
		u.hasClick = false
	}
	if !jsNil(u.bannerEl) {
		parent := u.bannerEl.Get("parentNode")
		if !jsNil(parent) {
			parent.Call("removeChild", u.bannerEl)
		}
		u.bannerEl = js.Undefined()
		u.msgEl = js.Undefined()
		u.btnEl = js.Undefined()
	}
}

func triggerUpdateReload() {
	defer func() {
		_ = recover()
	}()
	g := js.Global()
	if jsNil(g) {
		return
	}
	win, p := jsutil.SafeGet(g, "window")
	if p != nil || jsNil(win) {
		return
	}
	loc, p := jsutil.SafeGet(win, "location")
	if p != nil || jsNil(loc) {
		return
	}
	reloadFn, p := jsutil.SafeGet(loc, "reload")
	if p != nil || reloadFn.Type() != js.TypeFunction {
		return
	}
	loc.Call("reload")
}
