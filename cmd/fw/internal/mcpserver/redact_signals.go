package mcpserver

import "github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"

// redactSignal returns sig with its value scrubbed by the telemetry rules that
// fw_console and fw_network use. Signal values come from the page as JSON, so a
// secret can sit under a key whose name is sensitive (password, token, cookie and
// the like) or inside a string as a bearer token, JWT, known API-key format or
// email address. The signal's own key counts as the name of its value.
// The input is not modified.
func redactSignal(sig SignalSnapshot) SignalSnapshot {
	sig.Value = redactSignalValue(sig.Key, sig.Value)
	return sig
}

// redactSignals applies redactSignal to every entry, returning a new slice.
func redactSignals(sigs []SignalSnapshot) []SignalSnapshot {
	if sigs == nil {
		return nil
	}
	out := make([]SignalSnapshot, len(sigs))
	for i, sig := range sigs {
		out[i] = redactSignal(sig)
	}
	return out
}

// redactSignalValue scrubs one JSON value that was stored under name. A sensitive
// name replaces the whole value. Otherwise maps are walked key by key and arrays
// inherit the name of the value they sit under, so a secret-named key anywhere in
// the value is replaced and strings are scrubbed as text.
func redactSignalValue(name string, v any) any {
	if telemetry.IsSensitiveName(name) {
		return telemetry.Redacted
	}
	switch x := v.(type) {
	case string:
		return telemetry.RedactText(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = redactSignalValue(k, e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = redactSignalValue(name, e)
		}
		return out
	default:
		return v
	}
}
