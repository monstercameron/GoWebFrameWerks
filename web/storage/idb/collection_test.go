//go:build !js || !wasm

package idb

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
)

type colNote struct {
	ID        string
	Title     string
	UpdatedAt int64
}

type colNoteCodec struct{}

func (colNoteCodec) Encode(n colNote) ([]byte, error) {
	return []byte(n.ID + "|" + strconv.FormatInt(n.UpdatedAt, 10) + "|" + n.Title), nil
}

func (colNoteCodec) Decode(data []byte) (colNote, error) {
	parts := strings.Split(string(data), "|")
	if len(parts) != 3 {
		return colNote{}, errors.New("bad colNote")
	}
	ts, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return colNote{}, err
	}
	return colNote{ID: parts[0], UpdatedAt: ts, Title: parts[2]}, nil
}

func openNoteTestDB(t *testing.T, ctx context.Context, name string) *DB {
	t.Helper()
	db, err := Open(ctx, name, OpenOpts{
		Migrations: []Migration{
			{
				Version: 1,
				Up: func(u *Upgrader) error {
					return u.CreateStore(StoreSchema{Name: "notes"})
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Open(%q) error: %v", name, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestCollectionLoadPutDeleteSortingAndReactivity(t *testing.T) {
	ctx := testCtx(t)
	db := openNoteTestDB(t, ctx, "col_crud_db")

	// Seed initial records in unsorted UpdatedAt order.
	if err := Put(ctx, db, "notes", "n1", colNote{ID: "n1", Title: "Oldest", UpdatedAt: 10}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db, "notes", "n2", colNote{ID: "n2", Title: "Newest", UpdatedAt: 30}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db, "notes", "n3", colNote{ID: "n3", Title: "Middle", UpdatedAt: 20}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}

	col := NewCollection(ctx, db, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Equal: func(a, b colNote) bool { return a == b },
		Less:  func(a, b colNote) bool { return a.UpdatedAt > b.UpdatedAt }, // descending
	})

	var observedLens []int
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		observedLens = append(observedLens, col.List().Len(tr))
	})
	if len(observedLens) != 1 || observedLens[0] != 0 {
		t.Fatalf("initial observedLens = %v, want [0]", observedLens)
	}

	if err := col.Load(ctx); err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if col.Loading().Peek() {
		t.Fatal("expected Loading=false after Load completes")
	}
	if err := col.Err().Peek(); err != nil {
		t.Fatalf("unexpected Err after Load: %v", err)
	}

	got := col.List().PeekAll()
	if len(got) != 3 || got[0].ID != "n2" || got[1].ID != "n3" || got[2].ID != "n1" {
		t.Fatalf("after Load got %+v, want order [n2 n3 n1]", got)
	}

	// Optimistic Put of a newer item updates KeyedList immediately in sorted position.
	doneCh := make(chan error, 1)
	col.Put(colNote{ID: "n4", Title: "Top", UpdatedAt: 40}, func(err error) {
		doneCh <- err
	})
	gotAfterPut := col.List().PeekAll()
	if len(gotAfterPut) != 4 || gotAfterPut[0].ID != "n4" {
		t.Fatalf("optimistic Put order = %+v, want n4 first", gotAfterPut)
	}
	if err := <-doneCh; err != nil {
		t.Fatalf("Put onDone error: %v", err)
	}

	// Verify persisted in IndexedDB directly.
	persisted, found, err := Get[colNote](ctx, db, "notes", "n4", colNoteCodec{})
	if err != nil || !found || persisted.Title != "Top" {
		t.Fatalf("Get(n4) = (%+v, %v, %v), want Title=Top", persisted, found, err)
	}

	// Optimistic update re-sorts item when sort key changes.
	col.Put(colNote{ID: "n1", Title: "Promoted", UpdatedAt: 50})
	if err := col.Flush(ctx); err != nil {
		t.Fatalf("Flush error: %v", err)
	}
	gotPromoted := col.List().PeekAll()
	if len(gotPromoted) != 4 || gotPromoted[0].ID != "n1" || gotPromoted[0].Title != "Promoted" {
		t.Fatalf("after promoted Put got %+v, want n1 first", gotPromoted)
	}

	// Optimistic Delete removes from KeyedList and persists deletion.
	delDone := make(chan error, 1)
	col.Delete("n3", func(err error) {
		delDone <- err
	})
	if _, exists := col.List().PeekKey("n3"); exists {
		t.Fatal("expected n3 optimistically removed from KeyedList")
	}
	if err := <-delDone; err != nil {
		t.Fatalf("Delete onDone error: %v", err)
	}
	if _, found, err := Get[colNote](ctx, db, "notes", "n3", colNoteCodec{}); err != nil || found {
		t.Fatalf("expected n3 deleted in DB, got found=%v err=%v", found, err)
	}

	// Reload matches DB truth.
	if err := col.Reload(ctx); err != nil {
		t.Fatalf("Reload error: %v", err)
	}
	finalItems := col.List().PeekAll()
	if len(finalItems) != 3 || finalItems[0].ID != "n1" || finalItems[1].ID != "n4" || finalItems[2].ID != "n2" {
		t.Fatalf("after Reload got %+v, want [n1 n4 n2]", finalItems)
	}
}

func TestCollectionCrossTabSyncSharedMemoryDBAndBroadcastHub(t *testing.T) {
	mgr := NewMemoryManager()
	hub := realtime.NewBroadcastHub()

	ctxA, ownerA := rx.NewRootContext(WithManager(context.Background(), mgr))
	defer ownerA.Dispose()
	ctxB, ownerB := rx.NewRootContext(WithManager(context.Background(), mgr))
	defer ownerB.Dispose()

	dbA := openNoteTestDB(t, ctxA, "shared_notes_db")
	dbB := openNoteTestDB(t, ctxB, "shared_notes_db")

	busA, err := realtime.OpenChannelWithHub(ctxA, hub, "notes-sync")
	if err != nil {
		t.Fatalf("OpenChannelWithHub A error: %v", err)
	}
	defer busA.Close()
	busB, err := realtime.OpenChannelWithHub(ctxB, hub, "notes-sync")
	if err != nil {
		t.Fatalf("OpenChannelWithHub B error: %v", err)
	}
	defer busB.Close()

	less := func(a, b colNote) bool { return a.ID < b.ID }
	colA := NewCollection(ctxA, dbA, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Less:  less,
		Bus:   busA,
	})
	colB := NewCollection(ctxB, dbB, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Less:  less,
		Bus:   busB,
	})

	// Concurrent writes from both tabs must not lose each other's items.
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 5; i++ {
			id := "a-" + strconv.Itoa(i)
			colA.Put(colNote{ID: id, Title: "From A " + id, UpdatedAt: int64(i + 1)})
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 5; i++ {
			id := "b-" + strconv.Itoa(i)
			colB.Put(colNote{ID: id, Title: "From B " + id, UpdatedAt: int64(i + 1)})
		}
	}()
	close(start)
	wg.Wait()

	// Drain both queues twice so cross-triggered reloads finish deterministically.
	for i := 0; i < 2; i++ {
		if err := colA.Flush(ctxA); err != nil {
			t.Fatalf("colA.Flush(%d) error: %v", i, err)
		}
		if err := colB.Flush(ctxB); err != nil {
			t.Fatalf("colB.Flush(%d) error: %v", i, err)
		}
	}

	gotA := colA.List().PeekAll()
	gotB := colB.List().PeekAll()
	if len(gotA) != 10 {
		t.Fatalf("Tab A has %d items (%+v), want 10", len(gotA), gotA)
	}
	if len(gotB) != 10 {
		t.Fatalf("Tab B has %d items (%+v), want 10", len(gotB), gotB)
	}
	for i := range gotA {
		if gotA[i] != gotB[i] {
			t.Fatalf("mismatch at index %d: tabA=%+v tabB=%+v", i, gotA[i], gotB[i])
		}
	}

	// Update in Tab A propagates to Tab B automatically.
	colA.Put(colNote{ID: "a-0", Title: "Edited by A", UpdatedAt: 999})
	if err := colA.Flush(ctxA); err != nil {
		t.Fatal(err)
	}
	if err := colB.Flush(ctxB); err != nil {
		t.Fatal(err)
	}
	if itemB, ok := colB.List().PeekKey("a-0"); !ok || itemB.Title != "Edited by A" {
		t.Fatalf("Tab B did not receive Tab A update: got (%+v, %v)", itemB, ok)
	}

	// Delete in Tab B propagates to Tab A automatically.
	colB.Delete("b-4")
	if err := colB.Flush(ctxB); err != nil {
		t.Fatal(err)
	}
	if err := colA.Flush(ctxA); err != nil {
		t.Fatal(err)
	}
	if _, ok := colA.List().PeekKey("b-4"); ok {
		t.Fatal("Tab A still contains b-4 after Tab B delete")
	}
	if colA.List().PeekLen() != 9 || colB.List().PeekLen() != 9 {
		t.Fatalf("lengths after delete: A=%d B=%d, want 9", colA.List().PeekLen(), colB.List().PeekLen())
	}
}

func TestCollectionChannelOptionAndCleanup(t *testing.T) {
	mgr := NewMemoryManager()
	chName := "collection-channel-sync-" + t.Name()

	ctxA, ownerA := rx.NewRootContext(WithManager(context.Background(), mgr))
	ctxB, ownerB := rx.NewRootContext(WithManager(context.Background(), mgr))

	dbA := openNoteTestDB(t, ctxA, "chan_sync_db")
	dbB := openNoteTestDB(t, ctxB, "chan_sync_db")

	colA := NewCollection(ctxA, dbA, CollectionOptions[colNote]{
		Store:   "notes",
		Codec:   colNoteCodec{},
		Key:     func(n colNote) string { return n.ID },
		Channel: chName,
	})
	colB := NewCollection(ctxB, dbB, CollectionOptions[colNote]{
		Store:   "notes",
		Codec:   colNoteCodec{},
		Key:     func(n colNote) string { return n.ID },
		Channel: chName,
	})

	colA.Put(colNote{ID: "x1", Title: "Via Channel", UpdatedAt: 1})
	if err := colA.Flush(ctxA); err != nil {
		t.Fatal(err)
	}
	if err := colB.Flush(ctxB); err != nil {
		t.Fatal(err)
	}

	if got, ok := colB.List().PeekKey("x1"); !ok || got.Title != "Via Channel" {
		t.Fatalf("Tab B via opts.Channel got (%+v, %v), want Title='Via Channel'", got, ok)
	}

	// Disposing ownerB closes colB's channel & queue cleanly without breaking colA.
	ownerB.Dispose()
	colA.Put(colNote{ID: "x2", Title: "After B Disposed", UpdatedAt: 2})
	if err := colA.Flush(ctxA); err != nil {
		t.Fatal(err)
	}
	ownerA.Dispose()
}

func TestCollectionSharedQueueUnsortedAndErrors(t *testing.T) {
	ctx := testCtx(t)
	db := openNoteTestDB(t, ctx, "shared_queue_db")

	sharedQ := NewWriteQueue(ctx)
	defer sharedQ.Close()

	// Unsorted built-in string collection using shared WriteQueue (no custom codec).
	col := NewCollection(ctx, db, CollectionOptions[string]{
		Store: "notes",
		Key:   func(s string) string { return s },
		Queue: sharedQ,
	})

	col.Put("first")
	col.Put("second")
	col.Put("first") // in-place update without Less
	if err := col.Flush(ctx); err != nil {
		t.Fatalf("Flush error: %v", err)
	}
	all := col.List().PeekAll()
	if len(all) != 2 || all[0] != "first" || all[1] != "second" {
		t.Fatalf("unsorted collection got %v, want [first second]", all)
	}

	// Closing collection must not close the caller-owned shared queue.
	col.Close()
	if err := sharedQ.Flush(ctx); err != nil {
		t.Fatalf("shared queue should remain open after col.Close(), got %v", err)
	}

	// Error paths: missing store and closed DB.
	badCol := NewCollection(ctx, db, CollectionOptions[string]{
		Store: "does_not_exist",
		Key:   func(s string) string { return s },
	})
	if err := badCol.Load(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load missing store = %v, want ErrNotFound", err)
	}
	if err := badCol.Err().Peek(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Err() after missing store Load = %v, want ErrNotFound", err)
	}

	putErrCh := make(chan error, 1)
	badCol.Put("k", func(err error) { putErrCh <- err })
	if err := <-putErrCh; !errors.Is(err, ErrNotFound) {
		t.Fatalf("Put missing store onDone = %v, want ErrNotFound", err)
	}

	// Already-closed collection triggers onDone(ErrClosed) synchronously.
	closedCtx, cancel := context.WithCancel(ctx)
	cancel()
	closedCol := NewCollection(closedCtx, db, CollectionOptions[string]{
		Store: "notes",
		Key:   func(s string) string { return s },
	})
	var gotClosedErr error
	closedCol.Put("k", func(err error) { gotClosedErr = err })
	if !errors.Is(gotClosedErr, ErrClosed) {
		t.Fatalf("Put on closed collection got %v, want ErrClosed", gotClosedErr)
	}
	var gotDelErr error
	closedCol.Delete("k", func(err error) { gotDelErr = err })
	if !errors.Is(gotDelErr, ErrClosed) {
		t.Fatalf("Delete on closed collection got %v, want ErrClosed", gotDelErr)
	}
}

func TestCollectionNoGoroutineLeakOnDispose(t *testing.T) {
	before := runtime.NumGoroutine()
	mgr := NewMemoryManager()
	for i := 0; i < 10; i++ {
		ctx, owner := rx.NewRootContext(WithManager(context.Background(), mgr))
		db := openNoteTestDB(t, ctx, "leak_db_"+strconv.Itoa(i))
		col := NewCollection(ctx, db, CollectionOptions[string]{
			Store:   "notes",
			Key:     func(s string) string { return s },
			Channel: "leak-ch-" + strconv.Itoa(i),
		})
		col.Put("a")
		_ = col.Flush(ctx)
		owner.Dispose()
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= before+2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("goroutine count grew from %d to %d after disposing 10 collections", before, runtime.NumGoroutine())
}
