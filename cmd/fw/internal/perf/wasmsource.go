package perf

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/wasmsym"
)

// WasmLocator reads the Go WebAssembly module of a build output directory,
// named by its manifest, and returns the function that maps the WebAssembly
// frames of a CPU profile to Go source positions, for Names.Locate. A module
// that cannot be read, or whose Go release the line table does not support,
// gives a nil function and the reason, which the caller adds to the summary's
// warnings. The profile then keeps the names.
func WasmLocator(outDir string) (func(CallFrame) (GoLocation, bool), string) {
	m, _, err := OpenBuiltWasm(outDir)
	if err != nil {
		return nil, "Go line mapping unavailable: " + err.Error()
	}
	return func(f CallFrame) (GoLocation, bool) { return LocateWasm(m, f) }, ""
}

// LocateWasm maps one WebAssembly frame of a CPU profile or a paused stack to
// its Go source position in module m. It reports false when the frame cannot
// be mapped, and see WasmFrames for when that is.
func LocateWasm(m *wasmsym.Module, f CallFrame) (GoLocation, bool) {
	frames, ok := WasmFrames(m, f)
	if !ok {
		return GoLocation{}, false
	}
	in := frames[0]
	return GoLocation{Function: in.Function, File: in.File, Line: in.Line}, true
}

// WasmFrames maps one WebAssembly frame to the Go frames at its position,
// innermost first. The frame's URL must be a Wasm script, and its ColumnNumber
// the byte offset of the position in module m. The physical function's name
// must be the one the browser reports, or the module is not the one that ran,
// and the frame is not mapped.
func WasmFrames(m *wasmsym.Module, f CallFrame) ([]wasmsym.Frame, bool) {
	if !strings.HasPrefix(f.URL, "wasm:") && !strings.HasSuffix(f.URL, ".wasm") {
		return nil, false
	}
	frames, err := m.LookupPC(uint32(f.ColumnNumber))
	if err != nil || len(frames) == 0 {
		return nil, false
	}
	if sanitizeName(frames[len(frames)-1].Function) != f.FunctionName {
		return nil, false
	}
	return frames, true
}

// OpenBuiltWasm opens the Wasm module that the manifest of a build output
// directory names, and returns it with its bytes. The bytes let a caller check
// that a running page loaded this module.
func OpenBuiltWasm(outDir string) (*wasmsym.Module, []byte, error) {
	data, err := readBuiltWasm(outDir)
	if err != nil {
		return nil, nil, err
	}
	m, err := wasmsym.Open(data)
	if err != nil {
		return nil, nil, err
	}
	return m, data, nil
}

// readBuiltWasm returns the Wasm module the manifest of outDir names.
func readBuiltWasm(outDir string) ([]byte, error) {
	var manifest struct {
		Assets struct {
			Wasm string `json:"wasm"`
		} `json:"assets"`
	}
	raw, err := os.ReadFile(filepath.Join(outDir, "fw-manifest.json"))
	if err != nil {
		raw, err = os.ReadFile(filepath.Join(outDir, "manifest.json"))
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, err
	}
	if manifest.Assets.Wasm == "" || filepath.Base(manifest.Assets.Wasm) != manifest.Assets.Wasm {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(filepath.Join(outDir, manifest.Assets.Wasm))
}
