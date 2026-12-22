//go:build !js || !wasm

// Command ssrgen prints the Content-Security-Policy header and the server
// rendered document of the compact-markup fixture, for the browser test.
//
// Usage: go run ./tests/browser/compact-app/ssrgen <nonce> <build-hash> <buffered|stream> <path>
package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/app"
	compactapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/compact-app"
)

func main() {
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "usage: ssrgen <nonce> <build-hash> <buffered|stream> <path>")
		os.Exit(2)
	}
	nonce, buildHash, mode, path := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	ssrMode := app.SSRBuffered
	if mode == "stream" {
		ssrMode = app.SSRStream
	}
	assets := fstest.MapFS{
		"fw-manifest.json":           {Data: []byte(fmt.Sprintf(`{"schemaVersion":1,"buildHash":%q,"assets":{"wasm":"app.%s.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"}}`, buildHash, buildHash))},
		"app." + buildHash + ".wasm": {Data: []byte("placeholder")},
		"wasm_exec.js":               {Data: []byte("placeholder")},
		"loader.js":                  {Data: []byte("placeholder")},
	}
	hnd := compactapp.NewApp(app.WithBuildHash(buildHash)).Handler(
		app.WithAssets(assets),
		app.WithSSRMode(ssrMode),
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
