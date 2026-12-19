//go:build !js || !wasm

package rpcssr

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type todoItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func TestActionOptimisticRollbackEndToEnd(t *testing.T) {
	t.Run("server_rejection_and_cancel_roll_back_optimistic_update", func(t *testing.T) {
		tests := []struct {
			name        string
			serverErr   error
			cancelFirst bool
			wantStatus  int
			wantField   string
			wantErrSub  string
		}{
			{
				name:       "http_409_conflict_with_field_error",
				serverErr:  rpc.Error(http.StatusConflict, "CONFLICT", "stale version", map[string]string{"title": "already exists"}),
				wantStatus: http.StatusConflict,
				wantField:  "already exists",
				wantErrSub: "stale version",
			},
			{
				name:       "http_500_internal_error_sanitized",
				serverErr:  errors.New("secret-db-failure"),
				wantStatus: http.StatusInternalServerError,
				wantErrSub: "internal_error",
			},
			{
				name:        "client_context_canceled_before_response",
				cancelFirst: true,
				wantErrSub:  context.Canceled.Error(),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				gate := make(chan struct{})
				started := make(chan struct{}, 1)
				var queryCalls atomic.Int32

				reg := rpc.NewRegistry()
				getTodo := rpc.Query[string, todoItem](reg, "todo.get", rpc.WithTags("todos"))
				renameTodo := rpc.Action[todoItem, todoItem](reg, "todo.rename")

				rpc.Handle(reg, getTodo, func(_ context.Context, id string) (todoItem, error) {
					queryCalls.Add(1)
					return todoItem{ID: id, Title: "Original"}, nil
				})
				rpc.Handle(reg, renameTodo, func(ctx context.Context, in todoItem) (todoItem, error) {
					select {
					case started <- struct{}{}:
					default:
					}
					select {
					case <-gate:
						return todoItem{}, tc.serverErr
					case <-ctx.Done():
						return todoItem{}, ctx.Err()
					}
				})

				a := app.New(router.New(), app.WithRPC(reg))
				srv := httptest.NewServer(a.Handler())
				t.Cleanup(srv.Close)

				ctx, owner := rx.NewRootContext(context.Background())
				t.Cleanup(owner.Dispose)
				ctx = rpc.WithBaseURL(ctx, srv.URL)
				ctx = rpc.WithHTTPClient(ctx, srv.Client())
				ctx = rpc.WithQueryCache(ctx)

				qh := rpc.UseQueryStatic(ctx, getTodo, "t1")
				waitFor(t, "initial query ready", func() bool {
					return qh.IsReady(rx.Untracked())
				})
				if got := qh.Value(rx.Untracked()).Title; got != "Original" {
					t.Fatalf("initial title got %q, want %q", got, "Original")
				}
				initialFetches := queryCalls.Load()

				var onErrCalled atomic.Bool
				var onErrGot error
				var rollbacks atomic.Int32
				var mutErr error

				mh := rpc.UseMutation(ctx, renameTodo,
					rpc.WithInvalidates("todos"),
					rpc.WithOptimistic[todoItem, todoItem](func(in todoItem) func() {
						rb := qh.SetOptimistic(func(cur todoItem) todoItem {
							cur.Title = in.Title
							return cur
						})
						return func() {
							rollbacks.Add(1)
							rb()
						}
					}),
					rpc.WithMutationOnError[todoItem, todoItem](func(_ todoItem, err error) {
						onErrGot = err
						onErrCalled.Store(true)
					}),
				)

				callCtx, cancelCall := context.WithCancel(ctx)
				defer cancelCall()
				done := make(chan error, 1)
				go func() {
					_, err := mh.RunSync(callCtx, todoItem{ID: "t1", Title: "Optimistic"})
					done <- err
				}()

				waitChan(t, started, "action request reached server")
				if !mh.IsPending(rx.Untracked()) {
					t.Fatal("mutation Pending should be true while server request is in flight")
				}
				if got := qh.Value(rx.Untracked()).Title; got != "Optimistic" {
					t.Fatalf("optimistic title got %q, want %q", got, "Optimistic")
				}

				if tc.cancelFirst {
					cancelCall()
				}
				close(gate)
				mutErr = waitChan(t, done, "mutation completion")
				if mutErr == nil {
					t.Fatal("expected mutation error, got nil")
				}

				if got := qh.Value(rx.Untracked()).Title; got != "Original" {
					t.Fatalf("rolled-back title got %q, want %q", got, "Original")
				}
				if got := rollbacks.Load(); got != 1 {
					t.Fatalf("rollback count got %d, want 1", got)
				}
				if mh.IsPending(rx.Untracked()) {
					t.Fatal("mutation Pending should be false after rejection")
				}
				if !onErrCalled.Load() || onErrGot == nil {
					t.Fatal("expected WithMutationOnError to be called")
				}
				if tc.wantStatus > 0 {
					var se *rpc.StatusError
					if !errors.As(mutErr, &se) {
						t.Fatalf("error type got %T (%v), want *rpc.StatusError", mutErr, mutErr)
					}
					if se.Status != tc.wantStatus {
						t.Fatalf("StatusError.Status got %d, want %d", se.Status, tc.wantStatus)
					}
					if tc.wantField != "" && se.FieldErrors()["title"] != tc.wantField {
						t.Fatalf("FieldErrors[title] got %q, want %q", se.FieldErrors()["title"], tc.wantField)
					}
				}
				if got := queryCalls.Load(); got != initialFetches {
					t.Fatalf("failed mutation must not invalidate todos tag: fetches got %d, want %d", got, initialFetches)
				}
				assertNoGoroutineLeaks(t)
			})
		}
	})

	t.Run("dom_button_triggers_optimistic_update_then_rolls_back_on_409", func(t *testing.T) {
		gate := make(chan struct{})
		started := make(chan struct{}, 1)

		reg := rpc.NewRegistry()
		getTodo := rpc.Query[string, todoItem](reg, "dom.todo.get", rpc.WithTags("dom-todos"))
		renameTodo := rpc.Action[todoItem, todoItem](reg, "dom.todo.rename")
		rpc.Handle(reg, getTodo, func(_ context.Context, id string) (todoItem, error) {
			return todoItem{ID: id, Title: "Server Title"}, nil
		})
		rpc.Handle(reg, renameTodo, func(ctx context.Context, _ todoItem) (todoItem, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-gate:
				return todoItem{}, rpc.Error(http.StatusConflict, "CONFLICT", "version conflict")
			case <-ctx.Done():
				return todoItem{}, ctx.Err()
			}
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		var qh *rpc.QueryHandle[todoItem]
		var mh *rpc.MutationHandle[todoItem, todoItem]
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			// Clear testkit's mock transport so real HTTP hits httptest.NewServer.
			realCtx := rpc.WithTransport(ctx, nil)
			realCtx = rpc.WithBaseURL(realCtx, srv.URL)
			realCtx = rpc.WithHTTPClient(realCtx, srv.Client())

			qh = rpc.UseQueryStatic(realCtx, getTodo, "1")
			mh = rpc.UseMutation(realCtx, renameTodo,
				rpc.WithOptimistic[todoItem, todoItem](func(in todoItem) func() {
					return qh.SetOptimistic(func(cur todoItem) todoItem {
						cur.Title = in.Title
						return cur
					})
				}),
			)
			return h.Div(
				h.Span(h.Attr("data-testid", "title"), h.Text(func(tr *rx.Track) string {
					return qh.Value(tr).Title
				})),
				h.Span(h.Attr("data-testid", "err"), h.Text(func(tr *rx.Track) string {
					if err := mh.Err(tr); err != nil {
						return err.Error()
					}
					return ""
				})),
				h.Button(h.T("Rename"), h.Click(func() {
					mh.Run(todoItem{ID: "1", Title: "Pending Title"})
				})),
			)
		})

		waitFor(t, "initial DOM query ready", func() bool {
			dom.Flush()
			return dom.ByTestID("title").Text() == "Server Title"
		})

		dom.ByRole("button", "Rename").Click()
		waitChan(t, started, "rename action hit server")
		dom.Flush()
		if got := dom.ByTestID("title").Text(); got != "Pending Title" {
			t.Fatalf("optimistic DOM title got %q, want %q", got, "Pending Title")
		}

		close(gate)
		waitFor(t, "DOM rollback after 409", func() bool {
			dom.Flush()
			return dom.ByTestID("title").Text() == "Server Title" && dom.ByTestID("err").Text() != ""
		})
		if got := dom.ByTestID("err").Text(); got != "CONFLICT: version conflict" {
			t.Fatalf("DOM error text got %q, want %q", got, "CONFLICT: version conflict")
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("overlapping_optimistic_actions_preserve_surviving_patch", func(t *testing.T) {
		gate1 := make(chan struct{})
		gate2 := make(chan struct{})
		started := make(chan string, 2)

		reg := rpc.NewRegistry()
		getTodo := rpc.Query[string, todoItem](reg, "overlap.get")
		renameTodo := rpc.Action[todoItem, todoItem](reg, "overlap.rename")
		rpc.Handle(reg, getTodo, func(_ context.Context, id string) (todoItem, error) {
			return todoItem{ID: id, Title: "v0"}, nil
		})
		rpc.Handle(reg, renameTodo, func(ctx context.Context, in todoItem) (todoItem, error) {
			started <- in.Title
			if in.Title == "v1" {
				<-gate1
				return todoItem{}, rpc.Error(http.StatusConflict, "CONFLICT", "v1 rejected")
			}
			<-gate2
			return in, nil
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())
		ctx = rpc.WithQueryCache(ctx)

		qh := rpc.UseQueryStatic(ctx, getTodo, "1")
		waitFor(t, "initial query ready", func() bool {
			return qh.IsReady(rx.Untracked())
		})

		opt := renameTodo.Optimistic(rpc.OptimisticConfig[todoItem, todoItem]{
			Apply: func(in todoItem) func() {
				return qh.SetOptimistic(func(cur todoItem) todoItem {
					cur.Title = in.Title
					return cur
				})
			},
		})

		err1Ch := make(chan error, 1)
		err2Ch := make(chan error, 1)
		go func() {
			_, err := opt.Call(ctx, todoItem{ID: "1", Title: "v1"})
			err1Ch <- err
		}()
		waitChan(t, started, "v1 started")
		go func() {
			_, err := opt.Call(ctx, todoItem{ID: "1", Title: "v2"})
			err2Ch <- err
		}()
		waitChan(t, started, "v2 started")

		if got := opt.InFlight(); got != 2 {
			t.Fatalf("InFlight got %d, want 2", got)
		}
		if got := qh.Value(rx.Untracked()).Title; got != "v2" {
			t.Fatalf("top optimistic title got %q, want %q", got, "v2")
		}

		// Reject v1 while v2 is still in flight; v2 must remain visible.
		close(gate1)
		if err := waitChan(t, err1Ch, "v1 error"); err == nil {
			t.Fatal("expected v1 rejection error, got nil")
		}
		if got := qh.Value(rx.Untracked()).Title; got != "v2" {
			t.Fatalf("after v1 rollback title got %q, want %q", got, "v2")
		}

		// Complete v2; InFlight returns to 0.
		close(gate2)
		if err := waitChan(t, err2Ch, "v2 completion"); err != nil {
			t.Fatalf("v2 unexpected error: %v", err)
		}
		if got := opt.InFlight(); got != 0 {
			t.Fatalf("InFlight after completion got %d, want 0", got)
		}
		assertNoGoroutineLeaks(t)
	})
}

func TestTagInvalidationRefreshesDependentQueries(t *testing.T) {
	t.Run("mutation_invalidates_tagged_dependents_only", func(t *testing.T) {
		var mu sync.Mutex
		version := "v1"
		var todosCalls, countCalls, profileCalls atomic.Int32

		reg := rpc.NewRegistry()
		listTodos := rpc.Query[string, string](reg, "todos.list", rpc.WithTags("todos"))
		countTodos := rpc.Query[string, int](reg, "todos.count", rpc.WithTags("todos"))
		getProfile := rpc.Query[string, string](reg, "profile.me", rpc.WithTags("profile"))
		addTodo := rpc.Action[string, string](reg, "todos.add")

		rpc.Handle(reg, listTodos, func(context.Context, string) (string, error) {
			todosCalls.Add(1)
			mu.Lock()
			defer mu.Unlock()
			return "list-" + version, nil
		})
		rpc.Handle(reg, countTodos, func(context.Context, string) (int, error) {
			n := int(countCalls.Add(1))
			return n, nil
		})
		rpc.Handle(reg, getProfile, func(context.Context, string) (string, error) {
			profileCalls.Add(1)
			return "ada", nil
		})
		rpc.Handle(reg, addTodo, func(_ context.Context, next string) (string, error) {
			mu.Lock()
			version = next
			mu.Unlock()
			return next, nil
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())
		cache := rpc.NewQueryCache()
		ctx = rpc.ProvideQueryCache(ctx, cache)

		qhList := rpc.UseQueryStatic(ctx, listTodos, "")
		qhCount := rpc.UseQueryStatic(ctx, countTodos, "")
		qhProfile := rpc.UseQueryStatic(ctx, getProfile, "")

		waitFor(t, "initial queries ready", func() bool {
			return qhList.IsReady(rx.Untracked()) && qhCount.IsReady(rx.Untracked()) && qhProfile.IsReady(rx.Untracked())
		})
		if got := qhList.Value(rx.Untracked()); got != "list-v1" {
			t.Fatalf("initial list got %q, want %q", got, "list-v1")
		}
		if got := qhCount.Value(rx.Untracked()); got != 1 {
			t.Fatalf("initial count got %d, want 1", got)
		}

		mh := rpc.UseMutation(ctx, addTodo, rpc.WithInvalidates("todos"))
		if _, err := mh.RunSync(ctx, "v2"); err != nil {
			t.Fatalf("addTodo error: %v", err)
		}

		waitFor(t, "dependent queries refreshed after tag invalidation", func() bool {
			return qhList.Value(rx.Untracked()) == "list-v2" && qhCount.Value(rx.Untracked()) == 2
		})
		if got := profileCalls.Load(); got != 1 {
			t.Fatalf("unrelated profile query calls got %d, want 1", got)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("server_revalidate_header_refreshes_client_cache", func(t *testing.T) {
		var mu sync.Mutex
		version := "r1"
		var readCalls atomic.Int32

		reg := rpc.NewRegistry()
		getItems := rpc.Query[string, string](reg, "srv.items.get", rpc.WithTags("items"), rpc.WithStaleTime(time.Minute))
		bumpItems := rpc.Action[string, string](reg, "srv.items.bump")

		rpc.Handle(reg, getItems, func(context.Context, string) (string, error) {
			readCalls.Add(1)
			mu.Lock()
			defer mu.Unlock()
			return version, nil
		})
		rpc.Handle(reg, bumpItems, func(ctx context.Context, next string) (string, error) {
			mu.Lock()
			version = next
			mu.Unlock()
			rpc.Revalidate(ctx, "items")
			return next, nil
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		cache := rpc.NewQueryCache()
		client := rpc.NewClient(rpc.WithClientCache(cache))
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())
		ctx = rpc.ProvideQueryCache(ctx, cache)
		ctx = rpc.WithClient(ctx, client)

		qh := rpc.UseQueryStatic(ctx, getItems, "all")
		waitFor(t, "initial cached query ready", func() bool {
			return qh.Value(rx.Untracked()) == "r1"
		})
		// Cached fresh entry should prevent a redundant fetch on direct Call.
		if v, err := getItems.Call(ctx, "all"); err != nil || v != "r1" {
			t.Fatalf("cached Call got (%q, %v), want (%q, nil)", v, err, "r1")
		}
		if got := readCalls.Load(); got != 1 {
			t.Fatalf("expected cache hit (1 call), got %d", got)
		}

		// Server action calls rpc.Revalidate(ctx, "items") without client WithInvalidates.
		if _, err := bumpItems.Call(ctx, "r2"); err != nil {
			t.Fatalf("bumpItems.Call error: %v", err)
		}
		waitFor(t, "query refreshed via X-FW-Revalidate header", func() bool {
			return qh.Value(rx.Untracked()) == "r2"
		})
		if got := readCalls.Load(); got != 2 {
			t.Fatalf("readCalls after server revalidate got %d, want 2", got)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("key_scoped_invalidation_only_refreshes_matching_key", func(t *testing.T) {
		var callsA, callsB atomic.Int32
		reg := rpc.NewRegistry()
		itemQ := rpc.Query[string, int](reg, "scoped.item.get", rpc.WithStaleTime(time.Minute))
		rpc.Handle(reg, itemQ, func(_ context.Context, key string) (int, error) {
			if key == "a" {
				return int(callsA.Add(1)), nil
			}
			return int(callsB.Add(1)), nil
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())
		ctx = rpc.WithQueryCache(ctx)

		qhA := rpc.UseQueryStatic(ctx, itemQ, "a")
		qhB := rpc.UseQueryStatic(ctx, itemQ, "b")
		waitFor(t, "both keyed queries ready", func() bool {
			return qhA.Value(rx.Untracked()) == 1 && qhB.Value(rx.Untracked()) == 1
		})

		itemQ.Invalidate(ctx, "a")
		waitFor(t, "key a refreshed", func() bool {
			return qhA.Value(rx.Untracked()) == 2
		})
		if got := callsB.Load(); got != 1 {
			t.Fatalf("key b calls got %d, want 1 (should stay cached)", got)
		}
		if v, err := itemQ.Call(ctx, "b"); err != nil || v != 1 {
			t.Fatalf("cached key b Call got (%d, %v), want (1, nil)", v, err)
		}
		if got := callsB.Load(); got != 1 {
			t.Fatalf("key b calls after cached Call got %d, want 1", got)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("disposed_child_owner_stops_receiving_tag_invalidations", func(t *testing.T) {
		var calls atomic.Int32
		reg := rpc.NewRegistry()
		q := rpc.Query[string, int](reg, "dispose.tag.q", rpc.WithTags("ephemeral"))
		rpc.Handle(reg, q, func(context.Context, string) (int, error) {
			return int(calls.Add(1)), nil
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		rootCtx, rootOwner := rx.NewRootContext(context.Background())
		t.Cleanup(rootOwner.Dispose)
		cache := rpc.NewQueryCache()
		rootCtx = rpc.ProvideQueryCache(rootCtx, cache)
		rootCtx = rpc.WithBaseURL(rootCtx, srv.URL)
		rootCtx = rpc.WithHTTPClient(rootCtx, srv.Client())

		childOwner := rootOwner.NewChild()
		childCtx := rx.WithOwner(rootCtx, childOwner)
		qh := rpc.UseQueryStatic(childCtx, q, "k")
		waitFor(t, "child query initial fetch", func() bool {
			return qh.Value(rx.Untracked()) == 1
		})

		childOwner.Dispose()
		cache.InvalidateTag("ephemeral")

		if got := calls.Load(); got != 1 {
			t.Fatalf("disposed child query refetched: calls got %d, want 1", got)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("action_def_bind_over_http", func(t *testing.T) {
		reg := rpc.NewRegistry()
		save := rpc.Action[string, string](reg, "bind.save")
		rpc.Handle(reg, save, func(_ context.Context, in string) (string, error) {
			if in == "bad" {
				return "", rpc.Error(http.StatusUnprocessableEntity, "INVALID", "bad input")
			}
			return "saved:" + in, nil
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())

		act := save.Bind(ctx)
		act.Submit("ok")
		waitFor(t, "bound action success", func() bool {
			v, ok := act.Data(rx.Untracked())
			return ok && v == "saved:ok" && !act.IsPending(rx.Untracked())
		})
		act.Submit("bad")
		waitFor(t, "bound action error", func() bool {
			return act.Err(rx.Untracked()) != nil && !act.IsPending(rx.Untracked())
		})
		var se *rpc.StatusError
		if err := act.Err(rx.Untracked()); !errors.As(err, &se) || se.Status != http.StatusUnprocessableEntity {
			t.Fatalf("bound action error got %v, want *rpc.StatusError 422", err)
		}
		assertNoGoroutineLeaks(t)
	})
}
