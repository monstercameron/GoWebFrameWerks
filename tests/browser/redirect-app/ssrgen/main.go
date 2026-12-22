//go:build !js || !wasm

// Command ssrgen prints, as JSON, the documents of the first-load redirect
// fixture: the client-rendered shell and one server-rendered page per path.
//
// Usage: go run ./tests/browser/redirect-app/ssrgen <nonce> <build-hash> <path>...
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/app"
	redirectapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/redirect-app"
)

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: ssrgen <nonce> <build-hash> <path>...")
		os.Exit(2)
	}
	nonce, buildHash := os.Args[1], os.Args[2]
	out := struct {
		Shell string            `json:"shell"`
		SSR   map[string]string `json:"ssr"`
	}{Shell: render(nonce, buildHash, app.SSRCSR, "/"), SSR: map[string]string{}}
	for _, path := range os.Args[3:] {
		out.SSR[path] = render(nonce, buildHash, app.SSRBuffered, path)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func render(nonce, buildHash string, mode app.SSRMode, path string) string {
	assets := fstest.MapFS{
		"fw-manifest.json":           {Data: []byte(fmt.Sprintf(`{"schemaVersion":1,"buildHash":%q,"assets":{"wasm":"app.%s.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"}}`, buildHash, buildHash))},
		"app." + buildHash + ".wasm": {Data: []byte("placeholder")},
		"wasm_exec.js":               {Data: []byte("placeholder")},
		"loader.js":                  {Data: []byte("placeholder")},
	}
	hnd := redirectapp.NewApp(false, app.WithBuildHash(buildHash)).Handler(
		app.WithAssets(assets),
		app.WithSSRMode(mode),
		app.WithCSPNonce(func(*http.Request) string { return nonce }),
	)
	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		fmt.Fprintf(os.Stderr, "%s: unexpected status %d\n", path, rec.Code)
		os.Exit(1)
	}
	return rec.Body.String()
}
