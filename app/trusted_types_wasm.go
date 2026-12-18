//go:build js && wasm

package app

import (
	"sync"
	"syscall/js"
)

// TrustedTypesPolicyName is the W3C Trusted Types policy name created by the
// framework for internal template.innerHTML mounts.
const TrustedTypesPolicyName = "fw"

var (
	fwTTPolicyOnce sync.Once
	fwTTPolicy     js.Value
	fwTTCreateHTML js.Func
)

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

// fwTrustedHTMLPolicy lazily creates (once) the "fw" Trusted Types policy when
// window.trustedTypes.createPolicy is available. It never throws in sandboxed
// iframes or when a policy with the same name already exists.
func fwTrustedHTMLPolicy() js.Value {
	fwTTPolicyOnce.Do(func() {
		defer func() {
			if recover() != nil {
				fwTTPolicy = js.Undefined()
			}
		}()
		win := safeGetJS(js.Global(), "window")
		tt := safeGetJS(win, "trustedTypes")
		if jsNil(tt) {
			return
		}
		createPolicy := safeGetJS(tt, "createPolicy")
		if createPolicy.Type() != js.TypeFunction {
			return
		}
		objCtor := safeGetJS(js.Global(), "Object")
		if objCtor.Type() != js.TypeFunction {
			return
		}
		createHTMLFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if len(args) == 0 {
				return ""
			}
			return args[0]
		})
		rules := objCtor.New()
		rules.Set("createHTML", createHTMLFn)

		var policy js.Value
		created := false
		func() {
			defer func() {
				if recover() != nil {
					created = false
				}
			}()
			policy = tt.Call("createPolicy", TrustedTypesPolicyName, rules)
			created = !jsNil(policy)
		}()
		if created {
			fwTTCreateHTML = createHTMLFn
			fwTTPolicy = policy
			return
		}
		createHTMLFn.Release()
	})
	return fwTTPolicy
}

// setTemplateHTML assigns HTML to a <template> element's innerHTML, passing it
// through the "fw" Trusted Types policy when Trusted Types are available.
func setTemplateHTML(tpl js.Value, html string) {
	if jsNil(tpl) {
		return
	}
	if policy := fwTrustedHTMLPolicy(); !jsNil(policy) {
		tpl.Set("innerHTML", policy.Call("createHTML", html))
		return
	}
	tpl.Set("innerHTML", html)
}
