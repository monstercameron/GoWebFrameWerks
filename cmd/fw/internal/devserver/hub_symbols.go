package devserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// wasmFrameIndex matches a Wasm frame the browser reports without a name, such
// as "wasm-function[7]". The index is the post-wasm-opt function index.
var wasmFrameIndex = regexp.MustCompile(`^(?:wasm-)?func(?:tion)?\[(\d+)\]$`)

// symbolizeEntries names the Wasm frames in console entries from the newest
// app.*.sym.json in the app's dist directory. It is best effort: without a map,
// or with one that does not parse, the frames stay as the browser reported them.
// Entries are copied before they change, so the store keeps the raw frames.
func (h *AgentHub) symbolizeEntries(entries []telemetry.ConsoleEntry) {
	if h.projectDir == "" {
		return
	}
	var sm *diag.SymbolMap
	for i := range entries {
		copied := false
		for j, f := range entries[i].Stack {
			if !wasmFrameIndex.MatchString(f.Function) {
				continue
			}
			if sm == nil {
				sm = loadNewestSymbolMap(filepath.Join(h.projectDir, "dist"))
				if sm == nil {
					return
				}
			}
			name, ok := symbolFor(sm, f.Function)
			if !ok {
				continue
			}
			if !copied {
				entries[i].Stack = append([]telemetry.Frame(nil), entries[i].Stack...)
				copied = true
			}
			entries[i].Stack[j].Function = name
		}
	}
}

// symbolFor returns the Go name of a Wasm frame, if the map has one.
func symbolFor(sm *diag.SymbolMap, function string) (string, bool) {
	m := wasmFrameIndex.FindStringSubmatch(function)
	if len(m) != 2 {
		return "", false
	}
	idx, err := strconv.Atoi(m[1])
	if err != nil {
		return "", false
	}
	name, ok := sm.Functions[idx]
	return name, ok && name != ""
}

// loadNewestSymbolMap reads the most recently written app.*.sym.json in dir.
// It returns nil when there is none or it does not parse.
func loadNewestSymbolMap(dir string) *diag.SymbolMap {
	matches, _ := filepath.Glob(filepath.Join(dir, "app.*.sym.json"))
	var newest string
	var newestTime int64
	for _, p := range matches {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if t := info.ModTime().UnixNano(); newest == "" || t > newestTime {
			newest, newestTime = p, t
		}
	}
	if newest == "" {
		return nil
	}
	raw, err := os.ReadFile(newest)
	if err != nil {
		return nil
	}
	var sm diag.SymbolMap
	if err := json.Unmarshal(raw, &sm); err != nil {
		return nil
	}
	return &sm
}
