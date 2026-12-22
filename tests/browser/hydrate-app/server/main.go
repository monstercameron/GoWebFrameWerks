//go:build !js || !wasm

// Command server serves the hydration browser fixture: /…/ssr/… as buffered
// server HTML, /…/stream/… as a stream and /…/csr/… as an empty shell.
//
// Usage: server <dir with fw-manifest.json, the Wasm client and its loader>
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	hydrateapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/hydrate-app"
)

func main() {
	assets := app.WithAssets(os.DirFS(os.Args[1]))
	handler := func(mode app.SSRMode) http.Handler {
		return hydrateapp.NewApp(nil).Handler(assets, app.WithSSRMode(mode))
	}
	ssr, stream, csr := handler(app.SSRBuffered), handler(app.SSRStream), handler(app.SSRCSR)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /layouts", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(hydrateapp.LayoutNames())
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/csr/"):
			csr.ServeHTTP(w, r)
		case strings.Contains(r.URL.Path, "/stream/"):
			stream.ServeHTTP(w, r)
		default:
			ssr.ServeHTTP(w, r)
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("LISTENING http://%s\n", ln.Addr())
	_ = http.Serve(ln, mux)
}
