package tools

import (
	"go/build/constraint"
	"path"
	"sort"
	"strings"
)

// maxFreeBuildTags bounds the enumeration in constraintAllowsServer. A constraint
// with more platform tags than this is kept, since keeping a file is the safe answer.
const maxFreeBuildTags = 16

// serverBuildable reports whether a Go file can be part of a server (non-js,
// non-wasm) build. A file is excluded when its name ends in _js or _wasm, or
// when its //go:build line cannot hold with js and wasm both false. Every other
// GOOS and GOARCH may be the server's own platform, so those tags are free.
func serverBuildable(file string, src []byte) bool {
	if fileNameTargetsWasmOrJS(file) {
		return false
	}
	expr := goBuildExpr(src)
	if expr == nil {
		return true
	}
	return constraintAllowsServer(expr)
}

// fileNameTargetsWasmOrJS reports whether a file name ends in the _js or _wasm
// suffix that Go treats as a GOOS or GOARCH constraint, as in ui_js.go,
// ui_wasm.go or ui_js_test.go. Go honours only these two suffixes for the
// browser build; other platform suffixes such as _linux.go are left to the
// constraint evaluation.
func fileNameTargetsWasmOrJS(file string) bool {
	name := strings.TrimSuffix(path.Base(file), ".go")
	name = strings.TrimSuffix(name, "_test")
	if !strings.Contains(name, "_") {
		return false
	}
	last := name[strings.LastIndexByte(name, '_')+1:]
	return last == "js" || last == "wasm"
}

// goBuildExpr returns the expression of the //go:build line in the file header,
// or nil when there is none or it does not parse. A nil result means the file
// is kept.
func goBuildExpr(src []byte) constraint.Expr {
	for _, raw := range strings.Split(string(src), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if !strings.HasPrefix(line, "//go:build") {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			return nil
		}
		return expr
	}
	return nil
}

// constraintAllowsServer reports whether expr can hold for some server build,
// with js and wasm false and every other tag free. The free tags are
// enumerated, so a constraint such as js || linux holds through linux.
func constraintAllowsServer(expr constraint.Expr) bool {
	free := make(map[string]bool)
	collectFreeBuildTags(expr, free)
	names := make([]string, 0, len(free))
	for name := range free {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > maxFreeBuildTags {
		return true
	}
	for bits := 0; bits < 1<<len(names); bits++ {
		on := make(map[string]bool, len(names))
		for i, name := range names {
			on[name] = bits&(1<<i) != 0
		}
		if expr.Eval(func(tag string) bool {
			if tag == "js" || tag == "wasm" {
				return false
			}
			return on[tag]
		}) {
			return true
		}
	}
	return false
}

// collectFreeBuildTags adds every tag in expr other than js and wasm to out.
func collectFreeBuildTags(expr constraint.Expr, out map[string]bool) {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		if e.Tag != "js" && e.Tag != "wasm" {
			out[e.Tag] = true
		}
	case *constraint.NotExpr:
		collectFreeBuildTags(e.X, out)
	case *constraint.AndExpr:
		collectFreeBuildTags(e.X, out)
		collectFreeBuildTags(e.Y, out)
	case *constraint.OrExpr:
		collectFreeBuildTags(e.X, out)
		collectFreeBuildTags(e.Y, out)
	}
}
