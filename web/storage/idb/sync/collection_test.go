//go:build !js || !wasm

package idbsync_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"
)

type hlcDoc struct {
	ID        string
	Title     string
	TitleAt   idbsync.HLC
	Body      string
	BodyAt    idbsync.HLC
	UpdatedAt idbsync.HLC
}

type hlcDocCodec struct{}

func (hlcDocCodec) Encode(d hlcDoc) ([]byte, error) {
	return []byte(
		d.ID + "\x1f" +
			d.Title + "\x1f" +
			d.TitleAt.String() + "\x1f" +
			d.Body + "\x1f" +
			d.BodyAt.String() + "\x1f" +
			d.UpdatedAt.String(),
	), nil
}

func (hlcDocCodec) Decode(data []byte) (hlcDoc, error) {
	parts := strings.Split(string(data), "\x1f")
	if len(parts) != 6 {
		return hlcDoc{}, errors.New("corrupt hlcDoc")
	}
	titleAt, ok1 := idbsync.ParseHLC(parts[2])
	bodyAt, ok2 := idbsync.ParseHLC(parts[4])
	updAt, ok3 := idbsync.ParseHLC(parts[5])
	if !ok1 || !ok2 || !ok3 {
		return hlcDoc{}, errors.New("corrupt hlc timestamp")
	}
	return hlcDoc{
		ID:        parts[0],
		Title:     parts[1],
		TitleAt:   titleAt,
		Body:      parts[3],
		BodyAt:    bodyAt,
		UpdatedAt: updAt,
	}, nil
}

func TestHLCMonotonicitySkewAndParseRoundTrip(t *testing.T) {
	// 1. Monotonicity across flat clock, forward jump, and backward clock skew.
	var phys int64 = 1_000
	clk := idbsync.NewClockWithNow("node-a", func() int64 { return phys })

	t1 := clk.Now()
	if t1.WallMs != 1_000 || t1.Logical != 0 || t1.NodeID != "node-a" {
		t.Fatalf("t1 = %+v, want {1000 0 node-a}", t1)
	}

	// Same physical millisecond increments Logical.
	t2 := clk.Now()
	if !t2.After(t1) || t2.WallMs != 1_000 || t2.Logical != 1 {
		t.Fatalf("t2 = %+v, want WallMs=1000 Logical=1 after t1", t2)
	}

	// Physical clock jumps backward (NTP skew): HLC remains strictly monotonic.
	phys = 850
	t3 := clk.Now()
	if !t3.After(t2) || t3.WallMs != 1_000 || t3.Logical != 2 {
		t.Fatalf("t3 = %+v, want WallMs=1000 Logical=2 after backward skew", t3)
	}

	// Physical clock advances past last WallMs: Logical resets to 0.
	phys = 2_000
	t4 := clk.Now()
	if !t4.After(t3) || t4.WallMs != 2_000 || t4.Logical != 0 {
		t.Fatalf("t4 = %+v, want WallMs=2000 Logical=0", t4)
	}

	// 2. Causal Receive across severely skewed remote clocks.
	// Remote device is 60 seconds ahead of local physical clock.
	remoteFuture := idbsync.HLC{WallMs: 62_000, Logical: 7, NodeID: "node-b"}
	r1 := clk.Receive(remoteFuture)
	if !r1.After(t4) || !r1.After(remoteFuture) {
		t.Fatalf("r1 = %+v must order after both t4 (%+v) and remoteFuture (%+v)", r1, t4, remoteFuture)
	}
	if r1.WallMs != 62_000 || r1.Logical != 8 || r1.NodeID != "node-a" {
		t.Fatalf("r1 = %+v, want {62000 8 node-a}", r1)
	}

	// Subsequent local Now() while physical clock is still at 2_000 preserves causal order.
	afterRecv := clk.Now()
	if !afterRecv.After(r1) || afterRecv.WallMs != 62_000 || afterRecv.Logical != 9 {
		t.Fatalf("afterRecv = %+v, want {62000 9 node-a}", afterRecv)
	}

	// Receiving an equal-WallMs remote with higher logical counter advances past both.
	remoteSameWall := idbsync.HLC{WallMs: 62_000, Logical: 20, NodeID: "node-c"}
	r2 := clk.Receive(remoteSameWall)
	if !r2.After(afterRecv) || !r2.After(remoteSameWall) || r2.Logical != 21 {
		t.Fatalf("r2 = %+v, want {62000 21 node-a}", r2)
	}

	// Receiving a stale remote from the past still advances local clock monotonically.
	remotePast := idbsync.HLC{WallMs: 500, Logical: 99, NodeID: "node-old"}
	r3 := clk.Receive(remotePast)
	if !r3.After(r2) || r3.WallMs != 62_000 || r3.Logical != 22 {
		t.Fatalf("r3 = %+v, want {62000 22 node-a}", r3)
	}

	// 3. String / ParseHLC round-trip (zero fmt/regexp).
	cases := []idbsync.HLC{
		{},
		{WallMs: 1700000000123, Logical: 42, NodeID: "device-a"},
		{WallMs: -50, Logical: 0, NodeID: "tab:1:sub-node"},
		{WallMs: 9999, Logical: 1<<31 - 1, NodeID: ""},
	}
	for _, want := range cases {
		encoded := want.String()
		got, ok := idbsync.ParseHLC(encoded)
		if !ok || got != want {
			t.Fatalf("ParseHLC(%q) = (%+v, %v), want (%+v, true)", encoded, got, ok, want)
		}
	}
	for _, bad := range []string{"", "not-an-hlc", "123:456", ":0:node", "123::node", "abc:0:node", "123:-1:node"} {
		if got, ok := idbsync.ParseHLC(bad); ok {
			t.Fatalf("ParseHLC(%q) unexpectedly succeeded with %+v", bad, got)
		}
	}

	// 4. LastWriteWinsHLC total order tie-breaking.
	lww := idbsync.LastWriteWinsHLC(func(d hlcDoc) idbsync.HLC { return d.UpdatedAt })

	localHigherWall := hlcDoc{ID: "1", Title: "Local", UpdatedAt: idbsync.HLC{WallMs: 200, Logical: 0, NodeID: "a"}}
	remoteLowerWall := hlcDoc{ID: "1", Title: "Remote", UpdatedAt: idbsync.HLC{WallMs: 100, Logical: 9, NodeID: "z"}}
	if win := lww(localHigherWall, remoteLowerWall); win.Title != "Local" {
		t.Fatalf("LWW wall winner = %q, want Local", win.Title)
	}

	localTieNodeA := hlcDoc{ID: "1", Title: "NodeA", UpdatedAt: idbsync.HLC{WallMs: 200, Logical: 3, NodeID: "node-a"}}
	remoteTieNodeB := hlcDoc{ID: "1", Title: "NodeB", UpdatedAt: idbsync.HLC{WallMs: 200, Logical: 3, NodeID: "node-b"}}
	if win := lww(localTieNodeA, remoteTieNodeB); win.Title != "NodeB" {
		t.Fatalf("LWW node tie-breaker = %q, want NodeB", win.Title)
	}
	// Commutative regardless of argument order.
	if win := lww(remoteTieNodeB, localTieNodeA); win.Title != "NodeB" {
		t.Fatalf("LWW reverse node tie-breaker = %q, want NodeB", win.Title)
	}
}

func TestFieldMergeOfflineDisjointEdits(t *testing.T) {
	// Device A and Device B start from the same ancestor document while offline.
	baseClock := idbsync.HLC{WallMs: 1_000, Logical: 0, NodeID: "seed"}
	base := hlcDoc{
		ID:        "doc-1",
		Title:     "Original Title",
		TitleAt:   baseClock,
		Body:      "Original Body",
		BodyAt:    baseClock,
		UpdatedAt: baseClock,
	}

	var physA int64 = 2_000
	var physB int64 = 1_500 // Device B's wall clock is skewed behind A!
	clockA := idbsync.NewClockWithNow("device-a", func() int64 { return physA })
	clockB := idbsync.NewClockWithNow("device-b", func() int64 { return physB })
	clockA.Receive(baseClock)
	clockB.Receive(baseClock)

	// Device A edits ONLY Title offline.
	devA := base
	devA.Title = "Title Edited on Device A"
	devA.TitleAt = clockA.Now()
	devA.UpdatedAt = devA.TitleAt

	// Device B edits ONLY Body offline.
	devB := base
	devB.Body = "Body Edited on Device B"
	devB.BodyAt = clockB.Now()
	devB.UpdatedAt = devB.BodyAt

	resolver := idbsync.FieldMerge(
		idbsync.MergeField(
			func(d hlcDoc) string { return d.Title },
			func(d *hlcDoc, v string) { d.Title = v },
			func(d hlcDoc) idbsync.HLC { return d.TitleAt },
		),
		idbsync.MergeField(
			func(d hlcDoc) idbsync.HLC { return d.TitleAt },
			func(d *hlcDoc, v idbsync.HLC) { d.TitleAt = v },
			func(d hlcDoc) idbsync.HLC { return d.TitleAt },
		),
		idbsync.MergeFieldWithClock(
			func(d hlcDoc) string { return d.Body },
			func(d *hlcDoc, v string) { d.Body = v },
			func(d hlcDoc) idbsync.HLC { return d.BodyAt },
			func(d *hlcDoc, c idbsync.HLC) { d.BodyAt = c },
		),
	)

	// Merge on Device A (local=devA, remote=devB) and on Device B (local=devB, remote=devA).
	mergedOnA := resolver(devA, devB)
	mergedOnB := resolver(devB, devA)

	for name, m := range map[string]hlcDoc{"DeviceA": mergedOnA, "DeviceB": mergedOnB} {
		if m.Title != "Title Edited on Device A" {
			t.Fatalf("%s merged Title = %q, want Device A's Title", name, m.Title)
		}
		if m.Body != "Body Edited on Device B" {
			t.Fatalf("%s merged Body = %q, want Device B's Body", name, m.Body)
		}
		if m.TitleAt != devA.TitleAt {
			t.Fatalf("%s merged TitleAt = %+v, want %+v", name, m.TitleAt, devA.TitleAt)
		}
		if m.BodyAt != devB.BodyAt {
			t.Fatalf("%s merged BodyAt = %+v, want %+v", name, m.BodyAt, devB.BodyAt)
		}
	}

	// Verify end-to-end FieldMerge inside Collection.SyncNow!
	mgr := idb.NewMemoryManager()
	ctx := newTestContext(t, mgr)
	db := newTestDB(t, ctx, "field_merge_db")

	col := idbsync.NewCollection(ctx, idbsync.CollectionOptions[hlcDoc]{
		DB:         db,
		Store:      "notes",
		Codec:      hlcDocCodec{},
		Key:        func(d hlcDoc) string { return d.ID },
		OnConflict: resolver,
		Pull: func(_ context.Context, _ int64) ([]hlcDoc, []string, int64, error) {
			return []hlcDoc{devB}, nil, 1, nil
		},
	})

	if err := col.Put(ctx, devA); err != nil {
		t.Fatalf("Put devA failed: %v", err)
	}
	if err := col.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow failed: %v", err)
	}

	got, ok := col.List().Peek("doc-1")
	if !ok {
		t.Fatal("doc-1 missing after FieldMerge SyncNow")
	}
	if got.Title != "Title Edited on Device A" || got.Body != "Body Edited on Device B" {
		t.Fatalf("Collection FieldMerge result = %+v, want both A's Title and B's Body", got)
	}
	persisted, found, err := idb.Get[hlcDoc](ctx, db, "notes", "doc-1", hlcDocCodec{})
	if err != nil || !found || persisted.Title != got.Title || persisted.Body != got.Body {
		t.Fatalf("IDB persisted = (%+v, %v, %v), want %+v", persisted, found, err, got)
	}
}

func TestCollectionThreeTabsSharedLeaderSyncDeltaAndPresence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mgr := idb.NewMemoryManager()
		hub := realtime.NewBroadcastHub()

		ctx1 := newTestContext(t, mgr)
		ctx2 := newTestContext(t, mgr)
		ctx3 := newTestContext(t, mgr)

		db1 := newTestDB(t, ctx1, "shared_leader_db")
		db2 := newTestDB(t, ctx2, "shared_leader_db")
		db3 := newTestDB(t, ctx3, "shared_leader_db")

		openBus := func(ctx context.Context) *realtime.BroadcastBus {
			t.Helper()
			b, err := realtime.OpenChannelWithHub(ctx, hub, "unified-notes")
			if err != nil {
				t.Fatalf("OpenChannelWithHub: %v", err)
			}
			t.Cleanup(func() { _ = b.Close() })
			return b
		}
		bus1 := openBus(ctx1)
		bus2 := openBus(ctx2)
		bus3 := openBus(ctx3)

		var serverMu sync.Mutex
		serverStore := map[string]syncNote{
			"srv-1": {ID: "srv-1", Title: "Initial Cloud Note", UpdatedAt: 100},
		}
		var serverCursor int64 = 10

		var pushCalls [3]atomic.Int32
		var pullCalls [3]atomic.Int32
		deltaCh := make(chan idbsync.Delta[syncNote], 4)

		makeTab := func(idx int, ctx context.Context, db *idb.DB, bus *realtime.BroadcastBus) *idbsync.Collection[syncNote] {
			return idbsync.NewCollection(ctx, idbsync.CollectionOptions[syncNote]{
				DB:              db,
				Store:           "notes",
				Codec:           syncNoteCodec{},
				Key:             func(n syncNote) string { return n.ID },
				UpdatedAt:       func(n syncNote) int64 { return n.UpdatedAt },
				Less:            func(a, b syncNote) bool { return a.ID < b.ID },
				Bus:             bus,
				ShareConnection: true,
				PeerID:          "tab-" + strconv.Itoa(idx+1),
				DeltaStream:     deltaCh,
				Push: func(_ context.Context, muts []idbsync.Mutation[syncNote]) error {
					pushCalls[idx].Add(1)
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
					pullCalls[idx].Add(1)
					serverMu.Lock()
					defer serverMu.Unlock()
					items := make([]syncNote, 0, len(serverStore))
					for _, v := range serverStore {
						items = append(items, v)
					}
					serverCursor++
					return items, nil, serverCursor, nil
				},
			})
		}

		tab1 := makeTab(0, ctx1, db1, bus1)
		tab2 := makeTab(1, ctx2, db2, bus2)
		tab3 := makeTab(2, ctx3, db3, bus3)

		// 1. Exactly ONE tab (Tab 1) is elected leader.
		if !tab1.IsLeader(rx.Untracked()) || tab2.IsLeader(rx.Untracked()) || tab3.IsLeader(rx.Untracked()) {
			t.Fatalf("leader states = [%v %v %v], want [true false false]",
				tab1.IsLeader(rx.Untracked()), tab2.IsLeader(rx.Untracked()), tab3.IsLeader(rx.Untracked()))
		}

		// 2. Follower tabs (Tab 2 & Tab 3) write locally; all 3 tabs immediately see the items.
		if err := tab2.Put(ctx2, syncNote{ID: "f2", Title: "From Follower 2", UpdatedAt: 20}); err != nil {
			t.Fatalf("tab2.Put failed: %v", err)
		}
		if err := tab3.Put(ctx3, syncNote{ID: "f3", Title: "From Follower 3", UpdatedAt: 30}); err != nil {
			t.Fatalf("tab3.Put failed: %v", err)
		}

		for i, tab := range []*idbsync.Collection[syncNote]{tab1, tab2, tab3} {
			if _, ok := tab.List().Peek("f2"); !ok {
				t.Fatalf("tab %d missing f2", i+1)
			}
			if _, ok := tab.List().Peek("f3"); !ok {
				t.Fatalf("tab %d missing f3", i+1)
			}
			if got := tab.PendingCount(rx.Untracked()); got != 2 {
				t.Fatalf("tab %d PendingCount = %d, want 2", i+1, got)
			}
		}

		// 3. Follower Tab 2 triggers SyncNow -> forwards to Leader Tab 1.
		// Only Leader Tab 1 invokes server Push & Pull!
		if err := tab2.SyncNow(ctx2); err != nil {
			t.Fatalf("tab2.SyncNow failed: %v", err)
		}

		if pushCalls[0].Load() != 1 || pushCalls[1].Load() != 0 || pushCalls[2].Load() != 0 {
			t.Fatalf("pushCalls = [%d %d %d], want [1 0 0]",
				pushCalls[0].Load(), pushCalls[1].Load(), pushCalls[2].Load())
		}
		if pullCalls[0].Load() != 1 || pullCalls[1].Load() != 0 || pullCalls[2].Load() != 0 {
			t.Fatalf("pullCalls = [%d %d %d], want [1 0 0]",
				pullCalls[0].Load(), pullCalls[1].Load(), pullCalls[2].Load())
		}

		// Verify server received both follower writes via the leader.
		serverMu.Lock()
		_, hasF2 := serverStore["f2"]
		_, hasF3 := serverStore["f3"]
		serverMu.Unlock()
		if !hasF2 || !hasF3 {
			t.Fatalf("serverStore missing follower writes: hasF2=%v hasF3=%v", hasF2, hasF3)
		}

		// All 3 tabs converged on server-pulled "srv-1" AND cleared PendingCount to 0.
		for i, tab := range []*idbsync.Collection[syncNote]{tab1, tab2, tab3} {
			if got, ok := tab.List().Peek("srv-1"); !ok || got.Title != "Initial Cloud Note" {
				t.Fatalf("tab %d missing srv-1 after leader SyncNow: (%+v, %v)", i+1, got, ok)
			}
			if got := tab.PendingCount(rx.Untracked()); got != 0 {
				t.Fatalf("tab %d PendingCount after SyncNow = %d, want 0", i+1, got)
			}
		}

		// 4. Follower Delete syncs through the leader as well.
		if err := tab3.Delete(ctx3, "f2"); err != nil {
			t.Fatalf("tab3.Delete failed: %v", err)
		}
		if err := tab3.SyncNow(ctx3); err != nil {
			t.Fatalf("tab3.SyncNow failed: %v", err)
		}
		if pushCalls[0].Load() != 2 || pushCalls[1].Load() != 0 || pushCalls[2].Load() != 0 {
			t.Fatalf("after follower delete, pushCalls = [%d %d %d], want [2 0 0]",
				pushCalls[0].Load(), pushCalls[1].Load(), pushCalls[2].Load())
		}
		serverMu.Lock()
		_, stillHasF2 := serverStore["f2"]
		serverMu.Unlock()
		if stillHasF2 {
			t.Fatal("expected f2 deleted on server via leader")
		}
		for i, tab := range []*idbsync.Collection[syncNote]{tab1, tab2, tab3} {
			if _, ok := tab.List().Peek("f2"); ok {
				t.Fatalf("tab %d still has deleted f2", i+1)
			}
		}

		// 5. Live DeltaStream consumed ONLY by Leader Tab 1 fans straight into all 3 tabs!
		deltaCh <- idbsync.Delta[syncNote]{
			Upserts: []syncNote{{ID: "live-1", Title: "Streamed Live", UpdatedAt: 500}},
			Cursor:  50,
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			_, ok1 := tab1.List().Peek("live-1")
			_, ok2 := tab2.List().Peek("live-1")
			_, ok3 := tab3.List().Peek("live-1")
			if ok1 && ok2 && ok3 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("DeltaStream did not converge across all 3 tabs: ok=[%v %v %v]", ok1, ok2, ok3)
			}
			time.Sleep(5 * time.Millisecond)
		}

		// Direct ApplyDelta also updates all 3 tabs immediately.
		if err := tab1.ApplyDelta(ctx1, idbsync.Delta[syncNote]{
			Upserts: []syncNote{{ID: "live-2", Title: "Direct Delta", UpdatedAt: 600}},
			Deletes: []string{"srv-1"},
			Cursor:  51,
		}); err != nil {
			t.Fatalf("ApplyDelta failed: %v", err)
		}
		for i, tab := range []*idbsync.Collection[syncNote]{tab1, tab2, tab3} {
			if got, ok := tab.List().Peek("live-2"); !ok || got.Title != "Direct Delta" {
				t.Fatalf("tab %d missing live-2 after ApplyDelta: (%+v, %v)", i+1, got, ok)
			}
			if _, ok := tab.List().Peek("srv-1"); ok {
				t.Fatalf("tab %d still has srv-1 after ApplyDelta delete", i+1)
			}
			if tab.Cursor() != 51 {
				t.Fatalf("tab %d Cursor = %d, want 51", i+1, tab.Cursor())
			}
		}

		// 6. Cross-tab presence propagation.
		var observedPresence [][]idbsync.PeerState
		rx.Effect(ctx3, func(_ context.Context, tr *rx.Track) {
			observedPresence = append(observedPresence, tab3.Presence(tr))
		})

		tab1.SetPresence("alice", "live-2", "editing")
		tab2.SetPresence("bob", "f3", "viewing")

		for i, tab := range []*idbsync.Collection[syncNote]{tab1, tab2, tab3} {
			peers := tab.Presence(rx.Untracked())
			if len(peers) != 2 || peers[0].PeerID != "alice" || peers[0].ActiveKey != "live-2" || peers[0].Status != "editing" ||
				peers[1].PeerID != "bob" || peers[1].ActiveKey != "f3" || peers[1].Status != "viewing" {
				t.Fatalf("tab %d Presence = %+v, want [alice(live-2,editing), bob(f3,viewing)]", i+1, peers)
			}
		}
		if len(observedPresence) < 2 {
			t.Fatalf("expected reactive Presence signal to trigger Effect on tab3, got %d runs", len(observedPresence))
		}

		// 7. Leader failover: closing Tab 1 promotes exactly ONE survivor and removes alice's presence!
		tab1.Close()

		if tab1.IsLeader(rx.Untracked()) {
			t.Fatal("closed tab1 must not remain leader")
		}
		leaders := 0
		var newLeaderIdx int
		var survivorFollower *idbsync.Collection[syncNote]
		for idx, tab := range []*idbsync.Collection[syncNote]{tab2, tab3} {
			if tab.IsLeader(rx.Untracked()) {
				leaders++
				newLeaderIdx = idx + 1
			} else {
				survivorFollower = tab
			}
		}
		if leaders != 1 {
			t.Fatalf("after leader Close(), active leaders = %d, want exactly 1", leaders)
		}

		// Alice's presence is removed on surviving tabs.
		for _, tab := range []*idbsync.Collection[syncNote]{tab2, tab3} {
			peers := tab.Presence(rx.Untracked())
			if len(peers) != 1 || peers[0].PeerID != "bob" {
				t.Fatalf("presence after tab1 Close = %+v, want [bob]", peers)
			}
		}

		// Follower write + SyncNow now routes exclusively through the newly promoted leader!
		if err := survivorFollower.Put(ctx2, syncNote{ID: "after-failover", Title: "Failover Works", UpdatedAt: 700}); err != nil {
			t.Fatalf("survivorFollower.Put failed: %v", err)
		}
		if err := survivorFollower.SyncNow(ctx2); err != nil {
			t.Fatalf("survivorFollower.SyncNow failed: %v", err)
		}
		if pushCalls[newLeaderIdx].Load() != 1 {
			t.Fatalf("promoted leader (tab %d) pushCalls = %d, want 1", newLeaderIdx+1, pushCalls[newLeaderIdx].Load())
		}
		otherIdx := 3 - newLeaderIdx // if newLeaderIdx==1 -> 2, if 2 -> 1
		if pushCalls[otherIdx].Load() != 0 || pullCalls[otherIdx].Load() != 0 {
			t.Fatalf("remaining follower (tab %d) made server calls: push=%d pull=%d, want 0/0",
				otherIdx+1, pushCalls[otherIdx].Load(), pullCalls[otherIdx].Load())
		}
	})
}

type fakeLeaderElection struct {
	sig    *rx.Signal[bool]
	closed bool
}

func (f *fakeLeaderElection) IsLeader(t *rx.Track) bool { return f.sig.Get(t) }
func (f *fakeLeaderElection) Close()                    { f.closed = true }

func TestCollectionExternalLeaderElectionInterface(t *testing.T) {
	mgr := idb.NewMemoryManager()
	ctx := newTestContext(t, mgr)
	db := newTestDB(t, ctx, "ext_leader_db")

	ext := &fakeLeaderElection{sig: rx.New(false)}
	var pushes int

	col := idbsync.NewCollection(ctx, idbsync.CollectionOptions[syncNote]{
		DB:              db,
		Store:           "notes",
		Codec:           syncNoteCodec{},
		Key:             func(n syncNote) string { return n.ID },
		ShareConnection: true,
		Leader:          ext,
		Push: func(_ context.Context, _ []idbsync.Mutation[syncNote]) error {
			pushes++
			return nil
		},
	})

	if col.IsLeader(rx.Untracked()) {
		t.Fatal("expected IsLeader=false while external LeaderElection is false")
	}
	if err := col.Put(ctx, syncNote{ID: "x1", Title: "Pending", UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	// While follower, SyncNow must NOT invoke Push directly.
	if err := col.SyncNow(ctx); err != nil {
		t.Fatal(err)
	}
	if pushes != 0 {
		t.Fatalf("pushes while follower = %d, want 0", pushes)
	}

	// Promote via external LeaderElection signal -> SyncNow now pushes!
	ext.sig.Set(true)
	if !col.IsLeader(rx.Untracked()) {
		t.Fatal("expected Collection.IsLeader to reactively mirror external LeaderElection")
	}
	if err := col.SyncNow(ctx); err != nil {
		t.Fatal(err)
	}
	if pushes != 1 {
		t.Fatalf("pushes after promotion = %d, want 1", pushes)
	}
}
