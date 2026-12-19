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

func TestControlFlowAtomicSubtreeCommit(t *testing.T) {
	t.Run("error_boundary_fallback", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rejectCh := make(chan error, 1)
			midMount := make(chan struct{})
			resumeMount := make(chan struct{})

			dom := testkit.Mount(t, func(ctx context.Context) h.Node {
				res := rx.NewResource(ctx, func(fctx context.Context) (string, error) {
					select {
					case err := <-rejectCh:
						return "", err
					case <-fctx.Done():
						return "", fctx.Err()
					}
				})

				return h.ErrorBoundary(
					func(err error, _ func()) h.Node {
						return h.Div(
							h.TestID("eb-fallback"),
							h.P(h.TestID("eb-msg"), h.BindText(func(_ *rx.Track) string {
								close(midMount)
								<-resumeMount
								return "Failed: " + err.Error()
							})),
							h.Button(h.TestID("eb-reset"), h.T("Retry")),
						)
					},
					func(_ context.Context) h.Node {
						return h.Suspense(
							h.Span(h.TestID("loading"), h.T("Loading")),
							func(_ context.Context) h.Node {
								return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
									return h.Span(h.TestID("ready"), h.BindText(v.Get))
								})
							},
						)
					},
				)
			})

			if !dom.ByTestID("loading").Exists() {
				t.Fatal("expected loading fallback before rejection")
			}

			rejectCh <- errors.New("backend unavailable")
			<-midMount

			if dom.ByTestID("eb-fallback").Exists() {
				close(resumeMount)
				synctest.Wait()
				t.Fatalf("eb-fallback became visible before eb-msg committed; eb-msg got %q", dom.ByTestID("eb-msg").Text())
			}

			close(resumeMount)
			synctest.Wait()

			if !dom.ByTestID("eb-fallback").Exists() {
				t.Fatal("expected eb-fallback to exist after fallback mount completed")
			}
			if got, want := dom.ByTestID("eb-msg").Text(), "Failed: backend unavailable"; got != want {
				t.Fatalf("eb-msg text got %q, want %q", got, want)
			}
			if !dom.ByTestID("eb-reset").Exists() {
				t.Fatal("expected eb-reset to exist after fallback mount completed")
			}
		})
	})

	t.Run("cond_branch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			show := rx.New(false)
			midMount := make(chan struct{})
			resumeMount := make(chan struct{})

			dom := testkit.Mount(t, func(_ context.Context) h.Node {
				return h.If(show.Get, func(_ context.Context) h.Node {
					return h.Div(
						h.TestID("cond-root"),
						h.P(h.TestID("cond-msg"), h.BindText(func(_ *rx.Track) string {
							close(midMount)
							<-resumeMount
							return "Conditional Ready"
						})),
					)
				})
			})

			go func() {
				show.Set(true)
			}()
			<-midMount

			if dom.ByTestID("cond-root").Exists() {
				close(resumeMount)
				synctest.Wait()
				t.Fatalf("cond-root became visible before cond-msg committed; cond-msg got %q", dom.ByTestID("cond-msg").Text())
			}

			close(resumeMount)
			synctest.Wait()

			if got, want := dom.ByTestID("cond-msg").Text(), "Conditional Ready"; got != want {
				t.Fatalf("cond-msg text got %q, want %q", got, want)
			}
		})
	})

	t.Run("switch_branch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tab := rx.New("a")
			midMount := make(chan struct{})
			resumeMount := make(chan struct{})

			dom := testkit.Mount(t, func(_ context.Context) h.Node {
				return h.Switch(tab.Get,
					h.Case("a", func(_ context.Context) h.Node {
						return h.Div(h.TestID("tab-a"), h.T("A"))
					}),
					h.Case("b", func(_ context.Context) h.Node {
						return h.Div(
							h.TestID("tab-b"),
							h.P(h.TestID("tab-b-msg"), h.BindText(func(_ *rx.Track) string {
								close(midMount)
								<-resumeMount
								return "Tab B Ready"
							})),
						)
					}),
				)
			})

			go func() {
				tab.Set("b")
			}()
			<-midMount

			if dom.ByTestID("tab-b").Exists() {
				close(resumeMount)
				synctest.Wait()
				t.Fatalf("tab-b became visible before tab-b-msg committed; tab-b-msg got %q", dom.ByTestID("tab-b-msg").Text())
			}

			close(resumeMount)
			synctest.Wait()

			if got, want := dom.ByTestID("tab-b-msg").Text(), "Tab B Ready"; got != want {
				t.Fatalf("tab-b-msg text got %q, want %q", got, want)
			}
		})
	})

	t.Run("await_resolved", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			resolveCh := make(chan string, 1)
			midMount := make(chan struct{})
			resumeMount := make(chan struct{})

			dom := testkit.Mount(t, func(ctx context.Context) h.Node {
				res := rx.NewResource(ctx, func(fctx context.Context) (string, error) {
					select {
					case v := <-resolveCh:
						return v, nil
					case <-fctx.Done():
						return "", fctx.Err()
					}
				})

				return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Div(
						h.TestID("await-root"),
						h.P(h.TestID("await-msg"), h.BindText(func(tr *rx.Track) string {
							close(midMount)
							<-resumeMount
							return "Value: " + v.Get(tr)
						})),
					)
				})
			})

			resolveCh <- "Ada"
			<-midMount

			if dom.ByTestID("await-root").Exists() {
				close(resumeMount)
				synctest.Wait()
				t.Fatalf("await-root became visible before await-msg committed; await-msg got %q", dom.ByTestID("await-msg").Text())
			}

			close(resumeMount)
			synctest.Wait()

			if got, want := dom.ByTestID("await-msg").Text(), "Value: Ada"; got != want {
				t.Fatalf("await-msg text got %q, want %q", got, want)
			}
		})
	})

	t.Run("error_boundary_reset_disposes_fallback_owner", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rejectCh := make(chan error, 1)
			fallbackSig := rx.New("v1")
			fallbackWatchRuns := 0
			shouldFail := true

			dom := testkit.Mount(t, func(ctx context.Context) h.Node {
				return h.ErrorBoundary(
					func(err error, reset func()) h.Node {
						return h.Div(
							h.TestID("eb-fallback"),
							h.P(h.TestID("eb-msg"), h.BindText(func(tr *rx.Track) string {
								fallbackWatchRuns++
								return err.Error() + ":" + fallbackSig.Get(tr)
							})),
							h.Button(h.TestID("eb-reset"), h.Click(func() {
								shouldFail = false
								reset()
							}), h.T("Retry")),
						)
					},
					func(ebCtx context.Context) h.Node {
						if !shouldFail {
							return h.Span(h.TestID("recovered"), h.T("OK"))
						}
						res := rx.NewResource(ebCtx, func(fctx context.Context) (string, error) {
							select {
							case err := <-rejectCh:
								return "", err
							case <-fctx.Done():
								return "", fctx.Err()
							}
						})
						return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
							return h.Span(h.TestID("ready"), h.BindText(v.Get))
						})
					},
				)
			})

			rejectCh <- errors.New("boom")
			synctest.Wait()

			if got, want := dom.ByTestID("eb-msg").Text(), "boom:v1"; got != want {
				t.Fatalf("fallback text got %q, want %q", got, want)
			}

			dom.ByTestID("eb-reset").Click()
			synctest.Wait()

			if got, want := dom.ByTestID("recovered").Text(), "OK"; got != want {
				t.Fatalf("recovered text got %q, want %q", got, want)
			}
			runsAfterReset := fallbackWatchRuns
			fallbackSig.Set("v2")
			dom.Flush()
			if fallbackWatchRuns != runsAfterReset {
				t.Fatalf("fallback WatchSync ran after reset: got %d runs, want %d", fallbackWatchRuns, runsAfterReset)
			}
		})
	})
}
