package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// frameworkModulePrefix marks packages that belong to GoWebFrameWerks itself.
// A heavy import brought in by one of them is a framework cost, not an app bug.
const frameworkModulePrefix = "github.com/monstercameron/GoWebFrameWerks/"

// wasmAttribution breaks a built Wasm module into package rows. It reads the
// module itself, so the rows come from the real file and always add up to
// total. When the file is not Wasm it falls back to `go tool nm`, which also
// adds an explicit other row. The returned notes explain what could not be
// attributed.
func wasmAttribution(ctx context.Context, projectDir, clientPkg, binPath string, total int64) ([]PackageSize, bool, []string) {
	data, err := os.ReadFile(binPath)
	if err != nil {
		return nil, false, []string{"size breakdown unavailable: " + err.Error()}
	}
	if bd, err := ParseWasmBreakdown(data, clientPackages(ctx, projectDir, clientPkg)); err == nil {
		var notes []string
		if !bd.NamesPresent {
			notes = append(notes, "function names are stripped from this Wasm, so the breakdown has only the data and other rows; measure a build that keeps the name section to see packages")
		} else if bd.UnmatchedFunctions > 0 {
			notes = append(notes, fmt.Sprintf("%d functions matched no package in the client graph and are in the other row", bd.UnmatchedFunctions))
		}
		return bd.Packages, bd.NamesPresent, notes
	}
	rows, err := nmAttribution(ctx, binPath, total)
	if err != nil {
		return nil, false, []string{"size breakdown unavailable: go tool nm could not read " + binPath}
	}
	return rows, len(rows) > 0, nil
}

// nmAttribution sums symbol sizes per package from `go tool nm -size`. Every
// package is kept, and an other row takes what the symbols do not cover, so
// the rows add up to total.
func nmAttribution(ctx context.Context, binPath string, total int64) ([]PackageSize, error) {
	if strings.HasPrefix(strings.TrimSpace(binPath), "-") {
		return nil, fmt.Errorf("invalid binary path %q", binPath)
	}
	out, err := exec.CommandContext(ctx, "go", "tool", "nm", "-size", binPath).Output()
	if err != nil {
		return nil, err
	}
	totals := make(map[string]int64)
	var covered int64
	for _, line := range strings.Split(string(bytes.TrimSpace(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		sz, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		totals[extractPkgFromSymbol(fields[3])] += sz
		covered += sz
	}
	res := make([]PackageSize, 0, len(totals)+1)
	for pkg, sz := range totals {
		res = append(res, PackageSize{Package: pkg, Bytes: sz})
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].Bytes != res[j].Bytes {
			return res[i].Bytes > res[j].Bytes
		}
		return res[i].Package < res[j].Package
	})
	res = append(res, PackageSize{Package: wasmRowOther, Bytes: total - covered})
	return res, nil
}

// clientPackages returns the import paths linked into the client, or nil when
// the project cannot be listed.
func clientPackages(ctx context.Context, projectDir, clientPkg string) []string {
	if projectDir == "" || clientPkg == "" {
		return nil
	}
	present, _, err := readClientGraph(ctx, projectDir, clientPkg, nil)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(present))
	for p := range present {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
