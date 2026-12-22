package mcpserver

import "testing"

// TestFWSignalListMarksAutomaticNames checks that fw_signal_list passes the
// auto flag through, so a reader can tell a source-location name from a DevKey.
func TestFWSignalListMarksAutomaticNames(t *testing.T) {
	sigs := []SignalSnapshot{
		{Key: "ui/app.go:16", Value: 0, Auto: true},
		{Key: "menuOpen", Value: false},
	}
	_, h := newObserveTestServer(t, &signalRuntimeHub{sigs: sigs})
	_, _, env := callObserveTool(t, h, 1, "fw_signal_list", map[string]any{"sessionId": "tab-1"})
	data, _ := env["data"].(map[string]any)
	list, _ := data["signals"].([]any)
	if len(list) != 2 {
		t.Fatalf("signals = %v, want 2 entries", list)
	}
	auto, _ := list[0].(map[string]any)
	explicit, _ := list[1].(map[string]any)
	if auto["auto"] != true {
		t.Errorf("automatic entry %v has auto = %v, want true", auto["key"], auto["auto"])
	}
	if _, present := explicit["auto"]; present {
		t.Errorf("explicit entry carries an auto field: %v", explicit)
	}
	if _, present := data["hint"]; present {
		t.Errorf("non-empty list carries a hint: %v", data["hint"])
	}
}
