package mcpserver

import (
	"strings"
	"testing"
)

// TestFWSignalListHintOnlyWhenEmpty checks that an empty fw_signal_list says
// what it lists, and that a non-empty list carries no hint.
func TestFWSignalListHintOnlyWhenEmpty(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		_, h := newObserveTestServer(t, &signalRuntimeHub{})
		_, _, env := callObserveTool(t, h, 1, "fw_signal_list", map[string]any{"sessionId": "tab-1"})
		if env["ok"] != true {
			t.Fatalf("env = %+v, want ok", env)
		}
		data, _ := env["data"].(map[string]any)
		hint, _ := data["hint"].(string)
		if !strings.Contains(hint, "DevKey") || !strings.Contains(hint, "not listed") {
			t.Errorf("hint = %q, want the DevKey and not-listed wording", hint)
		}
		if list, _ := data["signals"].([]any); len(list) != 0 {
			t.Errorf("signals = %v, want an empty list", list)
		}
	})

	t.Run("not empty", func(t *testing.T) {
		_, h := newObserveTestServer(t, &signalRuntimeHub{sigs: []SignalSnapshot{{Key: "count", Value: 1}}})
		_, _, env := callObserveTool(t, h, 2, "fw_signal_list", map[string]any{"sessionId": "tab-1"})
		data, _ := env["data"].(map[string]any)
		if _, present := data["hint"]; present {
			t.Errorf("non-empty list carries a hint: %v", data["hint"])
		}
	})
}
