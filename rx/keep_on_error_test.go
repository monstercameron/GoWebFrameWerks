package rx_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var errKeepOnError = errors.New("load failed")

// keepWant is what a page can read from a Resource at one moment.
type keepWant struct {
	val   string
	ok    bool
	err   error
	state rx.ResourceState
}

func checkKeep(t *testing.T, step string, res *rx.Resource[string], want keepWant) {
	t.Helper()
	v, ok := res.Data(rx.Untracked())
	got := keepWant{val: v, ok: ok, err: res.Err(rx.Untracked()), state: res.State(rx.Untracked())}
	if got.val != want.val || got.ok != want.ok || !errors.Is(got.err, want.err) || got.state != want.state {
		t.Fatalf("%s: got %+v, want %+v", step, got, want)
	}
	if ready := res.IsReady(rx.Untracked()); ready != want.ok {
		t.Fatalf("%s: IsReady got %v, want %v", step, ready, want.ok)
	}
	snap := rx.UseResourceTracked(rx.Untracked(), res)
	if snap.Value != want.val || snap.Ready != want.ok || !errors.Is(snap.Err, want.err) {
		t.Fatalf("%s: snapshot got %+v, want %+v", step, snap, want)
	}
}

// keepReply is one answer of a scripted fetch.
type keepReply struct {
	val   string
	err   error
	panic bool
}

// keepFetch returns a fetch that blocks until the test sends its reply.
func keepFetch(replies chan keepReply) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		select {
		case r := <-replies:
			if r.panic {
				panic(r.err)
			}
			return r.val, r.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func inKeepBubble(t *testing.T, fn func(t *testing.T, ctx context.Context, replies chan keepReply)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer func() {
			root.Dispose()
			synctest.Wait()
		}()
		root.SetErrorHandler(func(error) bool { return true })
		fn(t, ctx, make(chan keepReply))
	})
}

// TestResourceFailedRefetch covers #212. Data drops the value after a failed
// refetch by default and with WithKeepPrevious, so a page that tests Data before
// Err still shows the error. WithKeepOnError keeps the value next to Err.
func TestResourceFailedRefetch(t *testing.T) {
	type opts = []rx.ResourceOption[string]
	tests := []struct {
		name     string
		opts     opts
		panics   bool
		loading  keepWant
		afterErr keepWant
	}{
		{
			name:     "no option",
			loading:  keepWant{state: rx.ResourcePending},
			afterErr: keepWant{err: errKeepOnError, state: rx.ResourceErrored},
		},
		{
			name:     "WithKeepPrevious",
			opts:     opts{rx.WithKeepPrevious[string]()},
			loading:  keepWant{val: "v1", ok: true, state: rx.ResourceRefreshing},
			afterErr: keepWant{err: errKeepOnError, state: rx.ResourceErrored},
		},
		{
			name:     "WithKeepOnError",
			opts:     opts{rx.WithKeepOnError[string]()},
			loading:  keepWant{val: "v1", ok: true, state: rx.ResourceRefreshing},
			afterErr: keepWant{val: "v1", ok: true, err: errKeepOnError, state: rx.ResourceErrored},
		},
		{
			name:     "WithKeepOnError and a panic in fetch",
			opts:     opts{rx.WithKeepOnError[string]()},
			panics:   true,
			loading:  keepWant{val: "v1", ok: true, state: rx.ResourceRefreshing},
			afterErr: keepWant{val: "v1", ok: true, err: errKeepOnError, state: rx.ResourceErrored},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
				res := rx.NewResource(ctx, keepFetch(replies), tc.opts...)
				replies <- keepReply{val: "v1"}
				synctest.Wait()
				checkKeep(t, "loaded", res, keepWant{val: "v1", ok: true, state: rx.ResourceReady})

				// Two failures in a row: the second must not lose the value either.
				for range 2 {
					res.Refetch()
					checkKeep(t, "refetching", res, tc.loading)
					replies <- keepReply{err: errKeepOnError, panic: tc.panics}
					synctest.Wait()
					checkKeep(t, "failed", res, tc.afterErr)
				}

				res.Refetch()
				replies <- keepReply{val: "v2"}
				synctest.Wait()
				checkKeep(t, "recovered", res, keepWant{val: "v2", ok: true, state: rx.ResourceReady})
			})
		})
	}
}

func TestResourceKeepOnErrorFirstLoadFails(t *testing.T) {
	inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
		res := rx.NewResource(ctx, keepFetch(replies), rx.WithKeepOnError[string]())
		replies <- keepReply{err: errKeepOnError}
		synctest.Wait()
		checkKeep(t, "failed", res, keepWant{err: errKeepOnError, state: rx.ResourceErrored})
	})
}

// TestResourceKeepOnErrorSourceKey checks that a value never appears as the
// value of another source key once that key's load has failed.
func TestResourceKeepOnErrorSourceKey(t *testing.T) {
	setup := func(t *testing.T, ctx context.Context, replies chan keepReply, opts ...rx.ResourceOption[string]) (*rx.Signal[string], *rx.Resource[string]) {
		t.Helper()
		key := rx.New("a")
		fetch := keepFetch(replies)
		res := rx.NewResourceSource(ctx, key.Get, func(ctx context.Context, k string) (string, error) {
			v, err := fetch(ctx)
			return k + v, err
		}, append(opts, rx.WithKeepOnError[string]())...)
		return key, res
	}
	load := func(replies chan keepReply, r keepReply) {
		synctest.Wait() // a cancelled fetch must be gone, or it could take the reply
		replies <- r
		synctest.Wait()
	}
	failed := keepWant{err: errKeepOnError, state: rx.ResourceErrored}

	t.Run("failure for another key drops the value for good", func(t *testing.T) {
		inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
			key, res := setup(t, ctx, replies)
			load(replies, keepReply{val: "1"})
			key.Set("b")
			checkKeep(t, "loading b", res, keepWant{val: "a1", ok: true, state: rx.ResourceRefreshing})
			load(replies, keepReply{err: errKeepOnError})
			checkKeep(t, "b failed", res, failed)
			if v, ok := res.PeekData(); ok || v != "" || res.Get(rx.Untracked()) != "" {
				t.Fatalf("PeekData after b failed got (%q, %v), want no value", v, ok)
			}
			res.Refetch()
			checkKeep(t, "retrying b", res, keepWant{state: rx.ResourcePending})
			res.Cancel()
			checkKeep(t, "retry cancelled", res, keepWant{state: rx.ResourceUnresolved})
			res.Refetch()
			load(replies, keepReply{val: "1"})
			checkKeep(t, "b loaded", res, keepWant{val: "b1", ok: true, state: rx.ResourceReady})
		})
	})

	t.Run("back to the key of the value before the other settles", func(t *testing.T) {
		inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
			key, res := setup(t, ctx, replies)
			load(replies, keepReply{val: "1"})
			// Many rounds: a cancelled load for b must never settle, or it would
			// drop the value of a.
			for range 200 {
				key.Set("b")
				key.Set("a")
			}
			synctest.Wait()
			load(replies, keepReply{err: errKeepOnError})
			checkKeep(t, "a failed", res, keepWant{val: "a1", ok: true, err: errKeepOnError, state: rx.ResourceErrored})
		})
	})

	t.Run("retry after a cancelled key change", func(t *testing.T) {
		inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
			key, res := setup(t, ctx, replies)
			load(replies, keepReply{val: "1"})
			key.Set("b")
			res.Cancel()
			synctest.Wait()
			res.Refetch()
			load(replies, keepReply{err: errKeepOnError})
			checkKeep(t, "b failed", res, failed)
		})
	})

	t.Run("initial value belongs to the first key", func(t *testing.T) {
		inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
			key, res := setup(t, ctx, replies, rx.WithInitial("seed"))
			res.Refetch()
			load(replies, keepReply{err: errKeepOnError})
			checkKeep(t, "a failed", res, keepWant{val: "seed", ok: true, err: errKeepOnError, state: rx.ResourceErrored})
			key.Set("b")
			load(replies, keepReply{err: errKeepOnError})
			checkKeep(t, "b failed", res, failed)
		})
	})

	t.Run("Mutate sets the value of the current key", func(t *testing.T) {
		inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
			key, res := setup(t, ctx, replies)
			load(replies, keepReply{val: "1"})
			key.Set("b")
			res.Mutate("mine")
			synctest.Wait()
			res.Refetch()
			load(replies, keepReply{err: errKeepOnError})
			checkKeep(t, "b failed", res, keepWant{val: "mine", ok: true, err: errKeepOnError, state: rx.ResourceErrored})
		})
	})
}

func TestResourceKeepOnErrorCancelAndMutate(t *testing.T) {
	inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
		res := rx.NewResource(ctx, keepFetch(replies), rx.WithKeepOnError[string]())
		replies <- keepReply{val: "v1"}
		synctest.Wait()
		res.Refetch()
		replies <- keepReply{err: errKeepOnError}
		synctest.Wait()
		kept := keepWant{val: "v1", ok: true, err: errKeepOnError, state: rx.ResourceErrored}
		checkKeep(t, "failed", res, kept)

		res.Cancel()
		checkKeep(t, "Cancel on a settled Resource", res, kept)

		// The cancelled fetch returns context.Canceled. That is not a failure.
		res.Refetch()
		res.Cancel()
		synctest.Wait()
		checkKeep(t, "cancelled retry", res, keepWant{val: "v1", ok: true, state: rx.ResourceReady})

		res.Mutate("mine")
		checkKeep(t, "mutated", res, keepWant{val: "mine", ok: true, state: rx.ResourceReady})
		res.Refetch()
		replies <- keepReply{err: errKeepOnError}
		synctest.Wait()
		checkKeep(t, "failed after Mutate", res, keepWant{val: "mine", ok: true, err: errKeepOnError, state: rx.ResourceErrored})
	})
}

func TestResourceKeepOnErrorStillThrows(t *testing.T) {
	inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
		owner, _ := rx.OwnerFromContext(ctx)
		var reported []error
		owner.SetErrorHandler(func(err error) bool {
			reported = append(reported, err)
			return true
		})
		res := rx.NewResource(ctx, keepFetch(replies), rx.WithKeepOnError[string](), rx.WithThrowError[string]())
		replies <- keepReply{val: "v1"}
		synctest.Wait()
		res.Refetch()
		replies <- keepReply{err: errKeepOnError}
		synctest.Wait()
		if got := res.Get(rx.Untracked()); got != "v1" {
			t.Fatalf("Get after the failure got %q, want %q", got, "v1")
		}
		if len(reported) != 1 || !errors.Is(reported[0], errKeepOnError) {
			t.Fatalf("errors reported to the owner got %v, want [%v]", reported, errKeepOnError)
		}
	})
}

// TestResourceKeepOnErrorHydrated checks that a value replayed from the page's
// boot data is kept like a loaded one, for the key it was rendered with only.
func TestResourceKeepOnErrorHydrated(t *testing.T) {
	inKeepBubble(t, func(t *testing.T, ctx context.Context, replies chan keepReply) {
		owner, _ := rx.OwnerFromContext(ctx)
		rxinternal.SetBootData(owner.Runtime(), "user", []byte("alice"))
		key := rx.New(1)
		fetch := keepFetch(replies)
		res := rx.NewResourceSource(ctx, key.Get, func(ctx context.Context, _ int) (string, error) {
			return fetch(ctx)
		}, rx.WithKey[string]("user"), rx.WithCodec[string](stringCodec{}), rx.WithKeepOnError[string]())
		checkKeep(t, "hydrated", res, keepWant{val: "alice", ok: true, state: rx.ResourceReady})

		res.Refetch()
		replies <- keepReply{err: errKeepOnError}
		synctest.Wait()
		checkKeep(t, "refetch failed", res, keepWant{val: "alice", ok: true, err: errKeepOnError, state: rx.ResourceErrored})

		key.Set(2)
		replies <- keepReply{err: errKeepOnError}
		synctest.Wait()
		checkKeep(t, "other key failed", res, keepWant{err: errKeepOnError, state: rx.ResourceErrored})
	})
}
