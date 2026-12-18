//go:build js && wasm

package fwlog

import (
	"io"
	"log/slog"
	"strings"
	"syscall/js"
)

func jsNil(v js.Value) bool {
	return v.IsUndefined() || v.IsNull()
}

func discoverPlatformOptions(endpoint, buildHash, requestID *string, routeFn *func() string) {
	defer func() { _ = recover() }()
	g := js.Global()
	win := g.Get("window")
	if jsNil(win) {
		win = g
	}
	doc := g.Get("document")

	if *endpoint == "" {
		if v := readMetaContent(doc, "fw-telemetry"); v != "" {
			*endpoint = v
		} else if v := readStringProp(win, "__FW_TELEMETRY_ENDPOINT__"); v != "" {
			*endpoint = v
		}
	}
	if *requestID == "" {
		if v := readMetaContent(doc, "fw-request-id"); v != "" {
			*requestID = v
		}
	}
	if *buildHash == "" {
		if v := readLoaderBuildHash(win); v != "" {
			*buildHash = v
		} else if v := readMetaContent(doc, "fw-build"); v != "" {
			*buildHash = v
		}
	}
	if *routeFn == nil {
		*routeFn = currentPathname
	}
}

func readMetaContent(doc js.Value, name string) string {
	if jsNil(doc) {
		return ""
	}
	qs := doc.Get("querySelector")
	if qs.Type() != js.TypeFunction {
		return ""
	}
	el := doc.Call("querySelector", `meta[name="`+name+`"]`)
	if jsNil(el) {
		return ""
	}
	ga := el.Get("getAttribute")
	if ga.Type() != js.TypeFunction {
		return ""
	}
	val := el.Call("getAttribute", "content")
	if val.Type() != js.TypeString {
		return ""
	}
	return strings.TrimSpace(val.String())
}

func readStringProp(obj js.Value, prop string) string {
	if jsNil(obj) {
		return ""
	}
	v := obj.Get(prop)
	if v.Type() != js.TypeString {
		return ""
	}
	return strings.TrimSpace(v.String())
}

func readLoaderBuildHash(scope js.Value) string {
	if jsNil(scope) {
		return ""
	}
	loader := scope.Get("__FW_LOADER__")
	if jsNil(loader) || loader.Type() != js.TypeObject {
		return ""
	}
	return readStringProp(loader, "buildHash")
}

func currentPathname() string {
	defer func() { _ = recover() }()
	win := js.Global().Get("window")
	if jsNil(win) {
		return ""
	}
	loc := win.Get("location")
	if jsNil(loc) {
		return ""
	}
	return readStringProp(loc, "pathname")
}

func installPlatformHooks(h *BrowserHandler) func() {
	defer func() { _ = recover() }()
	g := js.Global()
	win := g.Get("window")
	if jsNil(win) {
		win = g
	}

	setLevelFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].Type() != js.TypeString {
			return false
		}
		lvl, ok := parseLevelString(args[0].String())
		if !ok {
			return false
		}
		h.SetLevel(lvl)
		return true
	})
	win.Set("__FW_SET_LOG_LEVEL__", setLevelFn)

	var pageHideFn js.Func
	hasPageHide := false
	if addFn := win.Get("addEventListener"); addFn.Type() == js.TypeFunction {
		pageHideFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
			persisted := false
			if len(args) > 0 && !jsNil(args[0]) {
				p := args[0].Get("persisted")
				if p.Type() == js.TypeBoolean {
					persisted = p.Bool()
				}
			}
			if persisted {
				_ = h.Flush()
			} else {
				_ = h.Close()
			}
			return nil
		})
		win.Call("addEventListener", "pagehide", pageHideFn)
		hasPageHide = true
	}

	return func() {
		defer func() { _ = recover() }()
		if hasPageHide {
			if rmFn := win.Get("removeEventListener"); rmFn.Type() == js.TypeFunction {
				win.Call("removeEventListener", "pagehide", pageHideFn)
			}
			pageHideFn.Release()
		}
		cur := win.Get("__FW_SET_LOG_LEVEL__")
		if cur.Equal(setLevelFn.Value) {
			win.Delete("__FW_SET_LOG_LEVEL__")
		}
		setLevelFn.Release()
	}
}

func writeConsole(_ io.Writer, lvl slog.Level, payload []byte) {
	defer func() { _ = recover() }()
	console := js.Global().Get("console")
	if jsNil(console) {
		return
	}
	method := "info"
	switch {
	case lvl >= slog.LevelError:
		method = "error"
	case lvl >= slog.LevelWarn:
		method = "warn"
	case lvl >= slog.LevelInfo:
		method = "info"
	default:
		method = "debug"
	}
	fn := console.Get(method)
	if fn.Type() != js.TypeFunction {
		fn = console.Get("log")
		if fn.Type() != js.TypeFunction {
			return
		}
		console.Call("log", string(payload))
		return
	}
	console.Call(method, string(payload))
}

func defaultTransport(endpoint string, payload []byte) error {
	defer func() { _ = recover() }()
	g := js.Global()
	body := string(payload)

	if nav := g.Get("navigator"); !jsNil(nav) {
		if sendFn := nav.Get("sendBeacon"); sendFn.Type() == js.TypeFunction {
			var sent js.Value
			if blobCtor := g.Get("Blob"); blobCtor.Type() == js.TypeFunction {
				arr := g.Get("Array").New(body)
				opts := g.Get("Object").New()
				opts.Set("type", "application/json")
				blob := blobCtor.New(arr, opts)
				sent = nav.Call("sendBeacon", endpoint, blob)
			} else {
				sent = nav.Call("sendBeacon", endpoint, body)
			}
			if sent.Type() == js.TypeBoolean && sent.Bool() {
				return nil
			}
		}
	}

	if fetchFn := g.Get("fetch"); fetchFn.Type() == js.TypeFunction {
		headers := g.Get("Object").New()
		headers.Set("Content-Type", "application/json")
		init := g.Get("Object").New()
		init.Set("method", "POST")
		init.Set("headers", headers)
		init.Set("body", body)
		init.Set("keepalive", true)
		g.Call("fetch", endpoint, init)
	}
	return nil
}
