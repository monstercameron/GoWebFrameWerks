package storage

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func testBroadcastCtx(t *testing.T, hub *BroadcastHub) (context.Context, *rx.Owner) {
	t.Helper()
	ctx, owner := rx.NewRootContext(WithBroadcastHub(context.Background(), hub))
	t.Cleanup(owner.Dispose)
	return ctx, owner
}

func TestBroadcastChannelValidationAndNoSelfEcho(t *testing.T) {
	hub := NewBroadcastHub()
	ctx, _ := testBroadcastCtx(t, hub)

	if _, err := OpenChannel(ctx, ""); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("empty name got %v, want ErrInvalidKey", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := OpenChannel(canceled, "sync"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx got %v, want context.Canceled", err)
	}

	tabA, err := OpenChannel(ctx, "notes-sync")
	if err != nil {
		t.Fatalf("OpenChannel tabA error: %v", err)
	}
	tabB, err := OpenChannel(ctx, "notes-sync")
	if err != nil {
		t.Fatalf("OpenChannel tabB error: %v", err)
	}
	other, err := OpenChannel(ctx, "other-channel")
	if err != nil {
		t.Fatalf("OpenChannel other error: %v", err)
	}

	if tabA.Name() != "notes-sync" {
		t.Fatalf("Name() got %q, want %q", tabA.Name(), "notes-sync")
	}

	var gotA, gotB, gotOther []string
	tabA.Subscribe(func(msg string) { gotA = append(gotA, msg) })
	tabB.Subscribe(func(msg string) { gotB = append(gotB, msg) })
	other.Subscribe(func(msg string) { gotOther = append(gotOther, msg) })

	if err := tabA.Post("hello-from-A"); err != nil {
		t.Fatalf("tabA.Post error: %v", err)
	}

	if len(gotA) != 0 {
		t.Fatalf("sender tabA received self-echo: %v", gotA)
	}
	if len(gotB) != 1 || gotB[0] != "hello-from-A" {
		t.Fatalf("tabB got %v, want [hello-from-A]", gotB)
	}
	if len(gotOther) != 0 {
		t.Fatalf("other channel received cross-channel message: %v", gotOther)
	}

	// Close is idempotent and Post after Close fails with ErrChannelClosed.
	if err := tabA.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	if err := tabA.Close(); err != nil {
		t.Fatalf("second Close error: %v", err)
	}
	if err := tabA.Post("after-close"); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("Post after Close got %v, want ErrChannelClosed", err)
	}
}

func TestBroadcastChannelMultiSubscriberFanoutAndCleanup(t *testing.T) {
	hub := NewBroadcastHub()
	senderCtx, _ := testBroadcastCtx(t, hub)
	recvCtx, recvOwner := rx.NewRootContext(WithBroadcastHub(context.Background(), hub))

	sender, err := OpenChannel(senderCtx, "fanout")
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := OpenChannel(recvCtx, "fanout")
	if err != nil {
		t.Fatal(err)
	}

	var sub1Msgs, sub2Msgs []string
	unsub1 := receiver.Subscribe(func(msg string) { sub1Msgs = append(sub1Msgs, msg) })
	receiver.Subscribe(func(msg string) { sub2Msgs = append(sub2Msgs, msg) })

	// Nil subscriber is a safe no-op.
	nilUnsub := receiver.Subscribe(nil)
	nilUnsub()

	if err := sender.Post("m1"); err != nil {
		t.Fatal(err)
	}
	if len(sub1Msgs) != 1 || sub1Msgs[0] != "m1" || len(sub2Msgs) != 1 || sub2Msgs[0] != "m1" {
		t.Fatalf("fanout m1 got sub1=%v sub2=%v", sub1Msgs, sub2Msgs)
	}

	// Unsubscribing sub1 (idempotently) leaves sub2 active.
	unsub1()
	unsub1()
	if err := sender.Post("m2"); err != nil {
		t.Fatal(err)
	}
	if len(sub1Msgs) != 1 || len(sub2Msgs) != 2 || sub2Msgs[1] != "m2" {
		t.Fatalf("after unsub1 got sub1=%v sub2=%v", sub1Msgs, sub2Msgs)
	}

	// Disposing the receiver's Owner automatically closes receiver and removes listeners.
	recvOwner.Dispose()
	if err := sender.Post("m3"); err != nil {
		t.Fatal(err)
	}
	if len(sub2Msgs) != 2 {
		t.Fatalf("expected no delivery after Owner.Dispose(), got sub2=%v", sub2Msgs)
	}
	if err := receiver.Post("from-disposed"); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("Post on disposed channel got %v, want ErrChannelClosed", err)
	}

	// Context cancellation also closes channels without an Owner.
	cancelCtx, cancel := context.WithCancel(WithBroadcastHub(context.Background(), hub))
	ctxCh, err := OpenChannel(cancelCtx, "fanout")
	if err != nil {
		t.Fatal(err)
	}
	ctxHits := 0
	ctxCh.Subscribe(func(_ string) { ctxHits++ })
	if err := sender.Post("m4"); err != nil {
		t.Fatal(err)
	}
	if ctxHits != 1 {
		t.Fatalf("ctxHits got %d, want 1", ctxHits)
	}
	cancel()
	// Wait briefly for AfterFunc callback to close ctxCh.
	_ = ctxCh.Close()
	if err := sender.Post("m5"); err != nil {
		t.Fatal(err)
	}
	if ctxHits != 1 {
		t.Fatalf("expected no delivery after cancel/close, got %d", ctxHits)
	}
}

func TestBroadcastChannelDefaultPathSmoke(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	ch, err := OpenChannel(ctx, "fw-default-broadcast-smoke")
	if err != nil {
		t.Fatalf("OpenChannel default path error: %v", err)
	}
	unsub := ch.Subscribe(func(_ string) {})
	if err := ch.Post("ping"); err != nil {
		t.Fatalf("Post default path error: %v", err)
	}
	unsub()
	if err := ch.Close(); err != nil {
		t.Fatalf("Close default path error: %v", err)
	}
}

func TestTwoTabsConcurrentIDBAndBroadcastChannelNoLostEntries(t *testing.T) {
	hub := NewBroadcastHub()
	mgr := idb.NewMemoryManager()

	migrations := []idb.Migration{
		{
			Version: 1,
			Up: func(u *idb.Upgrader) error {
				return u.CreateStore(idb.StoreSchema{Name: "entries"})
			},
		},
	}

	tabACtx, tabAOwner := rx.NewRootContext(idb.WithManager(WithBroadcastHub(context.Background(), hub), mgr))
	defer tabAOwner.Dispose()
	tabBCtx, tabBOwner := rx.NewRootContext(idb.WithManager(WithBroadcastHub(context.Background(), hub), mgr))
	defer tabBOwner.Dispose()

	dbName := "two_tabs_concurrent_sync_db"
	dbA, _, err := idb.OpenWithFallback(tabACtx, dbName, idb.OpenOpts{Migrations: migrations})
	if err != nil {
		t.Fatalf("Tab A OpenWithFallback error: %v", err)
	}
	defer dbA.Close()

	dbB, _, err := idb.OpenWithFallback(tabBCtx, dbName, idb.OpenOpts{Migrations: migrations})
	if err != nil {
		t.Fatalf("Tab B OpenWithFallback error: %v", err)
	}
	defer dbB.Close()

	chA, err := OpenChannel(tabACtx, "entries-sync")
	if err != nil {
		t.Fatalf("Tab A OpenChannel error: %v", err)
	}
	chB, err := OpenChannel(tabBCtx, "entries-sync")
	if err != nil {
		t.Fatalf("Tab B OpenChannel error: %v", err)
	}

	type tabView struct {
		mu   sync.Mutex
		keys []string
	}
	readAllKeys := func(ctx context.Context, db *idb.DB) ([]string, error) {
		var keys []string
		err := db.ReadTx(ctx, []string{"entries"}, func(tx *idb.Tx) error {
			idb.Then(tx, idb.AllKeys(tx, "entries"), func(k []string) error {
				keys = k
				return nil
			})
			return nil
		})
		return keys, err
	}

	viewA := &tabView{}
	viewB := &tabView{}

	refresh := func(ctx context.Context, db *idb.DB, v *tabView) error {
		// Lock around the read too, as a tab does one thing at a time. Otherwise
		// a slow refresh could overwrite a newer view with its older read.
		v.mu.Lock()
		defer v.mu.Unlock()
		keys, err := readAllKeys(ctx, db)
		if err != nil {
			return err
		}
		v.keys = keys
		return nil
	}

	chA.Subscribe(func(_ string) {
		_ = refresh(tabACtx, dbA, viewA)
	})
	chB.Subscribe(func(_ string) {
		_ = refresh(tabBCtx, dbB, viewB)
	})

	// Launch Tab A and Tab B concurrent inserts + BroadcastChannel notifications!
	start := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		if err := idb.Put(tabACtx, dbA, "entries", "entry-a", "payload-a"); err != nil {
			errCh <- err
			return
		}
		if err := refresh(tabACtx, dbA, viewA); err != nil {
			errCh <- err
			return
		}
		if err := chA.Post("inserted:entry-a"); err != nil {
			errCh <- err
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		if err := idb.Put(tabBCtx, dbB, "entries", "entry-b", "payload-b"); err != nil {
			errCh <- err
			return
		}
		if err := refresh(tabBCtx, dbB, viewB); err != nil {
			errCh <- err
			return
		}
		if err := chB.Post("inserted:entry-b"); err != nil {
			errCh <- err
		}
	}()

	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent tab operation failed: %v", err)
	}

	want := []string{"entry-a", "entry-b"}
	checkKeys := func(label string, got []string) {
		t.Helper()
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("%s observed %v, want %v (lost entry!)", label, got, want)
		}
	}

	stored, err := readAllKeys(tabACtx, dbA)
	if err != nil {
		t.Fatal(err)
	}
	checkKeys("The database", stored)

	viewA.mu.Lock()
	gotA := append([]string(nil), viewA.keys...)
	viewA.mu.Unlock()
	viewB.mu.Lock()
	gotB := append([]string(nil), viewB.keys...)
	viewB.mu.Unlock()

	checkKeys("Tab A", gotA)
	checkKeys("Tab B", gotB)
}
