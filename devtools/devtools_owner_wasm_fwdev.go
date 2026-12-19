//go:build fwdev && js && wasm

package devtools

import (
	"encoding/json"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// --- 4. WeakMap Owner Inspector, Highlight Overlay & Flash-on-Update ---

func (s *wasmSession) installOwnerHooks() {
	if !isJSObject(s.ownerMap) {
		return
	}
	ownerMap := s.ownerMap
	global := s.global

	reg := func(el any, meta devhook.OwnerMeta) {
		if s.isClosed() {
			return
		}
		v, ok := el.(js.Value)
		if !ok || !isJSWeakMapKey(v) {
			return
		}
		defer func() { _ = recover() }()
		existed := ownerMap.Call("has", v).Bool()
		ownerMap.Call("set", v, ownerMetaToJS(global, meta, js.Undefined()))
		if !existed {
			incActiveOwners()
		}
		if meta.ID != 0 {
			devhook.RecordOwnerCreate(meta.ID, meta.ParentID, meta.Name)
		}
	}

	unreg := func(el any) {
		if s.isClosed() {
			return
		}
		v, ok := el.(js.Value)
		if !ok || !isJSWeakMapKey(v) {
			return
		}
		defer func() { _ = recover() }()
		var ownerID uint64
		if raw := ownerMap.Call("get", v); isJSObject(raw) {
			ownerID = uint64(jsNum(raw.Get("id")))
		}
		if ownerMap.Call("delete", v).Bool() {
			decActiveOwners()
			if ownerID != 0 {
				devhook.RecordOwnerDispose(ownerID)
			}
		}
	}

	lookup := func(el any) (meta devhook.OwnerMeta, found bool) {
		if s.isClosed() {
			return devhook.OwnerMeta{}, false
		}
		v, ok := el.(js.Value)
		if !ok || !isJSWeakMapKey(v) {
			return devhook.OwnerMeta{}, false
		}
		defer func() {
			if recover() != nil {
				meta = devhook.OwnerMeta{}
				found = false
			}
		}()
		raw := ownerMap.Call("get", v)
		if !isJSObject(raw) {
			return devhook.OwnerMeta{}, false
		}
		return jsToOwnerMeta(raw), true
	}

	devhook.SetOwnerDOMHooks(reg, unreg, lookup)
}

// --- Conversion & DOM Helpers ---

func ownerMetaToJS(global js.Value, meta devhook.OwnerMeta, element js.Value) js.Value {
	objCtor := global.Get("Object")
	arrCtor := global.Get("Array")

	item := objCtor.New()
	item.Set("__fwType", "fw.owner")
	item.Set("id", float64(meta.ID))
	item.Set("name", meta.Name)
	item.Set("parentId", float64(meta.ParentID))
	item.Set("bindCount", meta.BindCount)

	sigs := arrCtor.New()
	for _, k := range meta.Signals {
		sigs.Call("push", k)
	}
	item.Set("signals", sigs)
	if isJSObject(element) {
		item.Set("element", element)
	}
	return item
}

func jsToOwnerMeta(v js.Value) devhook.OwnerMeta {
	meta := devhook.OwnerMeta{
		ID:        uint64(jsNum(v.Get("id"))),
		Name:      jsStr(v.Get("name")),
		ParentID:  uint64(jsNum(v.Get("parentId"))),
		BindCount: int(jsNum(v.Get("bindCount"))),
	}
	sigs := v.Get("signals")
	if isJSObject(sigs) && sigs.Get("length").Type() == js.TypeNumber {
		n := sigs.Length()
		if n > 0 {
			meta.Signals = make([]string, 0, n)
			for i := 0; i < n; i++ {
				meta.Signals = append(meta.Signals, jsStr(sigs.Index(i)))
			}
		}
	}
	return meta
}

func goValToJS(global js.Value, v any) js.Value {
	switch x := v.(type) {
	case nil:
		return js.Null()
	case js.Value:
		return x
	case bool:
		return js.ValueOf(x)
	case string:
		return js.ValueOf(x)
	case int:
		return js.ValueOf(x)
	case int8:
		return js.ValueOf(int(x))
	case int16:
		return js.ValueOf(int(x))
	case int32:
		return js.ValueOf(x)
	case int64:
		return js.ValueOf(float64(x))
	case uint:
		return js.ValueOf(float64(x))
	case uint8:
		return js.ValueOf(int(x))
	case uint16:
		return js.ValueOf(int(x))
	case uint32:
		return js.ValueOf(float64(x))
	case uint64:
		return js.ValueOf(float64(x))
	case float32:
		return js.ValueOf(float64(x))
	case float64:
		return js.ValueOf(x)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return js.Null()
		}
		jsonObj := global.Get("JSON")
		if !isJSObject(jsonObj) {
			return js.Null()
		}
		var out js.Value
		func() {
			defer func() {
				if recover() != nil {
					out = js.Null()
				}
			}()
			out = jsonObj.Call("parse", string(b))
		}()
		return out
	}
}

func jsValToGo(global js.Value, v js.Value) any {
	switch v.Type() {
	case js.TypeString:
		return v.String()
	case js.TypeNumber:
		return v.Float()
	case js.TypeBoolean:
		return v.Bool()
	case js.TypeObject:
		if v.IsNull() {
			return nil
		}
		jsonObj := global.Get("JSON")
		if !isJSObject(jsonObj) {
			return nil
		}
		var raw string
		func() {
			defer func() { _ = recover() }()
			s := jsonObj.Call("stringify", v)
			if s.Type() == js.TypeString {
				raw = s.String()
			}
		}()
		if raw == "" {
			return nil
		}
		var out any
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil
		}
		return out
	default:
		return nil
	}
}
