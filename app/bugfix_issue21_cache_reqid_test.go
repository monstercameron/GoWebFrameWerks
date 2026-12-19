//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// bugfixIssue21RequestIDMeta returns the content of the fw-request-id meta tag,
// or "" when the tag is absent.
func bugfixIssue21RequestIDMeta(body string) string {
	const open = `<meta name="fw-request-id" content="`
	start := strings.Index(body, open)
	if start < 0 {
		return ""
	}
	rest := body[start+len(open):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func TestBugfixIssue21RouteCacheHitCarriesCurrentRequestID(t *testing.T) {
	cases := []struct {
		name      string
		secondID  string // X-FW-Request-ID sent with the cache-hit request
		wantFresh bool   // true: the HIT must carry a new, non-first id
	}{
		{name: "hit with client request id", secondID: "issue21-second", wantFresh: false},
		{name: "hit without client request id", secondID: "", wantFresh: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/", func(context.Context, *router.Context) h.Node {
				return h.Div(h.T("cached page"))
			})
			a := New(mux)
			rc := NewRouteCache(RouteCacheConfig{DefaultTTL: time.Minute})
			hnd := rc.Middleware(a.Handler())

			first := httptest.NewRecorder()
			req1 := httptest.NewRequest(http.MethodGet, "/", nil)
			req1.Header.Set(HeaderFWRequestID, "issue21-first")
			hnd.ServeHTTP(first, req1)
			if got := first.Header().Get(headerFWCache); got != "MISS" {
				t.Fatalf("first request cache state got %q, want MISS", got)
			}

			hit := httptest.NewRecorder()
			req2 := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.secondID != "" {
				req2.Header.Set(HeaderFWRequestID, tc.secondID)
			}
			hnd.ServeHTTP(hit, req2)
			if got := hit.Header().Get(headerFWCache); got != "HIT" {
				t.Fatalf("second request cache state got %q, want HIT", got)
			}

			hdrID := hit.Header().Get(HeaderFWRequestID)
			metaID := bugfixIssue21RequestIDMeta(hit.Body.String())
			if strings.Contains(hit.Body.String(), "issue21-first") {
				t.Errorf("HIT body leaks the first request id; body=%s", hit.Body.String())
			}
			if strings.Contains(hit.Header().Get(HeaderFWRequestID), "issue21-first") {
				t.Errorf("HIT header leaks the first request id: got %q", hdrID)
			}
			if tc.wantFresh {
				if hdrID == "" || hdrID == "issue21-first" {
					t.Errorf("HIT header request id got %q, want a fresh non-first id", hdrID)
				}
			} else if hdrID != tc.secondID {
				t.Errorf("HIT header request id got %q, want %q", hdrID, tc.secondID)
			}
			if metaID != hdrID {
				t.Errorf("HIT meta request id got %q, want it to match header %q", metaID, hdrID)
			}
		})
	}
}
