package tools

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// heavyImportGraphs are the two client graphs the heavy-import check reads. A
// package can be imported only under a build tag, so both are checked.
var heavyImportGraphs = []struct {
	name string
	args []string
}{{name: "untagged"}, {name: "production", args: []string{"-tags", "production"}}}

// heavyImportReport lists each heavy import once. Owners are the nearest
// GoWebFrameWerks packages that bring it into the client, so a warning names the
// framework package to change instead of blaming the app.
type heavyImportReport struct {
	Import    string
	Graphs    []string
	Owners    []string
	Framework bool // every owner is a framework package
}

// heavyImportChecks reads the client's dependency graphs with `go list` and
// reports every heavy import that is linked. Results come in heavyWasmImports
// order, and an import appears once even when both graphs contain it.
func heavyImportChecks(ctx context.Context, projectDir, clientPkg string) []heavyImportReport {
	byImport := map[string]*heavyImportReport{}
	for _, graph := range heavyImportGraphs {
		present, importers, err := readClientGraph(ctx, projectDir, clientPkg, graph.args)
		if err != nil {
			continue
		}
		for _, h := range heavyWasmImports {
			if !present[h] {
				continue
			}
			rep := byImport[h]
			if rep == nil {
				rep = &heavyImportReport{Import: h}
				byImport[h] = rep
				rep.Owners = nearestFrameworkOwners(h, importers)
			}
			rep.Graphs = append(rep.Graphs, graph.name)
		}
	}
	out := make([]heavyImportReport, 0, len(byImport))
	for _, h := range heavyWasmImports {
		rep := byImport[h]
		if rep == nil {
			continue
		}
		rep.Framework = len(rep.Owners) > 0
		for _, o := range rep.Owners {
			if !strings.HasPrefix(o, frameworkModulePrefix) {
				rep.Framework = false
			}
		}
		out = append(out, *rep)
	}
	return out
}

// readClientGraph returns the packages linked into clientPkg for GOOS=js
// GOARCH=wasm, and the direct importers of each package.
func readClientGraph(ctx context.Context, projectDir, clientPkg string, extra []string) (map[string]bool, map[string][]string, error) {
	args := append([]string{"list", "-deps", "-f", `{{.ImportPath}} {{join .Imports " "}}`}, extra...)
	args = append(args, clientPkg)
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = projectDir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, err
	}
	present := map[string]bool{}
	importers := map[string][]string{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 {
			continue
		}
		pkg := fields[0]
		present[pkg] = true
		for _, imp := range fields[1:] {
			importers[imp] = append(importers[imp], pkg)
		}
	}
	return present, importers, sc.Err()
}

// nearestFrameworkOwners walks the reverse import graph from heavy and stops at
// the first GoWebFrameWerks package on each path. When no framework package is
// on the path, the owners are the nearest app packages.
func nearestFrameworkOwners(heavy string, importers map[string][]string) []string {
	seen := map[string]bool{heavy: true}
	queue := []string{heavy}
	var framework, app []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, imp := range importers[cur] {
			if seen[imp] {
				continue
			}
			seen[imp] = true
			if strings.HasPrefix(imp, frameworkModulePrefix) {
				framework = append(framework, imp)
				continue
			}
			queue = append(queue, imp)
			app = append(app, imp)
		}
	}
	owners := framework
	if len(owners) == 0 {
		owners = app
	}
	sort.Strings(owners)
	return owners
}

// heavyImportWarningText is the one message per heavy import.
func heavyImportWarningText(clientPkg string, rep heavyImportReport) string {
	var who string
	switch {
	case len(rep.Owners) == 0:
		who = "no package in the client graph imports it directly"
	case rep.Framework:
		who = "framework-owned: linked in by " + strings.Join(rep.Owners, ", ")
	default:
		who = "linked in by " + strings.Join(rep.Owners, ", ")
	}
	return fmt.Sprintf("heavy import %q is in the %s Wasm dependency graph (%s); %s", rep.Import, clientPkg, strings.Join(rep.Graphs, ", "), who)
}
