//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
)

type syncItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type keyedSyncItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func (k keyedSyncItem) Key() string { return k.ID }

func TestSyncListDeltasAndOwnerCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		list := rx.NewKeyedList([]syncItem{
			{ID: "1", Title: "one"},
		}, func(it syncItem) string { return it.ID })

		deltas := make(chan ListDelta[string, syncItem], 8)
		stop := SyncList(ctx, list, deltas)
		defer stop()

		// Capture row 1's per-row reader to verify in-place updates preserve row identity
		// and do not bump OrderVersion.
		row1Read, _, ok := list.RowRead("1")
		if !ok {
			t.Fatalf("RowRead(\"1\") not found")
		}
		orderBefore := list.OrderVersion(rx.Untracked())

		// Upsert existing key "1" (in-place update, no order change).
		deltas <- ListDelta[string, syncItem]{
			Upsert: []syncItem{{ID: "1", Title: "ONE"}},
			Cursor: "c1",
		}
		synctest.Wait()

		if got := row1Read.Peek(); got.Title != "ONE" {
			t.Fatalf("row 1 title = %q, want ONE", got.Title)
		}
		if gotOrder := list.OrderVersion(rx.Untracked()); gotOrder != orderBefore {
			t.Fatalf("OrderVersion changed on in-place upsert: got %d, want %d", gotOrder, orderBefore)
		}

		// Upsert new key "2" and delete "1" in one delta.
		deltas <- ListDelta[string, syncItem]{
			Delete: []string{"1"},
			Upsert: []syncItem{{ID: "2", Title: "two"}, {ID: "3", Title: "three"}},
			Cursor: "c2",
		}
		synctest.Wait()

		all := list.PeekAll()
		if len(all) != 2 || all[0] != (syncItem{ID: "2", Title: "two"}) || all[1] != (syncItem{ID: "3", Title: "three"}) {
			t.Fatalf("after delete+upsert: %+v", all)
		}

		// Reset replaces full list.
		deltas <- ListDelta[string, syncItem]{
			Reset:  []syncItem{{ID: "9", Title: "nine"}},
			Cursor: "c3",
		}
		synctest.Wait()

		all = list.PeekAll()
		if len(all) != 1 || all[0].ID != "9" {
			t.Fatalf("after reset: %+v, want [9]", all)
		}

		// Non-nil empty Reset clears the list.
		deltas <- ListDelta[string, syncItem]{
			Reset: []syncItem{},
		}
		synctest.Wait()
		if list.PeekLen() != 0 {
			t.Fatalf("after empty reset len = %d, want 0", list.PeekLen())
		}

		// Disposing owner cleanly stops the SyncList goroutine.
		owner.Dispose()
		synctest.Wait()
	})
}

func TestApplyListDeltaWithKeyInterface(t *testing.T) {
	list := rx.NewKeyedList([]keyedSyncItem{
		{ID: "a", Title: "alpha"},
	}, func(it keyedSyncItem) string { return it.ID })

	ApplyListDelta(list, ListDelta[string, keyedSyncItem]{
		Upsert: []keyedSyncItem{
			{ID: "a", Title: "ALPHA"},
			{ID: "b", Title: "beta"},
		},
	})

	all := list.PeekAll()
	if len(all) != 2 || all[0].Title != "ALPHA" || all[1].Title != "beta" {
		t.Fatalf("unexpected keyed list contents: %+v", all)
	}
}

func TestSyncStreamListEndToEndSSE(t *testing.T) {
	reg := NewRegistry()
	stream := Stream[string, ListDelta[string, syncItem]](reg, "todos.deltas")

	sendCh := make(chan ListDelta[string, syncItem], 8)
	HandleStream(reg, stream, func(ctx context.Context, topic string, w *StreamWriter[ListDelta[string, syncItem]]) error {
		if topic != "board-1" {
			return Error(400, "bad_topic", "unexpected topic")
		}
		for {
			select {
			case <-ctx.Done():
				return nil
			case d, ok := <-sendCh:
				if !ok {
					return nil
				}
				if err := w.Send(d); err != nil {
					return err
				}
			}
		}
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	ctx, owner := rx.NewRootContext(WithBaseURL(context.Background(), srv.URL))
	defer owner.Dispose()

	list := rx.NewKeyedList[string, syncItem](nil, func(it syncItem) string { return it.ID })
	cursorSig := rx.New("")

	var (
		mu      sync.Mutex
		cursors []string
	)
	cursorDone := make(chan string, 8)
	errCh := make(chan error, 1)

	stop := SyncStreamList(ctx, list, stream, "board-1",
		WithCursorSignal(cursorSig),
		WithOnCursor(func(c string) {
			mu.Lock()
			cursors = append(cursors, c)
			mu.Unlock()
			cursorDone <- c
		}),
		WithOnError(func(err error) {
			select {
			case errCh <- err:
			default:
			}
		}),
	)
	defer stop()

	waitCursor := func(want string) {
		t.Helper()
		select {
		case got := <-cursorDone:
			if got != want {
				t.Fatalf("cursor = %q, want %q", got, want)
			}
		case err := <-errCh:
			t.Fatalf("unexpected stream error: %v", err)
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for cursor %q", want)
		}
	}

	// 1. Reset initial items over SSE.
	sendCh <- ListDelta[string, syncItem]{
		Reset: []syncItem{
			{ID: "1", Title: "first"},
			{ID: "2", Title: "second"},
		},
		Cursor: "cur-1",
	}
	waitCursor("cur-1")
	if got := list.PeekAll(); len(got) != 2 || got[0].Title != "first" || got[1].Title != "second" {
		t.Fatalf("after cur-1: %+v", got)
	}

	// 2. Upsert existing "1" + insert "3" + delete "2".
	sendCh <- ListDelta[string, syncItem]{
		Delete: []string{"2"},
		Upsert: []syncItem{
			{ID: "1", Title: "first-edited"},
			{ID: "3", Title: "third"},
		},
		Cursor: "cur-2",
	}
	waitCursor("cur-2")
	if got := list.PeekAll(); len(got) != 2 || got[0].Title != "first-edited" || got[1].ID != "3" {
		t.Fatalf("after cur-2: %+v", got)
	}

	// 3. Empty Reset over JSON SSE clears the list.
	sendCh <- ListDelta[string, syncItem]{
		Reset:  []syncItem{},
		Cursor: "cur-3",
	}
	waitCursor("cur-3")
	if list.PeekLen() != 0 {
		t.Fatalf("after cur-3 empty reset len = %d, want 0", list.PeekLen())
	}
	if cursorSig.Peek() != "cur-3" {
		t.Fatalf("cursorSig = %q, want cur-3", cursorSig.Peek())
	}

	close(sendCh)
	stop()
}

func TestCrossTabQueryCacheInvalidationNoEchoLoop(t *testing.T) {
	hub := realtime.NewBroadcastHub()
	opener := func(ctx context.Context, name string) (*realtime.BroadcastBus, error) {
		return realtime.OpenChannelWithHub(ctx, hub, name)
	}

	reg := NewRegistry()
	getItem := Query[string, testItem](reg, "items.get", WithStaleTime(time.Minute))

	var serverCalls atomic.Int32
	transport := func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
		n := serverCalls.Add(1)
		id := in.(string)
		*(outPtr.(*testItem)) = testItem{ID: id, Name: id + "-v" + string(rune('0'+n))}
		return nil
	}

	// Setup 3 isolated tabs (A, B, C) sharing the same BroadcastHub.
	makeTab := func() (context.Context, *rx.Owner, *QueryCache) {
		ctx, owner := rx.NewRootContext(realtime.WithBusOpener(context.Background(), opener))
		ctx = WithTransport(ctx, transport)
		ctx = WithQueryCache(ctx)
		cache, _ := QueryCacheFromContext(ctx)
		return ctx, owner, cache
	}

	ctxA, ownerA, cacheA := makeTab()
	ctxB, ownerB, cacheB := makeTab()
	ctxC, ownerC, cacheC := makeTab()
	defer ownerA.Dispose()
	defer ownerB.Dispose()
	defer ownerC.Dispose()

	stopA := EnableCrossTabInvalidation(ctxA, cacheA, "rpc-cache-sync")
	stopB := EnableCrossTabInvalidation(ctxB, cacheB, "rpc-cache-sync")
	stopC := EnableCrossTabInvalidation(ctxC, cacheC, "rpc-cache-sync")
	defer stopA()
	defer stopB()
	defer stopC()

	// Spy invalidation listeners on all 3 tabs to verify exact delivery counts (no echo loops!).
	var invA, invB, invC atomic.Int32
	unsubA := cacheA.subscribeInvalidation("items.get", func(string) { invA.Add(1) })
	unsubB := cacheB.subscribeInvalidation("items.get", func(string) { invB.Add(1) })
	unsubC := cacheC.subscribeInvalidation("items.get", func(string) { invC.Add(1) })
	defer unsubA()
	defer unsubB()
	defer unsubC()

	// Prime caches on Tab A, Tab B, and Tab C for "k1" and "k2".
	vA1, err := getItem.Call(ctxA, "k1")
	if err != nil {
		t.Fatalf("Tab A Call k1 err = %v", err)
	}
	vB1, err := getItem.Call(ctxB, "k1")
	if err != nil {
		t.Fatalf("Tab B Call k1 err = %v", err)
	}
	vB2, err := getItem.Call(ctxB, "k2")
	if err != nil {
		t.Fatalf("Tab B Call k2 err = %v", err)
	}
	if _, err := getItem.Call(ctxC, "k1"); err != nil {
		t.Fatalf("Tab C Call k1 err = %v", err)
	}
	callsAfterPrime := serverCalls.Load()

	// Verify cached hits do not hit transport.
	if got, _ := getItem.Call(ctxB, "k1"); got != vB1 {
		t.Fatalf("Tab B cached k1 = %+v, want %+v", got, vB1)
	}
	if serverCalls.Load() != callsAfterPrime {
		t.Fatalf("expected cache hit on Tab B, serverCalls went %d -> %d", callsAfterPrime, serverCalls.Load())
	}

	// Invalidate ONLY "k1" from Tab A via typed helper -> must invalidate A, B, C ONCE each (0 echoes!),
	// while keeping "k2" cached on Tab B!
	if err := InvalidateQueryAcrossTabs(ctxA, getItem, "k1"); err != nil {
		t.Fatalf("InvalidateQueryAcrossTabs err = %v", err)
	}
	if invA.Load() != 1 || invB.Load() != 1 || invC.Load() != 1 {
		t.Fatalf("invalidation counts A=%d B=%d C=%d, want 1, 1, 1 (no echo loops)",
			invA.Load(), invB.Load(), invC.Load())
	}

	// Tab B's "k2" must still be a cache hit.
	if got, _ := getItem.Call(ctxB, "k2"); got != vB2 {
		t.Fatalf("Tab B k2 = %+v, want cached %+v", got, vB2)
	}
	if serverCalls.Load() != callsAfterPrime {
		t.Fatalf("Tab B k2 should remain cached; serverCalls=%d want %d", serverCalls.Load(), callsAfterPrime)
	}

	// Tab B's "k1" must be evicted and re-fetched from server!
	vB1Fresh, err := getItem.Call(ctxB, "k1")
	if err != nil {
		t.Fatalf("Tab B refetch k1 err = %v", err)
	}
	if vB1Fresh == vB1 || vB1Fresh == vA1 {
		t.Fatalf("Tab B k1 was not refreshed: got %+v, old %+v", vB1Fresh, vB1)
	}

	// Test explicit InvalidateAcrossTabs(ctx, cache, bus, keys...) with injected BroadcastBus.
	busD, err := realtime.OpenChannelWithHub(context.Background(), hub, "rpc-cache-sync")
	if err != nil {
		t.Fatalf("open busD err = %v", err)
	}
	defer func() { _ = busD.Close() }()

	if err := InvalidateAcrossTabs(ctxA, nil, busD, "items.get"); err != nil {
		t.Fatalf("InvalidateAcrossTabs err = %v", err)
	}
	// A, B, C each receive 1 more invalidation (total 2 each).
	if invA.Load() != 2 || invB.Load() != 2 || invC.Load() != 2 {
		t.Fatalf("after InvalidateAcrossTabs counts A=%d B=%d C=%d, want 2, 2, 2",
			invA.Load(), invB.Load(), invC.Load())
	}

	// Disposing Owner C detaches C's bridge so further broadcasts do not hit C.
	ownerC.Dispose()
	if err := cacheA.BroadcastInvalidate("items.get"); err != nil {
		t.Fatalf("cacheA.BroadcastInvalidate err = %v", err)
	}
	if invA.Load() != 3 || invB.Load() != 3 || invC.Load() != 2 {
		t.Fatalf("after ownerC.Dispose counts A=%d B=%d C=%d, want 3, 3, 2",
			invA.Load(), invB.Load(), invC.Load())
	}

	// Verify stopping all bridges cleans up the bridge registry cleanly.
	stopA()
	stopB()
	if len(snapshotBridges(cacheA)) != 0 || len(snapshotBridges(cacheB)) != 0 || len(snapshotBridges(cacheC)) != 0 {
		t.Fatalf("expected 0 active cross-tab bridges after cleanup")
	}
}
