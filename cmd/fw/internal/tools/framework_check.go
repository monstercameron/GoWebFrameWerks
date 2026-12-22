package tools

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

const (
	frameworkModule = "github.com/monstercameron/GoWebFrameWerks"
	wireModule      = "github.com/monstercameron/GoWebFrameWire"
	wireProviders   = wireModule + "/providers/"
)

// wireMinimumFramework maps a GoWebFrameWire release to the lowest
// GoWebFrameWerks release its go.mod requires. A release missing from this
// table is not checked against the framework version. Add a row when a Wire
// release raises its framework minimum.
var wireMinimumFramework = map[string]string{
	"v0.3.0": "v1.18.0",
}

// inspectFramework reads the framework, Wire and provider requirements from
// go.mod and the Wire provider packages the project imports, and reports the
// combinations `fw check` cannot accept before anything starts.
func inspectFramework(projectDir string) FrameworkCheck {
	var result FrameworkCheck
	requires := map[string]string{}
	replaced := map[string]bool{}
	if raw, err := os.ReadFile(filepath.Join(projectDir, "go.mod")); err == nil {
		requires, replaced = parseGoModRequires(string(raw))
		result.Version = requires[frameworkModule]
	}
	providers := map[string]bool{}
	fset := token.NewFileSet()
	_ = filepath.WalkDir(projectDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil
		}
		for _, spec := range file.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err == nil {
				if module, ok := wireProviderModule(importPath); ok {
					providers[module] = true
				}
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			fun := call.Fun
			switch indexed := fun.(type) {
			case *ast.IndexExpr:
				fun = indexed.X
			case *ast.IndexListExpr:
				fun = indexed.X
			}
			selector, ok := fun.(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "Query" && selector.Sel.Name != "Action" && selector.Sel.Name != "Stream" {
				return true
			}
			lit, ok := call.Args[1].(*ast.BasicLit)
			if ok && lit.Kind == token.STRING {
				name := strings.Trim(lit.Value, "\"`")
				if name != "" {
					result.Procedures = append(result.Procedures, name)
				}
			}
			return true
		})
		return nil
	})
	sort.Strings(result.Procedures)
	result.Wire = requires[wireModule]
	result.Diagnostics = append(validateFrameworkModules(requires, replaced, providers), inspectBindings(projectDir)...)
	return result
}

// parseGoModRequires returns the required module versions and the set of
// modules that a replace directive redirects to a local path.
func parseGoModRequires(goMod string) (map[string]string, map[string]bool) {
	requires := map[string]string{}
	replaced := map[string]bool{}
	block := ""
	for _, line := range strings.Split(goMod, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if block != "" {
			if fields[0] == ")" {
				block = ""
				continue
			}
			addDirective(block, fields, requires, replaced)
			continue
		}
		if len(fields) == 2 && fields[1] == "(" {
			block = fields[0]
			continue
		}
		if len(fields) > 1 && (fields[0] == "require" || fields[0] == "replace") {
			addDirective(fields[0], fields[1:], requires, replaced)
		}
	}
	return requires, replaced
}

func addDirective(kind string, fields []string, requires map[string]string, replaced map[string]bool) {
	switch kind {
	case "require":
		if len(fields) >= 2 {
			requires[fields[0]] = fields[1]
		}
	case "replace":
		if len(fields) >= 1 {
			replaced[fields[0]] = true
		}
	}
}

// wireProviderModule returns the Wire provider module that importPath belongs
// to, such as providers/sql for providers/sql/postgres.
func wireProviderModule(importPath string) (string, bool) {
	rest, ok := strings.CutPrefix(importPath, wireProviders)
	if !ok || rest == "" {
		return "", false
	}
	name, _, _ := strings.Cut(rest, "/")
	return wireProviders + name, true
}

// validateFrameworkModules returns one error diagnostic per requirement that
// names no release or that the selected versions cannot satisfy together.
func validateFrameworkModules(requires map[string]string, replaced map[string]bool, providers map[string]bool) []diag.Diagnostic {
	var out []diag.Diagnostic
	add := func(code, message, hint string) {
		out = append(out, diag.Diagnostic{Code: code, Severity: "error", File: "go.mod", Message: message, Hint: hint})
	}
	fwVersion, hasFramework := requires[frameworkModule]
	frameworkLocal := replaced[frameworkModule]
	if hasFramework && !frameworkLocal && !isReleaseVersion(fwVersion) {
		add("FW-CHECK-VERSION", "go.mod requires GoWebFrameWerks "+fwVersion+", which names no release",
			"Require a tagged GoWebFrameWerks version, or use a replace directive for a local checkout")
	}
	wireVersion, hasWire := requires[wireModule]
	if hasWire && !replaced[wireModule] && !isReleaseVersion(wireVersion) {
		add("FW-CHECK-VERSION", "go.mod requires GoWebFrameWire "+wireVersion+", which names no release",
			"Require a tagged GoWebFrameWire version, or use a replace directive for a local checkout")
	}
	if hasWire {
		if minimum, known := wireMinimumFramework[wireVersion]; known && !frameworkLocal {
			switch {
			case !hasFramework:
				add("FW-CHECK-VERSION", "GoWebFrameWire "+wireVersion+" needs GoWebFrameWerks "+minimum+" or newer, but go.mod does not require GoWebFrameWerks",
					"Require GoWebFrameWerks "+minimum+" or newer")
			case semverLess(fwVersion, minimum):
				add("FW-CHECK-VERSION", "GoWebFrameWire "+wireVersion+" needs GoWebFrameWerks "+minimum+" or newer, but go.mod requires "+fwVersion,
					"Raise the GoWebFrameWerks requirement to "+minimum+" or newer")
			}
		}
	}
	names := make([]string, 0, len(providers))
	for module := range providers {
		names = append(names, module)
	}
	sort.Strings(names)
	for _, module := range names {
		version, required := requires[module]
		if !required {
			add("FW-CHECK-PROVIDER", "a package imports "+module+", which go.mod does not require",
				"Require "+module+" at the same version as GoWebFrameWire, or remove the import")
			continue
		}
		if hasWire && !replaced[module] && isReleaseVersion(version) && isReleaseVersion(wireVersion) && version != wireVersion {
			add("FW-CHECK-VERSION", module+" "+version+" does not match GoWebFrameWire "+wireVersion,
				"Require "+module+" at "+wireVersion)
		}
	}
	return out
}

// semverLess reports whether release a is older than release b. Both must be
// vMAJOR.MINOR.PATCH with an optional prerelease suffix, which is ignored; a
// version that does not parse is not older, so it is never reported.
func semverLess(a, b string) bool {
	x, okA := parseSemver(a)
	y, okB := parseSemver(b)
	if !okA || !okB {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return false
}

func parseSemver(v string) ([3]int, bool) {
	var out [3]int
	core, _, _ := strings.Cut(strings.TrimPrefix(v, "v"), "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
