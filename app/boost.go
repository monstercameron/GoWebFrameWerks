package app

// HTTP headers and DOM attribute used for htmx/Turbo-style boosted navigation
// and partial frame swaps before Go/Wasm finishes booting.
const (
	// HeaderBoost marks a boosted navigation or form submission request ("1").
	HeaderBoost = "X-FW-Boost"
	// HeaderBoostTarget names the enclosing [data-fw-frame] target ID, if any.
	HeaderBoostTarget = "X-FW-Target"
	// BoostFrameAttr identifies a swappable frame container element.
	BoostFrameAttr = "data-fw-frame"
)

// BoostScript is a tiny, zero-eval, Strict-CSP-safe browser script
// providing progressive boosted link navigation and form submission
// swaps during the pre-Wasm window. Before each swap it applies the partial CSS
// shipped in the frame (script[data-fw-css-chunk]) through CSSOM, so boosted
// frames are styled without a nonce.
//
// It automatically yields (no-ops) once window.__FW_WASM_READY__ is truthy so
// the Go/Wasm router owns navigation after hydration. The Wasm runtime sets
// window.__FW_WASM_READY__ = true once after mount/hydration and the first
// synchronous rx.Effect flush complete (in the same turn before yielding to the
// event loop or replaying boot events), preventing dropped or double-handled
// clicks during hand-off. HTML parsing uses the shared window.__FW_TT__ W3C
// Trusted Types "fw" policy slot (created at most once per page) when available and falls back safely otherwise, avoiding eval, new Function,
// javascript: URLs, and unguarded innerHTML.
const BoostScript = `(function(){const w=window,d=document,l=w.location;if(w.__FW_BOOST__)return;w.__FW_BOOST__=1;let tp=w.__FW_TT__;try{if(!tp&&w.trustedTypes&&w.trustedTypes.createPolicy)tp=w.__FW_TT__=w.trustedTypes.createPolicy("fw",{createHTML:function(s){return s;}});}catch(_){tp=w.__FW_TT__||w.trustedTypes&&w.trustedTypes.defaultPolicy||null;}function ok(){return!w.__FW_WASM_READY__;}function fr(el){const f=el&&el.closest?el.closest("[data-fw-frame]"):null;return f?f.getAttribute("data-fw-frame")||"":"";}function html(s){return tp&&tp.createHTML?tp.createHTML(s):s;}function ca(s){try{var c=w.__FW_CSS_SEEN__||(w.__FW_CSS_SEEN__={}),st=d.querySelector("style[data-fw-css]"),sh=st&&st.sheet;if(sh)JSON.parse(s).forEach(function(r){if(!c[r.rule]){c[r.rule]=1;try{sh.insertRule(r.rule,sh.cssRules.length);}catch(_){}}});}catch(_){}}function go(u,o,t,p){const h=o.headers=o.headers||{};h["X-FW-Boost"]="1";if(t)h["X-FW-Target"]=t;return w.fetch(u,o).then(function(r){if(!r.ok)throw 0;return r.text().then(function(txt){if(!ok())return;const doc=new w.DOMParser().parseFromString(html(txt),"text/html"),sel=t?'[data-fw-frame="'+t.replace(/["\\]/g,"\\$&")+'"]':"",src=sel&&doc.querySelector(sel)||doc.querySelector("main"),dst=sel&&d.querySelector(sel)||d.querySelector("main");if(!src||!dst)throw 0;src.querySelectorAll("script[data-fw-css-chunk]").forEach(function(n){ca(n.textContent);});dst.replaceWith(d.importNode(src,true));const ttl=doc.title||src.getAttribute("data-fw-title");if(ttl)d.title=ttl;if(p&&w.history&&w.history.pushState){const nu=r.url||u;if(nu!==l.href)w.history.pushState({fwBoost:1,t:t},"",nu);}});}).catch(function(){l.href=u;});}d.addEventListener("click",function(e){if(!ok()||e.defaultPrevented||e.button!==0||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey)return;const a=e.target&&e.target.closest?e.target.closest("a[href]"):null;if(!a||a.hasAttribute("download")||a.hasAttribute("data-fw-no-boost"))return;const tg=a.getAttribute("target");if(tg&&tg!=="_self")return;let u;try{u=new w.URL(a.href,l.href);}catch(_){return;}if(u.origin!==l.origin||(u.protocol!=="http:"&&u.protocol!=="https:"))return;if(u.pathname===l.pathname&&u.search===l.search&&u.hash)return;e.preventDefault();go(u.href,{method:"GET"},fr(a),true);});d.addEventListener("submit",function(e){if(!ok()||e.defaultPrevented)return;const f=e.target;if(!f||!f.hasAttribute||!f.hasAttribute("data-fw-boost")||f.hasAttribute("data-fw-no-boost"))return;const m=(f.getAttribute("method")||"GET").toUpperCase();let u;try{u=new w.URL(f.getAttribute("action")||l.href,l.href);}catch(_){return;}if(u.origin!==l.origin)return;const fd=new w.FormData(f),o={method:m};let url=u.href;if(m==="GET"){u.search=new w.URLSearchParams(fd).toString();url=u.href;}else{o.body=fd;}e.preventDefault();go(url,o,fr(f),m==="GET");});w.addEventListener("popstate",function(e){if(!ok())return;go(l.href,{method:"GET"},e.state&&e.state.t||"",false);});})();`
