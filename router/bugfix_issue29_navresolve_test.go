package router

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue29NavResolveErrorReported covers #29 UI-09: a client
// navigation whose Resolve fails (here a redirect loop) reaches the root
// owner's error handler, and the URL stays where it was.
func TestBugfixIssue29NavResolveErrorReported(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	var got []error
	owner.SetErrorHandler(func(err error) bool {
		got = append(got, err)
		return true
	})

	mux := New()
	mux.Handle("/", func(context.Context, *Context) h.Node { return h.P(h.T("home")) })
	mux.Handle("/a", func(context.Context, *Context) h.Node { return h.P(h.T("a")) },
		WithGuard(func(context.Context, *Context) GuardResult {
			return GuardResult{Action: GuardRedirectLocal, Target: "/b"}
		}))
	mux.Handle("/b", func(context.Context, *Context) h.Node { return h.P(h.T("b")) },
		WithGuard(func(context.Context, *Context) GuardResult {
			return GuardResult{Action: GuardRedirectLocal, Target: "/a"}
		}))
	rc := mux.Bind(ctx, "/", nil)
	rc.Navigate("/a")

	if len(got) != 1 {
		t.Fatalf("error handler calls = %d, want 1", len(got))
	}
	var fc interface{ FWCode() string }
	if !errors.As(got[0], &fc) || fc.FWCode() != string(errcode.RouterRedirectLoop) {
		t.Fatalf("reported error = %v, want code %q", got[0], errcode.RouterRedirectLoop)
	}
	if path := rc.Path(rx.Untracked()); path != "/" {
		t.Fatalf("Path() after failed navigation = %q, want %q", path, "/")
	}
}
