package builder

import (
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBugfixIssue15EmptyImagesManifestIsArray covers #15 item 8: an empty image
// tree must write an empty images array, not null.
func TestBugfixIssue15EmptyImagesManifestIsArray(t *testing.T) {
	srcDir := t.TempDir()
	outDir := t.TempDir()
	if _, err := OptimizeImages(srcDir, outDir, ImageOptOptions{}); err != nil {
		t.Fatalf("OptimizeImages: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(outDir, "images-manifest.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if !strings.Contains(string(raw), `"images": []`) {
		t.Fatalf("manifest got %s, want an empty images array", raw)
	}
}

func TestBugfixIssue15CacheDirectiveTypedNilFileSet(t *testing.T) {
	var fset *token.FileSet
	body := &ast.BlockStmt{List: []ast.Stmt{
		&ast.ExprStmt{X: &ast.Ident{Name: "session", NamePos: token.Pos(1)}},
	}}

	match, line := detectPublicCacheAuthAccess(fset, body)
	if match != "session" || line != 0 {
		t.Fatalf("detectPublicCacheAuthAccess(typed nil FileSet) got (%q, %d), want (%q, 0)", match, line, "session")
	}
}

// TestBugfixIssue15CacheDirectiveNilBody covers #15 item 10: a nil function
// body is a no-match, not a nil pointer dereference.
func TestBugfixIssue15CacheDirectiveNilBody(t *testing.T) {
	match, line := detectPublicCacheAuthAccess(token.NewFileSet(), nil)
	if match != "" || line != 0 {
		t.Fatalf("detectPublicCacheAuthAccess(nil) got (%q, %d), want (\"\", 0)", match, line)
	}
}
