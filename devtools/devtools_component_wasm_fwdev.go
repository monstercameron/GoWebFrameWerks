//go:build fwdev && js && wasm

package devtools

import (
	"encoding/json"
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// maxComponentValueBytes caps the JSON text of one value shown for a component
// read; a larger value is replaced by a marker so one huge list cannot flood
// an MCP reply.
const maxComponentValueBytes = 2048

// installComponentAPI adds the component inspector to the __FW_DEVTOOLS__ object:
//
//	components()      the registered components in creation order
//	component(id)     one component with the signals it reads and its effects
//
// The page's dev client combines these with the DOM (outer HTML, bounding box,
// the data-fw-owner elements) for fw_component_tree, fw_component and fw_highlight.
func (s *wasmSession) installComponentAPI(obj js.Value) {
	global := s.global
	objCtor := global.Get("Object")
	arrCtor := global.Get("Array")

	obj.Set("components", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		arr := arrCtor.New()
		for _, c := range devhook.Components() {
			arr.Call("push", componentInfoToJS(objCtor, c))
		}
		return arr
	}))

	obj.Set("component", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].Type() != js.TypeNumber {
			return js.Null()
		}
		d, ok := devhook.ComponentByID(uint64(args[0].Float()))
		if !ok {
			return js.Null()
		}
		item := componentInfoToJS(objCtor, d.ComponentInfo)
		reads := arrCtor.New()
		for _, r := range d.Reads {
			ri := objCtor.New()
			ri.Set("key", r.Key)
			ri.Set("ref", r.Ref)
			ri.Set("kind", r.Kind)
			ri.Set("hasValue", r.HasValue)
			if r.HasValue {
				ri.Set("value", componentValueToJS(global, r.Value))
			}
			reads.Call("push", ri)
		}
		item.Set("reads", reads)
		effects := arrCtor.New()
		for _, e := range d.Effects {
			ei := objCtor.New()
			ei.Set("name", e.Name)
			ei.Set("kind", e.Kind)
			ei.Set("runs", float64(e.Runs))
			ei.Set("lastRunMs", e.LastRunMs)
			ei.Set("lastDurationMs", e.LastDurationMs)
			effects.Call("push", ei)
		}
		item.Set("effects", effects)
		item.Set("nowMs", NowMs())
		return item
	}))
}

func componentInfoToJS(objCtor js.Value, c devhook.ComponentInfo) js.Value {
	item := objCtor.New()
	item.Set("ownerId", float64(c.OwnerID))
	item.Set("parentId", float64(c.ParentID))
	item.Set("name", c.Name)
	item.Set("kind", c.Kind)
	item.Set("route", c.Route)
	item.Set("file", c.File)
	item.Set("line", c.Line)
	// path is the absolute path for an editor link, "" when the build has none.
	item.Set("path", devhook.SourcePath(c.File, c.Line))
	item.Set("hasKey", c.HasKey)
	if c.HasKey {
		item.Set("key", c.Key)
	}
	item.Set("childCount", c.ChildCount)
	item.Set("seq", float64(c.Seq))
	return item
}

// componentValueToJS converts a read value to JS through JSON, replacing one
// that is too large or not encodable with a short marker string.
func componentValueToJS(global js.Value, v any) js.Value {
	b, err := json.Marshal(v)
	if err != nil {
		return js.ValueOf("[unencodable value]")
	}
	if len(b) > maxComponentValueBytes {
		return js.ValueOf("[value truncated: " + strconv.Itoa(len(b)) + " bytes of JSON] " + string(b[:maxComponentValueBytes]))
	}
	return goValToJS(global, v)
}
