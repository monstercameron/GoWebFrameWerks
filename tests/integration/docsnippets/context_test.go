//go:build !js || !wasm

package docsnippets_test

import (
	"go/build"
	"go/token"
	"testing"
)

func TestSourceContextDisablesCgo(t *testing.T) {
	linux := build.Default
	linux.GOOS = "linux"
	linux.GOARCH = "amd64"
	linux.CgoEnabled = true

	tests := []struct {
		name string
		base build.Context
	}{
		{"host default", build.Default},
		{"linux with cgo", linux},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newSourceContext(tc.base, "dir")
			if ctx.CgoEnabled {
				t.Error("CgoEnabled = true, want false")
			}
			if ctx.Dir != "dir" || ctx.GOOS != tc.base.GOOS {
				t.Errorf("got Dir=%q GOOS=%q, want Dir=%q GOOS=%q", ctx.Dir, ctx.GOOS, "dir", tc.base.GOOS)
			}
		})
	}
}

func TestNetHTTPTypeChecksOnLinuxWithoutCgo(t *testing.T) {
	linux := build.Default
	linux.GOOS = "linux"
	linux.GOARCH = "amd64"
	linux.CgoEnabled = true
	linux.ToolTags = nil
	ctx := newSourceContext(linux, t.TempDir())
	imp := newModuleImporter(token.NewFileSet(), ctx, "example.com/mod", map[string]string{})
	if _, err := imp.Import("net/http"); err != nil {
		t.Fatalf("import net/http as linux/amd64: %v", err)
	}
}
