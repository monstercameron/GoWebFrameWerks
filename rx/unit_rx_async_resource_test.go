package rx_test

import (
	"context"
	"errors"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type unitRxAsyncStringCodec struct {
	failUnmarshal bool
}

func (c unitRxAsyncStringCodec) Marshal(v any) ([]byte, error) {
	return []byte(v.(string)), nil
}

func (c unitRxAsyncStringCodec) Unmarshal(data []byte, dst any) error {
	if c.failUnmarshal {
		return errors.New("codec unmarshal failed")
	}
	*(dst.(*string)) = string(data)
	return nil
}

type unitRxAsyncTypedCodec struct {
	prefix     string
	failDecode bool
}

func (c unitRxAsyncTypedCodec) Encode(v string) ([]byte, error) {
	return []byte(c.prefix + v), nil
}

func (c unitRxAsyncTypedCodec) Decode(data []byte) (string, error) {
	if c.failDecode {
		return "", errors.New("typed decode failed")
	}
	return c.prefix + string(data), nil
}

type unitRxAsyncUncomparableErr struct {
	tags []string
}

func (e unitRxAsyncUncomparableErr) Error() string {
	return strings.Join(e.tags, ",")
}

func unitRxAsyncAdvance(d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	<-timer.C
	synctest.Wait()
}

func unitRxAsyncAssertNoLeaks(t *testing.T) {
	t.Helper()
	if p := pprof.Lookup("goroutineleak"); p != nil {
		if got := p.Count(); got > 0 {
			t.Fatalf("goroutineleak count got %d, want 0", got)
		}
	}
}

func unitRxAsyncAssertErrCode(t *testing.T, fn func(), want errcode.Code) {
	t.Helper()
	var rec any
	func() {
		defer func() { rec = recover() }()
		fn()
	}()
	if rec == nil {
		t.Fatalf("panic got nil, want %s", want)
	}
	err, ok := rec.(error)
	if !ok {
		t.Fatalf("panic type got %T (%v), want error with code %s", rec, rec, want)
	}
	got, ok := errcode.CodeOf(err)
	if !ok || got != want {
		t.Fatalf("error code got (%v, %v), want (%s, true)", got, ok, want)
	}
}

func TestUnitRxAsyncResourceGuardsAndOptions(t *testing.T) {
	t.Run("no owner panics with RXNoOwner", func(t *testing.T) {
		unitRxAsyncAssertErrCode(t, func() {
			rx.NewResource(context.Background(), func(_ context.Context) (int, error) {
				return 1, nil
			})
		}, errcode.RXNoOwner)

		unitRxAsyncAssertErrCode(t, func() {
			src := rx.New(1)
			rx.NewResourceSource(context.Background(), src.Get, func(_ context.Context, v int) (int, error) {
				return v, nil
			})
		}, errcode.RXNoOwner)
	})

	t.Run("nil fetch and nil option", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			res := rx.NewResource[string](ctx, nil, nil)
			if got := res.State(rx.Untracked()); got != rx.ResourceUnresolved {
				t.Fatalf("state got %v, want %v", got, rx.ResourceUnresolved)
			}
			if v, ok := res.Ready(rx.Untracked()); ok || v != "" {
				t.Fatalf("Ready got (%q, %v), want (\"\", false)", v, ok)
			}
			if v, ok := res.Peek(); ok || v != "" {
				t.Fatalf("Peek got (%q, %v), want (\"\", false)", v, ok)
			}
			if got := res.Get(rx.Untracked()); got != "" {
				t.Fatalf("Get got %q, want \"\"", got)
			}
			res.Refetch()
			synctest.Wait()
			if got := res.State(rx.Untracked()); got != rx.ResourceUnresolved {
				t.Fatalf("state after Refetch got %v, want %v", got, rx.ResourceUnresolved)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("already disposed owner does not fetch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			root.Dispose()

			var fetched atomic.Int32
			res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
				fetched.Add(1)
				return "nope", nil
			})
			res.Refetch()
			synctest.Wait()

			if got := fetched.Load(); got != 0 {
				t.Fatalf("fetched got %d, want 0", got)
			}
			if got := res.State(rx.Untracked()); got != rx.ResourceUnresolved {
				t.Fatalf("state got %v, want %v", got, rx.ResourceUnresolved)
			}

			initRes := rx.NewResource(ctx, func(_ context.Context) (string, error) {
				fetched.Add(1)
				return "nope", nil
			}, rx.WithInitial("seeded"))
			initRes.Refetch()
			synctest.Wait()
			if got := fetched.Load(); got != 0 {
				t.Fatalf("initRes fetched got %d, want 0", got)
			}
			if v, ok := initRes.Ready(rx.Untracked()); !ok || v != "seeded" {
				t.Fatalf("initRes Ready got (%q, %v), want (\"seeded\", true)", v, ok)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("boot hydration codecs and fallbacks", func(t *testing.T) {
		cases := []struct {
			name        string
			setBoot     bool
			bootPayload string
			key         string
			opts        func() []rx.ResourceOption[string]
			wantFetched bool
			wantVal     string
		}{
			{
				name:        "typed codec hydrates and skips fetch",
				setBoot:     true,
				bootPayload: "bob",
				key:         "k:typed",
				opts: func() []rx.ResourceOption[string] {
					return []rx.ResourceOption[string]{
						rx.WithKey[string]("k:typed"),
						rx.WithTypedCodec(unitRxAsyncTypedCodec{prefix: "typed:"}),
					}
				},
				wantFetched: false,
				wantVal:     "typed:bob",
			},
			{
				name:        "typed codec takes precedence over untyped codec",
				setBoot:     true,
				bootPayload: "carol",
				key:         "k:both",
				opts: func() []rx.ResourceOption[string] {
					return []rx.ResourceOption[string]{
						rx.WithKey[string]("k:both"),
						rx.WithCodec[string](unitRxAsyncStringCodec{}),
						rx.WithTypedCodec(unitRxAsyncTypedCodec{prefix: "t:"}),
					}
				},
				wantFetched: false,
				wantVal:     "t:carol",
			},
			{
				name:        "codec unmarshal error falls back to WithInitial",
				setBoot:     true,
				bootPayload: "bad",
				key:         "k:badcodec",
				opts: func() []rx.ResourceOption[string] {
					return []rx.ResourceOption[string]{
						rx.WithKey[string]("k:badcodec"),
						rx.WithCodec[string](unitRxAsyncStringCodec{failUnmarshal: true}),
						rx.WithInitial("fallback-init"),
					}
				},
				wantFetched: false,
				wantVal:     "fallback-init",
			},
			{
				name:        "typed codec decode error falls back to fetch",
				setBoot:     true,
				bootPayload: "bad",
				key:         "k:badtyped",
				opts: func() []rx.ResourceOption[string] {
					return []rx.ResourceOption[string]{
						rx.WithKey[string]("k:badtyped"),
						rx.WithTypedCodec(unitRxAsyncTypedCodec{failDecode: true}),
					}
				},
				wantFetched: true,
				wantVal:     "from-fetch",
			},
			{
				name:        "boot key without codec falls back to fetch",
				setBoot:     true,
				bootPayload: "raw",
				key:         "k:nocodec",
				opts: func() []rx.ResourceOption[string] {
					return []rx.ResourceOption[string]{
						rx.WithKey[string]("k:nocodec"),
					}
				},
				wantFetched: true,
				wantVal:     "from-fetch",
			},
			{
				name:    "missing boot key falls back to fetch",
				setBoot: false,
				key:     "k:missing",
				opts: func() []rx.ResourceOption[string] {
					return []rx.ResourceOption[string]{
						rx.WithKey[string]("k:missing"),
						rx.WithCodec[string](unitRxAsyncStringCodec{}),
					}
				},
				wantFetched: true,
				wantVal:     "from-fetch",
			},
			{
				name:        "hostile strings round-trip losslessly",
				setBoot:     true,
				bootPayload: "javascript:alert(1)</script></style>\u2028\u2029\xff\xfe" + strings.Repeat("x", 4096),
				key:         "k:hostile",
				opts: func() []rx.ResourceOption[string] {
					return []rx.ResourceOption[string]{
						rx.WithKey[string]("k:hostile"),
						rx.WithCodec[string](unitRxAsyncStringCodec{}),
					}
				},
				wantFetched: false,
				wantVal:     "javascript:alert(1)</script></style>\u2028\u2029\xff\xfe" + strings.Repeat("x", 4096),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, root := rx.NewRootContext(context.Background())
					t.Cleanup(root.Dispose)

					if tc.setBoot {
						rxinternal.SetBootData(root.Runtime(), tc.key, []byte(tc.bootPayload))
					}
					var fetched atomic.Bool
					res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
						fetched.Store(true)
						return "from-fetch", nil
					}, tc.opts()...)
					synctest.Wait()

					if got := fetched.Load(); got != tc.wantFetched {
						t.Fatalf("fetched got %v, want %v", got, tc.wantFetched)
					}
					if v, ok := res.Ready(rx.Untracked()); !ok || v != tc.wantVal {
						t.Fatalf("Ready got (%q, %v), want (%q, true)", v, ok, tc.wantVal)
					}
				})
			})
		}
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("WithThrowError escalates on Get when errored", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var reported []error
			root.SetErrorHandler(func(err error) bool {
				reported = append(reported, err)
				return true
			})

			boom := errors.New("fetch failed")
			var fail atomic.Bool
			res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
				if fail.Load() {
					return "", boom
				}
				return "ok", nil
			}, rx.WithThrowError[string]())

			synctest.Wait()
			if got := res.Get(rx.Untracked()); got != "ok" {
				t.Fatalf("Get got %q, want %q", got, "ok")
			}
			if len(reported) != 0 {
				t.Fatalf("reported len got %d, want 0", len(reported))
			}

			fail.Store(true)
			res.Refetch()
			synctest.Wait()

			if got := res.State(rx.Untracked()); got != rx.ResourceErrored {
				t.Fatalf("state got %v, want %v", got, rx.ResourceErrored)
			}
			_ = res.Get(rx.Untracked())
			if len(reported) != 1 || !errors.Is(reported[0], boom) {
				t.Fatalf("reported got %v, want [%v]", reported, boom)
			}
			// Ready returns false while errored, even though prior value exists in Peek.
			if v, ok := res.Ready(rx.Untracked()); ok || v != "" {
				t.Fatalf("Ready while errored got (%q, %v), want (\"\", false)", v, ok)
			}
			if v, ok := res.Peek(); !ok || v != "ok" {
				t.Fatalf("Peek while errored got (%q, %v), want (\"ok\", true)", v, ok)
			}

			// Refetch succeeding clears error and stops escalating.
			fail.Store(false)
			res.Refetch()
			synctest.Wait()
			_ = res.Get(rx.Untracked())
			if len(reported) != 1 {
				t.Fatalf("reported len after recovery got %d, want 1", len(reported))
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}

func TestUnitRxAsyncResourceStateMachineAndRefetch(t *testing.T) {
	t.Run("keepPrevious true vs false during refetch", func(t *testing.T) {
		cases := []struct {
			name        string
			keepPrev    bool
			wantState   rx.ResourceState
			wantReady   bool
			wantReadyV  string
			wantLoading bool
		}{
			{
				name:        "keepPrevious true preserves value while refreshing",
				keepPrev:    true,
				wantState:   rx.ResourceRefreshing,
				wantReady:   true,
				wantReadyV:  "v1",
				wantLoading: true,
			},
			{
				name:        "keepPrevious false clears ready while pending",
				keepPrev:    false,
				wantState:   rx.ResourcePending,
				wantReady:   false,
				wantReadyV:  "",
				wantLoading: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, root := rx.NewRootContext(context.Background())
					t.Cleanup(root.Dispose)

					var n atomic.Int32
					gate := make(chan struct{})
					var opts []rx.ResourceOption[string]
					if tc.keepPrev {
						opts = append(opts, rx.WithKeepPrevious[string]())
					}
					res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
						if n.Add(1) == 1 {
							return "v1", nil
						}
						<-gate
						return "v2", nil
					}, opts...)

					synctest.Wait()
					if v, ok := res.Ready(rx.Untracked()); !ok || v != "v1" {
						t.Fatalf("initial Ready got (%q, %v), want (\"v1\", true)", v, ok)
					}

					res.Refetch()
					synctest.Wait()

					if got := res.State(rx.Untracked()); got != tc.wantState {
						t.Fatalf("refetch state got %v, want %v", got, tc.wantState)
					}
					if got := res.Loading(rx.Untracked()); got != tc.wantLoading {
						t.Fatalf("refetch Loading got %v, want %v", got, tc.wantLoading)
					}
					if v, ok := res.Ready(rx.Untracked()); ok != tc.wantReady || v != tc.wantReadyV {
						t.Fatalf("refetch Ready got (%q, %v), want (%q, %v)", v, ok, tc.wantReadyV, tc.wantReady)
					}

					close(gate)
					synctest.Wait()
					if v, ok := res.Ready(rx.Untracked()); !ok || v != "v2" {
						t.Fatalf("final Ready got (%q, %v), want (\"v2\", true)", v, ok)
					}
				})
			})
		}
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("Cancel discards late result and allows refetch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			gate1 := make(chan struct{})
			var calls atomic.Int32
			res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
				if calls.Add(1) == 1 {
					// Intentionally ignore context cancellation.
					<-gate1
					return "stale-1", nil
				}
				return "fresh-2", nil
			})

			synctest.Wait()
			res.Cancel()
			res.Cancel() // double cancel is a safe no-op

			close(gate1)
			synctest.Wait()
			if v, ok := res.Peek(); ok || v != "" {
				t.Fatalf("cancelled fetch leaked value: got (%q, %v), want (\"\", false)", v, ok)
			}

			res.Refetch()
			synctest.Wait()
			if v, ok := res.Ready(rx.Untracked()); !ok || v != "fresh-2" {
				t.Fatalf("Ready after Refetch got (%q, %v), want (\"fresh-2\", true)", v, ok)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("out-of-order completion error and panic from stale fetch ignored", func(t *testing.T) {
		cases := []struct {
			name        string
			staleAction func() (string, error)
		}{
			{
				name:        "stale value",
				staleAction: func() (string, error) { return "stale-1", nil },
			},
			{
				name:        "stale error",
				staleAction: func() (string, error) { return "", errors.New("stale boom") },
			},
			{
				name:        "stale panic",
				staleAction: func() (string, error) { panic("stale panic") },
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, root := rx.NewRootContext(context.Background())
					t.Cleanup(root.Dispose)

					var reported atomic.Int32
					root.SetErrorHandler(func(_ error) bool {
						reported.Add(1)
						return true
					})

					gate1 := make(chan struct{})
					var calls atomic.Int32
					res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
						if calls.Add(1) == 1 {
							<-gate1
							return tc.staleAction()
						}
						return "winner-2", nil
					})

					synctest.Wait()
					res.Refetch()
					synctest.Wait()

					if v, ok := res.Ready(rx.Untracked()); !ok || v != "winner-2" {
						t.Fatalf("winner Ready got (%q, %v), want (\"winner-2\", true)", v, ok)
					}

					close(gate1)
					synctest.Wait()

					if v, ok := res.Ready(rx.Untracked()); !ok || v != "winner-2" {
						t.Fatalf("after stale completion Ready got (%q, %v), want (\"winner-2\", true)", v, ok)
					}
					if err := res.Err(rx.Untracked()); err != nil {
						t.Fatalf("stale completion set Err got %v, want nil", err)
					}
					if got := reported.Load(); got != 0 {
						t.Fatalf("stale completion reported %d errors, want 0", got)
					}
				})
			})
		}
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("panic with error vs non-error wraps ConcPanic", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var caught error
			root.SetErrorHandler(func(err error) bool {
				caught = err
				return true
			})

			sentinel := errors.New("root cause")
			var panicWithErr atomic.Bool
			panicWithErr.Store(true)

			res := rx.NewResource(ctx, func(_ context.Context) (int, error) {
				if panicWithErr.Load() {
					panic(sentinel)
				}
				panic("string panic")
			})

			synctest.Wait()
			if code, ok := errcode.CodeOf(caught); !ok || code != errcode.ConcPanic {
				t.Fatalf("panic error code got (%v, %v), want (%s, true)", code, ok, errcode.ConcPanic)
			}
			if !errors.Is(caught, sentinel) {
				t.Fatalf("panic error got %v, want wrapped %v", caught, sentinel)
			}

			caught = nil
			panicWithErr.Store(false)
			res.Refetch()
			synctest.Wait()
			if code, ok := errcode.CodeOf(caught); !ok || code != errcode.ConcPanic {
				t.Fatalf("string panic code got (%v, %v), want (%s, true)", code, ok, errcode.ConcPanic)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("already cancelled ctx cancels fetch immediately without leak", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			baseCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			ctx, cancel := context.WithCancel(baseCtx)
			cancel()

			var sawCancelled atomic.Bool
			res := rx.NewResource(ctx, func(fctx context.Context) (string, error) {
				if fctx.Err() != nil {
					sawCancelled.Store(true)
					return "", fctx.Err()
				}
				return "unexpected", nil
			})
			synctest.Wait()
			if !sawCancelled.Load() {
				t.Fatal("expected fetchCtx to be cancelled")
			}
			if !errors.Is(res.Err(rx.Untracked()), context.Canceled) {
				t.Fatalf("Err got %v, want context.Canceled", res.Err(rx.Untracked()))
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("NewResourceSource dedup nil fetch and WithInitial", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			src := rx.New(1)
			nilRes := rx.NewResourceSource[int, string](ctx, src.Get, nil)
			if got := nilRes.State(rx.Untracked()); got != rx.ResourceUnresolved {
				t.Fatalf("nil fetch state got %v, want %v", got, rx.ResourceUnresolved)
			}

			var fetches atomic.Int32
			res := rx.NewResourceSource(ctx, src.Get, func(_ context.Context, id int) (int, error) {
				fetches.Add(1)
				return id * 10, nil
			}, rx.WithInitial(999))
			synctest.Wait()
			if got := fetches.Load(); got != 0 {
				t.Fatalf("WithInitial initial fetches got %d, want 0", got)
			}
			if v, ok := res.Ready(rx.Untracked()); !ok || v != 999 {
				t.Fatalf("Ready got (%d, %v), want (999, true)", v, ok)
			}

			// Setting same value must not refetch.
			src.Set(1)
			synctest.Wait()
			if got := fetches.Load(); got != 0 {
				t.Fatalf("same-source fetches got %d, want 0", got)
			}

			// Refetch uses initial src value 1.
			res.Refetch()
			synctest.Wait()
			if got := fetches.Load(); got != 1 || res.Get(rx.Untracked()) != 10 {
				t.Fatalf("after Refetch got (fetches=%d, val=%d), want (1, 10)", got, res.Get(rx.Untracked()))
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("consecutive uncomparable errors recover because Refetch clears Err", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var n atomic.Int32
			res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
				if n.Add(1) == 1 {
					return "", unitRxAsyncUncomparableErr{tags: []string{"a"}}
				}
				return "", unitRxAsyncUncomparableErr{tags: []string{"b"}}
			})
			synctest.Wait()
			res.Refetch()
			synctest.Wait()
			if err := res.Err(rx.Untracked()); err == nil || err.Error() != "b" {
				t.Fatalf("Err got %v, want %q", err, "b")
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}

func TestUnitRxAsyncActionEdgeCases(t *testing.T) {
	t.Run("guards no owner nil fn and disposed", func(t *testing.T) {
		unitRxAsyncAssertErrCode(t, func() {
			rx.NewAction(context.Background(), func(_ context.Context, in int) (int, error) {
				return in, nil
			})
		}, errcode.RXNoOwner)

		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			nilAct := rx.NewAction[int, int](ctx, nil, nil)
			nilAct.Submit(1)
			synctest.Wait()
			if nilAct.Pending(rx.Untracked()) {
				t.Fatal("nil-fn Action Pending got true, want false")
			}

			root.Dispose()
			var called atomic.Bool
			deadAct := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				called.Store(true)
				return in, nil
			})
			deadAct.Submit(1)
			synctest.Wait()
			if called.Load() {
				t.Fatal("disposed Action executed Submit")
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("unknown concurrency mode does not deadlock", func(t *testing.T) {
		t.Skip("BUG: Action.Submit acquires a.mu and never unlocks when a.mode has no matching switch case, deadlocking Dispose/Reset/Submit (rx/async.go:493)")
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			unknownAct := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				return in, nil
			}, rx.WithConcurrency(rx.ActionConcurrency(99)))
			unknownAct.Submit(1)
			synctest.Wait()
			if unknownAct.Pending(rx.Untracked()) {
				t.Fatal("unknown-mode Action Pending got true, want false")
			}
			if _, ok := unknownAct.Value(rx.Untracked()); ok {
				t.Fatal("unknown-mode Action Value ok got true, want false")
			}
			// Subsequent Reset/Dispose must not deadlock.
			unknownAct.Reset()
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ActionDrop error panic recovery and dispose", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var caught error
			root.SetErrorHandler(func(err error) bool {
				caught = err
				return true
			})

			boom := errors.New("drop err")
			panicCause := errors.New("drop panic")
			act := rx.NewAction(ctx, func(_ context.Context, mode string) (string, error) {
				switch mode {
				case "ok":
					return "saved", nil
				case "err":
					return "", boom
				case "panic":
					panic(panicCause)
				default:
					return "recovered", nil
				}
			}, rx.WithConcurrency(rx.ActionDrop))

			act.Submit("ok")
			synctest.Wait()
			if v, ok := act.Value(rx.Untracked()); !ok || v != "saved" {
				t.Fatalf("Value got (%q, %v), want (\"saved\", true)", v, ok)
			}

			// Error preserves prior Value and sets Err.
			act.Submit("err")
			synctest.Wait()
			if act.Pending(rx.Untracked()) {
				t.Fatal("Pending after error got true, want false")
			}
			if !errors.Is(act.Err(rx.Untracked()), boom) {
				t.Fatalf("Err got %v, want %v", act.Err(rx.Untracked()), boom)
			}
			if v, ok := act.Value(rx.Untracked()); !ok || v != "saved" {
				t.Fatalf("Value after error got (%q, %v), want (\"saved\", true)", v, ok)
			}

			// Panic wraps ConcPanic + cause and resets running so next Submit runs.
			act.Submit("panic")
			synctest.Wait()
			if code, ok := errcode.CodeOf(caught); !ok || code != errcode.ConcPanic {
				t.Fatalf("panic code got (%v, %v), want (%s, true)", code, ok, errcode.ConcPanic)
			}
			if !errors.Is(caught, panicCause) {
				t.Fatalf("panic error got %v, want wrapped %v", caught, panicCause)
			}
			if act.Pending(rx.Untracked()) {
				t.Fatal("Pending after panic got true, want false")
			}

			act.Submit("recover")
			synctest.Wait()
			if act.Err(rx.Untracked()) != nil {
				t.Fatalf("Err after recovery got %v, want nil", act.Err(rx.Untracked()))
			}
			if v, ok := act.Value(rx.Untracked()); !ok || v != "recovered" {
				t.Fatalf("Value after recovery got (%q, %v), want (\"recovered\", true)", v, ok)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ActionLatest out-of-order stale error/panic and Reset reuse", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var reported atomic.Int32
			root.SetErrorHandler(func(_ error) bool {
				reported.Add(1)
				return true
			})

			gate1 := make(chan struct{})
			act := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				if in == 1 {
					<-gate1
					panic("stale action panic")
				}
				return in * 10, nil
			}, rx.WithConcurrency(rx.ActionLatest))

			act.Submit(1)
			synctest.Wait()
			act.Submit(2)
			synctest.Wait()

			if v, ok := act.Value(rx.Untracked()); !ok || v != 20 {
				t.Fatalf("Value got (%d, %v), want (20, true)", v, ok)
			}

			close(gate1)
			synctest.Wait()
			if got := reported.Load(); got != 0 {
				t.Fatalf("stale panic reported %d times, want 0", got)
			}
			if v, ok := act.Value(rx.Untracked()); !ok || v != 20 {
				t.Fatalf("Value after stale panic got (%d, %v), want (20, true)", v, ok)
			}

			// Reset mid-flight discards stale result and stays reusable.
			gate3 := make(chan struct{})
			act2 := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				if in == 3 {
					<-gate3
					return 30, nil
				}
				return in * 10, nil
			}, rx.WithConcurrency(rx.ActionLatest))
			act2.Submit(3)
			synctest.Wait()
			act2.Reset()
			close(gate3)
			synctest.Wait()

			if act2.Pending(rx.Untracked()) {
				t.Fatal("Pending after Reset got true, want false")
			}
			if _, ok := act2.Value(rx.Untracked()); ok {
				t.Fatal("Value after Reset ok got true, want false")
			}
			act2.Submit(4)
			synctest.Wait()
			if v, ok := act2.Value(rx.Untracked()); !ok || v != 40 {
				t.Fatalf("Value after reuse got (%d, %v), want (40, true)", v, ok)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ActionQueue error continues draining and panic clears queue", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var caught error
			root.SetErrorHandler(func(err error) bool {
				caught = err
				return true
			})

			var seen []int
			var mu sync.Mutex
			itemErr := errors.New("item 2 failed")
			act := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				mu.Lock()
				seen = append(seen, in)
				mu.Unlock()
				if in == 2 {
					return 0, itemErr
				}
				if in == 10 {
					panic("queue boom")
				}
				return in * 10, nil
			}, rx.WithConcurrency(rx.ActionQueue))

			// Item 2 errors, item 3 still runs and clears Err.
			act.Submit(1)
			act.Submit(2)
			act.Submit(3)
			synctest.Wait()

			mu.Lock()
			gotSeen := append([]int(nil), seen...)
			mu.Unlock()
			if len(gotSeen) != 3 || gotSeen[0] != 1 || gotSeen[1] != 2 || gotSeen[2] != 3 {
				t.Fatalf("queue seen got %v, want [1 2 3]", gotSeen)
			}
			if v, ok := act.Value(rx.Untracked()); !ok || v != 30 {
				t.Fatalf("Value got (%d, %v), want (30, true)", v, ok)
			}
			if act.Err(rx.Untracked()) != nil {
				t.Fatalf("Err after item 3 got %v, want nil", act.Err(rx.Untracked()))
			}

			// Item 10 panics -> items 11 and 12 must NOT run; next Submit(20) still works.
			mu.Lock()
			seen = nil
			mu.Unlock()
			act.Submit(10)
			act.Submit(11)
			act.Submit(12)
			synctest.Wait()

			mu.Lock()
			gotSeen = append([]int(nil), seen...)
			mu.Unlock()
			if len(gotSeen) != 1 || gotSeen[0] != 10 {
				t.Fatalf("after panic queue seen got %v, want [10]", gotSeen)
			}
			if code, ok := errcode.CodeOf(caught); !ok || code != errcode.ConcPanic {
				t.Fatalf("queue panic code got (%v, %v), want (%s, true)", code, ok, errcode.ConcPanic)
			}
			if act.Pending(rx.Untracked()) {
				t.Fatal("Pending after queue panic got true, want false")
			}

			act.Submit(20)
			synctest.Wait()
			if v, ok := act.Value(rx.Untracked()); !ok || v != 200 {
				t.Fatalf("Value after queue panic recovery got (%d, %v), want (200, true)", v, ok)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ActionQueue dispose cancels in-flight and drops queued items", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())

			var ran atomic.Int32
			started := make(chan struct{})
			cancelled := make(chan struct{})
			act := rx.NewAction(ctx, func(actCtx context.Context, in int) (int, error) {
				ran.Add(1)
				if in == 1 {
					close(started)
					<-actCtx.Done()
					close(cancelled)
					return 0, actCtx.Err()
				}
				return in, nil
			}, rx.WithConcurrency(rx.ActionQueue))

			act.Submit(1)
			act.Submit(2)
			act.Submit(3)
			<-started
			root.Dispose()
			synctest.Wait()

			select {
			case <-cancelled:
			default:
				t.Fatal("in-flight ActionQueue item was not cancelled on Dispose")
			}
			if got := ran.Load(); got != 1 {
				t.Fatalf("ran got %d, want 1", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ActionDrop dispose mid-flight cancels and ignores late panic", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())

			var reported atomic.Int32
			root.SetErrorHandler(func(_ error) bool {
				reported.Add(1)
				return true
			})

			gate := make(chan struct{})
			started := make(chan struct{})
			var sawCancel atomic.Bool
			act := rx.NewAction(ctx, func(actCtx context.Context, _ int) (int, error) {
				close(started)
				<-gate
				sawCancel.Store(actCtx.Err() != nil)
				panic("late panic after dispose")
			}, rx.WithConcurrency(rx.ActionDrop))

			act.Submit(1)
			<-started
			root.Dispose()
			close(gate)
			synctest.Wait()

			if !sawCancel.Load() {
				t.Fatal("expected actCtx to be cancelled on Dispose")
			}
			if got := reported.Load(); got != 0 {
				t.Fatalf("late panic reported %d errors, want 0", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ActionQueue Reset mid-flight drops queue and stays reusable", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			gate := make(chan struct{})
			started := make(chan struct{})
			var seen []int
			var mu sync.Mutex
			act := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				mu.Lock()
				seen = append(seen, in)
				mu.Unlock()
				if in == 1 {
					close(started)
					<-gate
				}
				return in * 10, nil
			}, rx.WithConcurrency(rx.ActionQueue))

			act.Submit(1)
			act.Submit(2)
			act.Submit(3)
			<-started
			act.Reset()
			close(gate)
			synctest.Wait()

			mu.Lock()
			gotSeen := append([]int(nil), seen...)
			mu.Unlock()
			if len(gotSeen) != 1 || gotSeen[0] != 1 {
				t.Fatalf("seen after Reset got %v, want [1]", gotSeen)
			}
			if act.Pending(rx.Untracked()) {
				t.Fatal("Pending after Reset got true, want false")
			}
			if _, ok := act.Value(rx.Untracked()); ok {
				t.Fatal("Value ok after Reset got true, want false")
			}

			act.Submit(4)
			synctest.Wait()
			if v, ok := act.Value(rx.Untracked()); !ok || v != 40 {
				t.Fatalf("Value after reuse got (%d, %v), want (40, true)", v, ok)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ActionQueue error on final item preserves Err", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			lastErr := errors.New("last item failed")
			act := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				if in == 2 {
					return 0, lastErr
				}
				return in, nil
			}, rx.WithConcurrency(rx.ActionQueue))

			act.Submit(1)
			act.Submit(2)
			synctest.Wait()

			if act.Pending(rx.Untracked()) {
				t.Fatal("Pending got true, want false")
			}
			if !errors.Is(act.Err(rx.Untracked()), lastErr) {
				t.Fatalf("Err got %v, want %v", act.Err(rx.Untracked()), lastErr)
			}
			if v, ok := act.Value(rx.Untracked()); !ok || v != 1 {
				t.Fatalf("Value got (%d, %v), want (1, true)", v, ok)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ActionQueue consecutive uncomparable errors panic and deadlock", func(t *testing.T) {
		t.Skip("BUG: ActionQueue sets consecutive uncomparable errors without clearing errSig to nil; a == b panics while Signal.mu is locked and recover deadlocks on errSig.Set (rx/async.go:464, rx/async.go:679, rx/signal.go:476)")
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			act := rx.NewAction(ctx, func(_ context.Context, tag string) (string, error) {
				if tag == "done" {
					return "ok", nil
				}
				return "", unitRxAsyncUncomparableErr{tags: []string{tag}}
			}, rx.WithConcurrency(rx.ActionQueue))
			act.Submit("a")
			act.Submit("b")
			act.Submit("done")
			synctest.Wait()
			if v, ok := act.Value(rx.Untracked()); !ok || v != "ok" {
				t.Fatalf("Value got (%q, %v), want (\"ok\", true)", v, ok)
			}
		})
	})
}
