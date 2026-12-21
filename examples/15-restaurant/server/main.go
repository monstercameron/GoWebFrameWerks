//go:build !js || !wasm

package main

import (
	"bytes"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	restaurant "github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")
	files := assets.MustOpen("examples/15-restaurant")
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, handler(files)); err != nil {
		log.Fatal(err)
	}
}

// handler serves the terminal in one of two ways, chosen per request.
//
// A first visit gets the floor rendered on the server, so the screen is
// there before the Wasm bundle has downloaded; the browser then hydrates it.
// The server can only render the evening as it opens, so that is correct only
// for a browser that has no saved service. A browser that has used the
// terminal before says so with the restaurant.ReturningCookie cookie, and gets
// the empty client shell instead, which renders its own saved state. Without
// that split the saved state and the server's markup would disagree and
// hydration would refuse the page.
func handler(files fs.FS) http.Handler {
	opts := func(extra ...app.HandlerOption) []app.HandlerOption {
		return append([]app.HandlerOption{
			app.WithAssets(files),
			app.WithHealthChecks("/livez", "/readyz"),
			app.WithImagePreviews(),
		}, extra...)
	}
	rendered := restaurant.NewApp().Handler(opts()...)
	shell := restaurant.NewApp().Handler(opts(app.WithSSRMode(app.SSRCSR))...)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(restaurant.ReturningCookie); err == nil {
			// The shell is a few hundred bytes; compression would only hide it.
			r.Header.Del("Accept-Encoding")
			uw := &unhydrated{ResponseWriter: w}
			shell.ServeHTTP(uw, r)
			uw.Close()
			return
		}
		rendered.ServeHTTP(w, r)
	})
}

// unhydrated removes the server-render marker from the client shell.
//
// The shell is empty, but the framework still marks its root as server
// rendered. The client then tries to hydrate nothing, reports a mismatch and
// mounts again, and the second mount keeps the effects that were created while
// the first page was rendered but disposed with it, so for example the theme
// stops following the menu. Without the marker the client mounts once, which
// is what a shell is for.
//
// TODO(app): the framework should not mark an empty CSR shell as server rendered.
type unhydrated struct {
	http.ResponseWriter
	buf    bytes.Buffer
	status int
	html   bool
}

func (u *unhydrated) WriteHeader(code int) {
	u.status = code
	u.html = strings.HasPrefix(u.Header().Get("Content-Type"), "text/html")
	if !u.html {
		u.ResponseWriter.WriteHeader(code)
	}
}

func (u *unhydrated) Write(b []byte) (int, error) {
	if u.status == 0 {
		u.WriteHeader(http.StatusOK)
	}
	if !u.html {
		return u.ResponseWriter.Write(b)
	}
	return u.buf.Write(b)
}

// Close sends the buffered shell once the handler has returned.
func (u *unhydrated) Close() {
	if !u.html {
		return
	}
	body := bytes.Replace(u.buf.Bytes(), []byte(` data-fw-root="app"`), nil, 1)
	u.Header().Set("Content-Length", strconv.Itoa(len(body)))
	u.ResponseWriter.WriteHeader(u.status)
	_, _ = u.ResponseWriter.Write(body)
}
