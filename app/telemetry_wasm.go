//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/web/vitals"
)

var (
	telemetryReqIDMu      sync.Mutex
	telemetryReqIDCached  string
	telemetryReqIDChecked bool
)

func readRequestIDMeta() string {
	telemetryReqIDMu.Lock()
	if telemetryReqIDChecked {
		id := telemetryReqIDCached
		telemetryReqIDMu.Unlock()
		return id
	}
	telemetryReqIDMu.Unlock()

	var id string
	docComplete := false
	func() {
		defer func() { _ = recover() }()
		doc := js.Global().Get("document")
		if jsNil(doc) {
			return
		}
		if rs := doc.Get("readyState"); rs.Type() == js.TypeString && rs.String() == "complete" {
			docComplete = true
		}
		el := doc.Call("querySelector", `meta[name="fw-request-id"]`)
		if jsNil(el) {
			return
		}
		c := el.Get("content")
		if c.Type() == js.TypeString {
			id = strings.TrimSpace(c.String())
		}
	}()

	if id != "" || docComplete {
		telemetryReqIDMu.Lock()
		telemetryReqIDCached = id
		telemetryReqIDChecked = true
		telemetryReqIDMu.Unlock()
	}
	return id
}

type telemetryRuntime struct{}

// StartClientTelemetry publishes ingestURL on window.__FW_TELEMETRY_ENDPOINT__
// (so LoaderJS crash beacons work even in pure CSR mode) and observes Core Web
// Vitals via web/vitals, reporting each measurement over navigator.sendBeacon
// with zero encoding/json or fmt overhead.
func StartClientTelemetry(ctx context.Context, ingestURL string, buildHash string) func() {
	if ingestURL == "" {
		return func() {}
	}
	setWindowTelemetryEndpoint(ingestURL)
	return vitals.Observe(ctx, func(m vitals.Metric) {
		sendVitalBeacon(ingestURL, buildHash, m)
	})
}

func attachClientTelemetry(cfg *telemetryConfig) {
	if cfg == nil {
		return
	}
	cfg.startClient = func(a *App, ctx context.Context, buildHash string) {
		a.startClientTelemetry(ctx, buildHash)
	}
	cfg.sendCrash = func(a *App, err error) {
		a.sendClientCrash(err)
	}
}

func (a *App) startClientTelemetry(ctx context.Context, buildHash string) {
	if a == nil || a.telemetry == nil || a.telemetry.ingestPath == "" {
		return
	}
	if buildHash == "" {
		buildHash = a.buildHash
	}
	StartClientTelemetry(ctx, a.telemetry.ingestPath, buildHash)
}

func (a *App) sendClientCrash(err error) {
	if a == nil || a.telemetry == nil || a.telemetry.ingestPath == "" || err == nil {
		return
	}
	buildHash := a.buildHash
	if bh := readLoaderBuildHash(js.Global().Get("window")); bh != "" {
		buildHash = bh
	}
	sendCrashBeacon(a.telemetry.ingestPath, buildHash, 1, err.Error())
}

func setWindowTelemetryEndpoint(ingestURL string) {
	defer func() { _ = recover() }()
	g := js.Global()
	win := g.Get("window")
	if !jsNil(win) {
		win.Set("__FW_TELEMETRY_ENDPOINT__", ingestURL)
		return
	}
	g.Set("__FW_TELEMETRY_ENDPOINT__", ingestURL)
}

func currentTelemetryPath() string {
	defer func() { _ = recover() }()
	win := js.Global().Get("window")
	if jsNil(win) {
		return ""
	}
	loc := win.Get("location")
	if jsNil(loc) {
		return ""
	}
	p := loc.Get("pathname")
	if p.Type() != js.TypeString {
		return ""
	}
	return p.String()
}

func sendVitalBeacon(endpoint, buildHash string, m vitals.Metric) {
	reqID := readRequestIDMeta()
	buf := make([]byte, 0, 224)
	buf = append(buf, `{"type":"vital","name":`...)
	buf = appendJSONString(buf, string(m.Name))
	buf = append(buf, `,"value":`...)
	buf = strconv.AppendFloat(buf, m.Value, 'f', -1, 64)
	buf = append(buf, `,"rating":`...)
	buf = appendJSONString(buf, string(m.Rating))
	buf = append(buf, `,"buildHash":`...)
	buf = appendJSONString(buf, buildHash)
	if reqID != "" {
		buf = append(buf, `,"requestId":`...)
		buf = appendJSONString(buf, reqID)
	}
	buf = append(buf, `,"url":`...)
	buf = appendJSONString(buf, scrubTelemetryText(currentTelemetryPath()))
	buf = append(buf, '}')
	sendBeaconJSON(endpoint, string(buf))
}

func sendCrashBeacon(endpoint, buildHash string, code int, errMsg string) {
	reqID := readRequestIDMeta()
	buf := make([]byte, 0, 224)
	buf = append(buf, `{"type":"crash","code":`...)
	buf = strconv.AppendInt(buf, int64(code), 10)
	buf = append(buf, `,"error":`...)
	buf = appendJSONString(buf, scrubTelemetryText(errMsg))
	buf = append(buf, `,"buildHash":`...)
	buf = appendJSONString(buf, buildHash)
	if reqID != "" {
		buf = append(buf, `,"requestId":`...)
		buf = appendJSONString(buf, reqID)
	}
	buf = append(buf, `,"url":`...)
	buf = appendJSONString(buf, scrubTelemetryText(currentTelemetryPath()))
	buf = append(buf, '}')
	sendBeaconJSON(endpoint, string(buf))
}

func sendBeaconJSON(endpoint, payload string) {
	defer func() { _ = recover() }()
	g := js.Global()
	nav := g.Get("navigator")
	if jsNil(nav) {
		return
	}
	sendFn := nav.Get("sendBeacon")
	if sendFn.Type() != js.TypeFunction {
		return
	}
	blobCtor := g.Get("Blob")
	if blobCtor.Type() == js.TypeFunction {
		arr := g.Get("Array").New(payload)
		opts := g.Get("Object").New()
		opts.Set("type", "application/json")
		blob := blobCtor.New(arr, opts)
		nav.Call("sendBeacon", endpoint, blob)
		return
	}
	nav.Call("sendBeacon", endpoint, payload)
}

func appendJSONString(dst []byte, s string) []byte {
	const hexDigits = "0123456789abcdef"
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			dst = append(dst, '\\', '"')
		case '\\':
			dst = append(dst, '\\', '\\')
		case '\b':
			dst = append(dst, '\\', 'b')
		case '\f':
			dst = append(dst, '\\', 'f')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			if c < 0x20 {
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0x0f])
			} else {
				dst = append(dst, c)
			}
		}
	}
	return append(dst, '"')
}
