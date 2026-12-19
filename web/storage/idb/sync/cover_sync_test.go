//go:build !js || !wasm

package idbsync

import (
	"bytes"
	"context"
	"errors"
	"math"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

type coverDoc struct {
	ID        string
	Title     string
	Body      string
	TitleAt   HLC
	BodyAt    HLC
	UpdatedAt int64
}

func coverDocCodec() idb.Codec[coverDoc] {
	return idb.RecordCodec(1, func(w *idb.RecordWriter, d coverDoc) {
		w.String(d.ID)
		w.String(d.Title)
		w.String(d.Body)
		w.String(d.TitleAt.String())
		w.String(d.BodyAt.String())
		w.Int64(d.UpdatedAt)
	}, func(r *idb.RecordReader) (coverDoc, error) {
		id := r.String()
		title := r.String()
		body := r.String()
		ts := r.String()
		bs := r.String()
		upd := r.Int64()
		if err := r.Err(); err != nil {
			return coverDoc{}, err
		}
		ta, _ := ParseHLC(ts)
		ba, _ := ParseHLC(bs)
		return coverDoc{ID: id, Title: title, Body: body, TitleAt: ta, BodyAt: ba, UpdatedAt: upd}, nil
	})
}

func coverOpenDB(t *testing.T, name string, stores ...string) *idb.DB {
	t.Helper()
	db, err := idb.Open(context.Background(), name, idb.OpenOpts{
		Migrations: []idb.Migration{{
			Version: 1,
			Up: func(u *idb.Upgrader) error {
				for _, s := range stores {
					if err := u.CreateStore(idb.StoreSchema{Name: s}); err != nil {
						return err
					}
				}
				return nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("idb.Open(%q) failed: %v", name, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestCoverHLCOrderingSkewAndConflictResolution(t *testing.T) {
	t.Run("Compare_Before_After_IsZero_and_ParseHLC", func(t *testing.T) {
		a := HLC{WallMs: 100, Logical: 1, NodeID: "a"}
		b := HLC{WallMs: 100, Logical: 1, NodeID: "b"}
		c := HLC{WallMs: 100, Logical: 2, NodeID: "a"}
		d := HLC{WallMs: 101, Logical: 0, NodeID: "a"}

		if !a.Before(b) || !b.After(a) || !a.Before(c) || !c.Before(d) {
			t.Fatal("total ordering failed across WallMs/Logical/NodeID")
		}
		if a.Compare(a) != 0 || d.Compare(c) != 1 || c.Compare(d) != -1 {
			t.Fatal("Compare symmetry/antisymmetry failed")
		}
		if !(HLC{}).IsZero() || a.IsZero() {
			t.Fatal("IsZero returned wrong result")
		}

		// Invalid ParseHLC inputs.
		for _, bad := range []string{"", "nocolon", "100:onlyone", "abc:1:n", "100:xyz:n"} {
			if _, ok := ParseHLC(bad); ok {
				t.Fatalf("ParseHLC(%q) unexpectedly succeeded", bad)
			}
		}
	})

	t.Run("Clock_nil_skew_and_Receive_all_branches", func(t *testing.T) {
		var nilClock *Clock
		if nilClock.NodeID() != "" || !nilClock.Last().IsZero() {
			t.Fatal("nil Clock getters must return zero values")
		}
		if nilClock.Now().WallMs == 0 {
			t.Fatal("nil Clock.Now() must return positive wall time")
		}
		rem := HLC{WallMs: 500, Logical: 3, NodeID: "remote"}
		if got := nilClock.Receive(rem); got != rem {
			t.Fatalf("nil Clock.Receive got %v, want %v", got, rem)
		}

		wall := int64(1000)
		clk := NewClockWithNow("node-a", func() int64 { return wall })
		if clk.NodeID() != "node-a" {
			t.Fatalf("NodeID got %q, want node-a", clk.NodeID())
		}
		t1 := clk.Now()
		if t1.WallMs != 1000 || t1.Logical != 0 {
			t.Fatalf("t1 got %v, want 1000:0", t1)
		}

		// Backward clock skew: wall goes backwards to 900, logical increments.
		wall = 900
		t2 := clk.Now()
		if !t2.After(t1) || t2.WallMs != 1000 || t2.Logical != 1 {
			t.Fatalf("backward skew t2 got %v, want 1000:1", t2)
		}

		// Receive when remote is far ahead (future clock skew).
		t3 := clk.Receive(HLC{WallMs: 2000, Logical: 5, NodeID: "node-b"})
		if t3.WallMs != 2000 || t3.Logical != 6 {
			t.Fatalf("remote ahead t3 got %v, want 2000:6", t3)
		}

		// Receive equal WallMs with lower remote logical (prevLog >= remote.Logical).
		t4 := clk.Receive(HLC{WallMs: 2000, Logical: 2, NodeID: "node-b"})
		if t4.WallMs != 2000 || t4.Logical != 7 {
			t.Fatalf("equal wall lower remote t4 got %v, want 2000:7", t4)
		}

		// Receive equal WallMs with higher remote logical.
		t5 := clk.Receive(HLC{WallMs: 2000, Logical: 10, NodeID: "node-b"})
		if t5.WallMs != 2000 || t5.Logical != 11 {
			t.Fatalf("equal wall higher remote t5 got %v, want 2000:11", t5)
		}

		// Receive older remote while local wall stays ahead (nextWall == prevWall).
		t6 := clk.Receive(HLC{WallMs: 1500, Logical: 99, NodeID: "node-b"})
		if t6.WallMs != 2000 || t6.Logical != 12 {
			t.Fatalf("local ahead t6 got %v, want 2000:12", t6)
		}

		// Receive when local physical wall jumps ahead of both prev and remote.
		wall = 5000
		t7 := clk.Receive(HLC{WallMs: 1500, Logical: 99, NodeID: "node-b"})
		if t7.WallMs != 5000 || t7.Logical != 0 {
			t.Fatalf("phys ahead t7 got %v, want 5000:0", t7)
		}
		if clk.Last() != t7 {
			t.Fatalf("Last() got %v, want %v", clk.Last(), t7)
		}

		// Logical uint32 wraparound carries into WallMs.
		clk.mu.Lock()
		clk.last = HLC{WallMs: 5000, Logical: math.MaxUint32, NodeID: "node-a"}
		clk.mu.Unlock()
		t8 := clk.Now()
		if t8.WallMs != 5001 || t8.Logical != 0 {
			t.Fatalf("wraparound Now() got %v, want 5001:0", t8)
		}
	})

	t.Run("LastWriteWins_and_FieldMerge_edges", func(t *testing.T) {
		l := coverDoc{ID: "1", Title: "local", UpdatedAt: 10, TitleAt: HLC{WallMs: 10, NodeID: "a"}}
		r := coverDoc{ID: "1", Title: "remote", UpdatedAt: 10, TitleAt: HLC{WallMs: 10, NodeID: "b"}}

		// Nil clockOf / updatedAt defaults to remote.
		if got := LastWriteWinsHLC[coverDoc](nil)(l, r); got.Title != "remote" {
			t.Fatalf("nil clockOf LWW-HLC got %q, want remote", got.Title)
		}
		if got := LastWriteWins[coverDoc](nil)(l, r); got.Title != "remote" {
			t.Fatalf("nil updatedAt LWW got %q, want remote", got.Title)
		}
		// Equal integer timestamps break tie in favor of remote.
		if got := LastWriteWins(func(d coverDoc) int64 { return d.UpdatedAt })(l, r); got.Title != "remote" {
			t.Fatalf("equal UpdatedAt LWW got %q, want remote", got.Title)
		}
		// NodeID breaks equal WallMs/Logical tie in HLC ("b" > "a").
		if got := LastWriteWinsHLC(func(d coverDoc) HLC { return d.TitleAt })(l, r); got.Title != "remote" {
			t.Fatalf("HLC tie-break got %q, want remote", got.Title)
		}
		if got := LastWriteWinsHLC(func(d coverDoc) HLC { return d.TitleAt })(r, l); got.Title != "remote" {
			t.Fatalf("reversed HLC tie-break got %q, want remote", got.Title)
		}

		// Empty FieldMerge returns remote.
		if got := FieldMerge[coverDoc]()(l, r); got.Title != "remote" {
			t.Fatalf("empty FieldMerge got %q, want remote", got.Title)
		}
		// MergeField with nil get/set, equal field, and nil updatedAt.
		resolver := FieldMerge(
			MergeField[coverDoc, string](nil, nil, nil),
			MergeField(func(d coverDoc) string { return d.Title }, func(d *coverDoc, v string) { d.Title = v }, nil),
			MergeField(func(d coverDoc) string { return d.Body }, func(d *coverDoc, v string) { d.Body = v }, func(d coverDoc) HLC { return d.BodyAt }),
		)
		localEdit := coverDoc{ID: "1", Title: "LT", Body: "same", BodyAt: HLC{WallMs: 5, NodeID: "a"}}
		remoteEdit := coverDoc{ID: "1", Title: "RT", Body: "same", BodyAt: HLC{WallMs: 9, NodeID: "b"}}
		merged := resolver(localEdit, remoteEdit)
		if merged.Title != "RT" || merged.Body != "same" {
			t.Fatalf("got %+v, want Title=RT Body=same", merged)
		}

		// MergeFieldWithClock with nil get/set and nil getClock/setClock.
		mw := FieldMerge(
			MergeFieldWithClock[coverDoc, string](nil, nil, nil, nil),
			MergeFieldWithClock(
				func(d coverDoc) string { return d.Title },
				func(d *coverDoc, v string) { d.Title = v },
				nil,
				nil,
			),
		)
		if got := mw(localEdit, remoteEdit); got.Title != "RT" {
			t.Fatalf("MergeFieldWithClock nil clocks got %q, want RT", got.Title)
		}
	})
}

func TestCoverEngineGuardsCodecsAndTombstones(t *testing.T) {
	t.Run("nil_engine_and_enum_strings", func(t *testing.T) {
		var nilEng *Engine[string]
		if nilEng.List() != nil || nilEng.Status(rx.Untracked()) != StatusIdle || nilEng.PendingCount(rx.Untracked()) != 0 || nilEng.Err(rx.Untracked()) != nil || nilEng.Cursor() != 0 {
			t.Fatal("nil Engine getters must return zero values")
		}
		nilEng.Close()
		if !errors.Is(nilEng.checkReady(), ErrClosed) {
			t.Fatalf("nil checkReady got %v, want ErrClosed", nilEng.checkReady())
		}
		if OpKind(99).String() != "unknown" || SyncStatus(99).String() != "unknown" {
			t.Fatal("unknown enum String() mismatch")
		}
	})

	t.Run("New_nil_ctx_canceled_and_corrupt_meta", func(t *testing.T) {
		//nolint:staticcheck // intentionally testing nil ctx guard
		eng := New(nil, Options[string]{})
		if err := eng.Load(nil); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("missing DB Load got %v, want ErrInvalidOptions", err)
		}
		eng.Close()

		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		closed := New(cctx, Options[string]{})
		if err := closed.Put(context.Background(), "x"); !errors.Is(err, ErrClosed) {
			t.Fatalf("canceled New Put got %v, want ErrClosed", err)
		}

		// Corrupt cursor in MetaStore surfaces parse error on Load.
		db := coverOpenDB(t, "cover-corrupt-meta", "docs", "meta")
		metaEng := New(context.Background(), Options[string]{
			DB:        db,
			Store:     "docs",
			MetaStore: "meta",
			Key:       func(s string) string { return s },
		})
		t.Cleanup(metaEng.Close)
		if err := idb.Put(context.Background(), db, "meta", metaEng.cursorKey(), []byte("not-a-number")); err != nil {
			t.Fatalf("seed corrupt cursor failed: %v", err)
		}
		if err := metaEng.Load(context.Background()); err == nil {
			t.Fatal("expected Load error on corrupt cursor")
		}

		// Corrupt outbox entry helpers.
		if _, err := metaEng.decodeOutboxEntry([]byte{1, 2}); err == nil {
			t.Fatal("expected error for short outbox entry")
		}
		badKind := make([]byte, outboxHeaderSize)
		badKind[0] = outboxEntryVersion
		badKind[1] = 99
		if _, err := metaEng.decodeOutboxEntry(badKind); err == nil {
			t.Fatal("expected error for corrupt outbox kind")
		}
		truncID := make([]byte, outboxHeaderSize)
		truncID[0] = outboxEntryVersion
		truncID[1] = byte(OpPut)
		putBEUint32(truncID[18:22], 10)
		if _, err := metaEng.decodeOutboxEntry(truncID); err == nil {
			t.Fatal("expected error for truncated outbox entry")
		}
		if _, ok := decodeOutboxSeq([]byte{0}); ok {
			t.Fatal("expected decodeOutboxSeq to reject short buffer")
		}
	})

	t.Run("builtin_encode_decode_items", func(t *testing.T) {
		bytesEng := New(context.Background(), Options[[]byte]{})
		enc, err := bytesEng.encodeItem([]byte("hi"))
		if err != nil || !bytes.Equal(enc, []byte("hi")) {
			t.Fatalf("[]byte encode got (%q, %v)", enc, err)
		}
		if dec, err := bytesEng.decodeItem(enc); err != nil || !bytes.Equal(dec, []byte("hi")) {
			t.Fatalf("[]byte decode got (%q, %v)", dec, err)
		}

		intEng := New(context.Background(), Options[int]{})
		if dec, err := intEng.decodeItem([]byte("bad")); err == nil || dec != 0 {
			t.Fatalf("bad int decode got (%d, %v)", dec, err)
		}
		i64Eng := New(context.Background(), Options[int64]{})
		if enc, err := i64Eng.encodeItem(-7); err != nil {
			t.Fatalf("int64 encode failed: %v", err)
		} else if dec, err := i64Eng.decodeItem(enc); err != nil || dec != -7 {
			t.Fatalf("int64 decode got (%d, %v)", dec, err)
		}
		f64Eng := New(context.Background(), Options[float64]{})
		if enc, err := f64Eng.encodeItem(3.25); err != nil {
			t.Fatalf("float64 encode failed: %v", err)
		} else if dec, err := f64Eng.decodeItem(enc); err != nil || dec != 3.25 {
			t.Fatalf("float64 decode got (%v, %v)", dec, err)
		}
		boolEng := New(context.Background(), Options[bool]{})
		if enc, err := boolEng.encodeItem(true); err != nil {
			t.Fatalf("bool encode failed: %v", err)
		} else if dec, err := boolEng.decodeItem(enc); err != nil || !dec {
			t.Fatalf("bool decode got (%v, %v)", dec, err)
		}
		structEng := New(context.Background(), Options[coverDoc]{})
		if _, err := structEng.encodeItem(coverDoc{}); !errors.Is(err, idb.ErrNoCodec) {
			t.Fatalf("struct encode got %v, want ErrNoCodec", err)
		}
		if _, err := structEng.decodeItem(nil); !errors.Is(err, idb.ErrNoCodec) {
			t.Fatalf("struct decode got %v, want ErrNoCodec", err)
		}
	})

	t.Run("tombstone_protects_dirty_put_and_dirty_delete", func(t *testing.T) {
		db := coverOpenDB(t, "cover-tombstones", "docs")
		ctx := context.Background()
		eng := New(ctx, Options[coverDoc]{
			DB:    db,
			Store: "docs",
			Codec: coverDocCodec(),
			Key:   func(d coverDoc) string { return d.ID },
			Pull: func(context.Context, int64) ([]coverDoc, []string, int64, error) {
				// Server tries to delete "keep" (dirty put) and resurrect "gone" (dirty delete).
				return []coverDoc{{ID: "gone", Title: "resurrected"}, {ID: ""}}, []string{"keep", ""}, 5, nil
			},
			IsOffline: func(err error) bool { return err.Error() == "net down" },
		})
		t.Cleanup(eng.Close)

		if err := eng.Put(ctx, coverDoc{ID: "keep", Title: "local edit"}); err != nil {
			t.Fatalf("Put keep failed: %v", err)
		}
		if err := eng.Delete(ctx, "gone"); err != nil {
			t.Fatalf("Delete gone failed: %v", err)
		}
		if err := eng.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow failed: %v", err)
		}
		if _, ok := eng.List().Peek("keep"); !ok {
			t.Fatal("remote tombstone wiped pending local put")
		}
		if _, ok := eng.List().Peek("gone"); ok {
			t.Fatal("remote upsert resurrected pending local delete")
		}
		if st := eng.statusForError(errors.New("net down")); st != StatusOffline {
			t.Fatalf("IsOffline predicate status got %v, want StatusOffline", st)
		}
	})
}

func TestCoverCollectionLeaderPresenceAndSyncedListEdges(t *testing.T) {
	t.Run("collection_nil_and_leader_presence_helpers", func(t *testing.T) {
		var nilCol *Collection[string]
		if nilCol.List() != nil || nilCol.Status(rx.Untracked()) != StatusIdle || nilCol.PendingCount(rx.Untracked()) != 0 ||
			nilCol.IsLeader(rx.Untracked()) || nilCol.Err(rx.Untracked()) != nil || nilCol.Presence(rx.Untracked()) != nil ||
			nilCol.Cursor() != 0 || nilCol.PeerID() != "" {
			t.Fatal("nil Collection getters must return zero values")
		}
		nilCol.SetPresence("", "", "")
		nilCol.ClearPresence("")
		if !errors.Is(nilCol.Load(context.Background()), ErrClosed) ||
			!errors.Is(nilCol.Put(context.Background(), "a"), ErrClosed) ||
			!errors.Is(nilCol.Delete(context.Background(), "a"), ErrClosed) ||
			!errors.Is(nilCol.SyncNow(context.Background()), ErrClosed) ||
			!errors.Is(nilCol.ApplyDelta(context.Background(), Delta[string]{}), ErrClosed) {
			t.Fatal("nil Collection mutators must return ErrClosed")
		}
		nilCol.Close()

		// decodeFields error cases.
		for _, bad := range [][]byte{{}, []byte("bad"), []byte("x:a"), []byte("-1:a"), []byte("5:ab")} {
			if _, ok := decodeFields(bad); ok {
				t.Fatalf("decodeFields(%q) unexpectedly succeeded", bad)
			}
		}
		if equalPeerStates([]PeerState{{PeerID: "a"}}, nil) {
			t.Fatal("equalPeerStates len mismatch returned true")
		}
		if equalPeerStates([]PeerState{{PeerID: "a"}}, []PeerState{{PeerID: "b"}}) {
			t.Fatal("equalPeerStates value mismatch returned true")
		}

		// Two-tab collection tie-breaking and sync error forwarding.
		hub := realtime.NewBroadcastHub()
		ctx := realtime.WithBroadcastHub(context.Background(), hub)
		db := coverOpenDB(t, "cover-col-edge", "docs")
		busA, err := realtime.OpenChannelWithHub(ctx, hub, "col-edge")
		if err != nil {
			t.Fatalf("open busA: %v", err)
		}
		lbusA, err := realtime.OpenChannelWithHub(ctx, hub, "col-edge-leader")
		if err != nil {
			t.Fatalf("open lbusA: %v", err)
		}
		busB, err := realtime.OpenChannelWithHub(ctx, hub, "col-edge")
		if err != nil {
			t.Fatalf("open busB: %v", err)
		}
		lbusB, err := realtime.OpenChannelWithHub(ctx, hub, "col-edge-leader")
		if err != nil {
			t.Fatalf("open lbusB: %v", err)
		}
		t.Cleanup(func() {
			_ = busA.Close()
			_ = lbusA.Close()
			_ = busB.Close()
			_ = lbusB.Close()
		})

		colA := NewCollection(ctx, CollectionOptions[coverDoc]{
			DB:              db,
			Store:           "docs",
			Codec:           coverDocCodec(),
			Key:             func(d coverDoc) string { return d.ID },
			Bus:             busA,
			LeaderBus:       lbusA,
			ShareConnection: true,
			PeerID:          "peer-a",
			Push: func(context.Context, []Mutation[coverDoc]) error {
				return ErrOffline
			},
		})
		colB := NewCollection(ctx, CollectionOptions[coverDoc]{
			DB:              db,
			Store:           "docs",
			Codec:           coverDocCodec(),
			Key:             func(d coverDoc) string { return d.ID },
			Bus:             busB,
			LeaderBus:       lbusB,
			ShareConnection: true,
			PeerID:          "peer-b",
		})
		t.Cleanup(colA.Close)
		t.Cleanup(colB.Close)

		if !colA.IsLeader(rx.Untracked()) || colB.IsLeader(rx.Untracked()) {
			t.Fatalf("expected peer-a leader and peer-b follower; got %v/%v", colA.IsLeader(rx.Untracked()), colB.IsLeader(rx.Untracked()))
		}
		if colA.PeerID() != "peer-a" || colA.Status(rx.Untracked()) != StatusIdle || colA.Err(rx.Untracked()) != nil {
			t.Fatal("unexpected initial colA state")
		}

		// Follower Put + SyncNow forwards to leader; leader Push returns ErrOffline.
		if err := colB.Put(ctx, coverDoc{ID: "d1", Title: "hi"}); err != nil {
			t.Fatalf("colB.Put failed: %v", err)
		}
		if err := colB.SyncNow(ctx); !errors.Is(err, ErrOffline) {
			t.Fatalf("colB.SyncNow got %v, want ErrOffline", err)
		}

		// Presence set, stale ignored, clear, and resign handover.
		colA.SetPresence("", "d1", "editing")
		colB.handlePresenceSet("peer-a", "d1", "stale", "1")
		if ps := colB.Presence(rx.Untracked()); len(ps) != 1 || ps[0].Status != "editing" {
			t.Fatalf("stale presence overwrote state: %+v", ps)
		}
		colA.ClearPresence("")
		if ps := colB.Presence(rx.Untracked()); len(ps) != 0 {
			t.Fatalf("expected empty presence after ClearPresence, got %+v", ps)
		}

		// Closing leader hands leadership to follower.
		colA.Close()
		if !colB.IsLeader(rx.Untracked()) {
			t.Fatal("expected peer-b to take leadership after peer-a closed")
		}
	})

	t.Run("synced_list_nil_guards_codecs_and_errors", func(t *testing.T) {
		var nilSL *SyncedList[string, string]
		if nilSL.List() != nil || nilSL.IsReady(rx.Untracked()) || nilSL.Err(rx.Untracked()) != nil {
			t.Fatal("nil SyncedList reads must return zero values")
		}
		if !errors.Is(nilSL.Put(context.Background(), "x"), ErrClosed) ||
			!errors.Is(nilSL.PutMany(context.Background(), []string{"x"}), ErrClosed) ||
			!errors.Is(nilSL.Delete(context.Background(), "x"), ErrClosed) ||
			!errors.Is(nilSL.DeleteMany(context.Background(), []string{"x"}), ErrClosed) ||
			!errors.Is(nilSL.Replace(context.Background(), []string{"x"}), ErrClosed) ||
			nilSL.Close() != nil {
			t.Fatal("nil SyncedList guards failed")
		}

		// Invalid options and canceled context.
		if _, err := NewSyncedList(context.Background(), SyncedListOptions[string, string]{}); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("invalid opts got %v, want ErrInvalidOptions", err)
		}
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := NewSyncedList(cctx, SyncedListOptions[string, string]{
			DBName: "x", StoreName: "s", Key: func(s string) string { return s },
		}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled NewSyncedList got %v, want context.Canceled", err)
		}

		// defaultEncodeKey / defaultDecodeKey round-trips for numeric types.
		if got := defaultEncodeKey(int64(-42)); got != "-42" {
			t.Fatalf("int64 key got %q, want -42", got)
		}
		if v, err := defaultDecodeKey[int64]("-42"); err != nil || v != -42 {
			t.Fatalf("decode int64 key got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[uint32]("99"); err != nil || v != 99 {
			t.Fatalf("decode uint32 key got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[int8]("-5"); err != nil || v != -5 {
			t.Fatalf("decode int8 key got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[uint8]("7"); err != nil || v != 7 {
			t.Fatalf("decode uint8 key got (%d, %v)", v, err)
		}
		type badKey struct{ a int }
		if _, err := defaultDecodeKey[badKey]("1"); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("unsupported key decode got %v, want ErrInvalidOptions", err)
		}

		// encodeSyncedItem / decodeSyncedItem scalar round-trips and error paths.
		if raw, err := encodeSyncedItem(int64(123456), nil); err != nil {
			t.Fatalf("encode int64: %v", err)
		} else if got, err := decodeSyncedItem[int64](nil, raw); err != nil || got != 123456 {
			t.Fatalf("decode int64 got (%d, %v)", got, err)
		}
		if raw, err := encodeSyncedItem(float64(9.5), nil); err != nil {
			t.Fatalf("encode float64: %v", err)
		} else if got, err := decodeSyncedItem[float64](nil, raw); err != nil || got != 9.5 {
			t.Fatalf("decode float64 got (%v, %v)", got, err)
		}
		if raw, err := encodeSyncedItem(true, nil); err != nil {
			t.Fatalf("encode bool: %v", err)
		} else if got, err := decodeSyncedItem[bool](nil, raw); err != nil || !got {
			t.Fatalf("decode bool got (%v, %v)", got, err)
		}
		if _, err := decodeSyncedItem[bool](nil, []byte{9}); !errors.Is(err, idb.ErrCodec) {
			t.Fatalf("invalid bool decode got %v, want ErrCodec", err)
		}
		if _, err := decodeSyncedItem[int](nil, []byte{1, 2}); !errors.Is(err, idb.ErrCodec) {
			t.Fatalf("short int decode got %v, want ErrCodec", err)
		}
		if _, err := encodeSyncedItem(coverDoc{}, nil); !errors.Is(err, idb.ErrNoCodec) {
			t.Fatalf("struct encode got %v, want ErrNoCodec", err)
		}

		// waitOp returns ctx.Err() when canceled.
		done := make(chan error)
		if err := waitOp(cctx, done); !errors.Is(err, context.Canceled) {
			t.Fatalf("waitOp canceled got %v, want context.Canceled", err)
		}
	})
}

func TestCoverRemainingSyncCollectionAndSyncedListPaths(t *testing.T) {
	t.Run("all_default_key_codecs_and_synced_item_codecs", func(t *testing.T) {
		if got := defaultEncodeKey(int(-3)); got != "-3" {
			t.Fatalf("int key got %q", got)
		}
		if got := defaultEncodeKey(int32(32)); got != "32" {
			t.Fatalf("int32 key got %q", got)
		}
		if got := defaultEncodeKey(int16(-16)); got != "-16" {
			t.Fatalf("int16 key got %q", got)
		}
		if got := defaultEncodeKey(int8(-8)); got != "-8" {
			t.Fatalf("int8 key got %q", got)
		}
		if got := defaultEncodeKey(uint(9)); got != "9" {
			t.Fatalf("uint key got %q", got)
		}
		if got := defaultEncodeKey(uint64(64)); got != "64" {
			t.Fatalf("uint64 key got %q", got)
		}
		if got := defaultEncodeKey(uint32(32)); got != "32" {
			t.Fatalf("uint32 key got %q", got)
		}
		if got := defaultEncodeKey(uint16(16)); got != "16" {
			t.Fatalf("uint16 key got %q", got)
		}
		if got := defaultEncodeKey(uint8(8)); got != "8" {
			t.Fatalf("uint8 key got %q", got)
		}
		if got := defaultEncodeKey(uintptr(11)); got != "11" {
			t.Fatalf("uintptr key got %q", got)
		}
		type customKey struct{ x int }
		if got := defaultEncodeKey(customKey{1}); got != "" {
			t.Fatalf("unsupported key encode got %q, want empty", got)
		}

		if v, err := defaultDecodeKey[int]("-3"); err != nil || v != -3 {
			t.Fatalf("decode int got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[int32]("32"); err != nil || v != 32 {
			t.Fatalf("decode int32 got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[int16]("-16"); err != nil || v != -16 {
			t.Fatalf("decode int16 got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[uint]("9"); err != nil || v != 9 {
			t.Fatalf("decode uint got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[uint64]("64"); err != nil || v != 64 {
			t.Fatalf("decode uint64 got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[uint16]("16"); err != nil || v != 16 {
			t.Fatalf("decode uint16 got (%d, %v)", v, err)
		}
		if v, err := defaultDecodeKey[uintptr]("11"); err != nil || v != 11 {
			t.Fatalf("decode uintptr got (%d, %v)", v, err)
		}

		// Synced item []byte, string, int, bool(false), and error cases.
		if raw, err := encodeSyncedItem([]byte("ab"), nil); err != nil {
			t.Fatalf("encode []byte: %v", err)
		} else if got, err := decodeSyncedItem[[]byte](nil, raw); err != nil || !bytes.Equal(got, []byte("ab")) {
			t.Fatalf("decode []byte got (%q, %v)", got, err)
		}
		if raw, err := encodeSyncedItem("txt", nil); err != nil {
			t.Fatalf("encode string: %v", err)
		} else if got, err := decodeSyncedItem[string](nil, raw); err != nil || got != "txt" {
			t.Fatalf("decode string got (%q, %v)", got, err)
		}
		if raw, err := encodeSyncedItem(int(77), nil); err != nil {
			t.Fatalf("encode int: %v", err)
		} else if got, err := decodeSyncedItem[int](nil, raw); err != nil || got != 77 {
			t.Fatalf("decode int got (%d, %v)", got, err)
		}
		if raw, err := encodeSyncedItem(false, nil); err != nil {
			t.Fatalf("encode false: %v", err)
		} else if got, err := decodeSyncedItem[bool](nil, raw); err != nil || got {
			t.Fatalf("decode false got (%v, %v)", got, err)
		}
		if _, err := decodeSyncedItem[int64](nil, []byte{1}); !errors.Is(err, idb.ErrCodec) {
			t.Fatalf("short int64 got %v, want ErrCodec", err)
		}
		if _, err := decodeSyncedItem[float64](nil, []byte{1}); !errors.Is(err, idb.ErrCodec) {
			t.Fatalf("short float64 got %v, want ErrCodec", err)
		}
		if _, err := decodeSyncedItem[coverDoc](nil, []byte{1}); !errors.Is(err, idb.ErrNoCodec) {
			t.Fatalf("struct decode got %v, want ErrNoCodec", err)
		}
	})

	t.Run("synced_list_messages_empty_batches_and_version_upgrade", func(t *testing.T) {
		sl, err := NewSyncedList(context.Background(), SyncedListOptions[int, int]{
			DBName:    "cover-sl-v2",
			StoreName: "nums",
			Version:   2,
			Key:       func(v int) int { return v },
		})
		if err != nil {
			t.Fatalf("NewSyncedList v2 failed: %v", err)
		}
		t.Cleanup(func() { _ = sl.Close() })

		// Empty PutMany / DeleteMany are no-ops.
		if err := sl.PutMany(context.Background(), nil); err != nil {
			t.Fatalf("empty PutMany failed: %v", err)
		}
		if err := sl.DeleteMany(context.Background(), nil); err != nil {
			t.Fatalf("empty DeleteMany failed: %v", err)
		}

		// Malformed, self-echo, and short frames must be ignored safely.
		sl.onMessage([]byte("bad"))
		sl.onMessage(encodeFields("SL:put", sl.senderID, "12345678"))
		sl.onMessage(encodeFields("SL:put", "other"))
		sl.onMessage(encodeFields("SL:del", "other"))

		// Decode errors surface on sl.Err().
		sl.onMessage(encodeFields("SL:put", "other", "short"))
		if sl.Err(rx.Untracked()) == nil {
			t.Fatal("expected decode error for SL:put")
		}
		sl.onMessage(encodeFields("SL:putm", "other", "short"))
		sl.onMessage(encodeFields("SL:del", "other", "notanint"))
		sl.onMessage(encodeFields("SL:delm", "other", "notanint"))
		sl.onMessage(encodeFields("SL:repl", "other", "short"))

		// Valid remote put without Less uses upsertLocalList fast path.
		raw10, err := encodeSyncedItem(10, nil)
		if err != nil {
			t.Fatalf("encode 10: %v", err)
		}
		sl.onMessage(encodeFields("SL:put", "other", string(raw10)))
		if _, ok := sl.List().Peek(10); !ok {
			t.Fatal("expected key 10 after valid SL:put")
		}
		// Valid remote replace swaps contents.
		raw20, err := encodeSyncedItem(20, nil)
		if err != nil {
			t.Fatalf("encode 20: %v", err)
		}
		sl.onMessage(encodeFields("SL:repl", "other", string(raw20)))
		if got := sl.List().PeekAll(); len(got) != 1 || got[0] != 20 {
			t.Fatalf("after SL:repl got %v, want [20]", got)
		}
		// Closing prevents further messages and calls.
		_ = sl.Close()
		sl.onMessage(encodeFields("SL:put", "other", string(raw10)))
		if !errors.Is(sl.Put(context.Background(), 30), ErrClosed) {
			t.Fatal("closed Put must return ErrClosed")
		}
	})

	t.Run("collection_pull_error_leader_demotion_and_presence_req", func(t *testing.T) {
		hub := realtime.NewBroadcastHub()
		ctx := realtime.WithBroadcastHub(context.Background(), hub)
		db := coverOpenDB(t, "cover-col-more", "docs")
		pullErr := errors.New("pull failed")

		col := NewCollection(ctx, CollectionOptions[coverDoc]{
			DB:              db,
			Store:           "docs",
			Codec:           coverDocCodec(),
			Key:             func(d coverDoc) string { return d.ID },
			Channel:         "cover-col-more-ch",
			LeaderChannel:   "cover-col-more-ldr",
			ShareConnection: true,
			PeerID:          "peer-z",
			Pull: func(context.Context, int64) ([]coverDoc, []string, int64, error) {
				return nil, nil, 0, pullErr
			},
		})
		t.Cleanup(col.Close)

		// Load, Put empty key, Delete empty key, SyncNow pull error, ApplyDelta canceled.
		if err := col.Load(context.Background()); err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if err := col.Put(context.Background(), coverDoc{ID: ""}); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("empty Put got %v, want ErrInvalidOptions", err)
		}
		if err := col.Delete(context.Background(), ""); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("empty Delete got %v, want ErrInvalidOptions", err)
		}
		if err := col.SyncNow(context.Background()); !errors.Is(err, pullErr) {
			t.Fatalf("SyncNow pull err got %v, want %v", err, pullErr)
		}
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := col.SyncNow(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled SyncNow got %v, want context.Canceled", err)
		}
		if err := col.ApplyDelta(cctx, Delta[coverDoc]{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled ApplyDelta got %v, want context.Canceled", err)
		}

		// Presence request re-announces owned peer state; unknown leave is no-op.
		col.SetPresence("peer-z", "doc1", "viewing")
		peerBus, err := realtime.OpenChannelWithHub(ctx, hub, "cover-col-more-ch")
		if err != nil {
			t.Fatalf("open peerBus: %v", err)
		}
		t.Cleanup(func() { _ = peerBus.Close() })
		var sawReannounce bool
		peerBus.OnMessage(func(raw []byte) {
			fields, ok := decodeFields(raw)
			if ok && len(fields) >= 4 && fields[0] == "P:set" && fields[1] == "peer-z" && fields[3] == "viewing" {
				sawReannounce = true
			}
		})
		col.handlePresenceReq()
		if !sawReannounce {
			t.Fatal("expected handlePresenceReq to re-announce owned presence")
		}
		col.handlePresenceLeave("")
		col.handlePresenceLeave("does-not-exist")

		// Sync error decoding (non-offline custom error).
		col.handleSyncErr("3", "custom remote err")
		if col.Status(rx.Untracked()) != StatusError || col.Err(rx.Untracked()) == nil || col.Err(rx.Untracked()).Error() != "custom remote err" {
			t.Fatalf("handleSyncErr got status=%v err=%v", col.Status(rx.Untracked()), col.Err(rx.Untracked()))
		}

		// Leader tie-break: higher PeerID ("peer-z") yields to lower PeerID ("peer-a").
		col.handleLeaderFields([]string{"L:hello", "peer-a"})
		col.handleLeaderFields([]string{"L:leader", "peer-a"})
		if col.IsLeader(rx.Untracked()) {
			t.Fatal("peer-z should have yielded leadership to peer-a")
		}
		// Resign from unrelated peer is ignored.
		col.handleLeaderFields([]string{"L:resign", "peer-m"})
		if col.IsLeader(rx.Untracked()) {
			t.Fatal("resign from non-leader should not promote peer-z")
		}
		// Peer put/delete with empty ID ignored.
		col.handlePeerPut("", "tok")
		col.handlePeerDelete("", "tok")
		col.handleSyncRequest() // follower ignores
	})

	t.Run("engine_put_delete_syncnow_guards", func(t *testing.T) {
		db := coverOpenDB(t, "cover-eng-guards", "docs", "meta")
		ctx := context.Background()
		eng := New(ctx, Options[string]{
			DB:        db,
			Store:     "docs",
			MetaStore: "meta",
			Key:       func(s string) string { return s },
			Push:      func(context.Context, []Mutation[string]) error { return errors.New("push boom") },
		})
		t.Cleanup(eng.Close)

		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if err := eng.Load(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Load got %v", err)
		}
		if err := eng.Put(cctx, "a"); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Put got %v", err)
		}
		if err := eng.Delete(cctx, "a"); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Delete got %v", err)
		}
		if err := eng.SyncNow(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled SyncNow got %v", err)
		}
		if err := eng.Put(ctx, ""); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("empty Put got %v", err)
		}
		if err := eng.Delete(ctx, ""); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("empty Delete got %v", err)
		}
		// Put + Delete with MetaStore, then SyncNow hits push error and keeps outbox.
		if err := eng.Put(ctx, "k1"); err != nil {
			t.Fatalf("Put k1 failed: %v", err)
		}
		if err := eng.Delete(ctx, "k2"); err != nil {
			t.Fatalf("Delete k2 failed: %v", err)
		}
		if err := eng.SyncNow(ctx); err == nil {
			t.Fatal("expected push error")
		}
		if eng.PendingCount(rx.Untracked()) != 2 || eng.Status(rx.Untracked()) != StatusError {
			t.Fatalf("expected 2 pending and StatusError, got %d / %v", eng.PendingCount(rx.Untracked()), eng.Status(rx.Untracked()))
		}
		eng.Close()
		eng.onPeerMessage() // closed no-op
	})
}
