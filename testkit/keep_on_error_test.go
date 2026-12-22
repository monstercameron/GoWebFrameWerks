//go:build !js || !wasm

package testkit_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type keepOnErrorReply struct {
	val string
	err error
}

func keepOnErrorResource(ctx context.Context, replies chan keepOnErrorReply) *rx.Resource[string] {
	return rx.NewResource(ctx, func(fctx context.Context) (string, error) {
		select {
		case r := <-replies:
			return r.val, r.err
		case <-fctx.Done():
			return "", fctx.Err()
		}
	}, rx.WithKeepOnError[string]())
}

// TestKeepOnErrorPattern renders the pattern of docs/02-reactivity-rx.md: the old
// content stays, with a message above it. The form in the content must not be
// mounted again, or the user's input would be lost (#212).
func TestKeepOnErrorPattern(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		replies := make(chan keepOnErrorReply)
		var res *rx.Resource[string]
		mounts := 0
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			res = keepOnErrorResource(ctx, replies)
			return h.Div(
				h.If(func(t *rx.Track) bool { return res.Err(t) != nil }, func(context.Context) h.Node {
					return h.P(h.TestID("error"), h.Role("alert"), h.Text(func(t *rx.Track) string {
						if err := res.Err(t); err != nil {
							return "Could not refresh: " + err.Error()
						}
						return ""
					}))
				}),
				h.If(res.IsReady, func(context.Context) h.Node {
					mounts++
					return h.Div(
						h.P(h.TestID("content"), h.Text(res.Get)),
						h.Input(h.TestID("draft")),
					)
				}),
			)
		})
		check := func(step, content string, failed bool) {
			t.Helper()
			synctest.Wait()
			if got := dom.ByTestID("error").Exists(); got != failed {
				t.Fatalf("%s: error message shown got %v, want %v", step, got, failed)
			}
			if got := dom.ByTestID("content").Text(); got != content {
				t.Fatalf("%s: content got %q, want %q", step, got, content)
			}
			if got := dom.ByTestID("draft").Value(); got != "half a sentence" {
				t.Fatalf("%s: draft got %q, want %q", step, got, "half a sentence")
			}
			if mounts != 1 {
				t.Fatalf("%s: content mounted %d times, want 1", step, mounts)
			}
		}

		replies <- keepOnErrorReply{val: "v1"}
		synctest.Wait()
		dom.ByTestID("draft").Input("half a sentence")
		check("loaded", "v1", false)

		res.Refetch()
		check("refetching", "v1", false)
		replies <- keepOnErrorReply{err: errors.New("offline")}
		check("failed", "v1", true)
		if got, want := dom.ByTestID("error").Text(), "Could not refresh: offline"; got != want {
			t.Fatalf("message got %q, want %q", got, want)
		}

		res.Refetch()
		check("retrying", "v1", false)
		replies <- keepOnErrorReply{val: "v2"}
		check("recovered", "v2", false)
	})
}

// TestKeepOnErrorAwaitStillFails checks that h.Await hands the error to the
// ErrorBoundary although the Resource kept its value.
func TestKeepOnErrorAwaitStillFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		replies := make(chan keepOnErrorReply)
		var res *rx.Resource[string]
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			res = keepOnErrorResource(ctx, replies)
			return h.ErrorBoundary(
				func(err error, _ func()) h.Node { return h.P(h.TestID("boundary"), h.T(err.Error())) },
				func(context.Context) h.Node {
					return h.Suspense(h.P(h.TestID("loading"), h.T("Loading")), func(context.Context) h.Node {
						return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
							return h.P(h.TestID("ready"), h.Text(v.Get))
						})
					})
				},
			)
		})
		if !dom.ByTestID("loading").Exists() {
			t.Fatal("first load: got no Suspense fallback, want one")
		}
		replies <- keepOnErrorReply{val: "v1"}
		synctest.Wait()

		res.Refetch()
		synctest.Wait()
		if dom.ByTestID("loading").Exists() || dom.ByTestID("ready").Text() != "v1" {
			t.Fatal("refetch: got the Suspense fallback, want the old content")
		}
		replies <- keepOnErrorReply{err: errors.New("offline")}
		synctest.Wait()
		if got := dom.ByTestID("boundary").Text(); got != "offline" {
			t.Fatalf("boundary text got %q, want %q", got, "offline")
		}
		if dom.ByTestID("ready").Exists() {
			t.Fatal("content is still shown next to the boundary's fallback")
		}
	})
}
