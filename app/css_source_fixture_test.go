//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// cssSourceFixtureDir holds the pages that `fw size --page` measures in its
// tests. They are rendered here, from a real app, so the classifier is tested
// on the markup the framework writes. Regenerate them with
// FW_WRITE_CSS_FIXTURES=1 go test -run TestCSSSourceFixtures ./app
const cssSourceFixtureDir = "../cmd/fw/internal/tools/testdata/cssources"

func cssSourceFixtureApp(t *testing.T, opts ...Option) *App {
	t.Helper()
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(
			css.Style(css.Padding("12px"), css.Color("blue")),
			h.Nav(h.A(h.Href("/"), h.T("home"))),
			h.T("widget"),
		)
	})
	all := append([]Option{
		WithDocument(DefaultDocument),
		WithGlobalCSS(
			css.RootVars(css.VarDecl{Name: "--accent", Value: "#111"}, css.VarDecl{Name: "--gap", Value: "8px"}),
			css.Reset(),
			css.Global(css.LayerBaseState, "nav a", css.Color("red")),
		),
	}, opts...)
	return New(mux, all...)
}

func TestCSSSourceFixtures(t *testing.T) {
	inline := cssSourceFixtureApp(t)
	ext := cssSourceFixtureApp(t, WithExternalCSS())
	pages := map[string]*App{"inline": inline, "external": ext}
	write := os.Getenv("FW_WRITE_CSS_FIXTURES") == "1"
	for name, a := range pages {
		res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
		if err != nil {
			t.Fatalf("%s: RenderToString: %v", name, err)
		}
		files := map[string]string{"index.html": res.HTML}
		if sh := a.externalCSS(); sh != nil {
			files[filepath.ToSlash(filepath.Join("_fw", "assets", sh.name))] = sh.body
		}
		for rel, content := range files {
			path := filepath.Join(cssSourceFixtureDir, name, filepath.FromSlash(rel))
			if write {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s: fixture missing, regenerate with FW_WRITE_CSS_FIXTURES=1: %v", path, err)
			}
			if string(got) != content {
				t.Fatalf("%s is stale; regenerate with FW_WRITE_CSS_FIXTURES=1 go test -run TestCSSSourceFixtures ./app", path)
			}
		}
	}
}
