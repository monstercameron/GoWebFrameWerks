//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// TestBugfixIssue48CSRShellIsNotServerRendered guards issue #48: an SSRCSR
// response sends only the empty client shell, so the mount node must not carry
// data-fw-root. Otherwise the client hydrates an empty tree, reports a mismatch
// and remounts.
func TestBugfixIssue48CSRShellIsNotServerRendered(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("server text") })
	rec := httptest.NewRecorder()
	New(mux).Handler(WithSSRMode(SSRCSR)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `<div id="app"`) {
		t.Fatalf("shell lacks the mount node:\n%s", body)
	}
	if strings.Contains(body, "data-fw-root") {
		t.Fatalf("client-only shell is marked server-rendered:\n%s", body)
	}
}

// TestBugfixIssue48SSRKeepsRootMarker checks the marker is still written when
// the server rendered content into the mount node.
func TestBugfixIssue48SSRKeepsRootMarker(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("server text") })
	rec := httptest.NewRecorder()
	New(mux).Handler(WithSSRMode(SSRBuffered)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), "data-fw-root") {
		t.Fatalf("server-rendered root lost its marker:\n%s", rec.Body.String())
	}
}
