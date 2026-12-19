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
// and data-fw-component. Whenever the resolved mode is "static" (including
// ModeStaticServer and unknown RenderMode values that default to "static"),
// Render also sets data-fw-static="1" so client hydration skips the boundary
// completely.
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
	modeStr := mode.String()
	items := make([]h.Item, 0, 4)
	items = append(items,
		h.Data(RenderModeAttr, modeStr),
		h.Data(RenderComponentAttr, id),
	)
	if modeStr == "static" {
		items = append(items, h.Data(RenderStaticAttr, "1"))
	}
	items = append(items, body)
	return h.Div(items...)
}

// AutoBridgeScript is a tiny (< 2 KiB), zero-eval, Strict-CSP-safe browser
// script that provides immediate server-driven interactivity for components
// rendered with ModeInteractiveServer ("server") or ModeAuto ("auto").
//
// Before window.__FW_WASM_READY__ is truthy, it intercepts click events only
// when the nearest [data-fw-action] is an activatable control (button, a,
// [role="button"], or input[type=button|submit]) — never a <form> and never
// when the click target is a text-entry or select control — and intercepts
// submit events on forms inside [data-fw-mode="auto"] and
// [data-fw-mode="server"] containers, sending a JSON POST to /_fw/auto with
// {component, action, formData, state}. Returned HTML fragments are swapped
// safely via DOMParser and the "fw" Trusted Types policy (when available)
// without eval, new Function, or innerHTML, preserving focus, text selection,
// and scroll position when the focused element survives by id or name.
//
// Once window.__FW_WASM_READY__ becomes truthy, components with
// data-fw-mode="auto" immediately stop being intercepted and yield to local
// Wasm handlers (and any in-flight "auto" bridge response that resolves after
// hand-off is discarded so it cannot clobber the hydrated Wasm tree), while
// data-fw-mode="server" continues posting to the server.
//
// Hand-off ordering: the Wasm runtime (app.Mount / app.MountContext and
// app.MountIslands) sets window.__FW_WASM_READY__ = true once after initial
// mount/hydration and the first synchronous rx.Effect flush complete, in the
// same synchronous JS/Wasm turn before yielding to the browser event loop or
// replaying buffered boot events. Because event handlers and initial effects
// are already live when the flag flips and no user event can interleave during
// that synchronous turn, clicks are neither dropped nor double-handled.
const AutoBridgeScript = `(()=>{const w=window,d=document,A="data-fw-action",M="data-fw-mode",S="submit",B="button",I="INPUT",U="BUTTON",G="string",T="scrollTop",L="scrollLeft",g=(n,k)=>n?.getAttribute?.(k)||"",p=n=>(n?.type||g(n,"type")).toLowerCase(),ok=m=>m==="server"||m==="auto"&&!w.__FW_WASM_READY__,rs=(n,a)=>a.map((v,i)=>v>-1&&(n[i?L:T]=v));if(w.__FW_AUTO_BRIDGE__)return;w.__FW_AUTO_BRIDGE__=1;const on=e=>{const t=e.target,l=t?.closest?t:t?.parentElement,r=l?.closest?.("["+M+"]"),m=g(r,M);if(!ok(m))return;let a,o={};if(e.type===S){w.FormData&&new FormData(l).forEach((v,k)=>typeof v===G&&(o[k]=v));a=g(l,A)||g(e.submitter,A)||g(l,"action")||S}else{const k=l.tagName,z=p(l);if(l.isContentEditable||/^(TEXTAREA|SELECT|OPTION)$/.test(k)||k===I&&z!==B&&z!==S)return;const c=l.closest("["+A+"]"),h=c?.tagName,y=p(c),u=h===U?!y||y===S:h===I&&y===S;if(!c||!r.contains(c)||(u?c.form&&r.contains(c.form):h!==U&&h!=="A"&&g(c,"role")!==B&&(h!==I||y!==B)))return;a=g(c,A)}e.preventDefault();w.fetch?.("/_fw/auto",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({component:g(r,"data-fw-component"),action:a,formData:o,state:g(r,"data-fw-state")})}).then(x=>x?.ok&&x.text()).then(h=>{if(!h||typeof h!==G||!w.DOMParser||!ok(m))return;const e=d.activeElement,i=e&&r.contains?.(e),o=[r[T],r[L]],j=i&&[e[T],e[L]],v=[w.scrollX,w.scrollY];let s,x=w.__FW_TT__;try{i&&(s=[e.selectionStart,e.selectionEnd,e.selectionDirection])}catch{}if(!x)try{x=w.__FW_TT__=w.trustedTypes?.createPolicy?.("fw",{createHTML:c=>c})}catch{}const b=new DOMParser().parseFromString(x?x.createHTML(h):h,"text/html").body;if(!b)return;const f=d.createDocumentFragment();while(b.firstChild)f.appendChild(b.firstChild);r.replaceChildren(f);const q=(k,c=e[k]||g(e,k))=>c&&r.querySelector?.("["+k+'="'+c.replace(/["\\]/g,"\\$&")+'"]'),n=i&&(q("id")||q("name"));if(n){try{n.focus?.({preventScroll:1});s?.[0]!=null&&n.setSelectionRange?.(...s)}catch{}rs(n,j)}rs(r,o);v[0]>-1&&w.scrollTo?.(...v)}).catch(()=>{})};["click",S].map(t=>d.addEventListener(t,on,1))})();`
