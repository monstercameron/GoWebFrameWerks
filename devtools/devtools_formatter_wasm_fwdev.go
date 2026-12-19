//go:build fwdev && js && wasm

package devtools

import (
	"strconv"
	"syscall/js"
)

// --- 3. Chrome Console Custom Object Formatters (window.devtoolsFormatters) ---

func (s *wasmSession) installFormatter() {
	if !isJSObject(s.win) {
		return
	}
	objCtor := s.global.Get("Object")
	arrCtor := s.global.Get("Array")

	formatter := objCtor.New()
	formatter.Set("__fwFormatter", true)

	formatter.Set("header", s.trackFunc(func(_ js.Value, args []js.Value) any {
		return formatHeader(s.global, args)
	}))
	formatter.Set("hasBody", s.trackFunc(func(_ js.Value, args []js.Value) any {
		return formatHasBody(args)
	}))
	formatter.Set("body", s.trackFunc(func(_ js.Value, args []js.Value) any {
		return formatBody(s.global, args)
	}))

	fmts := s.win.Get("devtoolsFormatters")
	if !isJSObject(fmts) || fmts.Get("length").Type() != js.TypeNumber {
		fmts = arrCtor.New()
		s.win.Set("devtoolsFormatters", fmts)
	}

	replaced := false
	n := fmts.Length()
	for i := 0; i < n; i++ {
		entry := fmts.Index(i)
		if isJSObject(entry) && entry.Get("__fwFormatter").Truthy() {
			fmts.SetIndex(i, formatter)
			replaced = true
			break
		}
	}
	if !replaced {
		fmts.Call("push", formatter)
	}
}

func removeFormatter(win js.Value) {
	defer func() { _ = recover() }()
	if !isJSObject(win) {
		return
	}
	fmts := win.Get("devtoolsFormatters")
	if !isJSObject(fmts) || fmts.Get("length").Type() != js.TypeNumber {
		return
	}
	for i := fmts.Length() - 1; i >= 0; i-- {
		entry := fmts.Index(i)
		if isJSObject(entry) && entry.Get("__fwFormatter").Truthy() {
			fmts.Call("splice", i, 1)
		}
	}
}

func fwTypeOf(args []js.Value) (js.Value, string) {
	if len(args) == 0 || !isJSObject(args[0]) {
		return js.Undefined(), ""
	}
	t := args[0].Get("__fwType")
	if t.Type() != js.TypeString {
		return js.Undefined(), ""
	}
	s := t.String()
	switch s {
	case "fw.signal", "fw.memory", "fw.owner", "fw.span":
		return args[0], s
	default:
		return js.Undefined(), ""
	}
}

func formatHeader(global js.Value, args []js.Value) (out any) {
	defer func() {
		if recover() != nil {
			out = js.Null()
		}
	}()
	obj, typ := fwTypeOf(args)
	if typ == "" {
		return js.Null()
	}

	switch typ {
	case "fw.signal":
		key := jsStr(obj.Get("key"))
		return jsonML(global, "span", "",
			jsonML(global, "span", "color:#0ea5e9;font-weight:bold;", "Signal"),
			" ",
			jsonML(global, "span", "color:#a855f7;", key),
			" = ",
			jsonMLObject(global, obj.Get("value")),
		)
	case "fw.memory":
		heapMB := formatBytesMB(jsNum(obj.Get("heapAllocBytes")))
		linearMB := formatBytesMB(jsNum(obj.Get("wasmLinearBytes")))
		numGC := strconv.FormatUint(uint64(jsNum(obj.Get("numGC"))), 10)
		goroutines := strconv.FormatInt(int64(jsNum(obj.Get("goroutines"))), 10)
		return jsonML(global, "span", "",
			jsonML(global, "span", "color:#10b981;font-weight:bold;", "FW Memory"),
			" heap=", heapMB, "MB / linear=", linearMB, "MB gc=", numGC, " goroutines=", goroutines,
		)
	case "fw.owner":
		name := jsStr(obj.Get("name"))
		id := strconv.FormatUint(uint64(jsNum(obj.Get("id"))), 10)
		binds := strconv.FormatInt(int64(jsNum(obj.Get("bindCount"))), 10)
		return jsonML(global, "span", "",
			jsonML(global, "span", "color:#f59e0b;font-weight:bold;", "Owner"),
			" <", name, "> #", id, " (binds=", binds, ")",
		)
	case "fw.span":
		kind := "Span"
		if obj.Get("marker").Truthy() {
			kind = "Marker"
		}
		track := jsStr(obj.Get("track"))
		label := jsStr(obj.Get("label"))
		dur := strconv.FormatFloat(jsNum(obj.Get("durationMs")), 'f', 3, 64)
		return jsonML(global, "span", "",
			jsonML(global, "span", "color:#6366f1;font-weight:bold;", kind),
			" [", track, "] ", label, " (", dur, "ms)",
		)
	default:
		return js.Null()
	}
}

func formatHasBody(args []js.Value) (out any) {
	defer func() {
		if recover() != nil {
			out = false
		}
	}()
	_, typ := fwTypeOf(args)
	return typ != ""
}

func formatBody(global js.Value, args []js.Value) (out any) {
	defer func() {
		if recover() != nil {
			out = js.Null()
		}
	}()
	obj, typ := fwTypeOf(args)
	if typ == "" {
		return js.Null()
	}

	const listStyle = "list-style-type:none;padding-left:12px;margin:0;"
	const keyStyle = "color:#94a3b8;"

	row := func(k string, v any) js.Value {
		return jsonML(global, "li", "",
			jsonML(global, "span", keyStyle, k+": "),
			v,
		)
	}

	switch typ {
	case "fw.signal":
		return jsonML(global, "ol", listStyle,
			row("key", jsStr(obj.Get("key"))),
			row("typeTag", jsStr(obj.Get("typeTag"))),
			row("value", jsonMLObject(global, obj.Get("value"))),
		)
	case "fw.memory":
		return jsonML(global, "ol", listStyle,
			row("heapAlloc", formatBytesMB(jsNum(obj.Get("heapAllocBytes")))+" MB"),
			row("heapSys", formatBytesMB(jsNum(obj.Get("heapSysBytes")))+" MB"),
			row("heapObjects", strconv.FormatUint(uint64(jsNum(obj.Get("heapObjects"))), 10)),
			row("wasmLinear", formatBytesMB(jsNum(obj.Get("wasmLinearBytes")))+" MB"),
			row("numGC", strconv.FormatUint(uint64(jsNum(obj.Get("numGC"))), 10)),
			row("lastGCPauseUs", strconv.FormatUint(uint64(jsNum(obj.Get("lastGCPauseUs"))), 10)+" us"),
			row("goroutines", strconv.FormatInt(int64(jsNum(obj.Get("goroutines"))), 10)),
		)
	case "fw.owner":
		children := []any{
			row("id", strconv.FormatUint(uint64(jsNum(obj.Get("id"))), 10)),
			row("name", jsStr(obj.Get("name"))),
			row("parentId", strconv.FormatUint(uint64(jsNum(obj.Get("parentId"))), 10)),
			row("bindCount", strconv.FormatInt(int64(jsNum(obj.Get("bindCount"))), 10)),
			row("signals", jsonMLObject(global, obj.Get("signals"))),
		}
		if el := obj.Get("element"); isJSObject(el) {
			children = append(children, row("element", jsonMLObject(global, el)))
		}
		return jsonML(global, "ol", listStyle, children...)
	case "fw.span":
		return jsonML(global, "ol", listStyle,
			row("track", jsStr(obj.Get("track"))),
			row("label", jsStr(obj.Get("label"))),
			row("color", jsStr(obj.Get("color"))),
			row("detail", jsStr(obj.Get("detail"))),
			row("startMs", strconv.FormatFloat(jsNum(obj.Get("startMs")), 'f', 3, 64)),
			row("endMs", strconv.FormatFloat(jsNum(obj.Get("endMs")), 'f', 3, 64)),
			row("durationMs", strconv.FormatFloat(jsNum(obj.Get("durationMs")), 'f', 3, 64)),
			row("marker", strconv.FormatBool(obj.Get("marker").Truthy())),
		)
	default:
		return js.Null()
	}
}

func jsonML(global js.Value, tag, style string, children ...any) js.Value {
	arr := global.Get("Array").New()
	arr.Call("push", tag)
	attrs := global.Get("Object").New()
	if style != "" {
		attrs.Set("style", style)
	}
	arr.Call("push", attrs)
	for _, c := range children {
		arr.Call("push", c)
	}
	return arr
}

func jsonMLObject(global js.Value, val js.Value) js.Value {
	arr := global.Get("Array").New()
	arr.Call("push", "object")
	attrs := global.Get("Object").New()
	attrs.Set("object", val)
	arr.Call("push", attrs)
	return arr
}
