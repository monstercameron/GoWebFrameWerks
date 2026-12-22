package telemetry

import (
	"net/url"
	"regexp"
	"strings"
)

// The Wasm positions a browser reports mean nothing without the module they
// came from, and fw dev replaces that module on every build. The store therefore
// records which build the page fetched, stamps it on each entry that holds Wasm
// positions, and lets the owner of the build outputs rewrite those positions
// while the module is still there.

// wasmBuildName matches the file name of a content-hashed client module.
var wasmBuildName = regexp.MustCompile(`^app\.[0-9a-f]{12}(?:\.simd)?\.wasm$`)

// IsWasmBuildName reports whether name is a client module's file name. A page
// reports the name, so it is checked before it is used as a path.
func IsWasmBuildName(name string) bool { return wasmBuildName.MatchString(name) }

// wasmBuildOf returns the module name a request URL fetches, or "".
func wasmBuildOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	name := u.Path[strings.LastIndexByte(u.Path, '/')+1:]
	if !IsWasmBuildName(name) {
		return ""
	}
	return name
}

// IsWasmFrame reports whether f is a position in a Wasm module. Chrome names the
// script of a module by the URL it was streamed from, or wasm://wasm/<hash> for
// one instantiated from bytes.
func IsWasmFrame(f Frame) bool {
	return strings.HasPrefix(f.URL, "wasm:") || strings.HasSuffix(f.URL, ".wasm")
}

// HasWasmPositions reports whether e holds positions in a Wasm module.
func HasWasmPositions(e *ConsoleEntry) bool {
	for _, f := range e.Stack {
		if IsWasmFrame(f) {
			return true
		}
	}
	return strings.Contains(e.Text, "wasm-function[")
}

// SetSymbolizer sets the function that rewrites the Wasm positions of an entry
// before it is stored and announced. It is given the name of the module the
// entry came from, and is called with no lock held.
func (s *Store) SetSymbolizer(fn func(build string, e *ConsoleEntry)) {
	s.mu.Lock()
	s.symbolizer = fn
	s.mu.Unlock()
}

// symbolize stamps e with its module and rewrites its Wasm positions.
//
// The module is the one the page had fetched when a script of e's stack was
// first seen. Each instance has its own script URL, so an instance that a hot
// swap is replacing keeps the module it loaded, provided it logged before the
// new module was fetched.
func (s *Store) symbolize(e *ConsoleEntry) {
	if !HasWasmPositions(e) {
		return
	}
	s.mu.Lock()
	fn := s.symbolizer
	if e.Build == "" {
		e.Build = s.build
		for _, f := range e.Stack {
			if !IsWasmFrame(f) {
				continue
			}
			if name := wasmBuildOf(f.URL); name != "" {
				e.Build = name
			} else if known, ok := s.scripts[f.URL]; ok {
				e.Build = known
			} else if s.build != "" {
				if s.scripts == nil || len(s.scripts) >= maxScripts {
					s.scripts = make(map[string]string)
				}
				s.scripts[f.URL] = s.build
			}
			break
		}
	}
	s.mu.Unlock()
	if fn != nil && e.Build != "" {
		fn(e.Build, e)
	}
}

// maxScripts bounds the script to module map of one store.
const maxScripts = 64
