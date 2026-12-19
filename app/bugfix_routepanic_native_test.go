//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// bugfixRoutePanicErrors collects errors delivered to app.WithOnError.
type bugfixRoutePanicErrors struct {
	mu   sync.Mutex
	errs []error
}

func (c *bugfixRoutePanicErrors) record(_ context.Context, err error) {
	c.mu.Lock()
	c.errs = append(c.errs, err)
	c.mu.Unlock()
}

func (c *bugfixRoutePanicErrors) snapshot() []error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]error(nil), c.errs...)
}

// TestBugfixRoutePanicReachesOnError covers a route page that panics during
// SSR: the failure must reach app.WithOnError instead of only producing an
// empty or error response. A route with a WithLayoutError boundary still renders
// its boundary, and the failure is reported too.
func TestBugfixRoutePanicReachesOnError(t *testing.T) {
	cases := []struct {
		name     string
		page     func() h.Node
		wantCode string
		opts     []router.RouteOption
		wantBody string
	}{
		{name: "string panic", page: func() h.Node { panic("route boom") }, wantCode: string(errcode.ConcPanic)},
		{
			name:     "string panic with layout error boundary",
			page:     func() h.Node { panic("route boom") },
			wantCode: string(errcode.ConcPanic),
			opts: []router.RouteOption{router.WithLayoutError(func(context.Context, error) h.Node {
				return h.P(h.T("bugfix-boundary"))
			})},
			wantBody: "bugfix-boundary",
		},
		{
			name:     "coded css panic keeps its code",
			page:     func() h.Node { _ = css.RawDecl("bad;prop", "x"); return h.None() },
			wantCode: string(errcode.SecRawCSSEscape),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/boom", func(context.Context, *router.Context) h.Node {
				return tc.page()
			}, tc.opts...)
			var got bugfixRoutePanicErrors
			a := New(mux, WithOnError(got.record))
			rec := httptest.NewRecorder()
			_, _ = a.renderToStreamWithOpts(context.Background(), rec, httptest.NewRequest("GET", "/boom", nil), "", assetRefs{}, 0, false)

			errs := got.snapshot()
			if len(errs) == 0 {
				t.Fatalf("onError calls: got 0, want at least 1")
			}
			var fc interface{ FWCode() string }
			if !errors.As(errs[0], &fc) || fc.FWCode() != tc.wantCode {
				t.Fatalf("onError error: got %v, want code %q", errs[0], tc.wantCode)
			}
			if tc.wantBody != "" && !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("body: got %q, want it to contain %q", rec.Body.String(), tc.wantBody)
			}
		})
	}
}
