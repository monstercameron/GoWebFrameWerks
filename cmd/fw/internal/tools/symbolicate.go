package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/wasmsym"
)

var reWasmFuncIndex = regexp.MustCompile(`(?:wasm-)?func(?:tion)?\[(\d+)\]`)

// SymbolMatch records a resolved post-wasm-opt function index.
type SymbolMatch struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

// SymbolicateResult summarizes `fw symbolicate` output.
type SymbolicateResult struct {
	SymFile           string            `json:"symFile"`
	SymbolicatedTrace string            `json:"symbolicatedTrace"`
	Resolved          []SymbolMatch     `json:"resolved"`
	Buckets           diag.StackBuckets `json:"buckets"`
	// Mode is how the positions were resolved: "line-table" (the Go line table
	// of the module), "symbol-map" (a .sym.json), "names" (the module's name
	// section) or "none" (the trace is returned unchanged).
	Mode string `json:"mode"`
	// Warnings says why a better source was not used, such as a module whose
	// Go release the line table does not read.
	Warnings []string `json:"warnings,omitempty"`
}

// Symbolicate resolves the positions in stackTrace, which are wasm-function[N]:0xOFF
// as Chrome and Node print them. A Go module (wasmOrSymPath, or the build's
// manifest) is read through its Go line table, so each position becomes
// "pkg.Func (file.go:line)" and no symbol map is needed. When the line table
// cannot be read, the positions fall back to a .sym.json map, then to the
// module's name section, and the reason goes in Warnings. The trace is
// classified into 3 bounded LLM buckets.
func Symbolicate(projectDir string, cfg config.Config, wasmOrSymPath, stackTrace string) (SymbolicateResult, error) {
	if strings.TrimSpace(stackTrace) == "" {
		return SymbolicateResult{}, fmt.Errorf("stack trace is empty (pass --stack <trace|file> or pipe via stdin)")
	}
	var warnings []string
	wasmPath := wasmModulePath(projectDir, cfg, wasmOrSymPath)
	var wasmData []byte
	if wasmPath != "" {
		data, err := os.ReadFile(wasmPath)
		if err != nil {
			warnings = append(warnings, "read "+filepath.ToSlash(wasmPath)+": "+err.Error())
		} else {
			wasmData = data
			m, err := wasmsym.Open(data)
			if err != nil {
				warnings = append(warnings, "Go line table unavailable: "+err.Error())
			} else if out, mapped := m.Annotate(stackTrace); mapped > 0 {
				return SymbolicateResult{SymbolicatedTrace: out, Buckets: diag.ClassifyStack(out), Mode: "line-table", Warnings: warnings}, nil
			} else {
				warnings = append(warnings, "no position of the trace is in the module's Go line table")
			}
		}
	}

	symPath, err := resolveSymMapPath(projectDir, cfg, wasmOrSymPath)
	if err == nil {
		res, serr := symbolicateWithMap(symPath, stackTrace)
		if serr == nil {
			res.Mode, res.Warnings = "symbol-map", warnings
			return res, nil
		}
		err = serr
	}
	if wasmData != nil {
		names, nerr := wasmsym.ReadNames(wasmData)
		if nerr == nil && len(names) > 0 {
			out, mapped := wasmsym.AnnotateNames(names, stackTrace)
			if mapped > 0 {
				return SymbolicateResult{SymbolicatedTrace: out, Buckets: diag.ClassifyStack(out), Mode: "names", Warnings: warnings}, nil
			}
		}
	}
	if err != nil {
		if len(warnings) > 0 {
			return SymbolicateResult{}, fmt.Errorf("%w (%s)", err, strings.Join(warnings, "; "))
		}
		return SymbolicateResult{}, err
	}
	return SymbolicateResult{SymbolicatedTrace: stackTrace, Buckets: diag.ClassifyStack(stackTrace), Mode: "none", Warnings: warnings}, nil
}

// symbolicateWithMap resolves the positions with a .sym.json map.
func symbolicateWithMap(symPath, stackTrace string) (SymbolicateResult, error) {
	rawSym, err := os.ReadFile(symPath)
	if err != nil {
		return SymbolicateResult{}, fmt.Errorf("read symbol map %q: %w", symPath, err)
	}
	var sm diag.SymbolMap
	if err := json.Unmarshal(rawSym, &sm); err != nil {
		return SymbolicateResult{}, fmt.Errorf("parse symbol map %q: %w", symPath, err)
	}

	seen := make(map[int]bool)
	resolved := make([]SymbolMatch, 0)
	symbolicated := reWasmFuncIndex.ReplaceAllStringFunc(stackTrace, func(match string) string {
		sub := reWasmFuncIndex.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		idx, convErr := strconv.Atoi(sub[1])
		if convErr != nil {
			return match
		}
		name, ok := sm.Functions[idx]
		if !ok {
			return match
		}
		if !seen[idx] {
			seen[idx] = true
			resolved = append(resolved, SymbolMatch{Index: idx, Name: name})
		}
		return name
	})

	buckets := diag.ClassifyStack(symbolicated)
	return SymbolicateResult{
		SymFile:           filepath.ToSlash(symPath),
		SymbolicatedTrace: symbolicated,
		Resolved:          resolved,
		Buckets:           buckets,
	}, nil
}

// wasmModulePath returns the Wasm module to read: the --wasm argument when it
// names a .wasm file, otherwise the module the build manifest names. It returns
// "" when there is none.
func wasmModulePath(projectDir string, cfg config.Config, wasmOrSymPath string) string {
	if wasmOrSymPath != "" {
		if !strings.HasSuffix(strings.ToLower(wasmOrSymPath), ".wasm") || strings.ContainsRune(wasmOrSymPath, 0) {
			return ""
		}
		if filepath.IsAbs(wasmOrSymPath) || projectDir == "" {
			return wasmOrSymPath
		}
		return filepath.Join(projectDir, wasmOrSymPath)
	}
	outDir := cfg.App.OutDir
	if outDir == "" {
		outDir = "./dist"
	}
	if !filepath.IsAbs(outDir) && projectDir != "" {
		outDir = filepath.Join(projectDir, outDir)
	}
	for _, dir := range []string{outDir, filepath.Join(projectDir, ".fw", "dev")} {
		for _, mfName := range []string{"fw-manifest.json", "manifest.json"} {
			raw, err := os.ReadFile(filepath.Join(dir, mfName))
			if err != nil {
				continue
			}
			var m config.Manifest
			if json.Unmarshal(raw, &m) == nil && m.Assets.Wasm != "" && filepath.Base(m.Assets.Wasm) == m.Assets.Wasm {
				return filepath.Join(dir, m.Assets.Wasm)
			}
		}
	}
	return ""
}

func resolveSymMapPath(projectDir string, cfg config.Config, wasmOrSymPath string) (string, error) {
	if wasmOrSymPath != "" {
		if strings.ContainsRune(wasmOrSymPath, 0) || strings.HasPrefix(strings.TrimSpace(wasmOrSymPath), "-") {
			return "", fmt.Errorf("invalid --wasm/--sym path %q", wasmOrSymPath)
		}
		target := wasmOrSymPath
		if !filepath.IsAbs(target) && projectDir != "" {
			target = filepath.Join(projectDir, target)
		}
		if strings.HasSuffix(strings.ToLower(target), ".wasm") {
			target = trimWasmSuffixFold(target) + ".sym.json"
		}
		return target, nil
	}

	outDir := cfg.App.OutDir
	if outDir == "" {
		outDir = "./dist"
	}
	if !filepath.IsAbs(outDir) && projectDir != "" {
		outDir = filepath.Join(projectDir, outDir)
	}

	// Check fw-manifest.json first.
	for _, mfName := range []string{"fw-manifest.json", "manifest.json"} {
		raw, err := os.ReadFile(filepath.Join(outDir, mfName))
		if err != nil {
			continue
		}
		var m config.Manifest
		if json.Unmarshal(raw, &m) == nil {
			if m.Assets.SymMap != "" {
				cand := filepath.Join(outDir, m.Assets.SymMap)
				if _, statErr := os.Stat(cand); statErr == nil {
					return cand, nil
				}
				if projectDir != "" {
					privCand := filepath.Join(projectDir, m.Assets.SymMap)
					if _, statErr := os.Stat(privCand); statErr == nil {
						return privCand, nil
					}
					privSym := filepath.Join(projectDir, ".fw", "symbols", filepath.Base(m.Assets.SymMap))
					if _, statErr := os.Stat(privSym); statErr == nil {
						return privSym, nil
					}
				}
				return cand, nil
			}
			if m.Assets.Wasm != "" {
				symBase := trimWasmSuffixFold(m.Assets.Wasm) + ".sym.json"
				cand := filepath.Join(outDir, symBase)
				if _, statErr := os.Stat(cand); statErr == nil {
					return cand, nil
				}
				if projectDir != "" {
					privSym := filepath.Join(projectDir, ".fw", "symbols", filepath.Base(symBase))
					if _, statErr := os.Stat(privSym); statErr == nil {
						return privSym, nil
					}
				}
			}
		}
	}

	if matches, _ := filepath.Glob(filepath.Join(outDir, "*.sym.json")); len(matches) > 0 {
		return matches[0], nil
	}
	if projectDir != "" {
		if matches, _ := filepath.Glob(filepath.Join(projectDir, ".fw", "symbols", "*.sym.json")); len(matches) > 0 {
			return matches[0], nil
		}
	}
	return "", fmt.Errorf("no .sym.json symbol map found in %q (pass --wasm or --sym)", outDir)
}

// trimWasmSuffixFold removes a trailing ".wasm" in any letter case. Callers
// test the suffix with strings.ToLower, so the trim must match it the same way.
func trimWasmSuffixFold(s string) string {
	const suffix = ".wasm"
	if len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix) {
		return s[:len(s)-len(suffix)]
	}
	return s
}
