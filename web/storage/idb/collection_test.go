//go:build !js || !wasm

package idb

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	if col.IsLoading(rx.Untracked()) {
		t.Fatal("expected Loading=false after Load completes")
	}
	if err := col.Err(rx.Untracked()); err != nil {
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
	if _, exists := col.List().Peek("n3"); exists {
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
	if itemB, ok := colB.List().Peek("a-0"); !ok || itemB.Title != "Edited by A" {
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
	if _, ok := colA.List().Peek("b-4"); ok {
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

	if got, ok := colB.List().Peek("x1"); !ok || got.Title != "Via Channel" {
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
	if err := badCol.Err(rx.Untracked()); !errors.Is(err, ErrNotFound) {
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
	synctest.Test(t, func(t *testing.T) {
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
	})
}

func TestCollectionFailedPutAndDeleteRollbackList(t *testing.T) {
	ctx := testCtx(t)
	db := openNoteTestDB(t, ctx, "rollback_db")

	if err := Put(ctx, db, "notes", "n1", colNote{ID: "n1", Title: "Original", UpdatedAt: 10}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}

	col := NewCollection(ctx, db, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
	})
	if err := col.Load(ctx); err != nil {
		t.Fatal(err)
	}

	// Close the underlying DB so subsequent Put and Delete writes fail.
	_ = db.Close()

	// 1. Failed Put of a new item must roll back optimistically added entry.
	putNewDone := make(chan error, 1)
	col.Put(colNote{ID: "n2", Title: "Ghost", UpdatedAt: 20}, func(err error) {
		putNewDone <- err
	})
	if err := <-putNewDone; !errors.Is(err, ErrClosed) {
		t.Fatalf("failed new Put err = %v, want ErrClosed", err)
	}
	if _, exists := col.List().Peek("n2"); exists {
		t.Fatal("failed Put left ghost item n2 in List()")
	}

	// 2. Failed Put updating an existing item must roll back to persisted value.
	putUpdDone := make(chan error, 1)
	col.Put(colNote{ID: "n1", Title: "Mutated", UpdatedAt: 30}, func(err error) {
		putUpdDone <- err
	})
	if err := <-putUpdDone; !errors.Is(err, ErrClosed) {
		t.Fatalf("failed update Put err = %v, want ErrClosed", err)
	}
	if got, ok := col.List().Peek("n1"); !ok || got.Title != "Original" {
		t.Fatalf("failed update Put left List() = (%+v, %v), want Original", got, ok)
	}

	// 3. Failed Delete of an existing item must restore the item in List().
	delDone := make(chan error, 1)
	col.Delete("n1", func(err error) {
		delDone <- err
	})
	if err := <-delDone; !errors.Is(err, ErrClosed) {
		t.Fatalf("failed Delete err = %v, want ErrClosed", err)
	}
	if got, ok := col.List().Peek("n1"); !ok || got.Title != "Original" {
		t.Fatalf("failed Delete did not restore n1 in List(): got (%+v, %v)", got, ok)
	}
}

func TestCollectionQueueClosedBeforeQueuedJobRuns(t *testing.T) {
	ctx := testCtx(t)
	db := openNoteTestDB(t, ctx, "queued_close_db")

	if err := Put(ctx, db, "notes", "n1", colNote{ID: "n1", Title: "Keep", UpdatedAt: 1}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}

	sharedQ := NewWriteQueue(ctx)
	col := NewCollection(ctx, db, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Queue: sharedQ,
	})
	if err := col.Load(ctx); err != nil {
		t.Fatal(err)
	}

	// Block the shared queue worker on a sentinel job so subsequent Collection
	// operations remain queued (unstarted) when the queue closes.
	started := make(chan struct{})
	release := make(chan struct{})
	sharedQ.Enqueue(func(_ context.Context) error {
		close(started)
		<-release
		return nil
	})
	<-started

	putDone := make(chan error, 1)
	col.Put(colNote{ID: "n2", Title: "Unstarted", UpdatedAt: 2}, func(err error) {
		putDone <- err
	})
	delDone := make(chan error, 1)
	col.Delete("n1", func(err error) {
		delDone <- err
	})

	// Close the queue before the queued Put/Delete jobs can run.
	sharedQ.Close()
	close(release)

	select {
	case err := <-putDone:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("unstarted Put onDone = %v, want ErrClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unstarted Put onDone after queue Close")
	}

	select {
	case err := <-delDone:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("unstarted Delete onDone = %v, want ErrClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unstarted Delete onDone after queue Close")
	}

	if !errors.Is(col.Err(rx.Untracked()), ErrClosed) {
		t.Fatalf("col.Err() = %v, want ErrClosed", col.Err(rx.Untracked()))
	}
	if _, exists := col.List().Peek("n2"); exists {
		t.Fatal("unstarted Put n2 was not rolled back from List()")
	}
	if got, ok := col.List().Peek("n1"); !ok || got.Title != "Keep" {
		t.Fatalf("unstarted Delete n1 was not rolled back in List(): got (%+v, %v)", got, ok)
	}
}

func TestOpenWithFallbackExcludesVersionError(t *testing.T) {
	mgr := NewMemoryManager()
	ctx, owner := rx.NewRootContext(WithManager(context.Background(), mgr))
	defer owner.Dispose()

	mgr.SetOpenError(ErrVersion)
	if _, degraded, err := OpenWithFallback(ctx, "ver_err_db", OpenOpts{}); !errors.Is(err, ErrVersion) || degraded {
		t.Fatalf("OpenWithFallback(ErrVersion) = (degraded=%v, err=%v), want (false, ErrVersion)", degraded, err)
	}

	verErr := errors.New("idb: VersionError: requested version lower than existing")
	mgr.SetOpenError(verErr)
	if _, degraded, err := OpenWithFallback(ctx, "ver_str_db", OpenOpts{}); !errors.Is(err, verErr) || degraded {
		t.Fatalf("OpenWithFallback(VersionError) = (degraded=%v, err=%v), want (false, VersionError)", degraded, err)
	}

	if isFallbackOpenError(browserOpenError{err: ErrVersion}) {
		t.Fatal("isFallbackOpenError must return false for wrapped ErrVersion")
	}
	if isFallbackOpenError(browserOpenError{err: verErr}) {
		t.Fatal("isFallbackOpenError must return false for wrapped VersionError")
	}
}

type failingColNoteCodec struct {
	failTitle string
	err       error
}

func (f failingColNoteCodec) Encode(n colNote) ([]byte, error) {
	if n.Title == f.failTitle {
		return nil, f.err
	}
	return (colNoteCodec{}).Encode(n)
}

func (f failingColNoteCodec) Decode(data []byte) (colNote, error) {
	return (colNoteCodec{}).Decode(data)
}

func TestCollectionPutManyAndDeleteMany(t *testing.T) {
	// 1. Nil receiver and empty slice edge cases.
	var nilCol *Collection[colNote]
	var nilPutErr, nilDelErr error
	nilCol.PutMany([]colNote{{ID: "x"}}, func(err error) { nilPutErr = err })
	if !errors.Is(nilPutErr, ErrClosed) {
		t.Fatalf("nil PutMany err = %v, want ErrClosed", nilPutErr)
	}
	nilCol.DeleteMany([]string{"x"}, func(err error) { nilDelErr = err })
	if !errors.Is(nilDelErr, ErrClosed) {
		t.Fatalf("nil DeleteMany err = %v, want ErrClosed", nilDelErr)
	}

	mgr := NewMemoryManager()
	hub := realtime.NewBroadcastHub()

	ctxA, ownerA := rx.NewRootContext(WithManager(context.Background(), mgr))
	defer ownerA.Dispose()
	ctxB, ownerB := rx.NewRootContext(WithManager(context.Background(), mgr))
	defer ownerB.Dispose()
	ctxSpy, ownerSpy := rx.NewRootContext(context.Background())
	defer ownerSpy.Dispose()

	dbA := openNoteTestDB(t, ctxA, "bulk_notes_db")
	dbB := openNoteTestDB(t, ctxB, "bulk_notes_db")

	busA, err := realtime.OpenChannelWithHub(ctxA, hub, "bulk-sync")
	if err != nil {
		t.Fatalf("OpenChannelWithHub A: %v", err)
	}
	defer busA.Close()
	busB, err := realtime.OpenChannelWithHub(ctxB, hub, "bulk-sync")
	if err != nil {
		t.Fatalf("OpenChannelWithHub B: %v", err)
	}
	defer busB.Close()
	busSpy, err := realtime.OpenChannelWithHub(ctxSpy, hub, "bulk-sync")
	if err != nil {
		t.Fatalf("OpenChannelWithHub Spy: %v", err)
	}
	defer busSpy.Close()

	var spyMu sync.Mutex
	var spyMsgs []string
	busSpy.OnMessage(func(data []byte) {
		spyMu.Lock()
		spyMsgs = append(spyMsgs, string(data))
		spyMu.Unlock()
	})
	resetSpy := func() []string {
		spyMu.Lock()
		defer spyMu.Unlock()
		cp := append([]string(nil), spyMsgs...)
		spyMsgs = nil
		return cp
	}

	lessDesc := func(a, b colNote) bool { return a.UpdatedAt > b.UpdatedAt }
	colA := NewCollection(ctxA, dbA, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Equal: func(a, b colNote) bool { return a == b },
		Less:  lessDesc,
		Bus:   busA,
	})
	colB := NewCollection(ctxB, dbB, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Equal: func(a, b colNote) bool { return a == b },
		Less:  lessDesc,
		Bus:   busB,
	})

	// Empty PutMany / DeleteMany call onDone(nil) immediately with zero notifications.
	emptyPutCalled := false
	colA.PutMany(nil, func(err error) {
		if err != nil {
			t.Fatalf("empty PutMany err = %v", err)
		}
		emptyPutCalled = true
	})
	if !emptyPutCalled {
		t.Fatal("empty PutMany did not invoke onDone synchronously")
	}
	emptyDelCalled := false
	colA.DeleteMany(nil, func(err error) {
		if err != nil {
			t.Fatalf("empty DeleteMany err = %v", err)
		}
		emptyDelCalled = true
	})
	if !emptyDelCalled {
		t.Fatal("empty DeleteMany did not invoke onDone synchronously")
	}
	if msgs := resetSpy(); len(msgs) != 0 {
		t.Fatalf("empty PutMany/DeleteMany emitted broadcasts: %v", msgs)
	}

	// 2. Bulk PutMany with duplicate key (last wins), sorted order, single broadcast,
	//    persistence in IDB, and cross-tab sync.
	putManyDone := make(chan error, 1)
	colA.PutMany([]colNote{
		{ID: "n1", Title: "One", UpdatedAt: 10},
		{ID: "n2", Title: "Two-Old", UpdatedAt: 20},
		{ID: "n3", Title: "Three", UpdatedAt: 30},
		{ID: "n2", Title: "Two-Win", UpdatedAt: 50}, // duplicate key: last wins
		{ID: "n4", Title: "Four", UpdatedAt: 40},
	}, func(err error) { putManyDone <- err })

	// Optimistic list is immediately sorted & deduplicated.
	opt := colA.List().PeekAll()
	if len(opt) != 4 || opt[0].ID != "n2" || opt[0].Title != "Two-Win" || opt[1].ID != "n4" || opt[2].ID != "n3" || opt[3].ID != "n1" {
		t.Fatalf("optimistic PutMany list = %+v, want [n2(Two-Win) n4 n3 n1]", opt)
	}
	if err := <-putManyDone; err != nil {
		t.Fatalf("PutMany onDone err = %v", err)
	}
	if err := colB.Flush(ctxB); err != nil {
		t.Fatalf("colB.Flush after PutMany: %v", err)
	}

	// Verify single broadcast notification.
	if msgs := resetSpy(); len(msgs) != 1 || msgs[0] != "put-many" {
		t.Fatalf("PutMany broadcasts = %v, want [put-many]", msgs)
	}

	// Verify persistence in IDB directly.
	for _, want := range []colNote{
		{ID: "n1", Title: "One", UpdatedAt: 10},
		{ID: "n2", Title: "Two-Win", UpdatedAt: 50},
		{ID: "n3", Title: "Three", UpdatedAt: 30},
		{ID: "n4", Title: "Four", UpdatedAt: 40},
	} {
		got, found, err := Get[colNote](ctxA, dbA, "notes", want.ID, colNoteCodec{})
		if err != nil || !found || got != want {
			t.Fatalf("IDB Get(%q) = (%+v, %v, %v), want %+v", want.ID, got, found, err, want)
		}
	}

	// Verify cross-tab sync in Tab B.
	gotB := colB.List().PeekAll()
	if len(gotB) != 4 || gotB[0].ID != "n2" || gotB[0].Title != "Two-Win" || gotB[1].ID != "n4" || gotB[2].ID != "n3" || gotB[3].ID != "n1" {
		t.Fatalf("Tab B after PutMany = %+v, want [n2(Two-Win) n4 n3 n1]", gotB)
	}

	// 3. Bulk DeleteMany (with duplicate IDs), single broadcast, persistence, cross-tab sync.
	delManyDone := make(chan error, 1)
	colA.DeleteMany([]string{"n2", "n4", "n2"}, func(err error) { delManyDone <- err })
	optAfterDel := colA.List().PeekAll()
	if len(optAfterDel) != 2 || optAfterDel[0].ID != "n3" || optAfterDel[1].ID != "n1" {
		t.Fatalf("optimistic DeleteMany list = %+v, want [n3 n1]", optAfterDel)
	}
	if err := <-delManyDone; err != nil {
		t.Fatalf("DeleteMany onDone err = %v", err)
	}
	if err := colB.Flush(ctxB); err != nil {
		t.Fatalf("colB.Flush after DeleteMany: %v", err)
	}
	if msgs := resetSpy(); len(msgs) != 1 || msgs[0] != "del-many" {
		t.Fatalf("DeleteMany broadcasts = %v, want [del-many]", msgs)
	}
	for _, deletedID := range []string{"n2", "n4"} {
		if _, found, err := Get[colNote](ctxA, dbA, "notes", deletedID, colNoteCodec{}); err != nil || found {
			t.Fatalf("IDB Get(%q) after DeleteMany = (found=%v, err=%v), want not found", deletedID, found, err)
		}
	}
	gotBAfterDel := colB.List().PeekAll()
	if len(gotBAfterDel) != 2 || gotBAfterDel[0].ID != "n3" || gotBAfterDel[1].ID != "n1" {
		t.Fatalf("Tab B after DeleteMany = %+v, want [n3 n1]", gotBAfterDel)
	}

	// 4. Unsorted PutMany preserves earliest insertSeq when deduplicating duplicate keys.
	unsortedDB := openNoteTestDB(t, ctxA, "bulk_unsorted_db")
	unsortedCol := NewCollection(ctxA, unsortedDB, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
	})
	unsortedCol.PutMany([]colNote{
		{ID: "first", Title: "v1", UpdatedAt: 1},
		{ID: "second", Title: "v1", UpdatedAt: 2},
		{ID: "first", Title: "v2", UpdatedAt: 3},
	})
	uOpt := unsortedCol.List().PeekAll()
	if len(uOpt) != 2 || uOpt[0].ID != "first" || uOpt[0].Title != "v2" || uOpt[1].ID != "second" {
		t.Fatalf("unsorted PutMany dedupe order = %+v, want [first(v2) second(v1)]", uOpt)
	}
	if err := unsortedCol.Flush(ctxA); err != nil {
		t.Fatalf("unsorted Flush: %v", err)
	}

	// 5. Rollback on WriteTx error preserves newer concurrent Put.
	errCodecBoom := errors.New("codec boom")
	rbDB := openNoteTestDB(t, ctxA, "bulk_rollback_db")
	if err := Put(ctxA, rbDB, "notes", "existing", colNote{ID: "existing", Title: "Keep", UpdatedAt: 5}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}
	rbQ := NewWriteQueue(ctxA)
	defer rbQ.Close()
	rbCol := NewCollection(ctxA, rbDB, CollectionOptions[colNote]{
		Store: "notes",
		Codec: failingColNoteCodec{failTitle: "FAIL_ENCODE", err: errCodecBoom},
		Key:   func(n colNote) string { return n.ID },
		Less:  lessDesc,
		Queue: rbQ,
	})
	if err := rbCol.Load(ctxA); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	rbQ.Enqueue(func(_ context.Context) error {
		close(started)
		<-release
		return nil
	})
	<-started

	batchErrCh := make(chan error, 1)
	rbCol.PutMany([]colNote{
		{ID: "k1", Title: "batch-k1", UpdatedAt: 100},
		{ID: "k2", Title: "FAIL_ENCODE", UpdatedAt: 90},
		{ID: "k3", Title: "batch-k3", UpdatedAt: 80},
	}, func(err error) { batchErrCh <- err })

	// Queue a newer concurrent Put for k1 before PutMany finishes.
	newerErrCh := make(chan error, 1)
	rbCol.Put(colNote{ID: "k1", Title: "newer-k1", UpdatedAt: 110}, func(err error) {
		newerErrCh <- err
	})

	close(release)

	if err := <-batchErrCh; !errors.Is(err, errCodecBoom) {
		t.Fatalf("failed PutMany err = %v, want errCodecBoom", err)
	}
	if err := <-newerErrCh; err != nil {
		t.Fatalf("concurrent newer Put err = %v, want nil", err)
	}

	// k2 and k3 must be rolled back (and absent from IDB), while k1(newer-k1) and existing remain.
	rbList := rbCol.List().PeekAll()
	if len(rbList) != 2 || rbList[0].ID != "k1" || rbList[0].Title != "newer-k1" || rbList[1].ID != "existing" {
		t.Fatalf("after PutMany rollback + concurrent Put, List = %+v, want [k1(newer-k1) existing]", rbList)
	}
	for _, absent := range []string{"k2", "k3"} {
		if _, found, err := Get[colNote](ctxA, rbDB, "notes", absent, colNoteCodec{}); err != nil || found {
			t.Fatalf("rolled-back PutMany item %q persisted in IDB: found=%v err=%v", absent, found, err)
		}
	}
	if gotK1, found, err := Get[colNote](ctxA, rbDB, "notes", "k1", colNoteCodec{}); err != nil || !found || gotK1.Title != "newer-k1" {
		t.Fatalf("IDB Get(k1) = (%+v, %v, %v), want newer-k1", gotK1, found, err)
	}

	// 6. DeleteMany rollback on error preserves newer concurrent Put until that Put resolves.
	started2 := make(chan struct{})
	release2 := make(chan struct{})
	rbQ.Enqueue(func(_ context.Context) error {
		close(started2)
		<-release2
		return nil
	})
	<-started2

	delRbErrCh := make(chan error, 1)
	var listAtDelRollback []colNote
	rbCol.DeleteMany([]string{"k1", "existing"}, func(err error) {
		listAtDelRollback = rbCol.List().PeekAll()
		delRbErrCh <- err
	})
	putDuringDelErrCh := make(chan error, 1)
	rbCol.Put(colNote{ID: "k1", Title: "after-del-put", UpdatedAt: 120}, func(err error) {
		putDuringDelErrCh <- err
	})

	// Close DB so both queued ops fail.
	_ = rbDB.Close()
	close(release2)

	if err := <-delRbErrCh; !errors.Is(err, ErrClosed) {
		t.Fatalf("failed DeleteMany err = %v, want ErrClosed", err)
	}
	// At the moment DeleteMany rolled back, existing was restored while k1 kept the newer pending Put.
	if len(listAtDelRollback) != 2 || listAtDelRollback[0].ID != "k1" || listAtDelRollback[0].Title != "after-del-put" || listAtDelRollback[1].ID != "existing" {
		t.Fatalf("List at DeleteMany rollback = %+v, want [k1(after-del-put) existing]", listAtDelRollback)
	}
	if err := <-putDuringDelErrCh; !errors.Is(err, ErrClosed) {
		t.Fatalf("failed subsequent Put err = %v, want ErrClosed", err)
	}
	// After subsequent Put also fails, k1 rolls back to persisted newer-k1.
	finalRb := rbCol.List().PeekAll()
	if len(finalRb) != 2 || finalRb[0].ID != "k1" || finalRb[0].Title != "newer-k1" || finalRb[1].ID != "existing" {
		t.Fatalf("final List after both rollbacks = %+v, want [k1(newer-k1) existing]", finalRb)
	}
}

func TestCollectionPutManyPerformanceAndLinearity(t *testing.T) {
	ctx := testCtx(t)

	// 1. Insert 4,000 items via PutMany (sorted) and verify correctness + near-linear runtime.
	dbBulk := openNoteTestDB(t, ctx, "perf_put_many_db")
	lessDesc := func(a, b colNote) bool {
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt > b.UpdatedAt
		}
		return a.ID < b.ID
	}
	bulkCol := NewCollection(ctx, dbBulk, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Equal: func(a, b colNote) bool { return a == b },
		Less:  lessDesc,
	})

	const bulkN = 4000
	// timeBulk runs PutMany and DeleteMany of half the items on a fresh store of
	// n items. checkGrowth uses it when a run is slow, to tell a busy machine
	// from work that grows with the square of n.
	timeBulk := func(n int) (put, del time.Duration) {
		db := openNoteTestDB(t, ctx, "perf_growth_db_"+strconv.Itoa(n))
		col := NewCollection(ctx, db, CollectionOptions[colNote]{
			Store: "notes", Codec: colNoteCodec{}, Less: lessDesc,
			Key:   func(n colNote) string { return n.ID },
			Equal: func(a, b colNote) bool { return a == b },
		})
		notes, ids := make([]colNote, n), []string(nil)
		for i := range notes {
			notes[i] = colNote{ID: "item-" + strconv.Itoa(i), UpdatedAt: int64((i*7919 + 17) % n)}
			if i%2 == 0 {
				ids = append(ids, notes[i].ID)
			}
		}
		start := time.Now()
		col.PutMany(notes)
		if err := col.Flush(ctx); err != nil {
			t.Fatalf("growth PutMany(%d) Flush: %v", n, err)
		}
		put = time.Since(start)
		start = time.Now()
		col.DeleteMany(ids)
		if err := col.Flush(ctx); err != nil {
			t.Fatalf("growth DeleteMany(%d) Flush: %v", n, err)
		}
		return put, time.Since(start)
	}
	checkGrowth := func(op string, got time.Duration, pick func(put, del time.Duration) time.Duration) {
		t.Helper()
		if got < time.Second {
			return
		}
		// Eight times the items: linear work takes about 8 times as long,
		// quadratic work 64 times.
		small := pick(timeBulk(bulkN / 8))
		if large := pick(timeBulk(bulkN)); large > 32*small {
			t.Fatalf("%s took %v; %d items took %v and %d took %v, want near-linear growth", op, got, bulkN, large, bulkN/8, small)
		}
	}
	items := make([]colNote, bulkN)
	for i := 0; i < bulkN; i++ {
		// Scrambled timestamp order so sorting does real work.
		ts := int64((i*7919 + 17) % bulkN)
		items[i] = colNote{
			ID:        "item-" + strconv.Itoa(i),
			Title:     "Note " + strconv.Itoa(i),
			UpdatedAt: ts,
		}
	}

	startBulk := time.Now()
	bulkCol.PutMany(items)
	if err := bulkCol.Flush(ctx); err != nil {
		t.Fatalf("PutMany Flush error: %v", err)
	}
	bulkElapsed := time.Since(startBulk)
	checkGrowth("PutMany + Flush", bulkElapsed, func(put, _ time.Duration) time.Duration { return put })

	gotBulk := bulkCol.List().PeekAll()
	if len(gotBulk) != bulkN {
		t.Fatalf("PutMany len = %d, want %d", len(gotBulk), bulkN)
	}
	for i := 1; i < len(gotBulk); i++ {
		if lessDesc(gotBulk[i], gotBulk[i-1]) {
			t.Fatalf("PutMany list not sorted at %d: prev=%+v cur=%+v", i, gotBulk[i-1], gotBulk[i])
		}
	}
	var dbCount int
	if err := dbBulk.ReadTx(ctx, []string{"notes"}, func(tx *Tx) error {
		Then(tx, Count(tx, "notes"), func(n int) error {
			dbCount = n
			return nil
		})
		return nil
	}); err != nil {
		t.Fatalf("Count after PutMany: %v", err)
	}
	if dbCount != bulkN {
		t.Fatalf("IDB record count = %d, want %d", dbCount, bulkN)
	}

	// Bulk delete 2,000 items via DeleteMany and verify compaction + sorted order.
	delIDs := make([]string, 0, bulkN/2)
	for i := 0; i < bulkN; i += 2 {
		delIDs = append(delIDs, "item-"+strconv.Itoa(i))
	}
	startDelMany := time.Now()
	bulkCol.DeleteMany(delIDs)
	if err := bulkCol.Flush(ctx); err != nil {
		t.Fatalf("DeleteMany Flush error: %v", err)
	}
	checkGrowth("DeleteMany + Flush", time.Since(startDelMany), func(_, del time.Duration) time.Duration { return del })
	gotAfterDelMany := bulkCol.List().PeekAll()
	if len(gotAfterDelMany) != bulkN/2 {
		t.Fatalf("after DeleteMany len = %d, want %d", len(gotAfterDelMany), bulkN/2)
	}
	for i := 1; i < len(gotAfterDelMany); i++ {
		if lessDesc(gotAfterDelMany[i], gotAfterDelMany[i-1]) {
			t.Fatalf("after DeleteMany list not sorted at %d", i)
		}
	}

	// 2. Verify 2,000 sequential Put calls with Less != nil stay fast and exact.
	const seqN = 2000
	dbSorted := openNoteTestDB(t, ctx, "perf_seq_sorted_db")
	sortedCol := NewCollection(ctx, dbSorted, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Equal: func(a, b colNote) bool { return a == b },
		Less:  func(a, b colNote) bool { return a.UpdatedAt < b.UpdatedAt },
	})
	startSorted := time.Now()
	for i := 0; i < seqN; i++ {
		ts := int64((i*1009 + 3) % seqN)
		sortedCol.Put(colNote{
			ID:        "s-" + strconv.Itoa(i),
			Title:     "S " + strconv.Itoa(i),
			UpdatedAt: ts,
		})
	}
	// Also exercise in-place O(1) update (unchanged sort position) and move-left / move-right updates.
	sortedCol.Put(colNote{ID: "s-0", Title: "S 0 updated same pos", UpdatedAt: 3})
	sortedCol.Put(colNote{ID: "s-1", Title: "S 1 moved to front", UpdatedAt: -10})
	sortedCol.Put(colNote{ID: "s-2", Title: "S 2 moved to back", UpdatedAt: seqN + 10})
	sortedPutElapsed := time.Since(startSorted)
	if sortedPutElapsed >= 10*time.Second { // generous: a loaded CI machine is slow
		t.Fatalf("2,000 sequential sorted Puts took %v, want < 10s", sortedPutElapsed)
	}

	gotSorted := sortedCol.List().PeekAll()
	if len(gotSorted) != seqN {
		t.Fatalf("sorted seq Put len = %d, want %d", len(gotSorted), seqN)
	}
	if gotSorted[0].ID != "s-1" || gotSorted[seqN-1].ID != "s-2" {
		t.Fatalf("sorted seq Put extremes = (first=%+v, last=%+v), want s-1 and s-2", gotSorted[0], gotSorted[seqN-1])
	}
	for i := 1; i < len(gotSorted); i++ {
		if gotSorted[i].UpdatedAt < gotSorted[i-1].UpdatedAt {
			t.Fatalf("sorted seq Put out of order at %d: %d < %d", i, gotSorted[i].UpdatedAt, gotSorted[i-1].UpdatedAt)
		}
	}
	if err := sortedCol.Flush(ctx); err != nil {
		t.Fatalf("sortedCol.Flush: %v", err)
	}
	// Reload from IDB and confirm exact match with incremental list.
	if err := sortedCol.Reload(ctx); err != nil {
		t.Fatalf("sortedCol.Reload: %v", err)
	}
	reloadedSorted := sortedCol.List().PeekAll()
	if len(reloadedSorted) != seqN || reloadedSorted[0].ID != "s-1" || reloadedSorted[seqN-1].ID != "s-2" {
		t.Fatalf("reloaded sorted mismatch: len=%d first=%+v last=%+v", len(reloadedSorted), reloadedSorted[0], reloadedSorted[seqN-1])
	}

	// 3. Verify 2,000 sequential Put calls with Less == nil stay fast and exact.
	dbUnsorted := openNoteTestDB(t, ctx, "perf_seq_unsorted_db")
	unsortedCol := NewCollection(ctx, dbUnsorted, CollectionOptions[colNote]{
		Store: "notes",
		Codec: colNoteCodec{},
		Key:   func(n colNote) string { return n.ID },
		Equal: func(a, b colNote) bool { return a == b },
	})
	startUnsorted := time.Now()
	for i := 0; i < seqN; i++ {
		unsortedCol.Put(colNote{
			ID:        "u-" + strconv.Itoa(i),
			Title:     "U " + strconv.Itoa(i),
			UpdatedAt: int64(i),
		})
	}
	// In-place update preserves insertion position.
	unsortedCol.Put(colNote{ID: "u-500", Title: "U 500 edited", UpdatedAt: 9999})
	unsortedPutElapsed := time.Since(startUnsorted)
	if unsortedPutElapsed >= 10*time.Second { // generous: a loaded CI machine is slow
		t.Fatalf("2,000 sequential unsorted Puts took %v, want < 10s", unsortedPutElapsed)
	}
	gotUnsorted := unsortedCol.List().PeekAll()
	if len(gotUnsorted) != seqN {
		t.Fatalf("unsorted seq Put len = %d, want %d", len(gotUnsorted), seqN)
	}
	if gotUnsorted[0].ID != "u-0" || gotUnsorted[500].ID != "u-500" || gotUnsorted[500].Title != "U 500 edited" || gotUnsorted[seqN-1].ID != "u-"+strconv.Itoa(seqN-1) {
		t.Fatalf("unsorted seq Put order/edit mismatch: [0]=%+v [500]=%+v [last]=%+v", gotUnsorted[0], gotUnsorted[500], gotUnsorted[seqN-1])
	}
	if err := unsortedCol.Flush(ctx); err != nil {
		t.Fatalf("unsortedCol.Flush: %v", err)
	}
}

func TestCollectionSingleCopyRollbackAccuracy(t *testing.T) {
	ctx := testCtx(t)
	errBoom := errors.New("encode boom")
	lessDesc := func(a, b colNote) bool {
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt > b.UpdatedAt
		}
		return a.ID < b.ID
	}

	// 1. Chained Put -> Put where 1st succeeds and 2nd fails restores 1st persisted
	//    value (NOT the older pre-chain value) in sorted order.
	db1 := openNoteTestDB(t, ctx, "single_copy_chain_db")
	if err := Put(ctx, db1, "notes", "n1", colNote{ID: "n1", Title: "V0", UpdatedAt: 10}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db1, "notes", "n2", colNote{ID: "n2", Title: "Other", UpdatedAt: 25}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}

	q1 := NewWriteQueue(ctx)
	defer q1.Close()
	col1 := NewCollection(ctx, db1, CollectionOptions[colNote]{
		Store: "notes",
		Codec: failingColNoteCodec{failTitle: "FAIL", err: errBoom},
		Key:   func(n colNote) string { return n.ID },
		Equal: func(a, b colNote) bool { return a == b },
		Less:  lessDesc,
		Queue: q1,
	})
	if err := col1.Load(ctx); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	q1.Enqueue(func(_ context.Context) error {
		close(started)
		<-release
		return nil
	})
	<-started

	put1Done := make(chan error, 1)
	col1.Put(colNote{ID: "n1", Title: "V1", UpdatedAt: 30}, func(err error) { put1Done <- err })
	put2Done := make(chan error, 1)
	col1.Put(colNote{ID: "n1", Title: "FAIL", UpdatedAt: 5}, func(err error) { put2Done <- err })

	// Optimistic list reflects the 2nd Put before queue drains.
	opt := col1.List().PeekAll()
	if len(opt) != 2 || opt[0].ID != "n2" || opt[1].ID != "n1" || opt[1].Title != "FAIL" {
		t.Fatalf("optimistic chained Put list = %+v, want [n2 n1(FAIL)]", opt)
	}

	close(release)
	if err := <-put1Done; err != nil {
		t.Fatalf("1st Put err = %v, want nil", err)
	}
	if err := <-put2Done; !errors.Is(err, errBoom) {
		t.Fatalf("2nd Put err = %v, want errBoom", err)
	}

	gotChain := col1.List().PeekAll()
	if len(gotChain) != 2 || gotChain[0].ID != "n1" || gotChain[0].Title != "V1" || gotChain[0].UpdatedAt != 30 || gotChain[1].ID != "n2" {
		t.Fatalf("after 2nd Put failure list = %+v, want [n1(V1,30) n2(Other,25)]", gotChain)
	}

	// 2. Put of a new key that fails removes it cleanly.
	// Hold the queue so the optimistic row is observable before the failing write
	// rolls it back on the worker goroutine.
	ghostStarted := make(chan struct{})
	ghostRelease := make(chan struct{})
	q1.Enqueue(func(_ context.Context) error {
		close(ghostStarted)
		<-ghostRelease
		return nil
	})
	<-ghostStarted
	newFailDone := make(chan error, 1)
	col1.Put(colNote{ID: "ghost", Title: "FAIL", UpdatedAt: 100}, func(err error) { newFailDone <- err })
	if _, ok := col1.List().Peek("ghost"); !ok {
		t.Fatal("expected ghost optimistically present before write fails")
	}
	close(ghostRelease)
	if err := <-newFailDone; !errors.Is(err, errBoom) {
		t.Fatalf("new key failed Put err = %v, want errBoom", err)
	}
	if _, ok := col1.List().Peek("ghost"); ok {
		t.Fatal("failed new key Put left ghost in List()")
	}

	// 3. Chained Delete (succeeds) -> Put (fails) keeps key deleted.
	startedDelPut := make(chan struct{})
	releaseDelPut := make(chan struct{})
	q1.Enqueue(func(_ context.Context) error {
		close(startedDelPut)
		<-releaseDelPut
		return nil
	})
	<-startedDelPut

	delOK := make(chan error, 1)
	col1.Delete("n2", func(err error) { delOK <- err })
	putFailAfterDel := make(chan error, 1)
	col1.Put(colNote{ID: "n2", Title: "FAIL", UpdatedAt: 99}, func(err error) { putFailAfterDel <- err })
	close(releaseDelPut)

	if err := <-delOK; err != nil {
		t.Fatalf("Delete(n2) err = %v, want nil", err)
	}
	if err := <-putFailAfterDel; !errors.Is(err, errBoom) {
		t.Fatalf("Put(n2, FAIL) err = %v, want errBoom", err)
	}
	if _, ok := col1.List().Peek("n2"); ok {
		t.Fatal("n2 should remain deleted after Delete succeeded and subsequent Put failed")
	}

	// 4. Chained Put (succeeds) -> Delete (fails) restores newly persisted item in sorted order.
	startedPutDel := make(chan struct{})
	releasePutDel := make(chan struct{})
	q1.Enqueue(func(_ context.Context) error {
		close(startedPutDel)
		<-releasePutDel
		return nil
	})
	<-startedPutDel

	putN3Done := make(chan error, 1)
	col1.Put(colNote{ID: "n3", Title: "PersistedN3", UpdatedAt: 40}, func(err error) { putN3Done <- err })
	// Close DB between Put(n3) and Delete(n3) via an intermediate queue job so Put succeeds and Delete fails.
	q1.Enqueue(func(_ context.Context) error {
		return db1.Close()
	})
	delN3Done := make(chan error, 1)
	col1.Delete("n3", func(err error) { delN3Done <- err })
	close(releasePutDel)

	if err := <-putN3Done; err != nil {
		t.Fatalf("Put(n3) err = %v, want nil", err)
	}
	if err := <-delN3Done; !errors.Is(err, ErrClosed) {
		t.Fatalf("Delete(n3) after close err = %v, want ErrClosed", err)
	}
	gotAfterDelFail := col1.List().PeekAll()
	if len(gotAfterDelFail) != 2 || gotAfterDelFail[0].ID != "n3" || gotAfterDelFail[0].Title != "PersistedN3" || gotAfterDelFail[1].ID != "n1" {
		t.Fatalf("after failed Delete(n3) list = %+v, want [n3(PersistedN3,40) n1(V1,30)]", gotAfterDelFail)
	}
	if len(col1.pending) != 0 {
		t.Fatalf("expected 0 pending entries after settlement, got %d", len(col1.pending))
	}

	// 5. Load during in-flight Put preserves optimistic edit and refreshes rollback base
	//    from the freshly loaded DB snapshot (both updated record and remotely deleted record).
	db2 := openNoteTestDB(t, ctx, "single_copy_load_overlay_db")
	if err := Put(ctx, db2, "notes", "k1", colNote{ID: "k1", Title: "Init", UpdatedAt: 10}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db2, "notes", "k2", colNote{ID: "k2", Title: "Keep", UpdatedAt: 20}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db2, "notes", "k4", colNote{ID: "k4", Title: "WillBeDeletedRemotely", UpdatedAt: 5}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}

	q2 := NewWriteQueue(ctx)
	defer q2.Close()
	col2 := NewCollection(ctx, db2, CollectionOptions[colNote]{
		Store: "notes",
		Codec: failingColNoteCodec{failTitle: "FAIL", err: errBoom},
		Key:   func(n colNote) string { return n.ID },
		Equal: func(a, b colNote) bool { return a == b },
		Less:  lessDesc,
		Queue: q2,
	})
	if err := col2.Load(ctx); err != nil {
		t.Fatal(err)
	}

	startedLoad := make(chan struct{})
	releaseLoad := make(chan struct{})
	q2.Enqueue(func(_ context.Context) error {
		close(startedLoad)
		<-releaseLoad
		return nil
	})
	<-startedLoad

	// Mutate DB directly to simulate another tab writing before Load runs.
	if err := Put(ctx, db2, "notes", "k1", colNote{ID: "k1", Title: "RemoteV2", UpdatedAt: 15}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db2, "notes", "k3", colNote{ID: "k3", Title: "RemoteAdded", UpdatedAt: 25}, colNoteCodec{}); err != nil {
		t.Fatal(err)
	}
	if err := Delete(ctx, db2, "notes", "k4"); err != nil {
		t.Fatal(err)
	}

	k1Done := make(chan error, 1)
	col2.Put(colNote{ID: "k1", Title: "FAIL", UpdatedAt: 50}, func(err error) { k1Done <- err })
	k4Done := make(chan error, 1)
	col2.Put(colNote{ID: "k4", Title: "FAIL", UpdatedAt: 45}, func(err error) { k4Done <- err })

	// Load while both Puts are still in flight.
	if err := col2.Load(ctx); err != nil {
		t.Fatalf("Load during in-flight Put error: %v", err)
	}
	duringLoad := col2.List().PeekAll()
	if len(duringLoad) != 4 ||
		duringLoad[0].ID != "k1" || duringLoad[0].Title != "FAIL" ||
		duringLoad[1].ID != "k4" || duringLoad[1].Title != "FAIL" ||
		duringLoad[2].ID != "k3" || duringLoad[2].Title != "RemoteAdded" ||
		duringLoad[3].ID != "k2" {
		t.Fatalf("during in-flight Load list = %+v, want [k1(FAIL,50) k4(FAIL,45) k3(RemoteAdded,25) k2(Keep,20)]", duringLoad)
	}

	// Release queue: both Puts fail and must roll back to the freshly loaded DB snapshot!
	close(releaseLoad)
	if err := <-k1Done; !errors.Is(err, errBoom) {
		t.Fatalf("k1 Put err = %v, want errBoom", err)
	}
	if err := <-k4Done; !errors.Is(err, errBoom) {
		t.Fatalf("k4 Put err = %v, want errBoom", err)
	}

	afterRb := col2.List().PeekAll()
	if len(afterRb) != 3 ||
		afterRb[0].ID != "k3" || afterRb[0].Title != "RemoteAdded" ||
		afterRb[1].ID != "k2" || afterRb[1].Title != "Keep" ||
		afterRb[2].ID != "k1" || afterRb[2].Title != "RemoteV2" || afterRb[2].UpdatedAt != 15 {
		t.Fatalf("after refreshed-base rollback list = %+v, want [k3(25) k2(20) k1(RemoteV2,15)]", afterRb)
	}
	if _, ok := col2.List().Peek("k4"); ok {
		t.Fatal("k4 should be absent after rollback because Load observed it deleted in DB")
	}
	if len(col2.pending) != 0 {
		t.Fatalf("expected 0 pending entries after settlement, got %d", len(col2.pending))
	}
}

type intTask struct {
	ID       int64
	Title    string
	Priority int
}

func intTaskCodec() Codec[intTask] {
	return RecordCodec[intTask](
		1,
		func(w *RecordWriter, t intTask) {
			w.Int64(t.ID).String(t.Title).Int64(int64(t.Priority))
		},
		func(r *RecordReader) (intTask, error) {
			return intTask{
				ID:       r.Int64(),
				Title:    r.String(),
				Priority: int(r.Int64()),
			}, r.Err()
		},
	)
}

func TestKeyedCollectionInt64CRUDAndCrossTabSync(t *testing.T) {
	// 1. Nil receiver edge cases.
	var nilCol *KeyedCollection[int64, intTask]
	if nilCol.List() != nil || nilCol.IsLoading(rx.Untracked()) || nilCol.Err(rx.Untracked()) != nil {
		t.Fatal("expected zero reads and a nil list on nil KeyedCollection")
	}
	if !errors.Is(nilCol.Load(context.Background()), ErrClosed) {
		t.Fatal("expected ErrClosed from nil Load")
	}
	var nilErr error
	nilCol.Put(intTask{ID: 1}, func(err error) { nilErr = err })
	if !errors.Is(nilErr, ErrClosed) {
		t.Fatalf("nil Put err = %v, want ErrClosed", nilErr)
	}
	nilCol.PutMany([]intTask{{ID: 1}}, func(err error) { nilErr = err })
	if !errors.Is(nilErr, ErrClosed) {
		t.Fatalf("nil PutMany err = %v, want ErrClosed", nilErr)
	}
	nilCol.Delete(1, func(err error) { nilErr = err })
	if !errors.Is(nilErr, ErrClosed) {
		t.Fatalf("nil Delete err = %v, want ErrClosed", nilErr)
	}
	nilCol.DeleteMany([]int64{1}, func(err error) { nilErr = err })
	if !errors.Is(nilErr, ErrClosed) {
		t.Fatalf("nil DeleteMany err = %v, want ErrClosed", nilErr)
	}

	mgr := NewMemoryManager()
	hub := realtime.NewBroadcastHub()
	codec := intTaskCodec()

	ctxA, ownerA := rx.NewRootContext(WithManager(context.Background(), mgr))
	defer ownerA.Dispose()
	ctxB, ownerB := rx.NewRootContext(WithManager(context.Background(), mgr))
	defer ownerB.Dispose()

	dbA := openNoteTestDB(t, ctxA, "int64_tasks_db")
	dbB := openNoteTestDB(t, ctxB, "int64_tasks_db")

	// Seed two records directly in IDB using stringified int64 keys.
	if err := Put(ctxA, dbA, "notes", "10", intTask{ID: 10, Title: "Seed Low", Priority: 1}, codec); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctxA, dbA, "notes", "20", intTask{ID: 20, Title: "Seed High", Priority: 5}, codec); err != nil {
		t.Fatal(err)
	}

	busA, err := realtime.OpenChannelWithHub(ctxA, hub, "int64-tasks-sync")
	if err != nil {
		t.Fatal(err)
	}
	defer busA.Close()
	busB, err := realtime.OpenChannelWithHub(ctxB, hub, "int64-tasks-sync")
	if err != nil {
		t.Fatal(err)
	}
	defer busB.Close()

	less := func(a, b intTask) bool {
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		return a.ID < b.ID
	}

	colA := NewKeyedCollection(ctxA, dbA, KeyedCollectionOptions[int64, intTask]{
		Store:     "notes",
		Codec:     codec,
		Key:       func(t intTask) int64 { return t.ID },
		FormatKey: func(id int64) string { return strconv.FormatInt(id, 10) },
		Equal:     func(a, b intTask) bool { return a == b },
		Less:      less,
		Bus:       busA,
	})
	// Omit FormatKey on colB to verify automatic int64 key formatting fallback.
	colB := NewKeyedCollection(ctxB, dbB, KeyedCollectionOptions[int64, intTask]{
		Store: "notes",
		Codec: codec,
		Key:   func(t intTask) int64 { return t.ID },
		Equal: func(a, b intTask) bool { return a == b },
		Less:  less,
		Bus:   busB,
	})

	// 2. Load verifies sorted order with native int64 keys.
	if err := colA.Load(ctxA); err != nil {
		t.Fatalf("colA.Load error: %v", err)
	}
	gotLoad := colA.List().PeekAll()
	if len(gotLoad) != 2 || gotLoad[0].ID != 20 || gotLoad[1].ID != 10 {
		t.Fatalf("colA after Load = %+v, want [20 10]", gotLoad)
	}

	// 3. Put inserts and propagates to Tab B via BroadcastChannel.
	putDone := make(chan error, 1)
	colA.Put(intTask{ID: 30, Title: "Urgent", Priority: 10}, func(err error) { putDone <- err })
	if got, ok := colA.List().Peek(30); !ok || got.Title != "Urgent" {
		t.Fatalf("optimistic Put(30) = (%+v, %v), want Urgent", got, ok)
	}
	if err := <-putDone; err != nil {
		t.Fatalf("Put(30) err = %v", err)
	}
	if err := colB.Flush(ctxB); err != nil {
		t.Fatalf("colB.Flush after Put: %v", err)
	}
	if gotB, ok := colB.List().Peek(30); !ok || gotB.Title != "Urgent" {
		t.Fatalf("Tab B after Put(30) = (%+v, %v), want Urgent", gotB, ok)
	}
	if dbRec, found, err := Get[intTask](ctxA, dbA, "notes", "30", codec); err != nil || !found || dbRec.Title != "Urgent" {
		t.Fatalf("IDB Get(\"30\") = (%+v, %v, %v), want Urgent", dbRec, found, err)
	}

	// 4. PutMany with duplicate int64 key (last wins), sorted order, and cross-tab sync.
	putManyDone := make(chan error, 1)
	colA.PutMany([]intTask{
		{ID: 40, Title: "Forty-Old", Priority: 2},
		{ID: 50, Title: "Fifty", Priority: 8},
		{ID: 40, Title: "Forty-Win", Priority: 9},
		{ID: 10, Title: "Seed Low Promoted", Priority: 7},
	}, func(err error) { putManyDone <- err })
	if err := <-putManyDone; err != nil {
		t.Fatalf("PutMany err = %v", err)
	}
	if err := colB.Flush(ctxB); err != nil {
		t.Fatalf("colB.Flush after PutMany: %v", err)
	}

	wantOrder := []int64{30, 40, 50, 10, 20}
	for name, col := range map[string]*KeyedCollection[int64, intTask]{"A": colA, "B": colB} {
		all := col.List().PeekAll()
		if len(all) != len(wantOrder) {
			t.Fatalf("Tab %s len = %d (%+v), want %d", name, len(all), all, len(wantOrder))
		}
		for i, wantID := range wantOrder {
			if all[i].ID != wantID {
				t.Fatalf("Tab %s[%d].ID = %d, want %d (all=%+v)", name, i, all[i].ID, wantID, all)
			}
		}
		if item40, ok := col.List().Peek(40); !ok || item40.Title != "Forty-Win" {
			t.Fatalf("Tab %s key 40 = (%+v, %v), want Forty-Win", name, item40, ok)
		}
	}

	// 5. Delete from Tab B (using defaultFormatKey) propagates to Tab A.
	delDone := make(chan error, 1)
	colB.Delete(50, func(err error) { delDone <- err })
	if err := <-delDone; err != nil {
		t.Fatalf("colB.Delete(50) err = %v", err)
	}
	if err := colA.Flush(ctxA); err != nil {
		t.Fatalf("colA.Flush after Delete: %v", err)
	}
	if _, ok := colA.List().Peek(50); ok {
		t.Fatal("Tab A still contains key 50 after Tab B Delete")
	}

	// 6. DeleteMany (with duplicate keys) propagates to Tab B and removes from IDB.
	delManyDone := make(chan error, 1)
	colA.DeleteMany([]int64{10, 40, 10}, func(err error) { delManyDone <- err })
	if err := <-delManyDone; err != nil {
		t.Fatalf("colA.DeleteMany err = %v", err)
	}
	if err := colB.Flush(ctxB); err != nil {
		t.Fatalf("colB.Flush after DeleteMany: %v", err)
	}
	for name, col := range map[string]*KeyedCollection[int64, intTask]{"A": colA, "B": colB} {
		all := col.List().PeekAll()
		if len(all) != 2 || all[0].ID != 30 || all[1].ID != 20 {
			t.Fatalf("Tab %s after DeleteMany = %+v, want [30 20]", name, all)
		}
		if len(col.pending) != 0 {
			t.Fatalf("Tab %s pending = %d, want 0", name, len(col.pending))
		}
	}
	for _, deletedKey := range []string{"10", "40", "50"} {
		if _, found, err := Get[intTask](ctxA, dbA, "notes", deletedKey, codec); err != nil || found {
			t.Fatalf("IDB still contains deleted key %q: found=%v err=%v", deletedKey, found, err)
		}
	}
}

func TestCollectionReplaceExistingListAndCoalescedNotifications(t *testing.T) {
	ctx := testCtx(t)
	db := openNoteTestDB(t, ctx, "replace_existing_coalesce_db")

	lessDesc := func(a, b colNote) bool {
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt > b.UpdatedAt
		}
		return a.ID < b.ID
	}

	// Pre-populate an ExistingList and verify Collection reuses the exact same instance in place.
	existing := rx.NewKeyedListEqual(
		[]colNote{
			{ID: "n1", Title: "Seed1", UpdatedAt: 10},
			{ID: "n2", Title: "Seed2", UpdatedAt: 20},
		},
		func(n colNote) string { return n.ID },
		func(a, b colNote) bool { return a == b },
	)

	col := NewCollection(ctx, db, CollectionOptions[colNote]{
		Store:        "notes",
		Codec:        colNoteCodec{},
		Key:          func(n colNote) string { return n.ID },
		Equal:        func(a, b colNote) bool { return a == b },
		Less:         lessDesc,
		ExistingList: existing,
	})
	if col.List() != existing {
		t.Fatal("Collection did not reuse ExistingList pointer directly")
	}

	// Subscribe an effect to Len, OrderVersion, ContentVersion, All, and a row key
	// simultaneously; each batch mutation must trigger EXACTLY ONE reactive publish.
	var effectRuns atomic.Int64
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		_ = col.List().Len(tr)
		_ = col.List().OrderVersion(tr)
		_ = col.List().ContentVersion(tr)
		_ = col.List().All(tr)
		_, _ = col.List().Get(tr, "n2")
		effectRuns.Add(1)
	})
	if got := effectRuns.Load(); got != 1 {
		t.Fatalf("initial effectRuns = %d, want 1", got)
	}

	// 1. PutManyWithProgress: updates n2 and adds n3, n4 in ONE reactive publish.
	var putProgress [][2]int
	putDone := make(chan error, 1)
	col.PutManyWithProgress(
		[]colNote{
			{ID: "n2", Title: "Seed2-Updated", UpdatedAt: 25},
			{ID: "n3", Title: "Three", UpdatedAt: 30},
			{ID: "n4", Title: "Four", UpdatedAt: 15},
			{ID: "n3", Title: "Three-Win", UpdatedAt: 35},
		},
		func(done, total int) { putProgress = append(putProgress, [2]int{done, total}) },
		func(err error) { putDone <- err },
	)
	if err := <-putDone; err != nil {
		t.Fatalf("PutManyWithProgress err = %v", err)
	}
	if got := effectRuns.Load(); got != 2 {
		t.Fatalf("after PutMany effectRuns = %d, want 2 (single publish per batch)", got)
	}
	if len(putProgress) == 0 || putProgress[len(putProgress)-1] != [2]int{3, 3} {
		t.Fatalf("PutManyWithProgress callbacks = %v, want final [3 3]", putProgress)
	}
	gotPut := existing.PeekAll()
	if len(gotPut) != 4 || gotPut[0].ID != "n3" || gotPut[0].Title != "Three-Win" || gotPut[1].ID != "n2" || gotPut[2].ID != "n4" || gotPut[3].ID != "n1" {
		t.Fatalf("after PutMany existing list = %+v, want [n3 n2 n4 n1]", gotPut)
	}

	// 2. ReplaceWithProgress: removes n1 & n4, updates n2, inserts n5 in ONE reactive publish.
	var repProgress [][2]int
	repDone := make(chan error, 1)
	col.ReplaceWithProgress(
		[]colNote{
			{ID: "n5", Title: "Five", UpdatedAt: 50},
			{ID: "n2", Title: "Seed2-Replaced", UpdatedAt: 40},
			{ID: "n3", Title: "Three-Win", UpdatedAt: 35},
		},
		func(done, total int) { repProgress = append(repProgress, [2]int{done, total}) },
		func(err error) { repDone <- err },
	)
	if err := <-repDone; err != nil {
		t.Fatalf("ReplaceWithProgress err = %v", err)
	}
	if got := effectRuns.Load(); got != 3 {
		t.Fatalf("after Replace effectRuns = %d, want 3 (single publish per batch)", got)
	}
	// Total work = 2 deletes (n1, n4) + 3 puts (n5, n2, n3) = 5.
	if len(repProgress) == 0 || repProgress[len(repProgress)-1] != [2]int{5, 5} {
		t.Fatalf("ReplaceWithProgress callbacks = %v, want final [5 5]", repProgress)
	}
	gotRep := existing.PeekAll()
	if len(gotRep) != 3 || gotRep[0].ID != "n5" || gotRep[1].ID != "n2" || gotRep[1].Title != "Seed2-Replaced" || gotRep[2].ID != "n3" {
		t.Fatalf("after Replace existing list = %+v, want [n5 n2 n3]", gotRep)
	}
	for _, removed := range []string{"n1", "n4"} {
		if _, found, err := Get[colNote](ctx, db, "notes", removed, colNoteCodec{}); err != nil || found {
			t.Fatalf("IDB still contains replaced-out key %q: found=%v err=%v", removed, found, err)
		}
	}

	// 3. DeleteMany: removes n3 & n5 in ONE reactive publish.
	delDone := make(chan error, 1)
	col.DeleteMany([]string{"n3", "n5"}, func(err error) { delDone <- err })
	if err := <-delDone; err != nil {
		t.Fatalf("DeleteMany err = %v", err)
	}
	if got := effectRuns.Load(); got != 4 {
		t.Fatalf("after DeleteMany effectRuns = %d, want 4 (single publish per batch)", got)
	}
	gotDel := existing.PeekAll()
	if len(gotDel) != 1 || gotDel[0].ID != "n2" {
		t.Fatalf("after DeleteMany existing list = %+v, want [n2]", gotDel)
	}

	// 4. Failed Replace rolls back both deleted and newly inserted items in one publish.
	_ = db.Close()
	failRepDone := make(chan error, 1)
	col.Replace([]colNote{{ID: "n9", Title: "Ghost", UpdatedAt: 99}}, func(err error) { failRepDone <- err })
	if got := effectRuns.Load(); got < 5 || got > 6 {
		t.Fatalf("after optimistic Replace effectRuns = %d, want 5 or 6", got)
	}
	if err := <-failRepDone; !errors.Is(err, ErrClosed) {
		t.Fatalf("failed Replace err = %v, want ErrClosed", err)
	}
	if got := effectRuns.Load(); got != 6 {
		t.Fatalf("after failed Replace rollback effectRuns = %d, want 6 (single rollback publish)", got)
	}
	gotRollback := existing.PeekAll()
	if len(gotRollback) != 1 || gotRollback[0].ID != "n2" || gotRollback[0].Title != "Seed2-Replaced" {
		t.Fatalf("after failed Replace rollback existing list = %+v, want [n2(Seed2-Replaced)]", gotRollback)
	}
	if len(col.pending) != 0 {
		t.Fatalf("expected 0 pending entries after failed Replace rollback, got %d", len(col.pending))
	}
}

func BenchmarkCollectionBulkOps(b *testing.B) {
	const n = 1000
	items := make([]colNote, n)
	for i := 0; i < n; i++ {
		items[i] = colNote{
			ID:        "n-" + strconv.Itoa(i),
			Title:     "Note " + strconv.Itoa(i),
			UpdatedAt: int64((i*7919 + 17) % n),
		}
	}
	delIDs := make([]string, n/2)
	for i := 0; i < n/2; i++ {
		delIDs[i] = items[i*2].ID
	}
	lessDesc := func(a, b colNote) bool { return a.UpdatedAt > b.UpdatedAt }

	b.Run("PutMany_Empty_1000", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			ctx, owner := rx.NewRootContext(WithManager(context.Background(), NewMemoryManager()))
			db, _ := Open(ctx, "bench_put_empty", OpenOpts{
				Migrations: []Migration{{Version: 1, Up: func(u *Upgrader) error { return u.CreateStore(StoreSchema{Name: "notes"}) }}},
			})
			col := NewCollection(ctx, db, CollectionOptions[colNote]{
				Store: "notes",
				Codec: colNoteCodec{},
				Key:   func(n colNote) string { return n.ID },
				Less:  lessDesc,
			})
			b.StartTimer()
			col.PutMany(items)
			_ = col.Flush(ctx)
			b.StopTimer()
			owner.Dispose()
			_ = db.Close()
		}
	})

	b.Run("Replace_1000", func(b *testing.B) {
		ctx, owner := rx.NewRootContext(WithManager(context.Background(), NewMemoryManager()))
		defer owner.Dispose()
		db, _ := Open(ctx, "bench_replace", OpenOpts{
			Migrations: []Migration{{Version: 1, Up: func(u *Upgrader) error { return u.CreateStore(StoreSchema{Name: "notes"}) }}},
		})
		defer db.Close()
		col := NewCollection(ctx, db, CollectionOptions[colNote]{
			Store: "notes",
			Codec: colNoteCodec{},
			Key:   func(n colNote) string { return n.ID },
			Less:  lessDesc,
		})
		col.PutMany(items)
		_ = col.Flush(ctx)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			col.Replace(items)
			_ = col.Flush(ctx)
		}
	})

	b.Run("DeleteMany_500", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			ctx, owner := rx.NewRootContext(WithManager(context.Background(), NewMemoryManager()))
			db, _ := Open(ctx, "bench_del", OpenOpts{
				Migrations: []Migration{{Version: 1, Up: func(u *Upgrader) error { return u.CreateStore(StoreSchema{Name: "notes"}) }}},
			})
			col := NewCollection(ctx, db, CollectionOptions[colNote]{
				Store: "notes",
				Codec: colNoteCodec{},
				Key:   func(n colNote) string { return n.ID },
				Less:  lessDesc,
			})
			col.PutMany(items)
			_ = col.Flush(ctx)
			b.StartTimer()
			col.DeleteMany(delIDs)
			_ = col.Flush(ctx)
			b.StopTimer()
			owner.Dispose()
			_ = db.Close()
		}
	})
}
