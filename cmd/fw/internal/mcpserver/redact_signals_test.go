package mcpserver

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

func TestRedactSignalValue(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value any
		want  any
	}{
		{name: "plain string is kept", key: "orders.filter", value: "open", want: "open"},
		{name: "number is kept", key: "count", value: float64(3), want: float64(3)},
		{name: "sensitive signal key hides the whole value", key: "session.token", value: "tok-plain-value", want: telemetry.Redacted},
		{name: "sensitive key hides an object", key: "auth", value: map[string]any{"user": "ann"}, want: telemetry.Redacted},
		{name: "sensitive key inside an object", key: "form", value: map[string]any{"password": "hunter2", "user": "ann"}, want: map[string]any{"password": telemetry.Redacted, "user": "ann"}},
		{name: "sensitive key inside an array of objects", key: "rows", value: []any{map[string]any{"apiKey": "k1"}, map[string]any{"id": "7"}}, want: []any{map[string]any{"apiKey": telemetry.Redacted}, map[string]any{"id": "7"}}},
		{name: "array under sensitive name", key: "cookies", value: []any{"a=b"}, want: telemetry.Redacted},
		{name: "bearer credential in a string", key: "lastLog", value: "sent Bearer abcdef123456", want: "sent Bearer " + telemetry.Redacted},
		{name: "known API key prefix in a string", key: "note", value: "ghp_abcdefghijklmnop", want: telemetry.Redacted},
		{name: "email address in a string", key: "note", value: "ping ann@example.com", want: "ping " + telemetry.Redacted},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := redactSignalValue(tc.key, tc.value)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("redactSignalValue(%q, %v) = %v, want %v", tc.key, tc.value, got, tc.want)
			}
		})
	}
}

func TestRedactSignalsDoesNotModifyInput(t *testing.T) {
	in := []SignalSnapshot{{Key: "session.token", Value: "tok-plain-value"}}
	out := redactSignals(in)
	if in[0].Value != "tok-plain-value" {
		t.Fatalf("input value = %v, want unchanged", in[0].Value)
	}
	if out[0].Value != telemetry.Redacted {
		t.Fatalf("output value = %v, want %q", out[0].Value, telemetry.Redacted)
	}
	if redactSignals(nil) != nil {
		t.Errorf("redactSignals(nil) = non-nil, want nil")
	}
}

// signalRuntimeHub serves fixed signals and inspect data to the signal tools.
type signalRuntimeHub struct {
	mockObserveHub
	sigs []SignalSnapshot
}

func (h *signalRuntimeHub) Signals(string) ([]SignalSnapshot, error) { return h.sigs, nil }

func (h *signalRuntimeHub) Inspect(ctx context.Context, sessionID string) (InspectSnapshot, error) {
	return InspectSnapshot{SessionID: sessionID, Route: "/", Signals: h.sigs}, nil
}

func (h *signalRuntimeHub) GetSignal(_, key string) (SignalSnapshot, error) {
	for _, s := range h.sigs {
		if s.Key == key {
			return s, nil
		}
	}
	return SignalSnapshot{Key: key}, nil
}

// secretSignals holds values that must never reach an agent through a signal tool.
func secretSignals() []SignalSnapshot {
	return []SignalSnapshot{
		{Key: "session.token", TypeTag: "string", Value: "tok-plain-7f3a"},
		{Key: "login", TypeTag: "object", Value: map[string]any{"user": "ann", "password": "hunter2-plain"}},
		{Key: "note", TypeTag: "string", Value: "reach ann@example.com"},
		{Key: "orders.filter", TypeTag: "string", Value: "open"},
	}
}

// signalJSON returns the JSON a tool sent and fails the test if a secret from
// secretSignals survives in it.
func signalJSON(t *testing.T, tool string, raw any) string {
	t.Helper()
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("%s: marshal result: %v", tool, err)
	}
	text := string(b)
	for _, secret := range []string{"tok-plain-7f3a", "hunter2-plain", "ann@example.com"} {
		if strings.Contains(text, secret) {
			t.Errorf("%s result contains %q, want it redacted: %s", tool, secret, text)
		}
	}
	return text
}

func TestSignalToolsRedactSecretValues(t *testing.T) {
	hub := &signalRuntimeHub{sigs: secretSignals()}
	_, h := newObserveTestServer(t, hub)

	t.Run("fw_signal_list", func(t *testing.T) {
		_, _, env := callObserveTool(t, h, 1, "fw_signal_list", map[string]any{"sessionId": "tab-1"})
		if env["ok"] != true {
			t.Fatalf("fw_signal_list env = %+v, want ok", env)
		}
		if text := signalJSON(t, "fw_signal_list", env["data"]); !strings.Contains(text, `"open"`) {
			t.Errorf("fw_signal_list lost the ordinary value: %s", text)
		}
	})

	t.Run("fw_inspect", func(t *testing.T) {
		_, _, env := callObserveTool(t, h, 2, "fw_inspect", map[string]any{"sessionId": "tab-1"})
		if env["ok"] != true {
			t.Fatalf("fw_inspect env = %+v, want ok", env)
		}
		if text := signalJSON(t, "fw_inspect", env["data"]); !strings.Contains(text, `"open"`) {
			t.Errorf("fw_inspect lost the ordinary value: %s", text)
		}
	})

	t.Run("fw_signal_get", func(t *testing.T) {
		_, _, env := callObserveTool(t, h, 3, "fw_signal_get", map[string]any{"sessionId": "tab-1", "key": "session.token"})
		if env["ok"] != true {
			t.Fatalf("fw_signal_get env = %+v, want ok", env)
		}
		signalJSON(t, "fw_signal_get", env["data"])
	})
}
