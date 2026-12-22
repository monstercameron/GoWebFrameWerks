package tools

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

const devtoolsPkgPath = "github.com/monstercameron/GoWebFrameWerks/devtools"

// checkDevtoolsTestCalls reports devtools.Break and devtools.Probe calls in a
// _test.go file. Both compile to nothing in a production build, so a call there
// is not a production risk; it is a debugging call left in test code. It runs in
// every test that uses the helper, records snapshots and probe records under the
// test's own labels, and can pause a test run in a DevTools tab. Call sites belong
// in the code under test.
//
// RunVet skips _test.go files, so RunVet calls this for each one it walks.
func checkDevtoolsTestCalls(rootDir, path string) []diag.Diagnostic {
	// The devtools package's own tests exercise Break and Probe directly, so its
	// directory is exempt. Every other package's test files are checked.
	if filepath.Dir(path) == filepath.Join(rootDir, "devtools") {
		return nil
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	aliases, dot := importIdents(f, devtoolsPkgPath, false)
	if len(aliases) == 0 && !dot {
		return nil
	}
	rel, err := filepath.Rel(rootDir, path)
	if err != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)
	var diags []diag.Diagnostic
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !isImportedCall(call, aliases, dot, "Break", "Probe") {
			return true
		}
		pos := fset.Position(call.Pos())
		diags = append(diags, diag.Diagnostic{
			Code:     "FW-VET-DEVTOOLS-TEST",
			Severity: "error",
			File:     rel,
			Line:     pos.Line,
			Col:      pos.Column,
			Message:  "devtools call in a test file; move it into the code under test",
			Hint:     "Remove the call from the test helper. Keep devtools.Break and devtools.Probe in the component or handler the test exercises.",
			Docs:     "docs/18-troubleshooting.md",
		})
		return true
	})
	return diags
}
