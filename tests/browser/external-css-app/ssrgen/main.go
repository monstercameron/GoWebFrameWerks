//go:build !js || !wasm

// Command ssrgen prints the Content-Security-Policy header and the server
// rendered document of the external-stylesheet fixture, for the browser test.
//
// Usage: go run ./tests/browser/external-css-app/ssrgen <nonce> <build-hash> <inline|external|csr> <path>
package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/app"
	externalcssapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/external-css-app"
)

var sheetRef = regexp.MustCompile(`href="(/_fw/assets/app.[0-9a-f]{16}.css)"`)

func main() {
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "usage: ssrgen <nonce> <build-hash> <inline|external|csr> <path>")
		os.Exit(2)
	}
	nonce, buildHash, mode, path := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	opts := []app.Option{app.WithBuildHash(buildHash)}
	ssrMode := app.SSRBuffered
	if mode == "external" || mode == "csr" {
		opts = append(opts, app.WithExternalCSS())
	}
	if mode == "csr" {
		// An empty shell: the client renders the page after the sheet is linked.
		ssrMode = app.SSRCSR
	}
	assets := fstest.MapFS{
		"fw-manifest.json":           {Data: []byte(fmt.Sprintf(`{"schemaVersion":1,"buildHash":%q,"assets":{"wasm":"app.%s.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"}}`, buildHash, buildHash))},
		"app." + buildHash + ".wasm": {Data: []byte("placeholder")},
		"wasm_exec.js":               {Data: []byte("placeholder")},
		"loader.js":                  {Data: []byte("placeholder")},
	}
	hnd := externalcssapp.NewApp(opts...).Handler(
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
	// The external sheet is fetched through the same handler, as a browser would.
	fmt.Print("\n---CSS---\n")
	if m := sheetRef.FindStringSubmatch(rec.Body.String()); m != nil {
		sheet := httptest.NewRecorder()
		hnd.ServeHTTP(sheet, httptest.NewRequest(http.MethodGet, m[1], nil))
		fmt.Print(sheet.Body.String())
	}
}
