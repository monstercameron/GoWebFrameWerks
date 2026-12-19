//go:build !js || !wasm

package idbsync

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

type syncedTask struct {
	ID      string
	Title   string
	Version int64
	Order   int
}

var syncedTaskCodec = idb.RecordCodec[syncedTask](
	1,
	func(w *idb.RecordWriter, t syncedTask) {
		w.String(t.ID).String(t.Title).Int64(t.Version).Int(t.Order)
	},
	func(r *idb.RecordReader) (syncedTask, error) {
		return syncedTask{
			ID:      r.String(),
			Title:   r.String(),
			Version: r.Int64(),
			Order:   r.Int(),
		}, nil
	},
)

func newSyncedTabCtx(t *testing.T, mgr *idb.Manager, hub *realtime.BroadcastHub) (context.Context, *rx.Owner) {
	t.Helper()
	base := idb.WithManager(context.Background(), mgr)
	base = realtime.WithBroadcastHub(base, hub)
	ctx, owner := rx.NewRootContext(base)
	t.Cleanup(owner.Dispose)
	return ctx, owner
}

func TestNewSyncedListValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := NewSyncedList[string, syncedTask](ctx, SyncedListOptions[string, syncedTask]{
		StoreName: "tasks",
		Key:       func(t syncedTask) string { return t.ID },
	}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("missing DBName err = %v, want ErrInvalidOptions", err)
	}
	if _, err := NewSyncedList[string, syncedTask](ctx, SyncedListOptions[string, syncedTask]{
		DBName: "db",
		Key:    func(t syncedTask) string { return t.ID },
	}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("missing StoreName err = %v, want ErrInvalidOptions", err)
	}
	if _, err := NewSyncedList[string, syncedTask](ctx, SyncedListOptions[string, syncedTask]{
		DBName:    "db",
		StoreName: "tasks",
	}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("missing Key err = %v, want ErrInvalidOptions", err)
	}
}

func TestSyncedListTwoTabsSyncCRUD(t *testing.T) {
	hub := realtime.NewBroadcastHub()
	mgr1 := idb.NewMemoryManager()
	mgr2 := idb.NewMemoryManager()
	ctx1, _ := newSyncedTabCtx(t, mgr1, hub)
	ctx2, _ := newSyncedTabCtx(t, mgr2, hub)

	existing := rx.NewKeyedList[string, syncedTask](nil, func(t syncedTask) string { return t.ID })

	less := func(a, b syncedTask) bool {
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.ID < b.ID
	}

	tab1, err := NewSyncedList[string, syncedTask](ctx1, SyncedListOptions[string, syncedTask]{
		DBName:       "app_db",
		StoreName:    "tasks",
		ChannelName:  "tasks-sync-crud",
		Key:          func(t syncedTask) string { return t.ID },
		Codec:        syncedTaskCodec,
		Less:         less,
		ExistingList: existing,
	})
	if err != nil {
		t.Fatalf("tab1 NewSyncedList: %v", err)
	}
	tab2, err := NewSyncedList[string, syncedTask](ctx2, SyncedListOptions[string, syncedTask]{
		DBName:      "app_db",
		StoreName:   "tasks",
		ChannelName: "tasks-sync-crud",
		Key:         func(t syncedTask) string { return t.ID },
		Codec:       syncedTaskCodec,
		Less:        less,
	})
	if err != nil {
		t.Fatalf("tab2 NewSyncedList: %v", err)
	}

	if tab1.List() != existing {
		t.Fatal("expected tab1.List() to reuse ExistingList without copying")
	}
	if !tab1.IsReady(rx.Untracked()) || !tab2.IsReady(rx.Untracked()) {
		t.Fatal("expected Ready() to be true after initialization")
	}
	if tab1.Err(rx.Untracked()) != nil || tab2.Err(rx.Untracked()) != nil {
		t.Fatalf("unexpected initial errors: tab1=%v tab2=%v", tab1.Err(rx.Untracked()), tab2.Err(rx.Untracked()))
	}

	// Single Put syncs from tab1 -> tab2.
	if err := tab1.Put(ctx1, syncedTask{ID: "t2", Title: "Second", Version: 1, Order: 2}); err != nil {
		t.Fatalf("tab1.Put: %v", err)
	}
	if got := tab2.List().PeekAll(); len(got) != 1 || got[0].ID != "t2" || got[0].Title != "Second" {
		t.Fatalf("tab2 after Put = %+v, want [t2]", got)
	}

	// Bulk PutMany syncs and preserves sort order on both tabs.
	if err := tab1.PutMany(ctx1, []syncedTask{
		{ID: "t3", Title: "Third", Version: 1, Order: 3},
		{ID: "t1", Title: "First", Version: 1, Order: 1},
	}); err != nil {
		t.Fatalf("tab1.PutMany: %v", err)
	}
	got2 := tab2.List().PeekAll()
	if len(got2) != 3 || got2[0].ID != "t1" || got2[1].ID != "t2" || got2[2].ID != "t3" {
		t.Fatalf("tab2 after PutMany = %+v, want [t1 t2 t3]", got2)
	}

	// Single Delete syncs from tab2 -> tab1.
	if err := tab2.Delete(ctx2, "t2"); err != nil {
		t.Fatalf("tab2.Delete: %v", err)
	}
	got1 := tab1.List().PeekAll()
	if len(got1) != 2 || got1[0].ID != "t1" || got1[1].ID != "t3" {
		t.Fatalf("tab1 after Delete = %+v, want [t1 t3]", got1)
	}

	// Bulk DeleteMany syncs from tab1 -> tab2.
	if err := tab1.DeleteMany(ctx1, []string{"t1", "t3"}); err != nil {
		t.Fatalf("tab1.DeleteMany: %v", err)
	}
	if got := tab2.List().PeekAll(); len(got) != 0 {
		t.Fatalf("tab2 after DeleteMany = %+v, want empty", got)
	}

	// Replace syncs full snapshot from tab2 -> tab1.
	if err := tab2.Replace(ctx2, []syncedTask{
		{ID: "r2", Title: "Repl 2", Version: 2, Order: 2},
		{ID: "r1", Title: "Repl 1", Version: 2, Order: 1},
	}); err != nil {
		t.Fatalf("tab2.Replace: %v", err)
	}
	got1 = tab1.List().PeekAll()
	if len(got1) != 2 || got1[0].ID != "r1" || got1[1].ID != "r2" {
		t.Fatalf("tab1 after Replace = %+v, want [r1 r2]", got1)
	}

	// Flush pending remote persistence writes and verify tab1 DB actually persisted them.
	if err := tab1.queue.Flush(ctx1); err != nil {
		t.Fatalf("tab1.queue.Flush: %v", err)
	}
	persisted, found, err := idb.Get[syncedTask](ctx1, tab1.db, "tasks", "r1", syncedTaskCodec)
	if err != nil || !found || persisted.Title != "Repl 1" {
		t.Fatalf("tab1 DB Get(r1) = (%+v, %v, %v), want Repl 1", persisted, found, err)
	}
}

func TestSyncedListEchoSuppressionAndConflictResolution(t *testing.T) {
	hub := realtime.NewBroadcastHub()
	mgr1 := idb.NewMemoryManager()
	mgr2 := idb.NewMemoryManager()
	ctx1, _ := newSyncedTabCtx(t, mgr1, hub)
	ctx2, _ := newSyncedTabCtx(t, mgr2, hub)

	var tab1Conflicts, tab2Conflicts int
	makeResolver := func(counter *int) func(local, remote syncedTask) syncedTask {
		return func(local, remote syncedTask) syncedTask {
			*counter++
			if local.Version > remote.Version {
				return local
			}
			return remote
		}
	}

	tab1, err := NewSyncedList[string, syncedTask](ctx1, SyncedListOptions[string, syncedTask]{
		DBName:      "conflict_db",
		StoreName:   "tasks",
		ChannelName: "tasks-sync-conflict",
		Key:         func(t syncedTask) string { return t.ID },
		Codec:       syncedTaskCodec,
		OnConflict:  makeResolver(&tab1Conflicts),
	})
	if err != nil {
		t.Fatalf("tab1 NewSyncedList: %v", err)
	}
	tab2, err := NewSyncedList[string, syncedTask](ctx2, SyncedListOptions[string, syncedTask]{
		DBName:      "conflict_db",
		StoreName:   "tasks",
		ChannelName: "tasks-sync-conflict",
		Key:         func(t syncedTask) string { return t.ID },
		Codec:       syncedTaskCodec,
		OnConflict:  makeResolver(&tab2Conflicts),
	})
	if err != nil {
		t.Fatalf("tab2 NewSyncedList: %v", err)
	}

	// Seed tab1 with newer version (10) and tab2 with older version (5) for the same key.
	if err := tab1.Put(ctx1, syncedTask{ID: "doc1", Title: "Local V10", Version: 10}); err != nil {
		t.Fatal(err)
	}
	// Now tab2 writes a stale V5 update (simulate conflict where local on tab1 is newer).
	if err := tab2.Put(ctx2, syncedTask{ID: "doc1", Title: "Remote V5", Version: 5}); err != nil {
		t.Fatal(err)
	}
	if tab1Conflicts == 0 {
		t.Fatal("expected tab1 OnConflict to be called on conflicting remote Put")
	}
	if item, ok := tab1.List().Peek("doc1"); !ok || item.Version != 10 || item.Title != "Local V10" {
		t.Fatalf("tab1 after stale remote V5 = (%+v, %v), want Local V10", item, ok)
	}

	// Now tab2 sends a newer V20 update -> remote wins on tab1.
	if err := tab2.Put(ctx2, syncedTask{ID: "doc1", Title: "Remote V20", Version: 20}); err != nil {
		t.Fatal(err)
	}
	if item, ok := tab1.List().Peek("doc1"); !ok || item.Version != 20 || item.Title != "Remote V20" {
		t.Fatalf("tab1 after newer remote V20 = (%+v, %v), want Remote V20", item, ok)
	}

	// Explicit echo suppression test: a message carrying tab1.senderID arriving
	// from another handle on the same channel must be ignored by tab1.
	echoBus, err := realtime.OpenChannelWithHub(ctx1, hub, "tasks-sync-conflict")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = echoBus.Close() }()

	prevTab1Conflicts := tab1Conflicts
	rawEcho, err := encodeSyncedItem(syncedTask{ID: "doc1", Title: "Echoed V999", Version: 999}, syncedTaskCodec)
	if err != nil {
		t.Fatal(err)
	}
	if err := echoBus.Post(encodeFields("SL:put", tab1.senderID, string(rawEcho))); err != nil {
		t.Fatal(err)
	}
	if tab1Conflicts != prevTab1Conflicts {
		t.Fatal("expected self-originated echo message to be suppressed on tab1 without calling OnConflict")
	}
	if item, ok := tab1.List().Peek("doc1"); !ok || item.Version != 20 {
		t.Fatalf("tab1 after echoed message = (%+v, %v), want unchanged V20", item, ok)
	}
}

func TestSyncedListOwnerCleanupAndIntKeys(t *testing.T) {
	hub := realtime.NewBroadcastHub()
	mgr := idb.NewMemoryManager()
	ctx, owner := newSyncedTabCtx(t, mgr, hub)

	sl, err := NewSyncedList[int64, int64](ctx, SyncedListOptions[int64, int64]{
		DBName:      "int_db",
		StoreName:   "nums",
		ChannelName: "nums-sync",
		Key:         func(n int64) int64 { return n },
	})
	if err != nil {
		t.Fatalf("NewSyncedList int64: %v", err)
	}
	if err := sl.Put(ctx, 42); err != nil {
		t.Fatalf("Put(42): %v", err)
	}
	if got := sl.List().PeekAll(); len(got) != 1 || got[0] != 42 {
		t.Fatalf("List() = %v, want [42]", got)
	}

	owner.Dispose()

	if err := sl.Put(context.Background(), 99); !errors.Is(err, ErrClosed) {
		t.Fatalf("Put after owner.Dispose() err = %v, want ErrClosed", err)
	}
	// Close must be idempotent.
	if err := sl.Close(); err != nil {
		t.Fatalf("second Close() err = %v", err)
	}
}
