//go:build js && wasm

package interop

import (
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const customElementIDProp = "__fwCustomElementID"

var (
	ceIDSeq        atomic.Uint64
	ceInstancesMu  sync.Mutex
	ceInstances    map[uint64]*customElementInstance
	ceRetainedFunc []js.Func
	ceRetainedMu   sync.Mutex
)

func retainCEFunc(fn js.Func) js.Func {
	ceRetainedMu.Lock()
	ceRetainedFunc = append(ceRetainedFunc, fn)
	ceRetainedMu.Unlock()
	return fn
}

func instanceIDOf(el js.Value) (uint64, bool) {
	v := el.Get(customElementIDProp)
	if v.IsUndefined() || v.IsNull() || v.Type() != js.TypeNumber {
		return 0, false
	}
	f := v.Float()
	if f <= 0 {
		return 0, false
	}
	return uint64(f), true
}

// defineCustomElementPlatform registers a Strict-CSP HTMLElement subclass
// with window.customElements.define using Reflect.construct and
// Object.setPrototypeOf (zero eval, zero new Function).
func defineCustomElementPlatform(def *customElementDef) error {
	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return errcode.New(errcode.SecCSPViolation, "interop: js global is unavailable for customElements.define", nil)
	}
	registry := g.Get("customElements")
	if registry.IsUndefined() || registry.IsNull() || registry.Get("define").Type() != js.TypeFunction {
		return errcode.New(errcode.SecCSPViolation, "interop: customElements registry is unavailable", nil)
	}
	htmlEl := g.Get("HTMLElement")
	if htmlEl.IsUndefined() || htmlEl.IsNull() {
		return errcode.New(errcode.SecCSPViolation, "interop: HTMLElement constructor is unavailable", nil)
	}
	reflectObj := g.Get("Reflect")
	if reflectObj.IsUndefined() || reflectObj.IsNull() || reflectObj.Get("construct").Type() != js.TypeFunction {
		return errcode.New(errcode.SecCSPViolation, "interop: Reflect.construct is unavailable", nil)
	}
	objCtor := g.Get("Object")
	if objCtor.IsUndefined() || objCtor.IsNull() {
		return errcode.New(errcode.SecCSPViolation, "interop: Object global is unavailable", nil)
	}

	existing := registry.Call("get", def.tag)
	if !existing.IsUndefined() && !existing.IsNull() {
		return errcode.New(errcode.AppInvalidConfig, "interop: custom element already defined: "+def.tag, nil)
	}

	emptyArgs := g.Get("Array").New()
	var ctor js.Func
	ctor = retainCEFunc(js.FuncOf(func(_ js.Value, _ []js.Value) any {
		return reflectObj.Call("construct", htmlEl, emptyArgs, ctor.Value)
	}))

	proto := ctor.Value.Get("prototype")
	objCtor.Call("setPrototypeOf", proto, htmlEl.Get("prototype"))
	objCtor.Call("setPrototypeOf", ctor.Value, htmlEl)

	if len(def.opts.ObservedAttributes) > 0 {
		obsArr := g.Get("Array").New(len(def.opts.ObservedAttributes))
		for i, name := range def.opts.ObservedAttributes {
			obsArr.SetIndex(i, name)
		}
		obsGetter := retainCEFunc(js.FuncOf(func(_ js.Value, _ []js.Value) any {
			return obsArr
		}))
		desc := objCtor.New()
		desc.Set("get", obsGetter)
		objCtor.Call("defineProperty", ctor.Value, "observedAttributes", desc)
	}

	connected := retainCEFunc(js.FuncOf(func(this js.Value, _ []js.Value) any {
		if id, ok := instanceIDOf(this); ok {
			ceInstancesMu.Lock()
			_, exists := ceInstances[id]
			ceInstancesMu.Unlock()
			if exists {
				return nil
			}
		}

		initial := make(map[string]string, len(def.opts.ObservedAttributes))
		if this.Get("getAttribute").Type() == js.TypeFunction {
			for _, attr := range def.opts.ObservedAttributes {
				v := this.Call("getAttribute", attr)
				if !v.IsUndefined() && !v.IsNull() {
					initial[attr] = v.String()
				}
			}
		}

		host := any(this)
		if def.opts.ShadowDOM && this.Get("attachShadow").Type() == js.TypeFunction {
			sr := this.Get("shadowRoot")
			if sr.IsUndefined() || sr.IsNull() {
				init := objCtor.New()
				init.Set("mode", def.opts.ShadowMode)
				sr = this.Call("attachShadow", init)
			}
			host = sr
		}

		inst := newCustomElementInstance(def, host, initial)
		id := ceIDSeq.Add(1)
		ceInstancesMu.Lock()
		if ceInstances == nil {
			ceInstances = make(map[uint64]*customElementInstance)
		}
		ceInstances[id] = inst
		ceInstancesMu.Unlock()
		this.Set(customElementIDProp, float64(id))
		return nil
	}))

	attrChanged := retainCEFunc(js.FuncOf(func(this js.Value, args []js.Value) any {
		if len(args) < 3 {
			return nil
		}
		id, ok := instanceIDOf(this)
		if !ok {
			return nil
		}
		ceInstancesMu.Lock()
		inst := ceInstances[id]
		ceInstancesMu.Unlock()
		if inst == nil {
			return nil
		}
		name := args[0].String()
		val := ""
		if !args[2].IsUndefined() && !args[2].IsNull() {
			val = args[2].String()
		}
		inst.setAttr(name, val)
		return nil
	}))

	disconnected := retainCEFunc(js.FuncOf(func(this js.Value, _ []js.Value) any {
		id, ok := instanceIDOf(this)
		if !ok {
			return nil
		}
		ceInstancesMu.Lock()
		inst := ceInstances[id]
		delete(ceInstances, id)
		ceInstancesMu.Unlock()
		this.Delete(customElementIDProp)
		if inst != nil {
			inst.disconnect()
		}
		return nil
	}))

	proto.Set("connectedCallback", connected)
	proto.Set("attributeChangedCallback", attrChanged)
	proto.Set("disconnectedCallback", disconnected)

	var defineErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				defineErr = recoverToPanicError(r)
			}
		}()
		registry.Call("define", def.tag, ctor.Value)
	}()
	return defineErr
}
