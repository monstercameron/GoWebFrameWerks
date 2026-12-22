//go:build js && wasm

package app

import (
	"syscall/js"
)

// The chunk hydrators of a stream live on the runtime (wasmRuntime.chunkHydrators),
// not in a package-level map, so two apps on one page never share them. The
// runtime runs on the single Wasm goroutine, so no lock is needed.

// Streaming SSR MutationObserver

// Helpers

func collectNodesBetween(openC, closeC js.Value) mountedRange {
	var mr mountedRange
	for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
		mr.nodes = append(mr.nodes, cur)
	}
	return mr
}

func removeBetweenMarkers(openC, closeC js.Value) {
	p := openC.Get("parentNode")
	if jsNil(p) {
		return
	}
	for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); {
		next := cur.Get("nextSibling")
		p.Call("removeChild", cur)
		cur = next
	}
}

func findClosingCommentAfter(startNode js.Value, closeText string, limitNode js.Value) js.Value {
	for cur := startNode.Get("nextSibling"); !jsNil(cur) && !cur.Equal(limitNode); cur = cur.Get("nextSibling") {
		if jsInt(cur.Get("nodeType")) == 8 && jsString(cur.Get("nodeValue")) == closeText {
			return cur
		}
	}
	return js.Undefined()
}

func removeDOMNode(n js.Value) {
	if jsNil(n) {
		return
	}
	p := n.Get("parentNode")
	if !jsNil(p) {
		p.Call("removeChild", n)
	}
}
