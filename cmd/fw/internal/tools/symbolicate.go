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
}

// Symbolicate resolves post-wasm-opt function indices in stackTrace using a
// .sym.json symbol map (specified via wasmOrSymPath or discovered in outDir)
// and classifies the trace into 3 bounded LLM buckets.
func Symbolicate(projectDir string, cfg config.Config, wasmOrSymPath, stackTrace string) (SymbolicateResult, error) {
	if strings.TrimSpace(stackTrace) == "" {
		return SymbolicateResult{}, fmt.Errorf("stack trace is empty (pass --stack <trace|file> or pipe via stdin)")
	}
	symPath, err := resolveSymMapPath(projectDir, cfg, wasmOrSymPath)
	if err != nil {
		return SymbolicateResult{}, err
	}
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
			target = strings.TrimSuffix(target, ".wasm") + ".sym.json"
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
				return filepath.Join(outDir, m.Assets.SymMap), nil
			}
			if m.Assets.Wasm != "" {
				cand := filepath.Join(outDir, strings.TrimSuffix(m.Assets.Wasm, ".wasm")+".sym.json")
				if _, statErr := os.Stat(cand); statErr == nil {
					return cand, nil
				}
			}
		}
	}

	matches, _ := filepath.Glob(filepath.Join(outDir, "*.sym.json"))
	if len(matches) > 0 {
		return matches[0], nil
	}
	return "", fmt.Errorf("no .sym.json symbol map found in %q (pass --wasm or --sym)", outDir)
}
