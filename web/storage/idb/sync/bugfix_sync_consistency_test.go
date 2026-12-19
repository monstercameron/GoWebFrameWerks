//go:build !js || !wasm

package idbsync

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

type bugfixSyncNote struct {
	ID        string
	Title     string
	UpdatedAt int64
}

type bugfixSyncNoteCodec struct{}

func (bugfixSyncNoteCodec) Encode(n bugfixSyncNote) ([]byte, error) {
	return []byte(n.ID + "\x1f" + n.Title + "\x1f" + strconv.FormatInt(n.UpdatedAt, 10)), nil
}

func (bugfixSyncNoteCodec) Decode(data []byte) (bugfixSyncNote, error) {
	parts := strings.Split(string(data), "\x1f")
	if len(parts) != 3 {
		return bugfixSyncNote{}, errors.New("corrupt bugfixSyncNote")
	}
	ts, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return bugfixSyncNote{}, err
	}
	return bugfixSyncNote{ID: parts[0], Title: parts[1], UpdatedAt: ts}, nil
}

func bugfixOpenSyncDB(t *testing.T, ctx context.Context, name, store string) *idb.DB {
	t.Helper()
	db, err := idb.Open(ctx, name, idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: store})
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("idb.Open(%q): got %v, want nil", name, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type bugfixSyncRelay struct {
	mu          sync.Mutex
	partitioned bool
	qAB         [][]byte
	qBA         [][]byte
	busA        *realtime.BroadcastBus
	busB        *realtime.BroadcastBus
}

func newBugfixSyncRelay(t *testing.T, ctx context.Context, hubA, hubB *realtime.BroadcastHub, channel string) *bugfixSyncRelay {
	t.Helper()
	busA, err := realtime.OpenChannelWithHub(ctx, hubA, channel)
	if err != nil {
		t.Fatalf("OpenChannelWithHub A: got %v, want nil", err)
	}
	busB, err := realtime.OpenChannelWithHub(ctx, hubB, channel)
	if err != nil {
		_ = busA.Close()
		t.Fatalf("OpenChannelWithHub B: got %v, want nil", err)
	}
	r := &bugfixSyncRelay{busA: busA, busB: busB}
	busA.OnMessage(func(raw []byte) {
		r.mu.Lock()
		if r.partitioned {
			r.qAB = append(r.qAB, slices.Clone(raw))
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		_ = busB.Post(raw)
	})
	busB.OnMessage(func(raw []byte) {
		r.mu.Lock()
		if r.partitioned {
			r.qBA = append(r.qBA, slices.Clone(raw))
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		_ = busA.Post(raw)
	})
	t.Cleanup(func() {
		_ = busA.Close()
		_ = busB.Close()
	})
	return r
}

func (r *bugfixSyncRelay) setPartitioned(p bool) {
	r.mu.Lock()
	r.partitioned = p
	r.mu.Unlock()
}

func (r *bugfixSyncRelay) healAndDrain() {
	for {
		r.mu.Lock()
		r.partitioned = false
		ab := r.qAB
		ba := r.qBA
		r.qAB = nil
		r.qBA = nil
		r.mu.Unlock()
		if len(ab) == 0 && len(ba) == 0 {
			return
		}
		for _, m := range ab {
			_ = r.busB.Post(m)
		}
		for _, m := range ba {
			_ = r.busA.Post(m)
		}
	}
}

func TestBugfixCollectionSyncNowDeleteNotResurrectedByStalePull(t *testing.T) {
	t.Run("collection_syncnow_suppresses_stale_pull_after_push_delete", func(t *testing.T) {
		mgr := idb.NewMemoryManager()
		ctx, owner := rx.NewRootContext(idb.WithManager(context.Background(), mgr))
		t.Cleanup(owner.Dispose)
		db := bugfixOpenSyncDB(t, ctx, "bugfix_col_stale_pull", "notes")

		var pushed []Mutation[bugfixSyncNote]
		pullRound := 0
		col := NewCollection(ctx, CollectionOptions[bugfixSyncNote]{
			DB:        db,
			Store:     "notes",
			Codec:     bugfixSyncNoteCodec{},
			Key:       func(n bugfixSyncNote) string { return n.ID },
			UpdatedAt: func(n bugfixSyncNote) int64 { return n.UpdatedAt },
			Push: func(_ context.Context, muts []Mutation[bugfixSyncNote]) error {
				pushed = append(pushed, muts...)
				return nil
			},
			Pull: func(_ context.Context, _ int64) ([]bugfixSyncNote, []string, int64, error) {
				pullRound++
				if pullRound == 1 {
					return []bugfixSyncNote{{ID: "victim", Title: "pre-delete", UpdatedAt: 1}}, nil, 2, nil
				}
				return []bugfixSyncNote{{ID: "victim", Title: "recreated", UpdatedAt: 10}}, nil, 3, nil
			},
		})
		t.Cleanup(col.Close)

		if err := col.Put(ctx, bugfixSyncNote{ID: "victim", Title: "pre-delete", UpdatedAt: 1}); err != nil {
			t.Fatalf("Put: got %v, want nil", err)
		}
		if err := col.Delete(ctx, "victim"); err != nil {
			t.Fatalf("Delete: got %v, want nil", err)
		}
		if err := col.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow 1: got %v, want nil", err)
		}
		if len(pushed) != 1 || pushed[0].Kind != OpDelete || pushed[0].ID != "victim" {
			t.Fatalf("pushed: got %+v, want [OpDelete victim]", pushed)
		}
		if got, exists := col.List().PeekKey("victim"); exists {
			t.Fatalf("List after stale pull: got (%+v, true), want absent", got)
		}
		if got, found, err := idb.Get[bugfixSyncNote](ctx, db, "notes", "victim", bugfixSyncNoteCodec{}); err != nil || found {
			t.Fatalf("IDB after stale pull: got (%+v, %v, %v), want absent", got, found, err)
		}

		// Subsequent SyncNow with a genuine remote recreate must succeed.
		if err := col.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow 2: got %v, want nil", err)
		}
		if got, exists := col.List().PeekKey("victim"); !exists || got.Title != "recreated" {
			t.Fatalf("List after genuine recreate: got (%+v, %v), want recreated", got, exists)
		}
	})

	t.Run("engine_syncnow_suppresses_stale_pull_after_push_delete", func(t *testing.T) {
		mgr := idb.NewMemoryManager()
		ctx, owner := rx.NewRootContext(idb.WithManager(context.Background(), mgr))
		t.Cleanup(owner.Dispose)
		db := bugfixOpenSyncDB(t, ctx, "bugfix_eng_stale_pull", "notes")

		eng := New(ctx, Options[bugfixSyncNote]{
			DB:        db,
			Store:     "notes",
			Codec:     bugfixSyncNoteCodec{},
			Key:       func(n bugfixSyncNote) string { return n.ID },
			UpdatedAt: func(n bugfixSyncNote) int64 { return n.UpdatedAt },
			Push:      func(_ context.Context, _ []Mutation[bugfixSyncNote]) error { return nil },
			Pull: func(_ context.Context, _ int64) ([]bugfixSyncNote, []string, int64, error) {
				return []bugfixSyncNote{{ID: "k1", Title: "stale", UpdatedAt: 1}}, nil, 2, nil
			},
		})
		t.Cleanup(eng.Close)

		if err := eng.Put(ctx, bugfixSyncNote{ID: "k1", Title: "stale", UpdatedAt: 1}); err != nil {
			t.Fatalf("Put: got %v, want nil", err)
		}
		if err := eng.Delete(ctx, "k1"); err != nil {
			t.Fatalf("Delete: got %v, want nil", err)
		}
		if err := eng.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow: got %v, want nil", err)
		}
		if got, exists := eng.List().PeekKey("k1"); exists {
			t.Fatalf("Engine.List after stale pull: got (%+v, true), want absent", got)
		}
	})
}

func TestBugfixSyncedListTombstonesPreventResurrectionAndConverge(t *testing.T) {
	lww := func(local, remote bugfixSyncNote) bugfixSyncNote {
		if local.UpdatedAt > remote.UpdatedAt {
			return local
		}
		return remote
	}

	t.Run("delayed_put_after_delete_does_not_resurrect_and_peers_converge", func(t *testing.T) {
		hubA := realtime.NewBroadcastHub()
		hubB := realtime.NewBroadcastHub()
		mgrA := idb.NewMemoryManager()
		mgrB := idb.NewMemoryManager()
		ctxA, ownerA := rx.NewRootContext(realtime.WithBroadcastHub(idb.WithManager(context.Background(), mgrA), hubA))
		ctxB, ownerB := rx.NewRootContext(realtime.WithBroadcastHub(idb.WithManager(context.Background(), mgrB), hubB))
		t.Cleanup(ownerA.Dispose)
		t.Cleanup(ownerB.Dispose)

		relay := newBugfixSyncRelay(t, ctxA, hubA, hubB, "bugfix-sl-tomb")

		slA, err := NewSyncedList(ctxA, SyncedListOptions[string, bugfixSyncNote]{
			DBName:      "bugfix_sl_tomb_a",
			StoreName:   "notes",
			ChannelName: "bugfix-sl-tomb",
			Key:         func(n bugfixSyncNote) string { return n.ID },
			Codec:       bugfixSyncNoteCodec{},
			OnConflict:  lww,
		})
		if err != nil {
			t.Fatalf("NewSyncedList A: got %v, want nil", err)
		}
		t.Cleanup(func() { _ = slA.Close() })

		slB, err := NewSyncedList(ctxB, SyncedListOptions[string, bugfixSyncNote]{
			DBName:      "bugfix_sl_tomb_b",
			StoreName:   "notes",
			ChannelName: "bugfix-sl-tomb",
			Key:         func(n bugfixSyncNote) string { return n.ID },
			Codec:       bugfixSyncNoteCodec{},
			OnConflict:  lww,
		})
		if err != nil {
			t.Fatalf("NewSyncedList B: got %v, want nil", err)
		}
		t.Cleanup(func() { _ = slB.Close() })

		if err := slA.Put(ctxA, bugfixSyncNote{ID: "k1", Title: "v1", UpdatedAt: 1}); err != nil {
			t.Fatalf("initial Put: got %v, want nil", err)
		}

		relay.setPartitioned(true)
		if err := slA.Put(ctxA, bugfixSyncNote{ID: "k1", Title: "v2-stale", UpdatedAt: 2}); err != nil {
			t.Fatalf("partitioned Put: got %v, want nil", err)
		}
		if err := slB.Delete(ctxB, "k1"); err != nil {
			t.Fatalf("partitioned Delete: got %v, want nil", err)
		}
		relay.healAndDrain()

		if got, exists := slB.List().PeekKey("k1"); exists {
			t.Fatalf("slB resurrected k1: got %+v, want absent", got)
		}
		if got, exists := slA.List().PeekKey("k1"); exists {
			t.Fatalf("slA did not converge to deleted k1: got %+v, want absent", got)
		}

		// Subsequent recreate after delete must succeed and converge on both peers.
		if err := slA.Put(ctxA, bugfixSyncNote{ID: "k1", Title: "v3-recreated", UpdatedAt: 3}); err != nil {
			t.Fatalf("recreate Put: got %v, want nil", err)
		}
		gotA := slA.List().PeekAll()
		gotB := slB.List().PeekAll()
		if len(gotA) != 1 || gotA[0].Title != "v3-recreated" || !slices.Equal(gotA, gotB) {
			t.Fatalf("after recreate: got A=%+v B=%+v, want [v3-recreated] on both", gotA, gotB)
		}
	})

	t.Run("reversed_sender_order_delete_vs_put_converges", func(t *testing.T) {
		hubA := realtime.NewBroadcastHub()
		hubB := realtime.NewBroadcastHub()
		mgrA := idb.NewMemoryManager()
		mgrB := idb.NewMemoryManager()
		ctxA, ownerA := rx.NewRootContext(realtime.WithBroadcastHub(idb.WithManager(context.Background(), mgrA), hubA))
		ctxB, ownerB := rx.NewRootContext(realtime.WithBroadcastHub(idb.WithManager(context.Background(), mgrB), hubB))
		t.Cleanup(ownerA.Dispose)
		t.Cleanup(ownerB.Dispose)

		relay := newBugfixSyncRelay(t, ctxA, hubA, hubB, "bugfix-sl-rev")

		// Create deleter first so deleter has lower senderID than putter.
		slDel, err := NewSyncedList(ctxA, SyncedListOptions[string, bugfixSyncNote]{
			DBName:      "bugfix_sl_rev_del",
			StoreName:   "notes",
			ChannelName: "bugfix-sl-rev",
			Key:         func(n bugfixSyncNote) string { return n.ID },
			Codec:       bugfixSyncNoteCodec{},
			OnConflict:  lww,
		})
		if err != nil {
			t.Fatalf("NewSyncedList del: got %v, want nil", err)
		}
		t.Cleanup(func() { _ = slDel.Close() })

		slPut, err := NewSyncedList(ctxB, SyncedListOptions[string, bugfixSyncNote]{
			DBName:      "bugfix_sl_rev_put",
			StoreName:   "notes",
			ChannelName: "bugfix-sl-rev",
			Key:         func(n bugfixSyncNote) string { return n.ID },
			Codec:       bugfixSyncNoteCodec{},
			OnConflict:  lww,
		})
		if err != nil {
			t.Fatalf("NewSyncedList put: got %v, want nil", err)
		}
		t.Cleanup(func() { _ = slPut.Close() })

		if err := slPut.Put(ctxB, bugfixSyncNote{ID: "k1", Title: "v1", UpdatedAt: 1}); err != nil {
			t.Fatalf("initial Put: got %v, want nil", err)
		}

		relay.setPartitioned(true)
		if err := slPut.Put(ctxB, bugfixSyncNote{ID: "k1", Title: "v2", UpdatedAt: 2}); err != nil {
			t.Fatalf("partitioned Put: got %v, want nil", err)
		}
		if err := slDel.Delete(ctxA, "k1"); err != nil {
			t.Fatalf("partitioned Delete: got %v, want nil", err)
		}
		relay.healAndDrain()

		gotDel := slDel.List().PeekAll()
		gotPut := slPut.List().PeekAll()
		if len(gotDel) != 0 || !slices.Equal(gotDel, gotPut) {
			t.Fatalf("reversed sender convergence: got del=%+v put=%+v, want both empty", gotDel, gotPut)
		}
	})

	t.Run("decode_fields_overflow_safe", func(t *testing.T) {
		huge := []byte(strconv.FormatInt(math.MaxInt64, 10) + ":a")
		if _, ok := decodeFields(huge); ok {
			t.Errorf("decodeFields(%q): got ok=true, want false", huge)
		}
	})
}
