//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
)

// ============================================================================
// NET-8: Optimistic Updates with Automatic Rollback
// ============================================================================

func TestOptimisticActionCommitAndRollback(t *testing.T) {
	t.Run("apply synchronous and commit on success", func(t *testing.T) {
		reg := NewRegistry()
		save := Action[string, string](reg, "opt.save")

		var stateMu sync.Mutex
		state := "initial"
		var rollbackCalls atomic.Int32
		var successOut string

		started := make(chan struct{})
		release := make(chan struct{})

		ctx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			// Optimistic state MUST already be visible before the RPC finishes.
			stateMu.Lock()
			got := state
			stateMu.Unlock()
			if got != "optimistic:"+in.(string) {
				t.Errorf("expected optimistic state during RPC, got %q", got)
			}
			close(started)
			<-release
			*(outPtr.(*string)) = "server:" + in.(string)
			return nil
		})

		opt := save.Optimistic(OptimisticConfig[string, string]{
			Apply: func(in string) func() {
				stateMu.Lock()
				prev := state
				state = "optimistic:" + in
				stateMu.Unlock()
				return func() {
					rollbackCalls.Add(1)
					stateMu.Lock()
					state = prev
					stateMu.Unlock()
				}
			},
			OnSuccess: func(_ string, out string) {
				successOut = out
				stateMu.Lock()
				state = out
				stateMu.Unlock()
			},
			OnError: func(_ string, err error) {
				t.Errorf("unexpected OnError: %v", err)
			},
		})

		done := make(chan string, 1)
		go func() {
			out, err := opt.Call(ctx, "hello")
			if err != nil {
				t.Errorf("Call failed: %v", err)
			}
			done <- out
		}()

		<-started
		if opt.InFlight() != 1 {
			t.Fatalf("InFlight = %d, want 1", opt.InFlight())
		}
		close(release)
		gotOut := <-done

		if gotOut != "server:hello" || successOut != "server:hello" {
			t.Fatalf("gotOut=%q successOut=%q", gotOut, successOut)
		}
		if rollbackCalls.Load() != 0 {
			t.Fatalf("rollback called %d times on success, want 0", rollbackCalls.Load())
		}
		if state != "server:hello" {
			t.Fatalf("final state = %q, want server:hello", state)
		}
		if opt.InFlight() != 0 {
			t.Fatalf("InFlight after finish = %d, want 0", opt.InFlight())
		}
	})

	t.Run("automatic idempotent rollback on error", func(t *testing.T) {
		reg := NewRegistry()
		del := Action[string, bool](reg, "opt.delete")

		boom := errors.New("server rejected")
		state := "present"
		var rollbackCount atomic.Int32
		var errSeen error

		ctx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, _ any) error {
			return boom
		})

		opt := UseOptimistic(del, OptimisticConfig[string, bool]{
			Apply: func(_ string) func() {
				prev := state
				state = "deleted"
				return func() {
					rollbackCount.Add(1)
					state = prev
				}
			},
			OnError: func(_ string, err error) {
				errSeen = err
			},
		})

		_, err := opt.Call(ctx, "item-1")
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
		if state != "present" {
			t.Fatalf("state = %q after rollback, want present", state)
		}
		if rollbackCount.Load() != 1 {
			t.Fatalf("rollbackCount = %d, want 1", rollbackCount.Load())
		}
		if !errors.Is(errSeen, boom) {
			t.Fatalf("OnError got %v, want %v", errSeen, boom)
		}
	})

	t.Run("automatic rollback on panic", func(t *testing.T) {
		state := 10
		var rollbackCount atomic.Int32
		var onErrCalled atomic.Bool

		opt := NewOptimisticAction(OptimisticConfig[int, int]{
			Apply: func(delta int) func() {
				prev := state
				state += delta
				return func() {
					rollbackCount.Add(1)
					state = prev
				}
			},
			OnError: func(_ int, err error) {
				if err != nil {
					onErrCalled.Store(true)
				}
			},
		}, func(_ context.Context, _ int) (int, error) {
			panic("transport exploded")
		})

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_, _ = opt.Call(context.Background(), 5)
		}()

		if recovered != "transport exploded" {
			t.Fatalf("recovered = %v, want 'transport exploded'", recovered)
		}
		if state != 10 {
			t.Fatalf("state = %d after panic rollback, want 10", state)
		}
		if rollbackCount.Load() != 1 {
			t.Fatalf("rollbackCount = %d, want 1", rollbackCount.Load())
		}
		if !onErrCalled.Load() {
			t.Fatalf("expected OnError to be called on panic")
		}
	})

	t.Run("automatic rollback on context cancellation", func(t *testing.T) {
		state := "orig"
		var rollbackCount atomic.Int32

		ctx, cancel := context.WithCancel(context.Background())
		opt := NewOptimisticAction(OptimisticConfig[string, string]{
			Apply: func(v string) func() {
				prev := state
				state = v
				return func() {
					rollbackCount.Add(1)
					state = prev
				}
			},
		}, func(c context.Context, _ string) (string, error) {
			cancel()
			// Even if the underlying function ignores ctx and returns nil, ctx.Err() triggers rollback!
			return "ignored", nil
		})

		_, err := opt.Call(ctx, "draft")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if state != "orig" {
			t.Fatalf("state = %q, want orig", state)
		}
		if rollbackCount.Load() != 1 {
			t.Fatalf("rollbackCount = %d, want 1", rollbackCount.Load())
		}
	})

	t.Run("overlapping concurrent optimistic mutations isolate rollbacks", func(t *testing.T) {
		var mu sync.Mutex
		items := map[string]bool{}

		gateA := make(chan struct{})
		gateB := make(chan struct{})
		inFlightA := make(chan struct{})
		inFlightB := make(chan struct{})

		opt := NewOptimisticAction(OptimisticConfig[string, string]{
			Apply: func(key string) func() {
				mu.Lock()
				items[key] = true
				mu.Unlock()
				return func() {
					mu.Lock()
					delete(items, key)
					mu.Unlock()
				}
			},
		}, func(_ context.Context, key string) (string, error) {
			if key == "A" {
				close(inFlightA)
				<-gateA
				return "", errors.New("A failed")
			}
			close(inFlightB)
			<-gateB
			return "ok-B", nil
		})

		var wg sync.WaitGroup
		wg.Add(2)
		var errA, errB error
		go func() {
			defer wg.Done()
			_, errA = opt.Call(context.Background(), "A")
		}()
		go func() {
			defer wg.Done()
			_, errB = opt.Call(context.Background(), "B")
		}()

		<-inFlightA
		<-inFlightB

		mu.Lock()
		bothApplied := items["A"] && items["B"]
		mu.Unlock()
		if !bothApplied {
			t.Fatalf("expected both A and B applied optimistically, got %v", items)
		}

		// Commit B first, then fail A.
		close(gateB)
		close(gateA)
		wg.Wait()

		if errA == nil || errB != nil {
			t.Fatalf("errA=%v errB=%v", errA, errB)
		}
		mu.Lock()
		hasA, hasB := items["A"], items["B"]
		mu.Unlock()
		if hasA || !hasB {
			t.Fatalf("expected only A rolled back and B committed, got items=%v", items)
		}
	})
}

// ============================================================================
// NET-9: Tagged Query Cache Invalidation & Paged/Infinite Queries
// ============================================================================

func TestTaggedQueryCacheInvalidation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		getUser := Query[string, string](reg, "users.get", WithStaleTime(time.Minute), WithTags("users", "profile"))
		listUsers := Query[string, string](reg, "users.list", WithStaleTime(time.Minute), WithTags("users"))
		listPosts := Query[string, string](reg, "posts.list", WithStaleTime(time.Minute), WithTags("posts"))

		if got := getUser.Tags(); len(got) != 2 || got[0] != "users" || got[1] != "profile" {
			t.Fatalf("getUser.Tags() = %v", got)
		}

		var calls sync.Map
		bump := func(name string) int64 {
			v, _ := calls.LoadOrStore(name, &atomic.Int64{})
			return v.(*atomic.Int64).Add(1)
		}

		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		ctx = WithQueryCache(ctx)
		ctx = WithTransport(ctx, func(_ context.Context, procName string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			n := bump(procName)
			*(outPtr.(*string)) = procName + ":" + in.(string) + "#" + string(rune('0'+n))
			return nil
		})

		// Prime cache for all three queries.
		v1, err := getUser.Call(ctx, "1")
		if err != nil || v1 != "users.get:1#1" {
			t.Fatalf("getUser initial = (%q, %v)", v1, err)
		}
		v2, err := listUsers.Call(ctx, "all")
		if err != nil || v2 != "users.list:all#1" {
			t.Fatalf("listUsers initial = (%q, %v)", v2, err)
		}
		v3, err := listPosts.Call(ctx, "all")
		if err != nil || v3 != "posts.list:all#1" {
			t.Fatalf("listPosts initial = (%q, %v)", v3, err)
		}

		// Confirm cache hits before invalidation.
		if v, _ := getUser.Call(ctx, "1"); v != "users.get:1#1" {
			t.Fatalf("expected cached getUser, got %q", v)
		}

		// Mount a reactive Resource for getUser and verify deduplicated refetch when both its tags are invalidated.
		inSig := rx.New("1")
		res := getUser.Resource(ctx, inSig.Get)
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if _, ok := res.PeekData(); ok {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}

		beforeCalls := callsCount(&calls, "users.get")

		// Package-level InvalidateTags with BOTH tags of getUser should refetch getUser only once,
		// evict listUsers, and leave listPosts untouched.
		InvalidateTags(ctx, "users", "profile")

		deadline = time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if callsCount(&calls, "users.get") > beforeCalls {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		// Give a brief moment to ensure no duplicate refetch fires.
		time.Sleep(20 * time.Millisecond)
		if got := callsCount(&calls, "users.get") - beforeCalls; got != 1 {
			t.Fatalf("expected exactly 1 deduplicated Resource refetch for getUser, got %d", got)
		}

		// listUsers was invalidated -> must hit transport again (#2).
		if v, err := listUsers.Call(ctx, "all"); err != nil || v != "users.list:all#2" {
			t.Fatalf("listUsers after tag invalidation = (%q, %v), want #2", v, err)
		}
		// listPosts has tag "posts" -> must STILL be cached (#1).
		if v, err := listPosts.Call(ctx, "all"); err != nil || v != "posts.list:all#1" {
			t.Fatalf("listPosts should stay cached, got (%q, %v)", v, err)
		}
	})
}

func callsCount(m *sync.Map, name string) int64 {
	v, ok := m.Load(name)
	if !ok {
		return 0
	}
	return v.(*atomic.Int64).Load()
}

func TestTaggedInvalidationCrossTab(t *testing.T) {
	reg := NewRegistry()
	qUsers := Query[string, string](reg, "ct.users", WithStaleTime(time.Minute), WithTags("users"))
	qOther := Query[string, string](reg, "ct.other", WithStaleTime(time.Minute), WithTags("other"))

	var seq atomic.Int64
	transport := func(_ context.Context, procName string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
		*(outPtr.(*string)) = procName + "#" + string(rune('0'+seq.Add(1)))
		return nil
	}

	hub := realtime.NewBroadcastHub()
	opener := func(ctx context.Context, name string) (*realtime.BroadcastBus, error) {
		return realtime.OpenChannelWithHub(ctx, hub, name)
	}

	ctxA, ownerA := rx.NewRootContext(realtime.WithBusOpener(context.Background(), opener))
	defer ownerA.Dispose()
	ctxA = WithTransport(WithQueryCache(ctxA), transport)
	cacheA, _ := QueryCacheFromContext(ctxA)

	ctxB, ownerB := rx.NewRootContext(realtime.WithBusOpener(context.Background(), opener))
	defer ownerB.Dispose()
	ctxB = WithTransport(WithQueryCache(ctxB), transport)
	cacheB, _ := QueryCacheFromContext(ctxB)

	stopA := EnableCrossTabInvalidation(ctxA, cacheA, "rpc-tags")
	defer stopA()
	stopB := EnableCrossTabInvalidation(ctxB, cacheB, "rpc-tags")
	defer stopB()

	// Prime Tab B with both queries (Tab A has NOT even executed qUsers yet!).
	uB1, err := qUsers.Call(ctxB, "1")
	if err != nil {
		t.Fatal(err)
	}
	oB1, err := qOther.Call(ctxB, "1")
	if err != nil {
		t.Fatal(err)
	}

	// Tab A invalidates tag "users" -> Tab B must evict qUsers while keeping qOther cached.
	InvalidateTag(ctxA, "users")

	uB2, err := qUsers.Call(ctxB, "1")
	if err != nil {
		t.Fatal(err)
	}
	if uB2 == uB1 {
		t.Fatalf("expected Tab B qUsers to be invalidated via cross-tab tag broadcast, still got %q", uB2)
	}
	oB2, err := qOther.Call(ctxB, "1")
	if err != nil {
		t.Fatal(err)
	}
	if oB2 != oB1 {
		t.Fatalf("expected Tab B qOther to stay cached (%q), got %q", oB1, oB2)
	}
}

type feedPage struct {
	Items      []string `json:"items"`
	NextCursor string   `json:"next_cursor,omitempty"`
}

func TestPagedQueryPaginationDedupAndStaleRejection(t *testing.T) {
	t.Run("paginates through cursor pages until exhausted", func(t *testing.T) {
		reg := NewRegistry()
		feed := Query[string, feedPage](reg, "feed.list")

		var calls atomic.Int32
		ctx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			calls.Add(1)
			cursor := in.(string)
			dst := outPtr.(*feedPage)
			switch cursor {
			case "":
				*dst = feedPage{Items: []string{"a", "b"}, NextCursor: "c2"}
			case "c2":
				*dst = feedPage{Items: []string{"c", "d"}, NextCursor: "c3"}
			case "c3":
				*dst = feedPage{Items: []string{"e"}, NextCursor: ""}
			default:
				return errors.New("unexpected cursor: " + cursor)
			}
			return nil
		})

		rctx, owner := rx.NewRootContext(ctx)
		defer owner.Dispose()

		pq := UsePagedQuery(rctx, feed, "", func(last feedPage) (string, bool) {
			return last.NextCursor, last.NextCursor != ""
		})

		if !pq.HasMore(rx.Untracked()) || len(pq.Pages(rx.Untracked())) != 0 {
			t.Fatalf("unexpected initial state")
		}

		if err := pq.FetchNext(rctx); err != nil {
			t.Fatalf("page 1 error: %v", err)
		}
		if got := pq.Pages(rx.Untracked()); len(got) != 1 || got[0].Items[0] != "a" || !pq.HasMore(rx.Untracked()) {
			t.Fatalf("after page 1: pages=%v hasMore=%v", got, pq.HasMore(rx.Untracked()))
		}

		if err := pq.FetchNext(rctx); err != nil {
			t.Fatalf("page 2 error: %v", err)
		}
		if err := pq.FetchNext(rctx); err != nil {
			t.Fatalf("page 3 error: %v", err)
		}
		if pq.HasMore(rx.Untracked()) {
			t.Fatalf("expected HasMore == false after final page")
		}
		if got := pq.Pages(rx.Untracked()); len(got) != 3 {
			t.Fatalf("expected 3 pages, got %d", len(got))
		}

		// Calling FetchNext again after HasMore==false is a no-op.
		if err := pq.FetchNext(rctx); err != nil {
			t.Fatalf("extra FetchNext error: %v", err)
		}
		if calls.Load() != 3 {
			t.Fatalf("expected 3 total RPC calls, got %d", calls.Load())
		}
	})

	t.Run("prevents duplicate concurrent FetchNext calls", func(t *testing.T) {
		var calls atomic.Int32
		started := make(chan struct{})
		release := make(chan struct{})

		pq := NewPagedQueryFunc("", func(_ context.Context, cursor string) (feedPage, error) {
			calls.Add(1)
			if cursor == "c2" {
				close(started)
				<-release
				return feedPage{Items: []string{"p2"}, NextCursor: ""}, nil
			}
			return feedPage{Items: []string{"p1"}, NextCursor: "c2"}, nil
		}, func(last feedPage) (string, bool) {
			return last.NextCursor, last.NextCursor != ""
		})

		if err := pq.FetchNext(context.Background()); err != nil {
			t.Fatal(err)
		}

		done := make(chan error, 1)
		go func() {
			done <- pq.FetchNext(context.Background())
		}()

		<-started
		if !pq.IsLoadingMore(rx.Untracked()) || pq.IsLoading(rx.Untracked()) {
			t.Fatalf("expected LoadingMore=true, Loading=false; got LoadingMore=%v Loading=%v",
				pq.IsLoadingMore(rx.Untracked()), pq.IsLoading(rx.Untracked()))
		}

		// Duplicate concurrent FetchNext while page 2 is in flight must NOT trigger another RPC.
		if err := pq.FetchNext(context.Background()); err != nil {
			t.Fatalf("duplicate FetchNext returned error: %v", err)
		}

		close(release)
		if err := <-done; err != nil {
			t.Fatalf("first FetchNext failed: %v", err)
		}
		if calls.Load() != 2 {
			t.Fatalf("expected 2 RPC calls (no duplicate), got %d", calls.Load())
		}
		if len(pq.Pages(rx.Untracked())) != 2 {
			t.Fatalf("expected 2 pages, got %d", len(pq.Pages(rx.Untracked())))
		}
	})

	t.Run("drops stale response when Reset runs in flight", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})

		pq := NewPagedQueryFunc("", func(_ context.Context, _ string) (feedPage, error) {
			close(started)
			<-release
			// Intentionally ignore context cancellation to prove generation guard drops stale data!
			return feedPage{Items: []string{"stale"}, NextCursor: "next"}, nil
		}, func(last feedPage) (string, bool) {
			return last.NextCursor, last.NextCursor != ""
		})

		done := make(chan error, 1)
		go func() {
			done <- pq.FetchNext(context.Background())
		}()

		<-started
		pq.Reset()
		close(release)
		<-done

		if pages := pq.Pages(rx.Untracked()); len(pages) != 0 {
			t.Fatalf("stale response leaked after Reset: pages=%v", pages)
		}
		if pq.Err(rx.Untracked()) != nil || pq.IsLoading(rx.Untracked()) || !pq.HasMore(rx.Untracked()) {
			t.Fatalf("unexpected state after Reset")
		}
	})

	t.Run("drops stale FetchNext when Refresh runs in flight", func(t *testing.T) {
		var version atomic.Int32
		version.Store(1)
		p2Started := make(chan struct{})
		p2Release := make(chan struct{})

		pq := NewPagedQueryFunc("", func(_ context.Context, cursor string) (feedPage, error) {
			if cursor == "c2" {
				close(p2Started)
				<-p2Release
				return feedPage{Items: []string{"stale-p2"}, NextCursor: "c3"}, nil
			}
			v := version.Load()
			return feedPage{Items: []string{"p1-v" + string(rune('0'+v))}, NextCursor: "c2"}, nil
		}, func(last feedPage) (string, bool) {
			return last.NextCursor, last.NextCursor != ""
		})

		if err := pq.FetchNext(context.Background()); err != nil {
			t.Fatal(err)
		}

		staleDone := make(chan error, 1)
		go func() {
			staleDone <- pq.FetchNext(context.Background())
		}()
		<-p2Started

		// Refresh to version 2 while page 2 is still in flight.
		version.Store(2)
		if err := pq.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh failed: %v", err)
		}

		// Now let stale page 2 complete — it MUST be dropped!
		close(p2Release)
		<-staleDone

		pages := pq.Pages(rx.Untracked())
		if len(pages) != 1 || pages[0].Items[0] != "p1-v2" {
			t.Fatalf("expected only refreshed page p1-v2, got %v", pages)
		}
	})

	t.Run("recovers cleanly from transient page error and cancels on owner dispose", func(t *testing.T) {
		boom := errors.New("page 2 failed")
		var failOnce atomic.Bool
		failOnce.Store(true)

		pq := NewPagedQueryFunc("", func(_ context.Context, cursor string) (feedPage, error) {
			if cursor == "c2" && failOnce.Swap(false) {
				return feedPage{}, boom
			}
			if cursor == "c2" {
				return feedPage{Items: []string{"p2"}, NextCursor: ""}, nil
			}
			return feedPage{Items: []string{"p1"}, NextCursor: "c2"}, nil
		}, func(last feedPage) (string, bool) {
			return last.NextCursor, last.NextCursor != ""
		})

		if err := pq.FetchNext(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := pq.FetchNext(context.Background()); !errors.Is(err, boom) {
			t.Fatalf("expected boom on page 2, got %v", err)
		}
		if !errors.Is(pq.Err(rx.Untracked()), boom) {
			t.Fatalf("Error() getter = %v, want %v", pq.Err(rx.Untracked()), boom)
		}
		if len(pq.Pages(rx.Untracked())) != 1 {
			t.Fatalf("expected page 1 preserved after error")
		}
		// Retry page 2 succeeds and clears error.
		if err := pq.FetchNext(context.Background()); err != nil {
			t.Fatalf("retry FetchNext failed: %v", err)
		}
		if pq.Err(rx.Untracked()) != nil || len(pq.Pages(rx.Untracked())) != 2 || pq.HasMore(rx.Untracked()) {
			t.Fatalf("unexpected state after retry: err=%v pages=%d hasMore=%v",
				pq.Err(rx.Untracked()), len(pq.Pages(rx.Untracked())), pq.HasMore(rx.Untracked()))
		}
	})
}

// ============================================================================
// NET-13: Bounded SSE Stream Buffers (Slow/Stalled Reader Protection)
// ============================================================================

type stalledResponseWriter struct {
	mu            sync.Mutex
	header        http.Header
	status        int
	writeDeadline time.Time
	blockAfter    int
	writes        int
	unblockCh     chan struct{}
}

func newStalledResponseWriter(blockAfter int) *stalledResponseWriter {
	return &stalledResponseWriter{
		header:     make(http.Header),
		blockAfter: blockAfter,
		unblockCh:  make(chan struct{}),
	}
}

func (s *stalledResponseWriter) Header() http.Header { return s.header }

func (s *stalledResponseWriter) WriteHeader(code int) {
	s.mu.Lock()
	s.status = code
	s.mu.Unlock()
}

func (s *stalledResponseWriter) Flush() {}

func (s *stalledResponseWriter) SetWriteDeadline(d time.Time) error {
	s.mu.Lock()
	s.writeDeadline = d
	s.mu.Unlock()
	return nil
}

func (s *stalledResponseWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.writes++
	n := s.writes
	dl := s.writeDeadline
	s.mu.Unlock()

	if n <= s.blockAfter {
		return len(p), nil
	}

	if dl.IsZero() {
		<-s.unblockCh
		return 0, context.DeadlineExceeded
	}
	wait := time.Until(dl)
	if wait <= 0 {
		return 0, context.DeadlineExceeded
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return 0, context.DeadlineExceeded
	case <-s.unblockCh:
		return 0, context.Canceled
	}
}

func TestBoundedSSEStreamSlowReaderTermination(t *testing.T) {
	t.Run("bounded buffer overflow and write deadline terminate stalled writer cleanly", func(t *testing.T) {
		reg := NewRegistry()
		st := Stream[string, string](reg, "sse.bounded")

		var sentCount atomic.Int32
		var sendErr atomic.Value
		handlerDone := make(chan struct{})

		HandleStream(reg, st, func(ctx context.Context, _ string, w *StreamWriter[string]) error {
			defer close(handlerDone)
			for i := 0; i < 500; i++ {
				if err := w.Send("payload-" + strings.Repeat("x", 64)); err != nil {
					sendErr.Store(err)
					return err
				}
				sentCount.Add(1)
			}
			return nil
		})

		handler := reg.HTTPHandler(
			WithStreamMaxBuffer(4),
			WithStreamWriteTimeout(60*time.Millisecond),
			WithPingInterval(time.Hour),
		)

		sw := newStalledResponseWriter(0) // stalls on very first frame write
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/sse.bounded", strings.NewReader(`"go"`))
		req.Header.Set("Content-Type", "application/json")

		serveDone := make(chan struct{})
		start := time.Now()
		go func() {
			defer close(serveDone)
			handler.ServeHTTP(sw, req)
		}()

		select {
		case <-serveDone:
		case <-time.After(2 * time.Second):
			close(sw.unblockCh)
			t.Fatalf("serveStream hung on stalled reader (exceeded 2s)")
		}
		elapsed := time.Since(start)

		select {
		case <-handlerDone:
		case <-time.After(time.Second):
			t.Fatalf("stream handler did not exit")
		}

		// Must be bounded: at most 1 in-flight write + maxBuffer (4) queued frames before failure.
		if got := sentCount.Load(); got > 10 {
			t.Fatalf("sentCount = %d, expected bounded sends (<= 10) for maxBuffer=4", got)
		}
		errVal, ok := sendErr.Load().(error)
		if !ok || errVal == nil {
			t.Fatalf("expected non-nil send error on stalled reader, got nil")
		}
		if !errors.Is(errVal, ErrStreamBufferOverflow) && !errors.Is(errVal, ErrStreamWriteTimeout) {
			t.Fatalf("sendErr = %v, want ErrStreamBufferOverflow or ErrStreamWriteTimeout", errVal)
		}
		if elapsed > 1500*time.Millisecond {
			t.Fatalf("stalled stream took too long to terminate: %v", elapsed)
		}
	})

	t.Run("real TCP stalled client terminated by write deadline", func(t *testing.T) {
		reg := NewRegistry()
		st := Stream[string, string](reg, "sse.tcpstalled")

		handlerDone := make(chan error, 1)
		HandleStream(reg, st, func(ctx context.Context, _ string, w *StreamWriter[string]) error {
			chunk := strings.Repeat("A", 32*1024)
			var lastErr error
			for i := 0; i < 4000; i++ {
				if err := w.Send(chunk); err != nil {
					lastErr = err
					break
				}
			}
			handlerDone <- lastErr
			return lastErr
		})

		srv := httptest.NewServer(reg.HTTPHandler(
			WithStreamMaxBuffer(2),
			WithStreamWriteTimeout(80*time.Millisecond),
			WithPingInterval(time.Hour),
		))
		defer srv.Close()

		// Connect raw TCP, send valid POST request, and NEVER read response bytes.
		conn, err := net.DialTimeout("tcp", srv.Listener.Addr().String(), time.Second)
		if err != nil {
			t.Fatalf("dial failed: %v", err)
		}
		defer conn.Close()

		reqRaw := "POST /_fw/rpc/sse.tcpstalled HTTP/1.1\r\n" +
			"Host: " + srv.Listener.Addr().String() + "\r\n" +
			"Content-Type: application/json\r\n" +
			"Content-Length: 4\r\n\r\n" +
			`"go"`
		if _, err := conn.Write([]byte(reqRaw)); err != nil {
			t.Fatalf("write request failed: %v", err)
		}

		select {
		case err := <-handlerDone:
			if err == nil {
				t.Fatalf("expected stream handler to fail on stalled TCP client, got nil")
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("stalled TCP SSE stream did not terminate within 3s")
		}
	})
}

// ============================================================================
// NET-15: Typed Upload Registration on *Registry
// ============================================================================

type uploadReceipt struct {
	Field       string            `json:"field"`
	Filename    string            `json:"filename"`
	ContentType string            `json:"content_type"`
	Size        int64             `json:"size"`
	Content     string            `json:"content"`
	Fields      map[string]string `json:"fields,omitempty"`
}

func TestRegisterUploadTypedRegistryAndMiddleware(t *testing.T) {
	reg := NewRegistry()
	metrics := NewMetricsRegistry()

	var mwCalled atomic.Int32
	var seenKind ProcedureKind
	var seenName string
	WithMiddleware(reg, metrics.Middleware(), func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			mwCalled.Add(1)
			seenKind = call.Kind
			seenName = call.Name
			return next(ctx, call, in)
		}
	})

	uploadAvatar := RegisterUpload(reg, "files.avatar", func(ctx context.Context, file UploadedFile) (uploadReceipt, error) {
		raw, err := io.ReadAll(file.Body)
		if err != nil {
			return uploadReceipt{}, err
		}
		_ = ResponseHeader(ctx, "X-Upload-Handled", "yes")
		return uploadReceipt{
			Field:       file.Field,
			Filename:    file.Filename,
			ContentType: file.ContentType,
			Size:        file.Size,
			Content:     string(raw),
			Fields:      file.Fields,
		}, nil
	},
		WithUploadField("avatar"),
		WithMaxUploadBytes(2048),
		WithAllowedContentTypes("image/*", "text/plain"),
	)

	// Verify procedure name appears in registry metadata.
	names := reg.RPCNames()
	if len(names) != 1 || names[0] != "files.avatar" {
		t.Fatalf("RPCNames() = %v, want [files.avatar]", names)
	}

	srv := httptest.NewServer(reg.HTTPHandler(WithBuildID("v-upload")))
	defer srv.Close()

	ctx := WithBaseURL(context.Background(), srv.URL)

	// 1. Happy path via typed UploadDef.Call with progress callback and fields.
	var progressSeen atomic.Bool
	receipt, err := uploadAvatar.Call(ctx, MultipartFile{
		Filename:    "pic.png",
		ContentType: "image/png",
		Body:        strings.NewReader("png-binary-data"),
	}, map[string]string{"folder": "profiles"}, func(sent, total int64) {
		if total > 0 && sent == total {
			progressSeen.Store(true)
		}
	})
	if err != nil {
		t.Fatalf("uploadAvatar.Call failed: %v", err)
	}
	if receipt.Field != "avatar" || receipt.Filename != "pic.png" || receipt.ContentType != "image/png" ||
		receipt.Content != "png-binary-data" || receipt.Fields["folder"] != "profiles" {
		t.Fatalf("unexpected upload receipt: %+v", receipt)
	}
	if !progressSeen.Load() {
		t.Fatalf("expected progress callback to report completion")
	}
	if mwCalled.Load() != 1 || seenKind != KindUpload || seenName != "files.avatar" {
		t.Fatalf("middleware state: called=%d kind=%v name=%q", mwCalled.Load(), seenKind, seenName)
	}

	// Verify MetricsRegistry recorded the upload procedure.
	snap := metrics.Snapshot()
	if len(snap) != 1 || snap[0].Procedure != "files.avatar" || snap[0].Requests != 1 || snap[0].Errors != 0 {
		t.Fatalf("unexpected metrics snapshot: %+v", snap)
	}

	// 2. Disallowed content type -> 415 Unsupported Media Type.
	_, err = uploadAvatar.Send(ctx, MultipartFile{
		Filename:    "evil.exe",
		ContentType: "application/octet-stream",
		Body:        strings.NewReader("mz"),
	})
	var se *StatusError
	if !errors.As(err, &se) || se.HTTPStatus() != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for disallowed content type, got %v", err)
	}

	// 3. Oversized upload -> 413 Request Entity Too Large.
	_, err = uploadAvatar.Send(ctx, MultipartFile{
		Filename:    "big.txt",
		ContentType: "text/plain",
		Body:        bytes.NewReader(bytes.Repeat([]byte("z"), 4096)),
	})
	if !errors.As(err, &se) || se.HTTPStatus() != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized upload, got %v", err)
	}

	// 4. Cross-site CSRF check inherited from Registry.HTTPHandler -> 403 Forbidden.
	csrfReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/files.avatar", strings.NewReader("--x--"))
	csrfReq.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfReq.Header.Set("Origin", "https://evil.example")
	resp, err := srv.Client().Do(csrfReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF block on cross-site upload, got %d", resp.StatusCode)
	}

	// 5. Split UploadProc + HandleUpload declaration works identically.
	reg2 := NewRegistry()
	docUpload := UploadProc[map[string]string](reg2, "docs.put")
	HandleUpload(reg2, docUpload, func(_ context.Context, file UploadedFile) (map[string]string, error) {
		raw, _ := io.ReadAll(file.Body)
		return map[string]string{"name": file.Filename, "body": string(raw)}, nil
	})
	srv2 := httptest.NewServer(reg2.HTTPHandler())
	defer srv2.Close()

	res2, err := docUpload.Send(WithBaseURL(context.Background(), srv2.URL), MultipartFile{
		Filename:    "note.txt",
		ContentType: "text/plain",
		Body:        strings.NewReader("hello world"),
	})
	if err != nil {
		t.Fatalf("docUpload.Send failed: %v", err)
	}
	if res2["name"] != "note.txt" || res2["body"] != "hello world" {
		t.Fatalf("unexpected res2: %v", res2)
	}

	// Verify SSR GET guard rejects UploadDef.Call.
	ssrCtx := context.WithValue(context.Background(), ssrModeKey{}, true)
	_, err = docUpload.Send(ssrCtx, MultipartFile{Filename: "a.txt", Body: strings.NewReader("x")})
	assertErrCode(t, err, errcode.RPCActionInSSR)

	// Verify non-multipart Content-Type -> 415 and GET -> 405 on upload endpoint.
	badCTReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/files.avatar", strings.NewReader(`{}`))
	badCTReq.Header.Set("Content-Type", "application/json")
	badCTResp, err := srv.Client().Do(badCTReq)
	if err != nil {
		t.Fatal(err)
	}
	badCTResp.Body.Close()
	if badCTResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for application/json on upload proc, got %d", badCTResp.StatusCode)
	}

	getResp, err := srv.Client().Get(srv.URL + "/_fw/rpc/files.avatar")
	if err != nil {
		t.Fatal(err)
	}
	getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET on upload proc, got %d", getResp.StatusCode)
	}

	// Verify ValidateCompleteness catches UploadProc without HandleUpload.
	regMissing := NewRegistry()
	UploadProc[string](regMissing, "missing.upload")
	assertPanicCode(t, errcode.RPCUnregistered, func() {
		regMissing.ValidateCompleteness()
	})
}

func TestUploadContentSniffingAndFilenameSanitization(t *testing.T) {
	t.Run("SanitizeFilename", func(t *testing.T) {
		longName := strings.Repeat("a", 300) + ".png"
		gotLong := SanitizeFilename(longName)
		if len(gotLong) > 255 {
			t.Fatalf("long filename len = %d, want <= 255", len(gotLong))
		}
		if !strings.HasSuffix(gotLong, ".png") {
			t.Fatalf("long filename should preserve .png extension, got %q", gotLong)
		}

		cases := []struct {
			in   string
			want string
		}{
			{"pic.png", "pic.png"},
			{"../../etc/passwd", "passwd"},
			{`..\..\evil.exe`, "evil.exe"},
			{`C:\Users\attacker\..\shell.sh`, "shell.sh"},
			{"report\x00.pdf", "report.pdf"},
			{"bad\r\nheader:value?.txt", "badheader_value_.txt"},
			{".", "upload"},
			{"..", "upload"},
			{"...", "upload"},
			{"../../../", "upload"},
			{"   ", "upload"},
			{"", "upload"},
			{"..hidden.txt", "hidden.txt"},
			{"trailing.txt...", "trailing.txt"},
		}
		for _, tc := range cases {
			if got := SanitizeFilename(tc.in); got != tc.want {
				t.Errorf("SanitizeFilename(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("rejects_spoofed_content_types_and_sanitizes_filenames", func(t *testing.T) {
		type rawUploadReceipt struct {
			Filename    string `json:"filename"`
			ContentType string `json:"content_type"`
			Raw         []byte `json:"raw"`
		}
		reg := NewRegistry()
		uploadImg := RegisterUpload(reg, "files.img", func(_ context.Context, file UploadedFile) (rawUploadReceipt, error) {
			raw, err := io.ReadAll(file.Body)
			if err != nil {
				return rawUploadReceipt{}, err
			}
			return rawUploadReceipt{
				Filename:    file.Filename,
				ContentType: file.ContentType,
				Raw:         raw,
			}, nil
		}, WithAllowedContentTypes("image/png"))

		uploadJSON := RegisterUpload(reg, "files.json", func(_ context.Context, file UploadedFile) (uploadReceipt, error) {
			raw, err := io.ReadAll(file.Body)
			if err != nil {
				return uploadReceipt{}, err
			}
			return uploadReceipt{
				Filename: file.Filename,
				Content:  string(raw),
			}, nil
		}, WithAllowedContentTypes("application/json"))

		srv := httptest.NewServer(reg.HTTPHandler())
		defer srv.Close()
		ctx := WithBaseURL(context.Background(), srv.URL)

		// 1. Valid PNG magic bytes with path-traversal filename -> accepted with sanitized filename and intact body.
		pngHeader := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte("A"), 600)...)
		rec, err := uploadImg.Send(ctx, MultipartFile{
			Filename:    "../../etc/avatar.png",
			ContentType: "image/png",
			Body:        bytes.NewReader(pngHeader),
		})
		if err != nil {
			t.Fatalf("valid PNG upload failed: %v", err)
		}
		if rec.Filename != "avatar.png" {
			t.Fatalf("sanitized filename = %q, want avatar.png", rec.Filename)
		}
		if !bytes.Equal(rec.Raw, pngHeader) {
			t.Fatalf("replayed PNG body mismatch: got %d bytes, want %d", len(rec.Raw), len(pngHeader))
		}

		// 1b. Windows path-traversal filename over HTTP multipart -> sanitized to basename.
		recWin, err := uploadImg.Send(ctx, MultipartFile{
			Filename:    `..\..\subdir\photo.png`,
			ContentType: "image/png",
			Body:        bytes.NewReader(pngHeader),
		})
		if err != nil {
			t.Fatalf("valid PNG upload with windows traversal failed: %v", err)
		}
		if recWin.Filename != "photo.png" {
			t.Fatalf("sanitized windows filename = %q, want photo.png", recWin.Filename)
		}

		// 2. Spoofed HTML payload claiming Content-Type: image/png -> 415 Unsupported Media Type.
		_, err = uploadImg.Send(ctx, MultipartFile{
			Filename:    "xss.png",
			ContentType: "image/png",
			Body:        strings.NewReader("<!DOCTYPE html><html><script>alert(1)</script></html>"),
		})
		var se *StatusError
		if !errors.As(err, &se) || se.HTTPStatus() != http.StatusUnsupportedMediaType {
			t.Fatalf("expected 415 for HTML spoofed as image/png, got %v", err)
		}

		// 3. Spoofed JS/plain-text payload claiming Content-Type: image/png -> 415.
		_, err = uploadImg.Send(ctx, MultipartFile{
			Filename:    "script.png",
			ContentType: "image/png",
			Body:        strings.NewReader("alert('xss')"),
		})
		if !errors.As(err, &se) || se.HTTPStatus() != http.StatusUnsupportedMediaType {
			t.Fatalf("expected 415 for JS spoofed as image/png, got %v", err)
		}

		// 4. Spoofed ELF executable claiming Content-Type: image/png -> 415.
		_, err = uploadImg.Send(ctx, MultipartFile{
			Filename:    `..\evil.exe`,
			ContentType: "image/png",
			Body:        bytes.NewReader([]byte{0x7f, 'E', 'L', 'F', 0x02, 0x01, 0x01, 0x00, 0x00}),
		})
		if !errors.As(err, &se) || se.HTTPStatus() != http.StatusUnsupportedMediaType {
			t.Fatalf("expected 415 for ELF spoofed as image/png, got %v", err)
		}

		// 5. Valid JSON upload (http.DetectContentType returns text/plain; charset=utf-8) -> accepted.
		jRec, err := uploadJSON.Send(ctx, MultipartFile{
			Filename:    `..\..\data.json`,
			ContentType: "application/json; charset=utf-8",
			Body:        strings.NewReader(`{"ok":true}`),
		})
		if err != nil {
			t.Fatalf("valid JSON upload failed: %v", err)
		}
		if jRec.Filename != "data.json" || jRec.Content != `{"ok":true}` {
			t.Fatalf("unexpected JSON upload receipt: %+v", jRec)
		}

		// 6. HTML payload spoofed as application/json -> still rejected with 415!
		_, err = uploadJSON.Send(ctx, MultipartFile{
			Filename:    "xss.json",
			ContentType: "application/json",
			Body:        strings.NewReader("<html><script>alert(1)</script></html>"),
		})
		if !errors.As(err, &se) || se.HTTPStatus() != http.StatusUnsupportedMediaType {
			t.Fatalf("expected 415 for HTML spoofed as application/json, got %v", err)
		}
	})
}
