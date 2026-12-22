package devserver

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// TestSymbolizeConsoleFrames checks that Wasm frames are named from the app's
// symbol map, that the store's own entries are left raw, and that a missing or
// broken map leaves every frame as the browser reported it.
func TestSymbolizeConsoleFrames(t *testing.T) {
	newEntries := func() []telemetry.ConsoleEntry {
		return []telemetry.ConsoleEntry{
			{Source: "go", Stack: []telemetry.Frame{{Function: "wasm-function[7]", URL: "app.wasm"}, {Function: "wasm-function[9]"}}},
			{Source: "js", Stack: []telemetry.Frame{{Function: "main.main"}}},
		}
	}

	t.Run("names the frames the map has", func(t *testing.T) {
		dir := t.TempDir()
		writeSymMap(t, filepath.Join(dir, "dist"), "app.abc.sym.json", `{"functions":{"7":"ui.HomePage.inc"}}`)
		h := &AgentHub{projectDir: dir}
		entries := newEntries()
		stored := entries[0].Stack
		h.symbolizeEntries(entries)
		if got := entries[0].Stack[0].Function; got != "ui.HomePage.inc" {
			t.Errorf("frame 0 = %q, want ui.HomePage.inc", got)
		}
		if got := entries[0].Stack[1].Function; got != "wasm-function[9]" {
			t.Errorf("frame 1 = %q, want it raw (the map has no entry)", got)
		}
		if got := entries[1].Stack[0].Function; got != "main.main" {
			t.Errorf("a named frame changed to %q", got)
		}
		if stored[0].Function != "wasm-function[7]" {
			t.Errorf("the source slice was changed to %q; the store must keep raw frames", stored[0].Function)
		}
	})

	t.Run("no map leaves the frames raw", func(t *testing.T) {
		h := &AgentHub{projectDir: t.TempDir()}
		entries := newEntries()
		h.symbolizeEntries(entries)
		if got := entries[0].Stack[0].Function; got != "wasm-function[7]" {
			t.Errorf("frame = %q, want raw without a map", got)
		}
	})

	t.Run("a broken map leaves the frames raw", func(t *testing.T) {
		dir := t.TempDir()
		writeSymMap(t, filepath.Join(dir, "dist"), "app.abc.sym.json", `{"functions": [`)
		h := &AgentHub{projectDir: dir}
		entries := newEntries()
		h.symbolizeEntries(entries)
		if got := entries[0].Stack[0].Function; got != "wasm-function[7]" {
			t.Errorf("frame = %q, want raw with a broken map", got)
		}
	})
}

func writeSymMap(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
