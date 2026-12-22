//go:build !js || !wasm

// Command ssrgen prints the Content-Security-Policy header and the server
// rendered document of the pre-paint fixture, for the browser test to serve.
//
// Usage: go run ./tests/browser/prepaint-app/ssrgen <nonce> <build-hash> [path]
package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/app"
	prepaintapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/prepaint-app"
)

func main() {
	if len(os.Args) != 3 && len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: ssrgen <nonce> <build-hash> [path]")
		os.Exit(2)
	}
	nonce, buildHash, path := os.Args[1], os.Args[2], "/"
	if len(os.Args) == 4 {
		path = os.Args[3]
	}
	assets := fstest.MapFS{
		"fw-manifest.json":           {Data: []byte(fmt.Sprintf(`{"schemaVersion":1,"buildHash":%q,"assets":{"wasm":"app.%s.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"}}`, buildHash, buildHash))},
		"app." + buildHash + ".wasm": {Data: []byte("placeholder")},
		"wasm_exec.js":               {Data: []byte("placeholder")},
		"loader.js":                  {Data: []byte("placeholder")},
	}
	hnd := prepaintapp.NewApp(app.WithBuildHash(buildHash)).Handler(
		app.WithAssets(assets),
		app.WithSSRMode(app.SSRBuffered),
		app.WithCSPNonce(func(*http.Request) string { return nonce }),
	)
	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		fmt.Fprintf(os.Stderr, "unexpected status %d\n", rec.Code)
		os.Exit(1)
	}
	fmt.Print(rec.Header().Get("Content-Security-Policy"))
	fmt.Print("\n---HTML---\n")
	fmt.Print(rec.Body.String())
}
