//go:build !js || !wasm

package main

import (
	"bytes"
	"context"
	"net/http"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// registerSuspense serves a streamed SSR page whose Suspense chunk reaches the
// browser in two parts, as a slow network delivers it: the template's start tag
// first, its content later.
func registerSuspense(mux *http.ServeMux) {
	pages := router.New()
	pages.Handle("/suspense-split", func(ctx context.Context, _ *router.Context) h.Node {
		res := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(50 * time.Millisecond) // the shell goes out before this resolves
			return "streamed content", nil
		})
		return h.Main(h.Suspense(h.P(h.T("loading")), func(context.Context) h.Node {
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.P(h.ID("streamed"), h.T(v.Peek()))
			})
		}))
	})
	page := app.New(pages).Handler(app.WithSSRMode(app.SSRStream), app.WithoutCompression())
	mux.HandleFunc("GET /suspense-split", func(w http.ResponseWriter, r *http.Request) {
		page.ServeHTTP(&splitWriter{ResponseWriter: w}, r)
	})
}

// splitWriter cuts each write after the start tag of a streamed template and
// sends the two parts 300 ms apart.
type splitWriter struct{ http.ResponseWriter }

func (s *splitWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *splitWriter) Write(b []byte) (int, error) {
	at := bytes.Index(b, []byte("<template data-fw-chunk="))
	if at < 0 {
		return s.ResponseWriter.Write(b)
	}
	at += bytes.IndexByte(b[at:], '>') + 1
	n, err := s.ResponseWriter.Write(b[:at])
	if err != nil {
		return n, err
	}
	_ = http.NewResponseController(s.ResponseWriter).Flush()
	time.Sleep(300 * time.Millisecond)
	m, err := s.ResponseWriter.Write(b[at:])
	return n + m, err
}
