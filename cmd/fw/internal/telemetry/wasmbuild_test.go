package telemetry

import "testing"

func TestStoreGivesWasmEntriesTheirBuild(t *testing.T) {
	s := NewStore()
	var seen []string
	s.SetSymbolizer(func(build string, _ *ConsoleEntry) { seen = append(seen, build) })
	fetch := func(id, name string) {
		s.BeginRequest(id, NetworkEntry{URL: "http://127.0.0.1:1/_fw/assets/" + name}, 0, false)
	}
	entry := func(script string) string {
		return s.AddConsole(ConsoleEntry{Text: "x", Stack: []Frame{{URL: script, Line: 1, Column: 2}}}).Build
	}
	const first, second = "app.aaaaaaaaaaaa.wasm", "app.bbbbbbbbbbbb.wasm"

	if got := entry("wasm://wasm/1"); got != "" {
		t.Errorf("before any module was fetched: build %q, want none", got)
	}
	fetch("1", first)
	if got := entry("wasm://wasm/2"); got != first {
		t.Errorf("build = %q, want %q", got, first)
	}
	fetch("2", second)
	// The instance that already logged keeps its module; a new one gets the new.
	if old, fresh := entry("wasm://wasm/2"), entry("wasm://wasm/3"); old != first || fresh != second {
		t.Errorf("after a rebuild: old %q and new %q, want %q and %q", old, fresh, first, second)
	}
	// A streamed module is named by its own URL.
	if got := entry("http://127.0.0.1:1/_fw/assets/" + first); got != first {
		t.Errorf("streamed module: build = %q, want %q", got, first)
	}
	if got := s.AddConsole(ConsoleEntry{Text: "no wasm"}).Build; got != "" {
		t.Errorf("an entry without Wasm positions has build %q", got)
	}
	if len(seen) != 4 {
		t.Errorf("symbolizer calls = %v, want one for each entry with a module", seen)
	}
	for name, want := range map[string]bool{first: true, "app.0123456789ab.simd.wasm": true, "../app.aaaaaaaaaaaa.wasm": false, "app.raw.wasm": false} {
		if IsWasmBuildName(name) != want {
			t.Errorf("IsWasmBuildName(%q) = %v, want %v", name, !want, want)
		}
	}
}
