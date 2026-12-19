package router

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixNavRenderErrorReported covers a navigation whose page panics: the
// failure must reach the root owner's error handler (app.WithOnError), both
// when a layout error boundary renders it and when no boundary exists.
func TestBugfixNavRenderErrorReported(t *testing.T) {
	cases := []struct {
		name string
		opts []RouteOption
	}{
		{name: "no boundary"},
		{name: "layout error boundary", opts: []RouteOption{WithLayoutError(func(context.Context, error) h.Node {
			return h.P(h.T("boundary"))
		})}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			var got []error
			owner.SetErrorHandler(func(err error) bool {
				got = append(got, err)
				return true
			})

			mux := New()
			mux.Handle("/", func(context.Context, *Context) h.Node { return h.P(h.T("home")) })
			mux.Handle("/boom", func(context.Context, *Context) h.Node { panic("nav boom") }, tc.opts...)
			rc := mux.Bind(ctx, "/", nil)
			rc.Navigate("/boom")

			if len(got) == 0 {
				t.Fatalf("error handler calls: got 0, want at least 1")
			}
			var fc interface{ FWCode() string }
			if !errors.As(got[0], &fc) || fc.FWCode() != string(errcode.ConcPanic) {
				t.Fatalf("reported error: got %v, want code %q", got[0], errcode.ConcPanic)
			}
		})
	}
}
