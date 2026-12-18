package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	// RenderModeAttr identifies a component's render/hydration mode.
	RenderModeAttr = "data-fw-mode"
	// RenderComponentAttr identifies the logical component name/ID.
	RenderComponentAttr = "data-fw-component"
	// RenderStaticAttr marks server-only static HTML boundaries that are never hydrated.
	RenderStaticAttr = "data-fw-static"
	// RenderStateAttr carries optional serialized component state for server-driven updates.
	RenderStateAttr = "data-fw-state"
	// RenderActionAttr names the server action triggered by a button or form submission.
	RenderActionAttr = "data-fw-action"

	// AutoEndpointPath is the default POST endpoint used by AutoBridgeScript.
	AutoEndpointPath = "/_fw/auto"
	// AutoBridgePath is the default path for serving AutoBridgeScript.
	AutoBridgePath = "/_fw/auto_bridge.js"
)

// RenderMode configures how a component renders and becomes interactive.
type RenderMode uint8

const (
	// ModeStaticServer renders SSR HTML only and never hydrates on the client.
	ModeStaticServer RenderMode = iota
	// ModeInteractiveServer handles interactions on the server via POST /_fw/auto.
	ModeInteractiveServer
	// ModeInteractiveWasm uses standard client-side Wasm hydration.
	ModeInteractiveWasm
	// ModeAuto starts interactive on the server immediately before Wasm finishes
	// loading, then hands off seamlessly to local Wasm once window.__FW_WASM_READY__ is set.
	ModeAuto
)

// String returns the canonical attribute representation of m.
func (m RenderMode) String() string {
	switch m {
	case ModeStaticServer:
		return "static"
	case ModeInteractiveServer:
		return "server"
	case ModeInteractiveWasm:
		return "wasm"
	case ModeAuto:
		return "auto"
	default:
		return "static"
	}
}

func alwaysRenderTrue(_ *rx.Track) bool { return true }

// Render wraps a component in a container <div> annotated with data-fw-mode
// and data-fw-component. For ModeStaticServer it also sets data-fw-static="1"
// so client hydration can skip the boundary completely.
//
// The render callback receives the active render/mount context so owner-scoped
// state, cleanups, and context values propagate normally.
func Render(mode RenderMode, id string, render func(ctx context.Context) h.Node) h.Node {
	var body h.Node
	if render == nil {
		body = h.None()
	} else {
		body = h.If(alwaysRenderTrue, render)
	}
	items := make([]h.Item, 0, 4)
	items = append(items,
		h.Data(RenderModeAttr, mode.String()),
		h.Data(RenderComponentAttr, id),
	)
	if mode == ModeStaticServer {
		items = append(items, h.Data(RenderStaticAttr, "1"))
	}
	items = append(items, body)
	return h.Div(items...)
}

// AutoBridgeScript is a tiny (< 2 KiB), zero-eval, Strict-CSP-safe browser
// script that provides immediate server-driven interactivity for components
// rendered with ModeInteractiveServer ("server") or ModeAuto ("auto").
//
// Before window.__FW_WASM_READY__ is truthy, it intercepts click events on
// [data-fw-action] elements and submit events on forms inside
// [data-fw-mode="auto"] and [data-fw-mode="server"] containers, sends a JSON
// POST to /_fw/auto with {component, action, formData, state}, and swaps the
// returned HTML fragment safely via DOMParser and the "fw" Trusted Types policy
// (when available) without using eval, new Function, or innerHTML.
//
// Once window.__FW_WASM_READY__ becomes truthy, components with
// data-fw-mode="auto" immediately stop being intercepted and yield to local
// Wasm handlers, while data-fw-mode="server" continues posting to the server.
const AutoBridgeScript = `(function(){const w=window,d=document;if(w.__FW_AUTO_BRIDGE__)return;w.__FW_AUTO_BRIDGE__=1;function tt(){if(w.__FW_TT__)return w.__FW_TT__;const t=w.trustedTypes;if(t&&t.createPolicy){try{return w.__FW_TT__=t.createPolicy("fw",{createHTML:function(s){return s}})}catch(e){}}return null}function swap(r,h){if(!h||typeof DOMParser!=="function")return;const p=tt(),v=p?p.createHTML(h):h,doc=new DOMParser().parseFromString(v,"text/html"),b=doc&&doc.body;if(!b)return;const f=d.createDocumentFragment();while(b.firstChild)f.appendChild(b.firstChild);if(r.replaceChildren)r.replaceChildren(f);else{while(r.firstChild)r.removeChild(r.firstChild);r.appendChild(f)}}function send(r,act,fd){if(typeof fetch!=="function")return;const c=r.getAttribute("data-fw-component")||"",s=r.getAttribute("data-fw-state")||"";fetch("/_fw/auto",{method:"POST",credentials:"same-origin",headers:{"Content-Type":"application/json"},body:JSON.stringify({component:c,action:act,formData:fd,state:s})}).then(function(res){if(res&&res.ok)return res.text()}).then(function(h){if(typeof h==="string")swap(r,h)}).catch(function(){})}function onEv(e){const t=e.target,el=t&&t.nodeType===1?t:t&&t.parentElement;if(!el||!el.closest)return;const r=el.closest("[data-fw-mode]");if(!r)return;const m=r.getAttribute("data-fw-mode");if(m!=="server"&&(m!=="auto"||w.__FW_WASM_READY__))return;if(e.type==="click"){const a=el.closest("[data-fw-action]");if(!a||!r.contains(a))return;if(a.tagName==="BUTTON"&&a.type==="submit"&&a.form&&r.contains(a.form))return;e.preventDefault();send(r,a.getAttribute("data-fw-action")||"",{});return}if(e.type==="submit"){e.preventDefault();const fd={};if(typeof FormData==="function"){new FormData(el).forEach(function(v,k){if(typeof v==="string")fd[k]=v})}const sub=e.submitter,act=el.getAttribute("data-fw-action")||(sub&&sub.getAttribute&&sub.getAttribute("data-fw-action"))||el.getAttribute("action")||"submit";send(r,act,fd)}}d.addEventListener("click",onEv,true);d.addEventListener("submit",onEv,true)})();`
