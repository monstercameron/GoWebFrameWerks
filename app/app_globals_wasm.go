//go:build js && wasm

package app

import (
	"syscall/js"
)

const svgNamespace = "http://www.w3.org/2000/svg"

func jsNil(v js.Value) bool {
	return v.IsUndefined() || v.IsNull()
}

// jsGlobals caches hot browser objects and bound document factory methods once
// per mounted runtime so DOM operations minimize syscall/js boundary crossings.
type jsGlobals struct {
	global    js.Value
	doc       js.Value
	win       js.Value
	jsonObj   js.Value
	arrayObj  js.Value
	objectObj js.Value

	createElement   js.Value
	createElementNS js.Value
	createTextNode  js.Value
	createComment   js.Value
	createDocFrag   js.Value
	querySelector   js.Value

	canUseTemplateHTML bool

	// ttPolicy and ttHTMLSetter cache this runtime's Trusted Types state: the
	// shared "fw" policy and the native innerHTML setter. They live on the
	// runtime, not in package variables, so runtimes on one page never reuse
	// each other's resolved setter.
	ttPolicy     js.Value
	ttHTMLSetter js.Value
}

func newJSGlobals() *jsGlobals {
	g := js.Global()
	doc := g.Get("document")
	win := g.Get("window")

	jg := &jsGlobals{
		global:    g,
		doc:       doc,
		win:       win,
		jsonObj:   g.Get("JSON"),
		arrayObj:  g.Get("Array"),
		objectObj: g.Get("Object"),
	}

	if !jsNil(doc) {
		jg.createDocFrag = bindDocMethod(doc, "createDocumentFragment")
		jg.querySelector = bindDocMethod(doc, "querySelector")
		jg.canUseTemplateHTML = probeTemplateHTML(jg, doc)
	}
	return jg
}

func bindDocMethod(doc js.Value, name string) js.Value {
	fn := doc.Get(name)
	if fn.Type() == js.TypeFunction {
		return fn.Call("bind", doc)
	}
	return js.Undefined()
}

func probeTemplateHTML(jg *jsGlobals, doc js.Value) bool {
	tpl := doc.Call("createElement", "template")
	if jsNil(tpl) {
		return false
	}
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		setTemplateHTML(jg, tpl, "<span></span>")
		content := tpl.Get("content")
		if !jsNil(content) {
			first := content.Get("firstChild")
			ok = !jsNil(first)
		}
	}()
	return ok
}

func (jg *jsGlobals) callDoc1(cached *js.Value, method, arg string) js.Value {
	if cached.IsUndefined() && !jsNil(jg.doc) {
		*cached = bindDocMethod(jg.doc, method)
	}
	if !cached.IsUndefined() {
		return cached.Invoke(arg)
	}
	return jg.doc.Call(method, arg)
}

func (jg *jsGlobals) newElement(tag string) js.Value {
	return jg.callDoc1(&jg.createElement, "createElement", tag)
}

func (jg *jsGlobals) newElementNS(ns, tag string) js.Value {
	if jg.createElementNS.IsUndefined() && !jsNil(jg.doc) {
		jg.createElementNS = bindDocMethod(jg.doc, "createElementNS")
	}
	if !jg.createElementNS.IsUndefined() {
		return jg.createElementNS.Invoke(ns, tag)
	}
	return jg.doc.Call("createElementNS", ns, tag)
}

func (jg *jsGlobals) newText(s string) js.Value {
	return jg.callDoc1(&jg.createTextNode, "createTextNode", s)
}

func (jg *jsGlobals) newComment(s string) js.Value {
	return jg.callDoc1(&jg.createComment, "createComment", s)
}

func (jg *jsGlobals) query(sel string) js.Value {
	if !jg.querySelector.IsUndefined() {
		return jg.querySelector.Invoke(sel)
	}
	return jg.doc.Call("querySelector", sel)
}
