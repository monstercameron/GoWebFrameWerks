//go:build js && wasm

package app

import (
	"syscall/js"
)

// TrustedTypesPolicyName is the W3C Trusted Types policy name created by the
// framework for internal template.innerHTML mounts.
const TrustedTypesPolicyName = "fw"

// fwTTSlot is the window property shared by every framework creator of the
// "fw" Trusted Types policy (AutoBridgeScript, ServerIslandScript,
// BoostScript, the loader and this file). The policy is created at most once
// per page; a strict policy without allow-duplicates rejects a second
// createPolicy("fw").
const fwTTSlot = "__FW_TT__"

func safeGetJS(obj js.Value, prop string) (val js.Value) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
		}
	}()
	if jsNil(obj) {
		return js.Undefined()
	}
	return obj.Get(prop)
}

// fwTrustedHTMLPolicy returns the shared "fw" Trusted Types policy, reusing
// window.__FW_TT__ when another script already created it and publishing the
// policy there otherwise. It returns an undefined value when Trusted Types are
// unavailable or the policy cannot be created (sandboxed iframes, a duplicate
// name rejected by the page CSP).
//
// The createHTML rule is the built-in String function: an identity transform
// for HTML strings that needs no js.Func, so no Wasm re-entry per mount.
func fwTrustedHTMLPolicy(jg *jsGlobals) js.Value {
	if !jg.ttPolicy.IsUndefined() && !jg.ttPolicy.IsNull() {
		return jg.ttPolicy
	}
	win := safeGetJS(js.Global(), "window")
	if shared := safeGetJS(win, fwTTSlot); !jsNil(shared) {
		jg.ttPolicy = shared
		return jg.ttPolicy
	}
	tt := safeGetJS(win, "trustedTypes")
	if jsNil(tt) {
		return js.Undefined()
	}
	createPolicy := safeGetJS(tt, "createPolicy")
	if createPolicy.Type() != js.TypeFunction {
		return js.Undefined()
	}
	objCtor := safeGetJS(js.Global(), "Object")
	strCtor := safeGetJS(js.Global(), "String")
	if objCtor.Type() != js.TypeFunction || strCtor.Type() != js.TypeFunction {
		return js.Undefined()
	}
	func() {
		defer func() {
			if recover() != nil {
				jg.ttPolicy = js.Undefined()
			}
		}()
		rules := objCtor.New()
		rules.Set("createHTML", strCtor)
		policy := tt.Call("createPolicy", TrustedTypesPolicyName, rules)
		if jsNil(policy) {
			return
		}
		jg.ttPolicy = policy
		win.Set(fwTTSlot, policy)
	}()
	if jsNil(jg.ttPolicy) {
		// Another creator may have won the race and published the slot.
		jg.ttPolicy = safeGetJS(win, fwTTSlot)
	}
	return jg.ttPolicy
}

// resolveTemplateHTMLSetter locates the innerHTML accessor setter by walking
// tpl's prototype chain, and caches it on jg for setTemplateHTMLCached. It
// returns false when innerHTML is a plain data property or an instance-level
// accessor (no shareable accessor to guard).
func resolveTemplateHTMLSetter(jg *jsGlobals, tpl js.Value) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	objCtor := js.Global().Get("Object")
	for o, depth := tpl, 0; !jsNil(o) && depth < 8; depth++ {
		desc := objCtor.Call("getOwnPropertyDescriptor", o, "innerHTML")
		if !jsNil(desc) {
			setter := desc.Get("set")
			// An accessor owned by the element itself (depth 0) may close over
			// per-element state, so it is only safe to share when it lives on a
			// prototype, as every real browser's innerHTML accessor does.
			if depth > 0 && setter.Type() == js.TypeFunction {
				jg.ttHTMLSetter = setter
				return true
			}
			break
		}
		o = objCtor.Call("getPrototypeOf", o)
	}
	jg.ttHTMLSetter = js.Undefined()
	return false
}

// setTemplateHTML assigns HTML to a <template> element's innerHTML through the
// shared "fw" Trusted Types policy when available. It re-resolves the native
// setter, so call it once per runtime (the capability probe); hot paths use
// setTemplateHTMLCached. A Trusted Types rejection panics with a recoverable
// js.Error instead of crashing the Wasm runtime.
func setTemplateHTML(jg *jsGlobals, tpl js.Value, html string) {
	if jsNil(tpl) {
		return
	}
	jg.ttPolicy = js.Undefined()
	resolveTemplateHTMLSetter(jg, tpl)
	setTemplateHTMLCached(jg, tpl, html)
}

// setTemplateHTMLCached is the hot-path variant of setTemplateHTML. It costs
// one JS boundary crossing (the guarded setter call), the same as the former
// direct property set, plus the policy createHTML call when Trusted Types are
// enforced.
func setTemplateHTMLCached(jg *jsGlobals, tpl js.Value, html string) {
	if jsNil(tpl) {
		return
	}
	var arg any = html
	if policy := fwTrustedHTMLPolicy(jg); !jsNil(policy) {
		arg = policy.Call("createHTML", html)
	}
	if jg.ttHTMLSetter.Type() == js.TypeFunction {
		jg.ttHTMLSetter.Call("call", tpl, arg)
		return
	}
	tpl.Set("innerHTML", arg)
}
