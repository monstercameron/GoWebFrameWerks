package app

import "strings"

// BootReplayScript is a tiny, zero-eval, Strict-CSP-safe browser script that
// captures user input events ("click", "input", "change", "keydown", "submit")
// and resource events ("load", "error") in the capture phase during the
// SSR-to-Wasm boot window and buffers up to 64 events in
// window.__FW_BOOT_EVENTS__.
//
// A server-rendered <img> or <iframe> can finish loading before Wasm has
// hydrated it, and h.On("load") or h.On("error") then never runs: the browser
// does not fire the event again. With this script in place before the element
// is parsed, ReplayBootEvents delivers one non-bubbling load or error to the
// handler. Only events whose target is itself a framework-managed element (it
// carries data-fw) are buffered, at most while the queue holds fewer than 32
// events, so a page full of images cannot push out user input.
//
// Only framework-managed forms (having or inside [data-fw]) have submit
// default navigation prevented during boot; plain native action= forms continue
// to work unmodified. A 15-second fallback timer automatically detaches all
// capture listeners if Wasm fails to load.
//
// Serve it as an external script via BootReplayHandler (e.g. /_fw/boot_replay.js)
// or inline it in a CSP-nonced <script nonce="...">. Once Go/Wasm finishes
// mounting or hydrating, call ReplayBootEvents or pass
// app.WithOnMount(app.OnMountReplayBootEvents) to atomically remove the
// pre-boot listeners and replay captured events in chronological order.
const BootReplayScript = `(function(){const w=window,d=document;if(w.__FW_BOOT_DRAIN__)return;const evs=["click","input","change","keydown","submit","load","error"],q=w.__FW_BOOT_EVENTS__=[];let tm=0;function onEv(e){const t=e.target,el=t&&t.nodeType===1?t:t&&t.parentElement,fwEl=el&&el.closest?el.closest("[data-fw]"):null,r=e.type==="load"||e.type==="error";if(r&&!(fwEl&&fwEl===t))return;if(e.type==="submit"){if(!fwEl)return;e.preventDefault();}if(q.length>=(r?32:64))return;q.push({type:e.type,target:t,fw:fwEl?fwEl.getAttribute("data-fw")||"":"",id:el&&el.id||"",key:typeof e.key==="string"?e.key:"",ctrlKey:!!e.ctrlKey,metaKey:!!e.metaKey,shiftKey:!!e.shiftKey,altKey:!!e.altKey,value:t&&typeof t.value==="string"?t.value:"",checked:!!(t&&t.checked),ts:typeof e.timeStamp==="number"?e.timeStamp:Date.now()});}for(let i=0;i<evs.length;i++)d.addEventListener(evs[i],onEv,true);w.__FW_BOOT_DRAIN__=function(){if(tm){if(typeof w.clearTimeout==="function")w.clearTimeout(tm);tm=0;}for(let i=0;i<evs.length;i++)d.removeEventListener(evs[i],onEv,true);return q.splice(0,q.length);};if(typeof w.setTimeout==="function")tm=w.setTimeout(w.__FW_BOOT_DRAIN__,15000);})();`

// BootEventRecord describes a single pre-boot DOM event captured before Wasm
// hydration completed.
type BootEventRecord struct {
	Type     string
	FWScope  string
	ID       string
	Key      string
	Value    string
	Checked  bool
	CtrlKey  bool
	MetaKey  bool
	ShiftKey bool
	AltKey   bool
}

// BootReplayStats reports how many pre-boot events were replayed onto live DOM
// targets and how many were dropped because their targets were missing or
// disconnected.
type BootReplayStats struct {
	Replayed int
	Dropped  int
}

// escapeCSSAttrValue escapes s for safe interpolation inside a double-quoted
// CSS attribute selector such as [data-fw="..."].
func escapeCSSAttrValue(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(s[i])
		case '\n':
			b.WriteString(`\a `)
		case '\r':
			b.WriteString(`\d `)
		case 0:
			b.WriteString(`\fffd `)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

type bootReplayPlanItem struct {
	Type          string
	TargetTag     string
	InputType     string
	LabelCtrlTag  string
	LabelCtrlType string
	IsSubmitCtrl  bool
	SubmitFormID  int
	FormGroupID   int
}

func isToggleControlTagType(tag, inputType string) bool {
	return tag == "INPUT" && (inputType == "checkbox" || inputType == "radio")
}

func isSubmitControlTagType(tag, inputType string) bool {
	if tag == "BUTTON" {
		return inputType == "" || inputType == "submit"
	}
	return tag == "INPUT" && (inputType == "submit" || inputType == "image")
}

// shouldSkipBootReplayItem deduplicates pre-boot events whose synthetic replay
// would double-submit a form or double-toggle a checkbox/radio control.
func shouldSkipBootReplayItem(items []bootReplayPlanItem, idx int) bool {
	if idx < 0 || idx >= len(items) {
		return false
	}
	cur := items[idx]
	if cur.Type != "click" {
		return false
	}
	// Never replay synthetic clicks onto checkbox/radio inputs (or their labels),
	// because browser default activation behavior toggles .checked a second time.
	// The subsequent input/change events replay with the live .checked state.
	if isToggleControlTagType(cur.TargetTag, cur.InputType) {
		return true
	}
	if cur.TargetTag == "LABEL" && isToggleControlTagType(cur.LabelCtrlTag, cur.LabelCtrlType) {
		return true
	}
	// Skip replaying synthetic clicks on submit controls when a subsequent
	// submit event for the same form is already queued for replay.
	if cur.IsSubmitCtrl && cur.SubmitFormID > 0 {
		for j := idx + 1; j < len(items); j++ {
			if items[j].Type == "submit" && items[j].FormGroupID == cur.SubmitFormID {
				return true
			}
		}
	}
	return false
}
