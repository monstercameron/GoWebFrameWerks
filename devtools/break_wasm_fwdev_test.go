//go:build fwdev && js && wasm

package devtools_test

import (
	"context"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
)

func jsJSON(t *testing.T, v js.Value) string {
	t.Helper()
	return js.Global().Get("JSON").Call("stringify", v).String()
}

// TestBreakProbeStackThroughConsoleAPI drives the same window.__FW_DEVTOOLS__ calls the dev
// client script makes, under real js/wasm: runtime.Callers symbolication, the pause call
// into the dev script's function, and the bounded rings.
func TestBreakProbeStackThroughConsoleAPI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	devtools.Install(ctx)
	dt := js.Global().Get("__FW_DEVTOOLS__")
	if dt.Type() != js.TypeObject {
		t.Fatalf("__FW_DEVTOOLS__ type = %v, want object", dt.Type())
	}
	t.Cleanup(func() {
		devtools.ResetBreaks()
		devtools.ResetProbes()
		devtools.DisableProbes("")
	})

	// A js.Func invoked from Go runs once the calling goroutine yields, so the pause
	// arguments arrive on a channel the test waits on; the real dev script is plain JS.
	type pauseCall struct{ label, fields, stack string }
	calls := make(chan pauseCall, 4)
	pause := js.FuncOf(func(_ js.Value, args []js.Value) any {
		calls <- pauseCall{args[0].String(), jsJSON(t, args[1]), jsJSON(t, args[2])}
		return args[0]
	})
	t.Cleanup(pause.Release)
	js.Global().Set("__FW_BREAK__", pause)
	t.Cleanup(func() { js.Global().Delete("__FW_BREAK__") })

	cfg := js.Global().Get("Object").New()
	cfg.Set("label", "wasm.break")
	cfg.Set("mode", "pause")
	cfg.Set("condition", "n > 1")
	if res := dt.Call("configureBreak", cfg); !res.Get("ok").Bool() {
		t.Fatalf("configureBreak = %s, want ok", jsJSON(t, res))
	}
	devtools.Break("wasm.break", devtools.Int("n", 1))
	devtools.Break("wasm.break", devtools.Int("n", 2), devtools.Str("password", "pw"))
	got := <-calls
	if got.label != "wasm.break" || !strings.Contains(got.fields, `"value":"2"`) || !strings.Contains(got.fields, "[REDACTED]") || strings.Contains(got.fields, `"pw"`) {
		t.Errorf("pause got label %q fields %s, want wasm.break with n=2 and the password redacted", got.label, got.fields)
	}
	if !strings.Contains(got.stack, "TestBreakProbeStackThroughConsoleAPI") {
		t.Errorf("pause stack %s lacks the calling test function", got.stack)
	}
	select {
	case extra := <-calls:
		t.Errorf("pause called again for %+v, want the n=1 call skipped by the condition", extra)
	default:
	}

	breaks := dt.Call("breaks")
	if breaks.Length() != 1 || breaks.Index(0).Get("label").String() != "wasm.break" || !breaks.Index(0).Get("paused").Bool() {
		t.Errorf("breaks() = %s, want one paused snapshot", jsJSON(t, breaks))
	}
	frames := breaks.Index(0).Get("stack")
	if frames.Length() == 0 || !strings.Contains(frames.Index(0).Get("function").String(), "TestBreakProbeStackThroughConsoleAPI") || frames.Index(0).Get("line").Int() == 0 {
		t.Errorf("snapshot stack under wasm = %s, want symbolicated frames with line numbers", jsJSON(t, frames))
	}

	bad := js.Global().Get("Object").New()
	bad.Set("label", "wasm.break")
	bad.Set("mode", "freeze")
	if res := dt.Call("configureBreak", bad); res.Get("ok").Bool() || !strings.HasPrefix(res.Get("error").String(), "[FW-DEVTOOLS-BREAK-CONFIG] ") {
		t.Errorf("configureBreak with a bad mode = %s, want ok=false and an [FW-DEVTOOLS-BREAK-CONFIG] error", jsJSON(t, res))
	}

	probes := dt.Get("probes")
	devtools.Probe("cart.add", devtools.Int("qty", 1))
	if n := probes.Call("read", "", 0).Length(); n != 0 {
		t.Errorf("disabled probe stored %d records, want 0", n)
	}
	probes.Call("enable", "cart.*")
	devtools.Probe("cart.add", devtools.Int("qty", 2))
	devtools.Probe("other", devtools.Int("qty", 3))
	recs := probes.Call("read", "", 0)
	if recs.Length() != 1 || recs.Index(0).Get("label").String() != "cart.add" {
		t.Errorf("probes.read() = %s, want the one cart.add record", jsJSON(t, recs))
	}
	if got := jsJSON(t, probes.Call("patterns")); got != `["cart.*"]` {
		t.Errorf("probes.patterns() = %s, want [\"cart.*\"]", got)
	}
	probes.Call("disable", "")
	if got := jsJSON(t, probes.Call("patterns")); got != "[]" {
		t.Errorf("probes.patterns() after disable = %s, want []", got)
	}

	stack := dt.Call("stack")
	if text := stack.Get("text").String(); !strings.Contains(text, "goroutine ") || !strings.Contains(text, "TestBreakProbeStackThroughConsoleAPI") {
		t.Errorf("stack().text = %q, want goroutine headers and the test function", text)
	}
	if stack.Get("goroutines").Length() == 0 {
		t.Error("stack().goroutines is empty, want parsed goroutines")
	}
}

// TestBreakWithoutDevScriptStaysRecord checks that pause mode degrades to a recorded
// snapshot when the dev script has not defined window.__FW_BREAK__.
func TestBreakWithoutDevScriptStaysRecord(t *testing.T) {
	js.Global().Delete("__FW_BREAK__")
	t.Cleanup(devtools.ResetBreaks)
	if _, err := devtools.ConfigureBreak(devtools.BreakConfig{Label: "wasm.nodev", Mode: devtools.BreakPause}); err != nil {
		t.Fatalf("ConfigureBreak: %v", err)
	}
	devtools.Break("wasm.nodev")
	if n := len(devtools.Breaks()); n != 1 {
		t.Errorf("snapshots = %d, want 1 recorded without the dev script", n)
	}
}
