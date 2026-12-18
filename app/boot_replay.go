package app

import "strings"

// BootReplayScript is a tiny, zero-eval, Strict-CSP-safe browser script that
// captures user input events ("click", "input", "change", "keydown", "submit")
// in the capture phase during the SSR-to-Wasm boot window and buffers up to 64
// events in window.__FW_BOOT_EVENTS__.
//
// Serve it as an external script via BootReplayHandler (e.g. /_fw/boot_replay.js)
// or inline it in a CSP-nonced <script nonce="...">. Once Go/Wasm finishes
// mounting or hydrating, call ReplayBootEvents or pass
// app.WithOnMount(app.OnMountReplayBootEvents) to atomically remove the
// pre-boot listeners and replay captured events in chronological order.
const BootReplayScript = `(function(){const w=window,d=document;if(w.__FW_BOOT_DRAIN__)return;const evs=["click","input","change","keydown","submit"],q=w.__FW_BOOT_EVENTS__=[];function onEv(e){if(e.type==="submit")e.preventDefault();if(q.length>=64)return;const t=e.target,el=t&&t.nodeType===1?t:t&&t.parentElement,fwEl=el&&el.closest?el.closest("[data-fw]"):null;q.push({type:e.type,target:t,fw:fwEl?fwEl.getAttribute("data-fw")||"":"",id:el&&el.id||"",key:typeof e.key==="string"?e.key:"",ctrlKey:!!e.ctrlKey,metaKey:!!e.metaKey,shiftKey:!!e.shiftKey,altKey:!!e.altKey,value:t&&typeof t.value==="string"?t.value:"",checked:!!(t&&t.checked),ts:typeof e.timeStamp==="number"?e.timeStamp:Date.now()});}for(let i=0;i<evs.length;i++)d.addEventListener(evs[i],onEv,true);w.__FW_BOOT_DRAIN__=function(){for(let i=0;i<evs.length;i++)d.removeEventListener(evs[i],onEv,true);return q.splice(0,q.length);};})();`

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
