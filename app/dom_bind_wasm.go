//go:build js && wasm

package app

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (st *serializeState) bindValueOnElement(ctx context.Context, el js.Value, bv view.BindValueItem, adopted bool) {
	bindValueDirect(ctx, st.rt, el, bv, adopted)
}

func (st *serializeState) bindCheckedOnElement(ctx context.Context, el js.Value, bc view.BindCheckedItem, adopted bool) {
	bindCheckedDirect(ctx, st.rt, el, bc, adopted)
}

func (st *serializeState) bindSelectOnElement(ctx context.Context, el js.Value, bs view.BindSelectItem, adopted bool, batchSt *serializeState) {
	if batchSt != nil {
		batchSt.postMount = append(batchSt.postMount, func() {
			bindSelectDirect(ctx, st.rt, el, bs, adopted)
		})
		return
	}
	bindSelectDirect(ctx, st.rt, el, bs, adopted)
}

func bindValueDirect(ctx context.Context, rt *wasmRuntime, el js.Value, bv view.BindValueItem, adopted bool) {
	composing := false
	rt.events.attachBindValue(
		ctx,
		el,
		func(target js.Value) {
			if composing || bv.Write == nil {
				return
			}
			bv.Write(jsString(target.Get("value")))
		},
		func() {
			composing = true
		},
		func(target js.Value) {
			composing = false
			if bv.Write != nil {
				bv.Write(jsString(target.Get("value")))
			}
		},
	)

	first := true
	rx.WatchSync(ctx, func(t *rx.Track) {
		if bv.Read == nil {
			return
		}
		next := bv.Read(t)
		if first && adopted {
			first = false
			return
		}
		wasFirst := first
		first = false
		if composing {
			return
		}
		if jsString(el.Get("value")) != next {
			el.Set("value", next)
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(el, "value")
			}
		}
	})
}

func bindCheckedDirect(ctx context.Context, rt *wasmRuntime, el js.Value, bc view.BindCheckedItem, adopted bool) {
	rt.events.attachBindChange(ctx, el, func(target js.Value) {
		if bc.Write != nil {
			bc.Write(jsBool(target.Get("checked")))
		}
	})

	first := true
	rx.WatchSync(ctx, func(t *rx.Track) {
		if bc.Read == nil {
			return
		}
		next := bc.Read(t)
		if first && adopted {
			first = false
			return
		}
		wasFirst := first
		first = false
		if jsBool(el.Get("checked")) != next {
			el.Set("checked", next)
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(el, "checked")
			}
		}
	})
}

func bindSelectDirect(ctx context.Context, rt *wasmRuntime, el js.Value, bs view.BindSelectItem, adopted bool) {
	rt.events.attachBindChange(ctx, el, func(target js.Value) {
		if bs.Write != nil {
			bs.Write(jsString(target.Get("value")))
		}
	})

	first := true
	rx.WatchSync(ctx, func(t *rx.Track) {
		if bs.Read == nil {
			return
		}
		next := bs.Read(t)
		if first && adopted {
			first = false
			return
		}
		wasFirst := first
		first = false
		if jsString(el.Get("value")) != next {
			el.Set("value", next)
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(el, "select")
			}
		}
	})
}

func setElementClass(el js.Value, cls string) {
	if !el.Get("namespaceURI").IsUndefined() && el.Get("namespaceURI").String() == svgNamespace {
		el.Call("setAttribute", "class", cls)
		return
	}
	el.Set("className", cls)
}

//go:noinline
func setBoolDOMAttr(el js.Value, name string, on bool) {
	prop := ""
	switch len(name) {
	case 4:
		if name == "open" || eqFoldASCII(name, "open") {
			prop = "open"
		}
	case 6:
		if name == "hidden" || eqFoldASCII(name, "hidden") {
			prop = "hidden"
		}
	case 7:
		if name == "checked" || eqFoldASCII(name, "checked") {
			prop = "checked"
		}
	case 8:
		switch {
		case name == "disabled" || eqFoldASCII(name, "disabled"):
			prop = "disabled"
		case name == "selected" || eqFoldASCII(name, "selected"):
			prop = "selected"
		case name == "readonly" || eqFoldASCII(name, "readonly"):
			prop = "readOnly"
		case name == "multiple" || eqFoldASCII(name, "multiple"):
			prop = "multiple"
		case name == "required" || eqFoldASCII(name, "required"):
			prop = "required"
		}
	}
	if prop != "" {
		el.Set(prop, on)
		return
	}
	if on {
		el.Call("setAttribute", name, "")
	} else {
		el.Call("removeAttribute", name)
	}
}
