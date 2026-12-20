//go:build js && wasm

package app

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// docAttrFake is a document with html and body elements that record attributes
// in Go, enough for headManager's attribute bindings.
type docAttrFake struct {
	doc   js.Value
	attrs map[string]map[string]string
	fns   []js.Func
}

func newDocAttrFake(t *testing.T, htmlAttrs, bodyAttrs map[string]string) *docAttrFake {
	t.Helper()
	f := &docAttrFake{attrs: map[string]map[string]string{"html": {}, "body": {}}}
	for k, v := range htmlAttrs {
		f.attrs["html"][k] = v
	}
	for k, v := range bodyAttrs {
		f.attrs["body"][k] = v
	}
	t.Cleanup(func() {
		for _, fn := range f.fns {
			fn.Release()
		}
	})
	f.doc = js.Global().Get("Object").New()
	for _, name := range []string{"html", "body"} {
		el := js.Global().Get("Object").New()
		store := f.attrs[name]
		el.Set("setAttribute", f.fn(func(args []js.Value) any {
			store[args[0].String()] = args[1].String()
			return nil
		}))
		el.Set("removeAttribute", f.fn(func(args []js.Value) any {
			delete(store, args[0].String())
			return nil
		}))
		el.Set("hasAttribute", f.fn(func(args []js.Value) any {
			_, ok := store[args[0].String()]
			return ok
		}))
		el.Set("getAttribute", f.fn(func(args []js.Value) any {
			return store[args[0].String()]
		}))
		if name == "html" {
			f.doc.Set("documentElement", el)
		} else {
			f.doc.Set("body", el)
		}
	}
	return f
}

func (f *docAttrFake) fn(fn func(args []js.Value) any) js.Func {
	jf := js.FuncOf(func(_ js.Value, args []js.Value) any { return fn(args) })
	f.fns = append(f.fns, jf)
	return jf
}

// has reports whether the element named target carries the attribute, and its value.
func (f *docAttrFake) has(target, name string) (string, bool) {
	v, ok := f.attrs[target][name]
	return v, ok
}

// directive applies an h item through the same path the runtime uses.
func docAttrDirective(t *testing.T, item h.Item) view.HeadDirective {
	t.Helper()
	d, ok := item.(view.HeadDirective)
	if !ok {
		t.Fatalf("got %T, want view.HeadDirective", item)
	}
	return d
}

// TestHeadAttrBindingRestoresSSRValueOnDisposal covers a theme bound to the html
// element: it follows the signal, an empty value removes the attribute, and
// disposing the owner restores the value the SSR shell rendered.
func TestHeadAttrBindingRestoresSSRValueOnDisposal(t *testing.T) {
	f := newDocAttrFake(t, map[string]string{"data-theme": "light"}, nil)
	hm := &headManager{js: &jsGlobals{doc: f.doc}}
	ctx, owner := rx.NewRootContext(context.Background())
	theme := rx.New("dark")

	hm.apply(ctx, docAttrDirective(t, h.BindHTMLAttr("data-theme", func(tr *rx.Track) string { return theme.Get(tr) })))
	if got, _ := f.has("html", "data-theme"); got != "dark" {
		t.Fatalf("data-theme after mount got %q, want %q", got, "dark")
	}
	theme.Set("contrast")
	if got, _ := f.has("html", "data-theme"); got != "contrast" {
		t.Fatalf("data-theme after change got %q, want %q", got, "contrast")
	}
	theme.Set("")
	if _, ok := f.has("html", "data-theme"); ok {
		t.Fatalf("data-theme after empty value still present, want removed")
	}
	theme.Set("dark")
	owner.Dispose()
	if got, _ := f.has("html", "data-theme"); got != "light" {
		t.Fatalf("data-theme after disposal got %q, want SSR value %q", got, "light")
	}
}

// TestHeadAttrPrecedenceAcrossOwners checks that the most recently applied live
// binding wins, that disposing it falls back to the next live one, and that the
// pre-binding value returns once no binding is left.
func TestHeadAttrPrecedenceAcrossOwners(t *testing.T) {
	f := newDocAttrFake(t, map[string]string{"data-theme": "light"}, nil)
	hm := &headManager{js: &jsGlobals{doc: f.doc}}
	ctxA, ownerA := rx.NewRootContext(context.Background())
	ctxB, ownerB := rx.NewRootContext(context.Background())

	hm.apply(ctxA, docAttrDirective(t, h.HTMLAttr("data-theme", "dark")))
	hm.apply(ctxB, docAttrDirective(t, h.HTMLAttr("data-theme", "contrast")))
	if got, _ := f.has("html", "data-theme"); got != "contrast" {
		t.Fatalf("data-theme with both live got %q, want %q", got, "contrast")
	}
	ownerB.Dispose()
	if got, _ := f.has("html", "data-theme"); got != "dark" {
		t.Fatalf("data-theme after newest disposed got %q, want %q", got, "dark")
	}
	ownerA.Dispose()
	if got, _ := f.has("html", "data-theme"); got != "light" {
		t.Fatalf("data-theme after all disposed got %q, want SSR value %q", got, "light")
	}
}

// TestHeadAttrAbsentBaselineAndStaticEmpty covers an attribute the shell did not
// render (it is removed again on disposal) and a static empty value, which is
// kept as attr="" rather than removed.
func TestHeadAttrAbsentBaselineAndStaticEmpty(t *testing.T) {
	f := newDocAttrFake(t, nil, nil)
	hm := &headManager{js: &jsGlobals{doc: f.doc}}
	ctx, owner := rx.NewRootContext(context.Background())

	hm.apply(ctx, docAttrDirective(t, h.BodyAttr("data-shell", "")))
	if got, ok := f.has("body", "data-shell"); !ok || got != "" {
		t.Fatalf("data-shell static empty got (%q, %v), want (%q, true)", got, ok, "")
	}
	owner.Dispose()
	if _, ok := f.has("body", "data-shell"); ok {
		t.Fatalf("data-shell after disposal still present, want removed")
	}
}
