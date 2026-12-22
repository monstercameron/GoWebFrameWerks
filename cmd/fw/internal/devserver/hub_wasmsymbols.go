package devserver

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/wasmsym"
)

// keptModules is how many parsed modules stay in memory: the build a page runs
// and the one a rebuild replaced it with.
const keptModules = 2

// wasmModules caches the parsed modules of the dev builds by file name, which
// holds the content hash, so a cached module is never stale. A wasmsym.Module
// decodes lazily and is not safe for concurrent use: use runs under the lock.
type wasmModules struct {
	mu     sync.Mutex
	names  []string // oldest first
	byName map[string]*wasmsym.Module
}

// use calls fn with the module of the build named name in outDir. It does
// nothing when that module is gone or its Go release is not supported.
func (c *wasmModules) use(outDir, name string, fn func(*wasmsym.Module)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.byName[name]
	if !ok {
		data, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			return // not cached: the file may not be written yet
		}
		m, err = wasmsym.Open(data)
		if err != nil {
			m = nil // cached, so the module is parsed once
		}
		if c.byName == nil {
			c.byName = make(map[string]*wasmsym.Module)
		}
		if len(c.names) == keptModules {
			delete(c.byName, c.names[0])
			c.names = c.names[1:]
		}
		c.byName[name] = m
		c.names = append(c.names, name)
	}
	if m != nil {
		fn(m)
	}
}

// symbolizeWasm rewrites the Wasm positions of a console entry as Go function,
// file and line, from the module of the build the entry came from. A position
// that does not map stays as it was. The frames are copied before they change.
func (h *AgentHub) symbolizeWasm(build string, e *telemetry.ConsoleEntry) {
	if h.projectDir == "" || !telemetry.IsWasmBuildName(build) || !telemetry.HasWasmPositions(e) {
		return
	}
	h.wasmModules.use(builder.DevOutDir(h.projectDir), build, func(m *wasmsym.Module) {
		e.Stack = goFrames(m, e.Stack)
		e.Text = goStackText(m, e.Text)
	})
}

// goFrames replaces each Wasm frame that maps with its Go frames, innermost
// first; a call that was inlined gives more than one.
func goFrames(m *wasmsym.Module, stack []telemetry.Frame) []telemetry.Frame {
	if !slices.ContainsFunc(stack, telemetry.IsWasmFrame) {
		return stack
	}
	out := make([]telemetry.Frame, 0, len(stack))
	for _, f := range stack {
		// Column is one past the byte offset Chrome reports.
		frames, ok := perf.WasmFrames(m, perf.CallFrame{FunctionName: strings.TrimPrefix(f.Function, "$"), URL: f.URL, ColumnNumber: f.Column - 1})
		if !ok || f.Column < 1 {
			out = append(out, f)
			continue
		}
		for _, g := range frames {
			out = append(out, telemetry.Frame{Function: g.Function, URL: g.File, Line: g.Line})
		}
	}
	return out
}

// jsWasmFrame matches the Wasm frame of a JavaScript Error.stack, such as
// "at main.work (wasm://wasm/1a2b:wasm-function[12]:0x1f0)".
var jsWasmFrame = regexp.MustCompile(`\bat (?:[^\n()]+ \()?[a-z]+://[^\s()]*?:(wasm-function\[\d+\]:0x[0-9a-fA-F]+)\)?`)

// goStackText rewrites the Wasm positions written in a console entry's text.
func goStackText(m *wasmsym.Module, text string) string {
	if !strings.Contains(text, "wasm-function[") {
		return text
	}
	text = jsWasmFrame.ReplaceAllStringFunc(text, func(frame string) string {
		position := jsWasmFrame.FindStringSubmatch(frame)[1]
		if named, n := m.Annotate(position); n == 1 {
			return "at " + named
		}
		return frame
	})
	text, _ = m.Annotate(text)
	return text
}
