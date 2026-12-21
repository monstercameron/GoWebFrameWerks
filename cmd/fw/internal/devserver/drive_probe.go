package devserver

import (
	"encoding/json"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// The scripts below run in the page through Runtime.evaluate and
// Runtime.callFunctionOn, which the page's CSP does not restrict, so the dev
// client needs no new code for trusted driving.

// jsDescribe defines describe(el): a short, stable description of an element
// such as `button#save.primary "Save"` or `input#email[type=text]`.
const jsDescribe = `function describe(e){
  if (!e) return "none";
  if (e.nodeType === 3) e = e.parentElement;
  if (!e || !e.tagName) return String(e);
  var tag = e.tagName.toLowerCase();
  var s = tag;
  if (e.id) s += "#" + e.id;
  var cls = (typeof e.className === "string" ? e.className : "").trim().split(/\s+/).filter(Boolean).slice(0, 3);
  if (cls.length) s += "." + cls.join(".");
  if (tag === "input" || tag === "textarea" || tag === "select") {
    var t = e.getAttribute("type"); if (t) s += "[type=" + t + "]";
    var n = e.getAttribute("name"); if (n) s += "[name=" + n + "]";
  } else if (tag !== "body" && tag !== "html") {
    var tx = (e.textContent || "").replace(/\s+/g, " ").trim();
    if (tx) s += ' "' + tx.slice(0, 30) + (tx.length > 30 ? "..." : "") + '"';
  }
  return s;
}`

// probeExpr reads what a step can change: the focused element, the recent
// causal events of a fwdev build and the route.
const probeExpr = `(function(){
  ` + jsDescribe + `
  var causal = [];
  try {
    var dt = window.__FW_DEVTOOLS__;
    if (dt && typeof dt.causalTrace === "function") {
      causal = (dt.causalTrace() || []).map(function(e){ return [String(e.kind || ""), String(e.target || ""), String(e.detail || "")]; });
    }
  } catch (_) {}
  return { focus: describe(document.activeElement), causal: causal, route: location.pathname + location.search + location.hash, w: document.documentElement.clientWidth, h: document.documentElement.clientHeight, origin: location.origin };
})()`

// settleExpr resolves after two animation frames, or after 250 ms when the
// page does not paint (a hidden tab), so a step's effects have landed.
const settleExpr = `new Promise(function(resolve){
  var n = 0;
  var timer = setTimeout(resolve, 250);
  function frame(){ if (++n >= 2) { clearTimeout(timer); resolve(); } else { requestAnimationFrame(frame); } }
  requestAnimationFrame(frame);
})`

// targetExpr returns the element a ref ID from fw_snapshot or a CSS selector
// names, or null. It resolves refs through window.__FW_REFS__, exactly as the
// in-page driver does.
func targetExpr(ref, selector string) string {
	r, _ := json.Marshal(ref)
	s, _ := json.Marshal(selector)
	return `(function(ref, sel){
  var refs = window.__FW_REFS__;
  if (!ref && sel.indexOf("ref:") === 0) { ref = sel.slice(4); sel = ""; }
  var el = null;
  if (ref) { el = (refs && typeof refs.get === "function" && refs.get(ref)) || null; }
  else if (sel) {
    try { el = document.querySelector(sel); } catch (e) { throw new Error("invalid selector " + JSON.stringify(sel)); }
  }
  return el && el.isConnected !== false ? el : null;
})(` + string(r) + `, ` + string(s) + `)`
}

// hitFn runs with the target as this and the element found at the pointer
// position as its argument. It says whether that element is the target or
// inside it, and describes it.
const hitFn = `function(h){
  ` + jsDescribe + `
  var n = h;
  while (n) {
    if (n === this) return { inside: true, el: describe(h) };
    n = n.parentNode || n.host;
  }
  return { inside: false, el: describe(h) };
}`

// describeFn describes the element it is called on.
const describeFn = `function(){ ` + jsDescribe + ` return describe(this); }`

// selectFn selects the whole value of an input or contenteditable element so
// that typing replaces it. It reports false for an element that is not editable.
const selectFn = `function(){
  if (typeof this.select === "function" && typeof this.value === "string") { this.select(); return true; }
  if (this.isContentEditable) {
    var s = getSelection(), r = document.createRange();
    r.selectNodeContents(this); s.removeAllRanges(); s.addRange(r);
    return true;
  }
  return false;
}`

// caretEndFn puts the caret after the existing value. It reports false for an
// element that is not editable.
const caretEndFn = `function(){
  if (typeof this.value === "string" && typeof this.setSelectionRange === "function") {
    try { var n = this.value.length; this.setSelectionRange(n, n); } catch (_) {}
    return true;
  }
  if (typeof this.value === "string") return true;
  if (this.isContentEditable) {
    var s = getSelection(), r = document.createRange();
    r.selectNodeContents(this); r.collapse(false); s.removeAllRanges(); s.addRange(r);
    return true;
  }
  return false;
}`

// pageProbe is the decoded result of probeExpr.
type pageProbe struct {
	Focus  string     `json:"focus"`
	Causal [][]string `json:"causal"`
	Route  string     `json:"route"`
	W      float64    `json:"w"`
	H      float64    `json:"h"`
	Origin string     `json:"origin"`
}

// newCausalEvents returns the events in after that were not in before. The
// trace is a ring buffer, so the old events may have been pushed out of the
// front: find the longest tail of before that is a head of after, and
// everything after that head is new.
func newCausalEvents(before, after [][]string) []mcpserver.CausalEvent {
	for drop := 0; drop <= len(before); drop++ {
		tail := before[drop:]
		if len(tail) > len(after) || !sameCausalRows(tail, after[:len(tail)]) {
			continue
		}
		fresh := after[len(tail):]
		if len(fresh) == 0 {
			return nil
		}
		out := make([]mcpserver.CausalEvent, 0, len(fresh))
		for _, row := range fresh {
			if len(row) == 3 {
				out = append(out, mcpserver.CausalEvent{Kind: row[0], Target: row[1], Detail: row[2]})
			}
		}
		return out
	}
	return nil
}

func sameCausalRows(a, b [][]string) bool {
	for i := range a {
		if len(a[i]) != len(b[i]) {
			return false
		}
		for j := range a[i] {
			if a[i][j] != b[i][j] {
				return false
			}
		}
	}
	return true
}

// describePoint formats a viewport point for a step's detail text.
func describePoint(x, y float64) string {
	return "(" + strconv.FormatFloat(x, 'f', -1, 64) + ", " + strconv.FormatFloat(y, 'f', -1, 64) + ")"
}
