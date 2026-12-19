//go:build !js || !wasm

package idbsync_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"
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
	if eng.PendingCount(rx.Untracked()) != 0 {
		t.Fatalf("PendingCount = %d, want 0", eng.PendingCount(rx.Untracked()))
	}

	// Track reactive status transitions.
	var statuses []idbsync.SyncStatus
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		statuses = append(statuses, eng.Status(tr))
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
	if got := eng.PendingCount(rx.Untracked()); got != 2 {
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
	if eng.Status(rx.Untracked()) != idbsync.StatusIdle {
		t.Fatalf("Status after SyncNow = %v, want idle", eng.Status(rx.Untracked()))
	}
	if eng.PendingCount(rx.Untracked()) != 0 {
		t.Fatalf("PendingCount after SyncNow = %d, want 0", eng.PendingCount(rx.Untracked()))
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
	if _, exists := eng.List().Peek("n1"); exists {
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

		if got, ok := eng.List().Peek("remote-newer"); !ok || got.Title != "Remote New" {
			t.Fatalf("remote-newer = (%+v, %v), want Remote New", got, ok)
		}
		if got, ok := eng.List().Peek("local-newer"); !ok || got.Title != "Local Fresh" {
			t.Fatalf("local-newer = (%+v, %v), want Local Fresh", got, ok)
		}
		if got, ok := eng.List().Peek("tie"); !ok || got.Title != "Remote Tie" {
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

		got, ok := eng.List().Peek("doc-1")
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
	if eng.Status(rx.Untracked()) != idbsync.StatusOffline {
		t.Fatalf("Status = %v, want StatusOffline", eng.Status(rx.Untracked()))
	}
	if eng.PendingCount(rx.Untracked()) != 2 {
		t.Fatalf("PendingCount after offline error = %d, want 2", eng.PendingCount(rx.Untracked()))
	}
	if !errors.Is(eng.Err(rx.Untracked()), idbsync.ErrOffline) {
		t.Fatalf("Err() = %v, want ErrOffline", eng.Err(rx.Untracked()))
	}

	// Attempt 2: Non-offline 503 error also preserves outbox and sets StatusError.
	offline = false
	transientServerErr = true
	err = eng.SyncNow(ctx)
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("attempt 2 err = %v, want 503", err)
	}
	if eng.Status(rx.Untracked()) != idbsync.StatusError {
		t.Fatalf("Status = %v, want StatusError", eng.Status(rx.Untracked()))
	}
	if eng.PendingCount(rx.Untracked()) != 2 {
		t.Fatalf("PendingCount after 503 = %d, want 2", eng.PendingCount(rx.Untracked()))
	}

	// Attempt 3: Server healthy -> retry flushes preserved outbox cleanly.
	transientServerErr = false
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("attempt 3 SyncNow failed: %v", err)
	}
	if pushAttempts != 3 {
		t.Fatalf("pushAttempts = %d, want 3", pushAttempts)
	}
	if eng.Status(rx.Untracked()) != idbsync.StatusIdle {
		t.Fatalf("Status after retry = %v, want StatusIdle", eng.Status(rx.Untracked()))
	}
	if eng.Err(rx.Untracked()) != nil {
		t.Fatalf("Err() after retry = %v, want nil", eng.Err(rx.Untracked()))
	}
	if eng.PendingCount(rx.Untracked()) != 0 {
		t.Fatalf("PendingCount after retry = %d, want 0", eng.PendingCount(rx.Untracked()))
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

	var serverMu sync.Mutex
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
	if gotB, ok := tabB.List().Peek("a1"); !ok || gotB.Title != "From Tab A" {
		t.Fatalf("Tab B did not converge after Tab A Put: got (%+v, %v)", gotB, ok)
	}

	// Tab B creates another note -> Tab A immediately converges.
	if err := tabB.Put(ctxB, syncNote{ID: "b1", Title: "From Tab B", UpdatedAt: 20}); err != nil {
		t.Fatalf("tabB.Put failed: %v", err)
	}
	if gotA, ok := tabA.List().Peek("b1"); !ok || gotA.Title != "From Tab B" {
		t.Fatalf("Tab A did not converge after Tab B Put: got (%+v, %v)", gotA, ok)
	}

	// Tab A syncs with the remote server (pulling "s1") -> Tab B immediately receives "s1"!
	if err := tabA.SyncNow(ctxA); err != nil {
		t.Fatalf("tabA.SyncNow failed: %v", err)
	}
	if gotB, ok := tabB.List().Peek("s1"); !ok || gotB.Title != "Cloud Note" {
		t.Fatalf("Tab B did not converge after Tab A SyncNow: got (%+v, %v)", gotB, ok)
	}

	// Tab B deletes "a1" -> Tab A immediately removes "a1"!
	if err := tabB.Delete(ctxB, "a1"); err != nil {
		t.Fatalf("tabB.Delete failed: %v", err)
	}
	if _, ok := tabA.List().Peek("a1"); ok {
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
	if got, ok := engB.List().Peek("c1"); !ok || got.Title != "Via Channel" {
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

func newTestDBWithMeta(t *testing.T, ctx context.Context, name string) *idb.DB {
	t.Helper()
	db, err := idb.Open(ctx, name, idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					if err := u.CreateStore(idb.StoreSchema{Name: "notes"}); err != nil {
						return err
					}
					return u.CreateStore(idb.StoreSchema{Name: "sync_meta"})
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

func TestMetaStorePersistsOutboxAndCursorAcrossReload(t *testing.T) {
	mgr := idb.NewMemoryManager()
	ctx1 := newTestContext(t, mgr)
	db1 := newTestDBWithMeta(t, ctx1, "durable_meta_db")

	var pullSinces []int64
	var pushed []idbsync.Mutation[syncNote]
	offline := false

	makeOpts := func(db *idb.DB) idbsync.Options[syncNote] {
		return idbsync.Options[syncNote]{
			DB:        db,
			Store:     "notes",
			MetaStore: "sync_meta",
			Codec:     syncNoteCodec{},
			Key:       func(n syncNote) string { return n.ID },
			UpdatedAt: func(n syncNote) int64 { return n.UpdatedAt },
			Push: func(_ context.Context, muts []idbsync.Mutation[syncNote]) error {
				if offline {
					return idbsync.ErrOffline
				}
				pushed = append(pushed, muts...)
				return nil
			},
			Pull: func(_ context.Context, since int64) ([]syncNote, []string, int64, error) {
				pullSinces = append(pullSinces, since)
				if since == 0 {
					return []syncNote{{ID: "s1", Title: "Seed", UpdatedAt: 10}}, nil, 500, nil
				}
				return nil, nil, 600, nil
			},
		}
	}

	// Session 1: initial sync establishes server cursor 500.
	eng1 := idbsync.New(ctx1, makeOpts(db1))
	if err := eng1.Load(ctx1); err != nil {
		t.Fatalf("eng1.Load: %v", err)
	}
	if err := eng1.SyncNow(ctx1); err != nil {
		t.Fatalf("eng1 initial SyncNow: %v", err)
	}
	if eng1.Cursor() != 500 {
		t.Fatalf("eng1.Cursor = %d, want 500", eng1.Cursor())
	}

	// Go offline, perform local Put + Delete, fail SyncNow, then tear down Session 1 (page reload).
	offline = true
	if err := eng1.Put(ctx1, syncNote{ID: "n1", Title: "Offline Draft", UpdatedAt: 20}); err != nil {
		t.Fatalf("eng1.Put n1: %v", err)
	}
	if err := eng1.Delete(ctx1, "s1"); err != nil {
		t.Fatalf("eng1.Delete s1: %v", err)
	}
	if err := eng1.SyncNow(ctx1); !errors.Is(err, idbsync.ErrOffline) {
		t.Fatalf("offline SyncNow = %v, want ErrOffline", err)
	}
	eng1.Close()

	// Session 2: fresh Engine after simulated reload must restore cursor=500 and both outbox entries.
	ctx2 := newTestContext(t, mgr)
	db2 := newTestDBWithMeta(t, ctx2, "durable_meta_db")
	eng2 := idbsync.New(ctx2, makeOpts(db2))
	if err := eng2.Load(ctx2); err != nil {
		t.Fatalf("eng2.Load: %v", err)
	}
	if eng2.Cursor() != 500 {
		t.Fatalf("restored Cursor = %d, want 500", eng2.Cursor())
	}
	if eng2.PendingCount(rx.Untracked()) != 2 {
		t.Fatalf("restored PendingCount = %d, want 2", eng2.PendingCount(rx.Untracked()))
	}

	// Come back online and sync: restored outbox pushes in FIFO order and Pull starts at cursor 500.
	offline = false
	if err := eng2.SyncNow(ctx2); err != nil {
		t.Fatalf("eng2.SyncNow: %v", err)
	}
	if len(pushed) != 2 || pushed[0].Kind != idbsync.OpPut || pushed[0].ID != "n1" || pushed[1].Kind != idbsync.OpDelete || pushed[1].ID != "s1" {
		t.Fatalf("pushed = %+v, want [OpPut(n1), OpDelete(s1)]", pushed)
	}
	if len(pullSinces) != 2 || pullSinces[1] != 500 {
		t.Fatalf("pullSinces = %v, want [0 500]", pullSinces)
	}
	if eng2.PendingCount(rx.Untracked()) != 0 || eng2.Cursor() != 600 {
		t.Fatalf("after sync: pending=%d cursor=%d, want 0 and 600", eng2.PendingCount(rx.Untracked()), eng2.Cursor())
	}
	eng2.Close()

	// Session 3: reload again confirms outbox was cleared in MetaStore and cursor 600 persisted.
	ctx3 := newTestContext(t, mgr)
	db3 := newTestDBWithMeta(t, ctx3, "durable_meta_db")
	eng3 := idbsync.New(ctx3, makeOpts(db3))
	if err := eng3.Load(ctx3); err != nil {
		t.Fatalf("eng3.Load: %v", err)
	}
	if eng3.PendingCount(rx.Untracked()) != 0 {
		t.Fatalf("session 3 PendingCount = %d, want 0", eng3.PendingCount(rx.Untracked()))
	}
	if eng3.Cursor() != 600 {
		t.Fatalf("session 3 Cursor = %d, want 600", eng3.Cursor())
	}
}

func TestPullDoesNotResurrectPendingDelete(t *testing.T) {
	mgr := idb.NewMemoryManager()
	ctx := newTestContext(t, mgr)
	db := newTestDBWithMeta(t, ctx, "pending_del_db")

	seed := syncNote{ID: "n1", Title: "Will Delete", UpdatedAt: 10}
	if err := idb.Put[syncNote](ctx, db, "notes", seed.ID, seed, syncNoteCodec{}); err != nil {
		t.Fatal(err)
	}

	var eng *idbsync.Engine[syncNote]
	var pushed []idbsync.Mutation[syncNote]
	pullCount := 0

	eng = idbsync.New(ctx, idbsync.Options[syncNote]{
		DB:        db,
		Store:     "notes",
		MetaStore: "sync_meta",
		Codec:     syncNoteCodec{},
		Key:       func(n syncNote) string { return n.ID },
		UpdatedAt: func(n syncNote) int64 { return n.UpdatedAt },
		Push: func(_ context.Context, muts []idbsync.Mutation[syncNote]) error {
			pushed = append(pushed, muts...)
			return nil
		},
		Pull: func(pctx context.Context, _ int64) ([]syncNote, []string, int64, error) {
			pullCount++
			if pullCount == 1 {
				// Simulate a local Delete happening concurrently while Pull is in flight.
				if err := eng.Delete(pctx, "n1"); err != nil {
					return nil, nil, 0, err
				}
				// Server hasn't seen our delete yet and returns an upsert for n1.
				return []syncNote{
					{ID: "n1", Title: "Server Stale Copy", UpdatedAt: 99},
					{ID: "n2", Title: "Other Server Note", UpdatedAt: 50},
				}, nil, 10, nil
			}
			return nil, nil, 11, nil
		},
	})

	if err := eng.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("first SyncNow: %v", err)
	}

	// n1 must NOT be resurrected in List or IndexedDB; n2 must be present.
	if _, exists := eng.List().Peek("n1"); exists {
		t.Fatal("Pull resurrected pending OpDelete n1 in List()")
	}
	if _, found, err := idb.Get[syncNote](ctx, db, "notes", "n1", syncNoteCodec{}); err != nil || found {
		t.Fatalf("Pull resurrected n1 in IDB: found=%v err=%v", found, err)
	}
	if _, exists := eng.List().Peek("n2"); !exists {
		t.Fatal("expected non-deleted remote item n2 to be merged")
	}
	if eng.PendingCount(rx.Untracked()) != 1 {
		t.Fatalf("PendingCount = %d, want 1 (pending OpDelete n1)", eng.PendingCount(rx.Untracked()))
	}

	// Next SyncNow must push the pending OpDelete for n1.
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("second SyncNow: %v", err)
	}
	if len(pushed) != 1 || pushed[0].Kind != idbsync.OpDelete || pushed[0].ID != "n1" {
		t.Fatalf("pushed = %+v, want [OpDelete(n1)]", pushed)
	}
}

func TestConflictResolutionReconcilesOutbox(t *testing.T) {
	t.Run("remote wins drops losing local outbox entry", func(t *testing.T) {
		mgr := idb.NewMemoryManager()
		ctx := newTestContext(t, mgr)
		db := newTestDBWithMeta(t, ctx, "conflict_drop_db")

		var eng *idbsync.Engine[syncNote]
		var pushed []idbsync.Mutation[syncNote]
		pullCount := 0

		eng = idbsync.New(ctx, idbsync.Options[syncNote]{
			DB:        db,
			Store:     "notes",
			MetaStore: "sync_meta",
			Codec:     syncNoteCodec{},
			Key:       func(n syncNote) string { return n.ID },
			UpdatedAt: func(n syncNote) int64 { return n.UpdatedAt },
			Push: func(_ context.Context, muts []idbsync.Mutation[syncNote]) error {
				pushed = append(pushed, muts...)
				return nil
			},
			Pull: func(pctx context.Context, _ int64) ([]syncNote, []string, int64, error) {
				pullCount++
				if pullCount == 1 {
					// Concurrent local write with older timestamp arrives during Pull.
					if err := eng.Put(pctx, syncNote{ID: "d1", Title: "Local Loser", UpdatedAt: 10}); err != nil {
						return nil, nil, 0, err
					}
					return []syncNote{{ID: "d1", Title: "Remote Winner", UpdatedAt: 100}}, nil, 100, nil
				}
				return nil, nil, 101, nil
			},
		})

		if err := eng.SyncNow(ctx); err != nil {
			t.Fatalf("first SyncNow: %v", err)
		}
		if got, ok := eng.List().Peek("d1"); !ok || got.Title != "Remote Winner" {
			t.Fatalf("List d1 = (%+v, %v), want Remote Winner", got, ok)
		}
		if eng.PendingCount(rx.Untracked()) != 0 {
			t.Fatalf("PendingCount = %d, want 0 after remote won cleanly", eng.PendingCount(rx.Untracked()))
		}

		// Second SyncNow must NOT push the losing local write.
		if err := eng.SyncNow(ctx); err != nil {
			t.Fatalf("second SyncNow: %v", err)
		}
		if len(pushed) != 0 {
			t.Fatalf("unexpected pushed mutations after remote won: %+v", pushed)
		}

		// Reload from MetaStore must also show 0 pending entries.
		if err := eng.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if eng.PendingCount(rx.Untracked()) != 0 {
			t.Fatalf("reloaded PendingCount = %d, want 0", eng.PendingCount(rx.Untracked()))
		}
	})

	t.Run("3-way merge updates pending outbox entry to resolved value", func(t *testing.T) {
		mgr := idb.NewMemoryManager()
		ctx := newTestContext(t, mgr)
		db := newTestDBWithMeta(t, ctx, "conflict_merge_db")

		var eng *idbsync.Engine[syncNote]
		var pushed []idbsync.Mutation[syncNote]
		pullCount := 0

		eng = idbsync.New(ctx, idbsync.Options[syncNote]{
			DB:        db,
			Store:     "notes",
			MetaStore: "sync_meta",
			Codec:     syncNoteCodec{},
			Key:       func(n syncNote) string { return n.ID },
			UpdatedAt: func(n syncNote) int64 { return n.UpdatedAt },
			OnConflict: func(local, remote syncNote) syncNote {
				return syncNote{
					ID:        local.ID,
					Title:     remote.Title,
					Body:      local.Body,
					Tags:      local.Tags + "+" + remote.Tags,
					UpdatedAt: 200,
				}
			},
			Push: func(_ context.Context, muts []idbsync.Mutation[syncNote]) error {
				pushed = append(pushed, muts...)
				return nil
			},
			Pull: func(pctx context.Context, _ int64) ([]syncNote, []string, int64, error) {
				pullCount++
				if pullCount == 1 {
					if err := eng.Put(pctx, syncNote{ID: "m1", Title: "Old Title", Body: "Local Body", Tags: "l", UpdatedAt: 50}); err != nil {
						return nil, nil, 0, err
					}
					return []syncNote{{ID: "m1", Title: "Remote Title", Body: "Old Body", Tags: "r", UpdatedAt: 60}}, nil, 60, nil
				}
				return nil, nil, 61, nil
			},
		})

		if err := eng.SyncNow(ctx); err != nil {
			t.Fatalf("first SyncNow: %v", err)
		}
		if eng.PendingCount(rx.Untracked()) != 1 {
			t.Fatalf("PendingCount = %d, want 1 (merged value to push)", eng.PendingCount(rx.Untracked()))
		}

		// Reload from MetaStore before pushing to confirm persisted outbox was also updated.
		if err := eng.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if err := eng.SyncNow(ctx); err != nil {
			t.Fatalf("second SyncNow: %v", err)
		}
		if len(pushed) != 1 {
			t.Fatalf("pushed len = %d, want 1", len(pushed))
		}
		got := pushed[0].Value
		if got.Title != "Remote Title" || got.Body != "Local Body" || got.Tags != "l+r" || got.UpdatedAt != 200 {
			t.Fatalf("pushed merged value = %+v, want Remote Title / Local Body / l+r / 200", got)
		}
	})
}

func TestPeerReloadLoopDrainsConcurrentPeerUpdate(t *testing.T) {
	mgr := idb.NewMemoryManager()
	hub := realtime.NewBroadcastHub()

	ctxA := newTestContext(t, mgr)
	ctxB := newTestContext(t, mgr)

	dbA := newTestDB(t, ctxA, "reload_dirty_db")
	dbB := newTestDB(t, ctxB, "reload_dirty_db")

	busA, err := realtime.OpenChannelWithHub(ctxA, hub, "reload-dirty-ch")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busA.Close() })

	busB, err := realtime.OpenChannelWithHub(ctxB, hub, "reload-dirty-ch")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busB.Close() })

	tabA := idbsync.New(ctxA, idbsync.Options[syncNote]{
		DB:    dbA,
		Store: "notes",
		Codec: syncNoteCodec{},
		Key:   func(n syncNote) string { return n.ID },
		Bus:   busA,
	})
	tabB := idbsync.New(ctxB, idbsync.Options[syncNote]{
		DB:    dbB,
		Store: "notes",
		Codec: syncNoteCodec{},
		Key:   func(n syncNote) string { return n.ID },
		Bus:   busB,
	})

	// While tabA's first peer-triggered Load is still in flight (publishing item-1),
	// emit a second peer write + broadcast from tabB. The reloadDirty loop must run
	// one follow-up Load so item-2 is never dropped.
	triggeredSecond := false
	rx.WatchSync(ctxA, func(tr *rx.Track) {
		items := tabA.List().All(tr)
		if !triggeredSecond && len(items) == 1 && items[0].ID == "item-1" {
			triggeredSecond = true
			if err := tabB.Put(ctxB, syncNote{ID: "item-2", Title: "Concurrent Second", UpdatedAt: 2}); err != nil {
				t.Errorf("tabB second Put failed: %v", err)
			}
		}
	})

	if err := tabB.Put(ctxB, syncNote{ID: "item-1", Title: "First", UpdatedAt: 1}); err != nil {
		t.Fatalf("tabB first Put failed: %v", err)
	}

	if !triggeredSecond {
		t.Fatal("expected watcher to trigger second peer write during first Load")
	}
	if _, ok := tabA.List().Peek("item-1"); !ok {
		t.Fatal("tabA missing item-1")
	}
	if got, ok := tabA.List().Peek("item-2"); !ok || got.Title != "Concurrent Second" {
		t.Fatalf("tabA dropped concurrent peer update item-2: got (%+v, %v)", got, ok)
	}
}
