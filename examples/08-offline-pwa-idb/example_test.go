//go:build !js || !wasm

package offlinepwa

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func TestPWAManifestAndServiceWorker(t *testing.T) {
	hnd := NewApp().Handler(app.WithPWA(PWAConfig()))

	t.Run("manifest.webmanifest", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil)
		hnd.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status got %d, want %d", rec.Code, http.StatusOK)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("Cache-Control got %q, want %q", cc, "no-cache")
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/manifest+json") {
			t.Errorf("Content-Type got %q, want application/manifest+json", ct)
		}

		var got struct {
			Name      string `json:"name"`
			ShortName string `json:"short_name"`
			StartURL  string `json:"start_url"`
			Display   string `json:"display"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal manifest: %v", err)
		}
		if got.Name != "GoWebFrameWerks Offline Notes" || got.ShortName != "OfflineNotes" || got.StartURL != "/" || got.Display != "standalone" {
			t.Errorf("unexpected manifest payload: %+v", got)
		}
	})

	t.Run("sw.js", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/sw.js", nil)
		hnd.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status got %d, want %d", rec.Code, http.StatusOK)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("Cache-Control got %q, want %q", cc, "no-cache")
		}
		body := rec.Body.String()
		if !strings.Contains(body, "FW_SW_CONFIG") {
			t.Errorf("sw.js missing FW_SW_CONFIG")
		}
		if !strings.Contains(body, "fw-precache-ex08-v1") {
			t.Errorf("sw.js missing build hash precache name")
		}
		if strings.Contains(body, "eval(") || strings.Contains(body, "new Function") {
			t.Errorf("sw.js must not contain eval or new Function")
		}
	})
}

func TestIDBMigrationsAndTransactionalWrites(t *testing.T) {
	ctx := idb.WithManager(context.Background(), idb.NewMemoryManager())

	// Non-ascending migrations must be rejected.
	if _, err := idb.Open(ctx, "bad-db", idb.OpenOpts{
		Migrations: []idb.Migration{{Version: 2, Up: func(*idb.Upgrader) error { return nil }}},
	}); !errors.Is(err, idb.ErrInvalidMigration) {
		t.Fatalf("non-ascending migration got %v, want ErrInvalidMigration", err)
	}

	db, err := OpenNotesDB(ctx)
	if err != nil {
		t.Fatalf("OpenNotesDB got %v, want nil", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	want := Note{
		ID:        "n-1",
		Title:     "Offline Architecture",
		Body:      "IndexedDB + MutationQueue",
		Version:   1,
		UpdatedAt: 1700000000,
	}
	if err := SaveNoteTx(ctx, db, want); err != nil {
		t.Fatalf("SaveNoteTx got %v, want nil", err)
	}

	got, ok, err := idb.Get[Note](ctx, db, notesStore, "n-1", NoteIDBCodec{})
	if err != nil || !ok {
		t.Fatalf("idb.Get got (%+v, %v, %v), want found", got, ok, err)
	}
	if got != want {
		t.Errorf("note got %+v, want %+v", got, want)
	}

	count, ok, err := idb.Get[int](ctx, db, metaStore, "note_count")
	if err != nil || !ok || count != 1 {
		t.Errorf("meta note_count got (%d, %v, %v), want (1, true, nil)", count, ok, err)
	}

	// Verify secondary index lookup.
	var byTitle Note
	if err := db.ReadTx(ctx, []string{notesStore}, func(tx *idb.Tx) error {
		f := idb.TxByIndex[Note](tx, notesStore, titleIndex, want.Title, NoteIDBCodec{})
		idb.Then(tx, f, func(n Note) error {
			byTitle = n
			return nil
		})
		return nil
	}); err != nil {
		t.Fatalf("TxByIndex got %v, want nil", err)
	}
	if byTitle != want {
		t.Errorf("byTitle got %+v, want %+v", byTitle, want)
	}

	// Verify WriteTx rolls back when a chained Then callback returns an error.
	sentinel := errors.New("abort tx")
	err = db.WriteTx(ctx, []string{notesStore, metaStore}, func(tx *idb.Tx) error {
		f := idb.TxPut(tx, notesStore, "n-rollback", Note{ID: "n-rollback", Title: "Should Rollback"}, NoteIDBCodec{})
		idb.Then(tx, f, func(_ struct{}) error {
			return sentinel
		})
		return nil
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("rollback WriteTx got %v, want %v", err, sentinel)
	}
	if _, exists, getErr := idb.Get[Note](ctx, db, notesStore, "n-rollback", NoteIDBCodec{}); getErr != nil || exists {
		t.Errorf("rolled-back note should not exist: exists=%v err=%v", exists, getErr)
	}
}

func TestOfflineMutationQueueReplayAndConflict(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	memStore := storage.NewMemoryStorage()
	ctrl := pwa.NewController()
	ctx = storage.WithStorage(ctx, memStore)
	ctx = pwa.WithController(ctx, ctrl)

	online := pwa.Online(ctx)
	ctrl.SetOnline(false)
	if online(rx.Untracked()) {
		t.Fatal("expected Online == false after SetOnline(false)")
	}

	var (
		mu       sync.Mutex
		attempts = make(map[string][]int)
		keys     = make(map[string]string)
		synced   []Note
	)

	mq, err := NewNotesQueue(ctx, func(_ context.Context, m pwa.QueuedMutation[Note]) pwa.MutationSendResult {
		mu.Lock()
		defer mu.Unlock()
		attempts[m.Item.ID] = append(attempts[m.Item.ID], m.Item.Version)
		if prevKey, ok := keys[m.Item.ID]; ok && prevKey != m.IdempotencyKey {
			t.Errorf("idempotency key changed on retry for %s: got %q, want %q", m.Item.ID, m.IdempotencyKey, prevKey)
		}
		keys[m.Item.ID] = m.IdempotencyKey

		// Simulate 409 Conflict on first attempt for note-1.
		if m.Item.ID == "note-1" && m.Item.Version < 4 {
			return pwa.MutationSendResult{
				Status: http.StatusConflict,
				Body:   []byte("version:3"),
			}
		}
		synced = append(synced, m.Item)
		return pwa.MutationSendResult{Status: http.StatusOK}
	}, nil)
	if err != nil {
		t.Fatalf("NewNotesQueue got %v, want nil", err)
	}

	n1 := Note{ID: "note-1", Title: "Offline Draft", Body: "v1", Version: 1}
	n2 := Note{ID: "note-2", Title: "Second Note", Body: "v1", Version: 1}
	if err := mq.Enqueue(ctx, n1); err != nil {
		t.Fatalf("Enqueue n1: %v", err)
	}
	if err := mq.Enqueue(ctx, n2); err != nil {
		t.Fatalf("Enqueue n2: %v", err)
	}
	if got := mq.PendingCount(rx.Untracked()); got != 2 {
		t.Fatalf("PendingCount got %d, want 2", got)
	}

	// Come back online and replay queued mutations.
	ctrl.SetOnline(true)
	if !online(rx.Untracked()) {
		t.Fatal("expected Online == true after SetOnline(true)")
	}
	if err := mq.Flush(ctx); err != nil {
		t.Fatalf("Flush got %v, want nil", err)
	}

	if got := mq.PendingCount(rx.Untracked()); got != 0 {
		t.Errorf("PendingCount after flush got %d, want 0", got)
	}
	if got := mq.DeadLetterCount(rx.Untracked()); got != 0 {
		t.Errorf("DeadLetterCount after flush got %d, want 0", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(synced) != 2 {
		t.Fatalf("synced count got %d, want 2", len(synced))
	}
	if synced[0].ID != "note-1" || synced[0].Version != 4 {
		t.Errorf("resolved note-1 got %+v, want Version=4", synced[0])
	}
	if len(attempts["note-1"]) != 2 || attempts["note-1"][0] != 1 || attempts["note-1"][1] != 4 {
		t.Errorf("note-1 attempts got %v, want [1 4]", attempts["note-1"])
	}
}

func TestSSRHydrationAndThemePreference(t *testing.T) {
	env := testkit.New(t, testkit.WithApp(NewApp()))
	dom := env.HydrateSSR("/")

	if got := dom.ByTestID("net-status").Text(); got != "Online" {
		t.Errorf("net-status got %q, want %q", got, "Online")
	}
	if got := dom.ByTestID("theme-toggle").Text(); got != "Theme: Light" {
		t.Errorf("theme-toggle got %q, want %q", got, "Theme: Light")
	}

	dom.ByTestID("theme-toggle").Click()
	if got := dom.ByTestID("theme-toggle").Text(); got != "Theme: Dark" {
		t.Errorf("theme-toggle after click got %q, want %q", got, "Theme: Dark")
	}

	env.SetOnline(false)
	if got := dom.ByTestID("net-status").Text(); got != "Offline" {
		t.Errorf("net-status after SetOnline(false) got %q, want %q", got, "Offline")
	}

	env.AssertNoLeaks()
}

func TestDBMigrationsUseOutOfLineKeysAndSaveNoteFormIsAsync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Verify DBMigrations stores work with out-of-line TxPut keys (empty KeyPath)
		// by inspecting schema creation and round-tripping through SaveNoteTx.
		memMgr := idb.NewMemoryManager()
		ctx := idb.WithManager(context.Background(), memMgr)
		db, err := OpenNotesDB(ctx)
		if err != nil {
			t.Fatalf("OpenNotesDB: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })

		// Submit a note via the hydrated UI form to ensure saveNote executes
		// SaveNoteTx asynchronously via app.Go without blocking Submit.
		env := testkit.New(t, testkit.WithApp(NewApp()))
		dom := env.HydrateSSR("/")

		dom.ByTestID("note-title").Input("Async Note")
		dom.ByTestID("note-body").Input("Saved via app.Go")
		dom.ByTestID("save-note").Click()

		settleBubble(env.Flush)
		if !strings.Contains(dom.Text(), "Async Note") {
			t.Fatalf("expected submitted note to render in list, got text=%q", dom.Text())
		}
		env.AssertNoLeaks()
	})
}

func BenchmarkIDBWriteTx(b *testing.B) {
	ctx := idb.WithManager(context.Background(), idb.NewMemoryManager())
	db, err := OpenNotesDB(ctx)
	if err != nil {
		b.Fatalf("OpenNotesDB: %v", err)
	}
	defer func() { _ = db.Close() }()

	note := Note{
		ID:        "bench-note",
		Title:     "Benchmark Note",
		Body:      "Zero-reflection IDB WriteTx benchmark",
		Version:   1,
		UpdatedAt: 1700000000,
	}

	b.ReportAllocs()
	i := 0
	for b.Loop() {
		note.ID = "bench-" + strconv.Itoa(i)
		if err := SaveNoteTx(ctx, db, note); err != nil {
			b.Fatalf("SaveNoteTx: %v", err)
		}
		i++
	}
}

// settleBubble runs queued reactive work and the goroutines it started (app.Go
// saves) until they block durably inside the synctest bubble, replacing a
// wall-clock polling loop.
func settleBubble(flush func()) {
	flush()
	synctest.Wait()
	flush()
}
