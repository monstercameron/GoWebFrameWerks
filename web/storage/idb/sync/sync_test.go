//go:build !js || !wasm

package sync_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	gosync "sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
	idbsync "github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"
)

type syncNote struct {
	ID        string
	Title     string
	Body      string
	Tags      string // comma-separated for 3-way merge testing
	UpdatedAt int64
}

type syncNoteCodec struct{}

func (syncNoteCodec) Encode(n syncNote) ([]byte, error) {
	return []byte(
		n.ID + "\x1f" +
			strconv.FormatInt(n.UpdatedAt, 10) + "\x1f" +
			n.Title + "\x1f" +
			n.Body + "\x1f" +
			n.Tags,
	), nil
}

func (syncNoteCodec) Decode(data []byte) (syncNote, error) {
	parts := strings.Split(string(data), "\x1f")
	if len(parts) != 5 {
		return syncNote{}, errors.New("corrupt syncNote")
	}
	ts, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return syncNote{}, err
	}
	return syncNote{
		ID:        parts[0],
		UpdatedAt: ts,
		Title:     parts[2],
		Body:      parts[3],
		Tags:      parts[4],
	}, nil
}

func newTestDB(t *testing.T, ctx context.Context, name string) *idb.DB {
	t.Helper()
	db, err := idb.Open(ctx, name, idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: "notes"})
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("idb.Open(%q) failed: %v", name, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newTestContext(t *testing.T, mgr *idb.Manager) context.Context {
	t.Helper()
	base := context.Background()
	if mgr != nil {
		base = idb.WithManager(base, mgr)
	}
	ctx, owner := rx.NewRootContext(base)
	t.Cleanup(owner.Dispose)
	return ctx
}

func TestOfflineLocalWritesThenReconnectSync(t *testing.T) {
	mgr := idb.NewMemoryManager()
	ctx := newTestContext(t, mgr)
	db := newTestDB(t, ctx, "offline_sync_db")

	// Pre-seed one cached note in IndexedDB to simulate returning to an offline app.
	seed := syncNote{ID: "n1", Title: "Cached Note", Body: "Already local", UpdatedAt: 10}
	if err := idb.Put[syncNote](ctx, db, "notes", seed.ID, seed, syncNoteCodec{}); err != nil {
		t.Fatalf("seed Put failed: %v", err)
	}

	var pushedBatches [][]idbsync.Mutation[syncNote]
	var pullSinces []int64
	remoteServer := map[string]syncNote{
		"n1": seed,
		"n9": {ID: "n9", Title: "Server Created", Body: "From cloud", UpdatedAt: 50},
	}

	eng := idbsync.New(ctx, idbsync.Options[syncNote]{
		DB:        db,
		Store:     "notes",
		Codec:     syncNoteCodec{},
		Key:       func(n syncNote) string { return n.ID },
		UpdatedAt: func(n syncNote) int64 { return n.UpdatedAt },
		Less:      func(a, b syncNote) bool { return a.UpdatedAt > b.UpdatedAt }, // newest first
		Push: func(_ context.Context, muts []idbsync.Mutation[syncNote]) error {
			cp := make([]idbsync.Mutation[syncNote], len(muts))
			copy(cp, muts)
			pushedBatches = append(pushedBatches, cp)
			for _, m := range muts {
				if m.Kind == idbsync.OpDelete {
					delete(remoteServer, m.ID)
				} else {
					remoteServer[m.ID] = m.Value
				}
			}
			return nil
		},
		Pull: func(_ context.Context, since int64) ([]syncNote, []string, int64, error) {
			pullSinces = append(pullSinces, since)
			if since == 0 {
				return []syncNote{remoteServer["n9"]}, nil, 100, nil
			}
			return nil, []string{"n1"}, 101, nil
		},
	})

	// 1. Instant offline Load populates KeyedList from local IDB.
	if err := eng.Load(ctx); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := eng.List().PeekAll(); len(got) != 1 || got[0].ID != "n1" {
		t.Fatalf("after Load got %+v, want [n1]", got)
	}
	if eng.PendingCount().Peek() != 0 {
		t.Fatalf("PendingCount = %d, want 0", eng.PendingCount().Peek())
	}

	// Track reactive status transitions.
	var statuses []idbsync.SyncStatus
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		statuses = append(statuses, eng.Status().Get(tr))
	})

	// 2. Perform offline local writes (create, update coalescing, delete).
	if err := eng.Put(ctx, syncNote{ID: "n2", Title: "Draft 1", Body: "v1", UpdatedAt: 20}); err != nil {
		t.Fatalf("Put n2 v1 failed: %v", err)
	}
	if err := eng.Put(ctx, syncNote{ID: "n2", Title: "Draft 1 Final", Body: "v2", UpdatedAt: 30}); err != nil {
		t.Fatalf("Put n2 v2 failed: %v", err)
	}
	if err := eng.Put(ctx, syncNote{ID: "n3", Title: "Temp", Body: "to delete", UpdatedAt: 25}); err != nil {
		t.Fatalf("Put n3 failed: %v", err)
	}
	if err := eng.Delete(ctx, "n3"); err != nil {
		t.Fatalf("Delete n3 failed: %v", err)
	}

	// PendingCount should reflect 2 distinct coalesced mutations (Put n2, Delete n3).
	if got := eng.PendingCount().Peek(); got != 2 {
		t.Fatalf("PendingCount after offline writes = %d, want 2", got)
	}
	// List updates immediately in sorted descending UpdatedAt order: [n2(30), n1(10)].
	if got := eng.List().PeekAll(); len(got) != 2 || got[0].ID != "n2" || got[0].Title != "Draft 1 Final" || got[1].ID != "n1" {
		t.Fatalf("offline List = %+v, want [n2(Draft 1 Final), n1]", got)
	}

	// 3. Reconnect and SyncNow: pushes outbox, clears pending count, pulls remote n9.
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow failed: %v", err)
	}
	if eng.Status().Peek() != idbsync.StatusIdle {
		t.Fatalf("Status after SyncNow = %v, want idle", eng.Status().Peek())
	}
	if eng.PendingCount().Peek() != 0 {
		t.Fatalf("PendingCount after SyncNow = %d, want 0", eng.PendingCount().Peek())
	}
	if eng.Cursor() != 100 {
		t.Fatalf("Cursor after SyncNow = %d, want 100", eng.Cursor())
	}
	if len(pushedBatches) != 1 || len(pushedBatches[0]) != 2 {
		t.Fatalf("pushedBatches = %+v, want 1 batch of 2 mutations", pushedBatches)
	}
	if pushedBatches[0][0].Kind != idbsync.OpPut || pushedBatches[0][0].ID != "n2" || pushedBatches[0][0].Value.Title != "Draft 1 Final" {
		t.Fatalf("first pushed mutation = %+v, want OpPut n2 Final", pushedBatches[0][0])
	}
	if pushedBatches[0][1].Kind != idbsync.OpDelete || pushedBatches[0][1].ID != "n3" {
		t.Fatalf("second pushed mutation = %+v, want OpDelete n3", pushedBatches[0][1])
	}

	// List should now contain [n9(50), n2(30), n1(10)].
	got := eng.List().PeekAll()
	if len(got) != 3 || got[0].ID != "n9" || got[1].ID != "n2" || got[2].ID != "n1" {
		t.Fatalf("List after SyncNow = %+v, want [n9, n2, n1]", got)
	}
	// Verify remote n9 was persisted to local IDB.
	if persisted, found, err := idb.Get[syncNote](ctx, db, "notes", "n9", syncNoteCodec{}); err != nil || !found || persisted.Title != "Server Created" {
		t.Fatalf("IDB Get(n9) = (%+v, %v, %v), want Server Created", persisted, found, err)
	}

	// 4. Second SyncNow receives remote deletion of n1 with since=100.
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("second SyncNow failed: %v", err)
	}
	if len(pullSinces) != 2 || pullSinces[0] != 0 || pullSinces[1] != 100 {
		t.Fatalf("pullSinces = %v, want [0 100]", pullSinces)
	}
	if _, exists := eng.List().PeekKey("n1"); exists {
		t.Fatal("expected n1 removed after remote delete pull")
	}
	if _, found, err := idb.Get[syncNote](ctx, db, "notes", "n1", syncNoteCodec{}); err != nil || found {
		t.Fatalf("expected n1 deleted in IDB, got found=%v err=%v", found, err)
	}

	// Confirm reactive status observed syncing -> idle transition.
	sawSyncing := false
	for _, s := range statuses {
		if s == idbsync.StatusSyncing {
			sawSyncing = true
		}
	}
	if !sawSyncing {
		t.Fatalf("expected reactive Status() to observe StatusSyncing, got %v", statuses)
	}
}

func TestConflictResolutionLastWriteWinsAndCustomThreeWay(t *testing.T) {
	t.Run("default LastWriteWins", func(t *testing.T) {
		mgr := idb.NewMemoryManager()
		ctx := newTestContext(t, mgr)
		db := newTestDB(t, ctx, "lww_conflict_db")

		// Seed two local notes:
		// - "remote-newer": local ts=100, remote ts=200 -> remote wins
		// - "local-newer":  local ts=300, remote ts=200 -> local wins
		// - "tie":          local ts=150, remote ts=150 -> remote wins on tie
		localNotes := []syncNote{
			{ID: "remote-newer", Title: "Local Old", UpdatedAt: 100},
			{ID: "local-newer", Title: "Local Fresh", UpdatedAt: 300},
			{ID: "tie", Title: "Local Tie", UpdatedAt: 150},
		}
		for _, n := range localNotes {
			if err := idb.Put[syncNote](ctx, db, "notes", n.ID, n, syncNoteCodec{}); err != nil {
				t.Fatal(err)
			}
		}

		eng := idbsync.New(ctx, idbsync.Options[syncNote]{
			DB:        db,
			Store:     "notes",
			Codec:     syncNoteCodec{},
			Key:       func(n syncNote) string { return n.ID },
			UpdatedAt: func(n syncNote) int64 { return n.UpdatedAt },
			Pull: func(_ context.Context, _ int64) ([]syncNote, []string, int64, error) {
				return []syncNote{
					{ID: "remote-newer", Title: "Remote New", UpdatedAt: 200},
					{ID: "local-newer", Title: "Remote Stale", UpdatedAt: 200},
					{ID: "tie", Title: "Remote Tie", UpdatedAt: 150},
				}, nil, 10, nil
			},
		})

		if err := eng.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow failed: %v", err)
		}

		if got, ok := eng.List().PeekKey("remote-newer"); !ok || got.Title != "Remote New" {
			t.Fatalf("remote-newer = (%+v, %v), want Remote New", got, ok)
		}
		if got, ok := eng.List().PeekKey("local-newer"); !ok || got.Title != "Local Fresh" {
			t.Fatalf("local-newer = (%+v, %v), want Local Fresh", got, ok)
		}
		if got, ok := eng.List().PeekKey("tie"); !ok || got.Title != "Remote Tie" {
			t.Fatalf("tie = (%+v, %v), want Remote Tie", got, ok)
		}

		// Ensure the winning resolved values were persisted back to IDB.
		persisted, found, err := idb.Get[syncNote](ctx, db, "notes", "local-newer", syncNoteCodec{})
		if err != nil || !found || persisted.Title != "Local Fresh" {
			t.Fatalf("IDB local-newer = (%+v, %v, %v), want Local Fresh", persisted, found, err)
		}
	})

	t.Run("custom 3-way resolver", func(t *testing.T) {
		mgr := idb.NewMemoryManager()
		ctx := newTestContext(t, mgr)
		db := newTestDB(t, ctx, "threeway_conflict_db")

		// Common ancestor base snapshot used by the custom 3-way merge resolver.
		base := map[string]syncNote{
			"doc-1": {ID: "doc-1", Title: "Original Title", Body: "Original Body", Tags: "go", UpdatedAt: 10},
		}

		// Local user changed Body and added tag "offline".
		localEdit := syncNote{ID: "doc-1", Title: "Original Title", Body: "Local Edited Body", Tags: "go,offline", UpdatedAt: 20}
		// Remote user changed Title and added tag "cloud".
		remoteEdit := syncNote{ID: "doc-1", Title: "Remote Renamed Title", Body: "Original Body", Tags: "go,cloud", UpdatedAt: 25}

		threeWay := func(local, remote syncNote) syncNote {
			ancestor := base[local.ID]
			merged := local
			if remote.Title != ancestor.Title && local.Title == ancestor.Title {
				merged.Title = remote.Title
			}
			if remote.Body != ancestor.Body && local.Body == ancestor.Body {
				merged.Body = remote.Body
			}
			// Union tags deterministically.
			seen := make(map[string]bool)
			var tags []string
			for _, src := range []string{local.Tags, remote.Tags} {
				for _, tag := range strings.Split(src, ",") {
					if tag != "" && !seen[tag] {
						seen[tag] = true
						tags = append(tags, tag)
					}
				}
			}
			merged.Tags = strings.Join(tags, ",")
			if remote.UpdatedAt > merged.UpdatedAt {
				merged.UpdatedAt = remote.UpdatedAt
			}
			return merged
		}

		eng := idbsync.New(ctx, idbsync.Options[syncNote]{
			DB:         db,
			Store:      "notes",
			Codec:      syncNoteCodec{},
			Key:        func(n syncNote) string { return n.ID },
			UpdatedAt:  func(n syncNote) int64 { return n.UpdatedAt },
			OnConflict: threeWay,
			Push:       func(_ context.Context, _ []idbsync.Mutation[syncNote]) error { return nil },
			Pull: func(_ context.Context, _ int64) ([]syncNote, []string, int64, error) {
				return []syncNote{remoteEdit}, nil, 25, nil
			},
		})

		if err := eng.Put(ctx, localEdit); err != nil {
			t.Fatalf("Put localEdit failed: %v", err)
		}
		if err := eng.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow failed: %v", err)
		}

		got, ok := eng.List().PeekKey("doc-1")
		if !ok {
			t.Fatal("doc-1 missing after 3-way merge")
		}
		if got.Title != "Remote Renamed Title" {
			t.Fatalf("merged Title = %q, want Remote Renamed Title", got.Title)
		}
		if got.Body != "Local Edited Body" {
			t.Fatalf("merged Body = %q, want Local Edited Body", got.Body)
		}
		if got.Tags != "go,offline,cloud" {
			t.Fatalf("merged Tags = %q, want go,offline,cloud", got.Tags)
		}

		// Persisted in IDB with merged state.
		persisted, found, err := idb.Get[syncNote](ctx, db, "notes", "doc-1", syncNoteCodec{})
		if err != nil || !found || persisted != got {
			t.Fatalf("IDB persisted = (%+v, %v, %v), want %+v", persisted, found, err, got)
		}
	})
}

func TestNetworkErrorPreservesOutboxAndSucceedsOnRetry(t *testing.T) {
	mgr := idb.NewMemoryManager()
	ctx := newTestContext(t, mgr)
	db := newTestDB(t, ctx, "retry_outbox_db")

	pushAttempts := 0
	offline := true
	transientServerErr := false
	var delivered []idbsync.Mutation[syncNote]

	eng := idbsync.New(ctx, idbsync.Options[syncNote]{
		DB:        db,
		Store:     "notes",
		Codec:     syncNoteCodec{},
		Key:       func(n syncNote) string { return n.ID },
		UpdatedAt: func(n syncNote) int64 { return n.UpdatedAt },
		Push: func(_ context.Context, muts []idbsync.Mutation[syncNote]) error {
			pushAttempts++
			if offline {
				return idbsync.ErrOffline
			}
			if transientServerErr {
				return errors.New("503 service unavailable")
			}
			delivered = append(delivered, muts...)
			return nil
		},
		Pull: func(_ context.Context, _ int64) ([]syncNote, []string, int64, error) {
			return nil, nil, 42, nil
		},
	})

	if err := eng.Put(ctx, syncNote{ID: "k1", Title: "Offline 1", UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := eng.Put(ctx, syncNote{ID: "k2", Title: "Offline 2", UpdatedAt: 2}); err != nil {
		t.Fatal(err)
	}

	// Attempt 1: Offline error preserves outbox and sets StatusOffline.
	err := eng.SyncNow(ctx)
	if !errors.Is(err, idbsync.ErrOffline) {
		t.Fatalf("attempt 1 err = %v, want ErrOffline", err)
	}
	if eng.Status().Peek() != idbsync.StatusOffline {
		t.Fatalf("Status = %v, want StatusOffline", eng.Status().Peek())
	}
	if eng.PendingCount().Peek() != 2 {
		t.Fatalf("PendingCount after offline error = %d, want 2", eng.PendingCount().Peek())
	}
	if !errors.Is(eng.Err().Peek(), idbsync.ErrOffline) {
		t.Fatalf("Err() = %v, want ErrOffline", eng.Err().Peek())
	}

	// Attempt 2: Non-offline 503 error also preserves outbox and sets StatusError.
	offline = false
	transientServerErr = true
	err = eng.SyncNow(ctx)
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("attempt 2 err = %v, want 503", err)
	}
	if eng.Status().Peek() != idbsync.StatusError {
		t.Fatalf("Status = %v, want StatusError", eng.Status().Peek())
	}
	if eng.PendingCount().Peek() != 2 {
		t.Fatalf("PendingCount after 503 = %d, want 2", eng.PendingCount().Peek())
	}

	// Attempt 3: Server healthy -> retry flushes preserved outbox cleanly.
	transientServerErr = false
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("attempt 3 SyncNow failed: %v", err)
	}
	if pushAttempts != 3 {
		t.Fatalf("pushAttempts = %d, want 3", pushAttempts)
	}
	if eng.Status().Peek() != idbsync.StatusIdle {
		t.Fatalf("Status after retry = %v, want StatusIdle", eng.Status().Peek())
	}
	if eng.Err().Peek() != nil {
		t.Fatalf("Err() after retry = %v, want nil", eng.Err().Peek())
	}
	if eng.PendingCount().Peek() != 0 {
		t.Fatalf("PendingCount after retry = %d, want 0", eng.PendingCount().Peek())
	}
	if len(delivered) != 2 || delivered[0].ID != "k1" || delivered[1].ID != "k2" {
		t.Fatalf("delivered = %+v, want [k1 k2]", delivered)
	}
}

func TestTwoTabsConvergeOverSharedMemoryIDBAndBroadcastHub(t *testing.T) {
	mgr := idb.NewMemoryManager()
	hub := realtime.NewBroadcastHub()

	ctxA := newTestContext(t, mgr)
	ctxB := newTestContext(t, mgr)

	dbA := newTestDB(t, ctxA, "multitab_sync_db")
	dbB := newTestDB(t, ctxB, "multitab_sync_db")

	busA, err := realtime.OpenChannelWithHub(ctxA, hub, "notes-sync")
	if err != nil {
		t.Fatalf("OpenChannelWithHub A: %v", err)
	}
	t.Cleanup(func() { _ = busA.Close() })

	busB, err := realtime.OpenChannelWithHub(ctxB, hub, "notes-sync")
	if err != nil {
		t.Fatalf("OpenChannelWithHub B: %v", err)
	}
	t.Cleanup(func() { _ = busB.Close() })

	var serverMu gosync.Mutex
	serverStore := map[string]syncNote{
		"s1": {ID: "s1", Title: "Cloud Note", UpdatedAt: 500},
	}

	makeOpts := func(db *idb.DB, bus *realtime.BroadcastBus) idbsync.Options[syncNote] {
		return idbsync.Options[syncNote]{
			DB:        db,
			Store:     "notes",
			Codec:     syncNoteCodec{},
			Key:       func(n syncNote) string { return n.ID },
			UpdatedAt: func(n syncNote) int64 { return n.UpdatedAt },
			Less:      func(a, b syncNote) bool { return a.ID < b.ID },
			Bus:       bus,
			Push: func(_ context.Context, muts []idbsync.Mutation[syncNote]) error {
				serverMu.Lock()
				defer serverMu.Unlock()
				for _, m := range muts {
					if m.Kind == idbsync.OpDelete {
						delete(serverStore, m.ID)
					} else {
						serverStore[m.ID] = m.Value
					}
				}
				return nil
			},
			Pull: func(_ context.Context, _ int64) ([]syncNote, []string, int64, error) {
				serverMu.Lock()
				defer serverMu.Unlock()
				out := make([]syncNote, 0, len(serverStore))
				for _, v := range serverStore {
					out = append(out, v)
				}
				return out, nil, 1, nil
			},
		}
	}

	tabA := idbsync.New(ctxA, makeOpts(dbA, busA))
	tabB := idbsync.New(ctxB, makeOpts(dbB, busB))

	// Tab A creates a note -> Tab B immediately converges via BroadcastChannel.
	if err := tabA.Put(ctxA, syncNote{ID: "a1", Title: "From Tab A", UpdatedAt: 10}); err != nil {
		t.Fatalf("tabA.Put failed: %v", err)
	}
	if gotB, ok := tabB.List().PeekKey("a1"); !ok || gotB.Title != "From Tab A" {
		t.Fatalf("Tab B did not converge after Tab A Put: got (%+v, %v)", gotB, ok)
	}

	// Tab B creates another note -> Tab A immediately converges.
	if err := tabB.Put(ctxB, syncNote{ID: "b1", Title: "From Tab B", UpdatedAt: 20}); err != nil {
		t.Fatalf("tabB.Put failed: %v", err)
	}
	if gotA, ok := tabA.List().PeekKey("b1"); !ok || gotA.Title != "From Tab B" {
		t.Fatalf("Tab A did not converge after Tab B Put: got (%+v, %v)", gotA, ok)
	}

	// Tab A syncs with the remote server (pulling "s1") -> Tab B immediately receives "s1"!
	if err := tabA.SyncNow(ctxA); err != nil {
		t.Fatalf("tabA.SyncNow failed: %v", err)
	}
	if gotB, ok := tabB.List().PeekKey("s1"); !ok || gotB.Title != "Cloud Note" {
		t.Fatalf("Tab B did not converge after Tab A SyncNow: got (%+v, %v)", gotB, ok)
	}

	// Tab B deletes "a1" -> Tab A immediately removes "a1"!
	if err := tabB.Delete(ctxB, "a1"); err != nil {
		t.Fatalf("tabB.Delete failed: %v", err)
	}
	if _, ok := tabA.List().PeekKey("a1"); ok {
		t.Fatal("Tab A still has a1 after Tab B Delete")
	}

	gotA := tabA.List().PeekAll()
	gotB := tabB.List().PeekAll()
	if len(gotA) != 2 || len(gotB) != 2 {
		t.Fatalf("lengths A=%d B=%d, want 2", len(gotA), len(gotB))
	}
	for i := range gotA {
		if gotA[i] != gotB[i] {
			t.Fatalf("tabs diverged at index %d: A=%+v B=%+v", i, gotA[i], gotB[i])
		}
	}
}

func TestChannelOptionStatusStringsAndEdgeCases(t *testing.T) {
	if idbsync.StatusIdle.String() != "idle" ||
		idbsync.StatusSyncing.String() != "syncing" ||
		idbsync.StatusOffline.String() != "offline" ||
		idbsync.StatusError.String() != "error" ||
		idbsync.SyncStatus(99).String() != "unknown" {
		t.Fatal("unexpected SyncStatus.String() output")
	}
	if idbsync.OpPut.String() != "put" ||
		idbsync.OpDelete.String() != "delete" ||
		idbsync.OpKind(99).String() != "unknown" {
		t.Fatal("unexpected OpKind.String() output")
	}

	mgr := idb.NewMemoryManager()
	ctxA, ownerA := rx.NewRootContext(idb.WithManager(context.Background(), mgr))
	ctxB, ownerB := rx.NewRootContext(idb.WithManager(context.Background(), mgr))
	defer ownerA.Dispose()

	dbA := newTestDB(t, ctxA, "chan_opt_db")
	dbB := newTestDB(t, ctxB, "chan_opt_db")
	ch := "sync-chan-" + t.Name()

	engA := idbsync.New(ctxA, idbsync.Options[syncNote]{
		DB:      dbA,
		Store:   "notes",
		Codec:   syncNoteCodec{},
		Key:     func(n syncNote) string { return n.ID },
		Channel: ch,
	})
	engB := idbsync.New(ctxB, idbsync.Options[syncNote]{
		DB:      dbB,
		Store:   "notes",
		Codec:   syncNoteCodec{},
		Key:     func(n syncNote) string { return n.ID },
		Channel: ch,
	})

	if err := engA.Put(ctxA, syncNote{ID: "c1", Title: "Via Channel", UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if got, ok := engB.List().PeekKey("c1"); !ok || got.Title != "Via Channel" {
		t.Fatalf("Channel fanout failed: got (%+v, %v)", got, ok)
	}

	// Disposing ownerB closes engB cleanly; further calls return ErrClosed.
	ownerB.Dispose()
	if err := engB.Put(ctxA, syncNote{ID: "c2", Title: "After Close"}); !errors.Is(err, idbsync.ErrClosed) {
		t.Fatalf("Put after Close = %v, want ErrClosed", err)
	}
	if err := engB.SyncNow(ctxA); !errors.Is(err, idbsync.ErrClosed) {
		t.Fatalf("SyncNow after Close = %v, want ErrClosed", err)
	}
}
