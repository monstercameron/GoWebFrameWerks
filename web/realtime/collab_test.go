//go:build !js || !wasm

package realtime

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
)

type cursorMeta struct {
	User string
	Line int
	Col  int
}

func encodeCursorMeta(m cursorMeta) ([]byte, error) {
	return []byte(m.User + "|" + strconv.Itoa(m.Line) + "|" + strconv.Itoa(m.Col)), nil
}

func decodeCursorMeta(raw []byte) (cursorMeta, error) {
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return cursorMeta{}, errors.New("invalid cursor frame")
	}
	line, err := strconv.Atoi(parts[1])
	if err != nil {
		return cursorMeta{}, err
	}
	col, err := strconv.Atoi(parts[2])
	if err != nil {
		return cursorMeta{}, err
	}
	return cursorMeta{User: parts[0], Line: line, Col: col}, nil
}

type cursorCodec struct{}

func (cursorCodec) Encode(m cursorMeta) ([]byte, error) { return encodeCursorMeta(m) }
func (cursorCodec) Decode(b []byte) (cursorMeta, error) { return decodeCursorMeta(b) }

func hubOpener(hub *BroadcastHub) BusOpener {
	return func(ctx context.Context, name string) (*BroadcastBus, error) {
		return OpenChannelWithHub(ctx, hub, name)
	}
}

func TestTypedChannelMultiTabAndOwnerCleanup(t *testing.T) {
	hub := NewBroadcastHub()

	ctxA, ownerA := rx.NewRootContext(WithBusOpener(context.Background(), hubOpener(hub)))
	ctxB, ownerB := rx.NewRootContext(WithBusOpener(context.Background(), hubOpener(hub)))
	defer ownerB.Dispose()

	if _, err := OpenTypedChannel[cursorMeta](ctxA, "room", nil, decodeCursorMeta); !errors.Is(err, ErrInvalidCodec) {
		t.Fatalf("nil encode err = %v, want ErrInvalidCodec", err)
	}
	if _, err := OpenTypedChannelCodec[cursorMeta](ctxA, "room", nil); !errors.Is(err, ErrInvalidCodec) {
		t.Fatalf("nil codec err = %v, want ErrInvalidCodec", err)
	}

	chA, err := OpenTypedChannel(ctxA, "doc-1", encodeCursorMeta, decodeCursorMeta)
	if err != nil {
		t.Fatalf("OpenTypedChannel A err = %v", err)
	}
	var decodeErrs []error
	chB, err := OpenTypedChannelCodec[cursorMeta](ctxB, "doc-1", cursorCodec{}, WithTypedErrorHandler(func(err error) {
		decodeErrs = append(decodeErrs, err)
	}))
	if err != nil {
		t.Fatalf("OpenTypedChannelCodec B err = %v", err)
	}

	var gotA, gotB []cursorMeta
	chA.OnMessage(func(m cursorMeta) { gotA = append(gotA, m) })
	chB.OnMessage(func(m cursorMeta) { gotB = append(gotB, m) })

	want := cursorMeta{User: "alice", Line: 12, Col: 4}
	if err := chA.Post(want); err != nil {
		t.Fatalf("chA.Post err = %v", err)
	}
	if len(gotA) != 0 {
		t.Fatalf("sender A received %d messages, want 0", len(gotA))
	}
	if len(gotB) != 1 || gotB[0] != want {
		t.Fatalf("peer B received %+v, want [%+v]", gotB, want)
	}

	// Corrupt raw frame triggers decode error handler without panicking.
	rawPeer, err := OpenChannelWithHub(context.Background(), hub, "doc-1")
	if err != nil {
		t.Fatalf("OpenChannelWithHub rawPeer err = %v", err)
	}
	defer func() { _ = rawPeer.Close() }()
	if err := rawPeer.Post([]byte("corrupt-payload")); err != nil {
		t.Fatalf("rawPeer.Post err = %v", err)
	}
	if len(decodeErrs) != 1 {
		t.Fatalf("decodeErrs = %d, want 1", len(decodeErrs))
	}

	// Disposing Owner A closes chA automatically.
	ownerA.Dispose()
	if err := chA.Post(want); !errors.Is(err, ErrClosed) {
		t.Fatalf("chA.Post after Owner.Dispose err = %v, want ErrClosed", err)
	}
	// Further messages from B must not be delivered to A.
	if err := chB.Post(cursorMeta{User: "bob", Line: 1, Col: 1}); err != nil {
		t.Fatalf("chB.Post err = %v", err)
	}
	if len(gotA) != 0 {
		t.Fatalf("closed A received %d messages, want 0", len(gotA))
	}
}

func TestLeaderElectionThreeTabsAndImmediateFailover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewBroadcastHub()
		opener := hubOpener(hub)

		ctx1, owner1 := rx.NewRootContext(context.Background())
		ctx2, owner2 := rx.NewRootContext(context.Background())
		ctx3, owner3 := rx.NewRootContext(context.Background())
		defer owner1.Dispose()
		defer owner2.Dispose()
		defer owner3.Dispose()

		// Start in reverse TabID order (tab-c, tab-b, tab-a) to exercise preemption.
		var loseC, loseB, becomeB, becomeC atomic.Int32

		eC, err := NewLeaderElection(ctx3, "app-leader", LeaderOptions{
			TabID:             "tab-c",
			HeartbeatInterval: 100 * time.Millisecond,
			LeaseDuration:     300 * time.Millisecond,
			OpenBus:           opener,
		})
		if err != nil {
			t.Fatalf("NewLeaderElection C err = %v", err)
		}
		eC.OnBecomeLeader(func() { becomeC.Add(1) })
		eC.OnLoseLeader(func() { loseC.Add(1) })

		if !eC.IsLeader(rx.Untracked()) || eC.LeaderID(rx.Untracked()) != "tab-c" {
			t.Fatalf("initial C leader=%v id=%q, want true, tab-c", eC.IsLeader(rx.Untracked()), eC.LeaderID(rx.Untracked()))
		}

		eB, err := NewLeaderElection(ctx2, "app-leader", LeaderOptions{
			TabID:             "tab-b",
			HeartbeatInterval: 100 * time.Millisecond,
			LeaseDuration:     300 * time.Millisecond,
			OpenBus:           opener,
		})
		if err != nil {
			t.Fatalf("NewLeaderElection B err = %v", err)
		}
		eB.OnBecomeLeader(func() { becomeB.Add(1) })
		eB.OnLoseLeader(func() { loseB.Add(1) })

		if !eB.IsLeader(rx.Untracked()) || eC.IsLeader(rx.Untracked()) {
			t.Fatalf("after B joins: B=%v C=%v, want true, false", eB.IsLeader(rx.Untracked()), eC.IsLeader(rx.Untracked()))
		}
		if loseC.Load() != 1 {
			t.Fatalf("C OnLoseLeader count = %d, want 1", loseC.Load())
		}

		eA, err := NewLeaderElection(ctx1, "app-leader", LeaderOptions{
			TabID:             "tab-a",
			HeartbeatInterval: 100 * time.Millisecond,
			LeaseDuration:     300 * time.Millisecond,
			OpenBus:           opener,
		})
		if err != nil {
			t.Fatalf("NewLeaderElection A err = %v", err)
		}
		var loseA atomic.Int32
		eA.OnLoseLeader(func() { loseA.Add(1) })

		// Assert exactly one leader ("tab-a") among all 3 tabs.
		assertSingleLeader := func(wantID string, tabs ...*LeaderElection) {
			t.Helper()
			leaders := 0
			for _, tab := range tabs {
				if tab.IsLeader(rx.Untracked()) {
					leaders++
					if tab.TabID() != wantID {
						t.Fatalf("unexpected leader %q, want %q", tab.TabID(), wantID)
					}
				}
				if got := tab.LeaderID(rx.Untracked()); got != wantID {
					t.Fatalf("tab %q sees LeaderID=%q, want %q", tab.TabID(), got, wantID)
				}
			}
			if leaders != 1 {
				t.Fatalf("leader count = %d, want 1", leaders)
			}
		}

		assertSingleLeader("tab-a", eA, eB, eC)
		if loseB.Load() != 1 {
			t.Fatalf("B OnLoseLeader count = %d, want 1", loseB.Load())
		}

		// Immediate failover when leader A closes (no timer wait!).
		if err := eA.Close(); err != nil {
			t.Fatalf("eA.Close err = %v", err)
		}
		if eA.IsLeader(rx.Untracked()) {
			t.Fatalf("closed A still reports IsLeader=true")
		}
		if loseA.Load() != 1 {
			t.Fatalf("A OnLoseLeader count = %d, want 1", loseA.Load())
		}

		assertSingleLeader("tab-b", eB, eC)
		if becomeB.Load() != 1 {
			t.Fatalf("B OnBecomeLeader count = %d, want 1", becomeB.Load())
		}
		if becomeC.Load() != 0 {
			t.Fatalf("C spuriously became leader (%d times) during B failover", becomeC.Load())
		}

		// Clean resignation via Owner.Dispose on B triggers immediate failover to C.
		owner2.Dispose()
		if eB.IsLeader(rx.Untracked()) {
			t.Fatalf("disposed B still reports IsLeader=true")
		}
		assertSingleLeader("tab-c", eC)
		if becomeC.Load() != 1 {
			t.Fatalf("C OnBecomeLeader count = %d, want 1", becomeC.Load())
		}

		owner3.Dispose()
		synctest.Wait()
	})
}

func TestLeaderElectionLeaseExpiryFailover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewBroadcastHub()

		busA, err := OpenChannelWithHub(context.Background(), hub, "lease-room")
		if err != nil {
			t.Fatalf("open busA err = %v", err)
		}
		busB, err := OpenChannelWithHub(context.Background(), hub, "lease-room")
		if err != nil {
			t.Fatalf("open busB err = %v", err)
		}
		defer func() {
			_ = busA.Close()
			_ = busB.Close()
		}()

		eA, err := NewLeaderElection(context.Background(), "lease-room", LeaderOptions{
			TabID:             "tab-1",
			HeartbeatInterval: 100 * time.Millisecond,
			LeaseDuration:     300 * time.Millisecond,
			Bus:               busA,
		})
		if err != nil {
			t.Fatalf("NewLeaderElection A err = %v", err)
		}
		defer func() { _ = eA.Close() }()

		eB, err := NewLeaderElection(context.Background(), "lease-room", LeaderOptions{
			TabID:             "tab-2",
			HeartbeatInterval: 100 * time.Millisecond,
			LeaseDuration:     300 * time.Millisecond,
			Bus:               busB,
		})
		if err != nil {
			t.Fatalf("NewLeaderElection B err = %v", err)
		}
		defer func() { _ = eB.Close() }()

		var bBecame atomic.Int32
		eB.OnBecomeLeader(func() { bBecame.Add(1) })

		if !eA.IsLeader(rx.Untracked()) || eB.IsLeader(rx.Untracked()) || eB.LeaderID(rx.Untracked()) != "tab-1" {
			t.Fatalf("initial state: A=%v B=%v B.leader=%q", eA.IsLeader(rx.Untracked()), eB.IsLeader(rx.Untracked()), eB.LeaderID(rx.Untracked()))
		}

		// Advance 250ms while A is alive: heartbeats keep A's lease fresh.
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		if !eA.IsLeader(rx.Untracked()) || eB.IsLeader(rx.Untracked()) {
			t.Fatalf("while alive: A=%v B=%v, want true, false", eA.IsLeader(rx.Untracked()), eB.IsLeader(rx.Untracked()))
		}

		// Simulate abrupt tab crash: close A's underlying bus directly without sending resign!
		_ = busA.Close()

		// Advance past LeaseDuration (300ms) -> B must take over via lease timeout.
		time.Sleep(400 * time.Millisecond)
		synctest.Wait()

		if !eB.IsLeader(rx.Untracked()) || eB.LeaderID(rx.Untracked()) != "tab-2" {
			t.Fatalf("after lease expiry: B.IsLeader=%v B.LeaderID=%q, want true, tab-2",
				eB.IsLeader(rx.Untracked()), eB.LeaderID(rx.Untracked()))
		}
		if bBecame.Load() != 1 {
			t.Fatalf("B OnBecomeLeader = %d, want 1", bBecame.Load())
		}

		_ = eA.Close()
		_ = eB.Close()
		synctest.Wait()
	})
}

func TestLeaderElectionConcurrentRaceFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewBroadcastHub()
		opener := hubOpener(hub)

		const n = 6
		elections := make([]*LeaderElection, n)
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				e, err := NewLeaderElection(context.Background(), "race-room", LeaderOptions{
					TabID:             "tab-" + strconv.Itoa(idx),
					HeartbeatInterval: 20 * time.Millisecond,
					LeaseDuration:     80 * time.Millisecond,
					OpenBus:           opener,
				})
				if err != nil {
					t.Errorf("NewLeaderElection %d err = %v", idx, err)
					return
				}
				elections[idx] = e
			}(i)
		}
		wg.Wait()

		// Wait briefly for any concurrent startup claims to settle, then close all cleanly.
		time.Sleep(50 * time.Millisecond)

		leaders := 0
		for _, e := range elections {
			if e != nil && e.IsLeader(rx.Untracked()) {
				leaders++
			}
		}
		if leaders != 1 {
			t.Fatalf("settled leader count = %d, want 1", leaders)
		}

		for _, e := range elections {
			if e != nil {
				_ = e.Close()
			}
		}
	})
}

func TestPresenceJoinUpdateLeaveAndTTLExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewBroadcastHub()
		opener := hubOpener(hub)

		ctxA, ownerA := rx.NewRootContext(context.Background())
		ctxB, ownerB := rx.NewRootContext(context.Background())
		ctxC, ownerC := rx.NewRootContext(context.Background())
		defer ownerA.Dispose()
		defer ownerB.Dispose()
		defer ownerC.Dispose()

		if _, err := NewPresence[cursorMeta](ctxA, "room", PresenceOptions[cursorMeta]{OpenBus: opener}); !errors.Is(err, ErrInvalidCodec) {
			t.Fatalf("missing codec err = %v, want ErrInvalidCodec", err)
		}

		pA, err := NewPresence(ctxA, "doc-presence", PresenceOptions[cursorMeta]{
			PeerID:            "peer-a",
			InitialState:      cursorMeta{User: "Alice", Line: 1, Col: 1},
			HeartbeatInterval: 100 * time.Millisecond,
			PeerTTL:           300 * time.Millisecond,
			Codec:             cursorCodec{},
			OpenBus:           opener,
		})
		if err != nil {
			t.Fatalf("NewPresence A err = %v", err)
		}

		// Track reactive Count(t) changes on Tab A.
		var countObserved []int
		rx.Effect(ctxA, func(_ context.Context, tr *rx.Track) {
			countObserved = append(countObserved, pA.Count(tr))
		})
		if len(countObserved) != 1 || countObserved[0] != 0 {
			t.Fatalf("initial countObserved = %v, want [0]", countObserved)
		}

		// Tab B joins -> A and B immediately discover each other.
		pB, err := NewPresence(ctxB, "doc-presence", PresenceOptions[cursorMeta]{
			PeerID:            "peer-b",
			InitialState:      cursorMeta{User: "Bob", Line: 5, Col: 2},
			HeartbeatInterval: 100 * time.Millisecond,
			PeerTTL:           300 * time.Millisecond,
			Encode:            encodeCursorMeta,
			Decode:            decodeCursorMeta,
			OpenBus:           opener,
		})
		if err != nil {
			t.Fatalf("NewPresence B err = %v", err)
		}

		peersA := pA.Peers(rx.Untracked())
		peersB := pB.Peers(rx.Untracked())
		if len(peersA) != 1 || peersA[0].ID != "peer-b" || peersA[0].State.User != "Bob" {
			t.Fatalf("peersA after B join = %+v, want [peer-b/Bob]", peersA)
		}
		if len(peersB) != 1 || peersB[0].ID != "peer-a" || peersB[0].State.User != "Alice" {
			t.Fatalf("peersB after B join = %+v, want [peer-a/Alice]", peersB)
		}
		if got := pA.Count(rx.Untracked()); got != 1 {
			t.Fatalf("pA.Count = %d, want 1", got)
		}

		// SetState updates peer metadata on A without spuriously changing Count.
		prevCountLen := len(countObserved)
		wantUpdated := cursorMeta{User: "Bob", Line: 42, Col: 9}
		if err := pB.SetState(wantUpdated); err != nil {
			t.Fatalf("pB.SetState err = %v", err)
		}
		peersA = pA.Peers(rx.Untracked())
		if len(peersA) != 1 || peersA[0].State != wantUpdated {
			t.Fatalf("peersA after SetState = %+v, want state %+v", peersA, wantUpdated)
		}
		if len(countObserved) != prevCountLen {
			t.Fatalf("Count effect re-ran on state update: %v", countObserved)
		}

		// Tab C joins via explicit Bus (so we can simulate silent crash later).
		busC, err := OpenChannelWithHub(ctxC, hub, "doc-presence")
		if err != nil {
			t.Fatalf("open busC err = %v", err)
		}
		pC, err := NewPresence(ctxC, "doc-presence", PresenceOptions[cursorMeta]{
			PeerID:            "peer-c",
			InitialState:      cursorMeta{User: "Carol", Line: 10, Col: 0},
			HeartbeatInterval: 100 * time.Millisecond,
			PeerTTL:           300 * time.Millisecond,
			Codec:             cursorCodec{},
			Bus:               busC,
		})
		if err != nil {
			t.Fatalf("NewPresence C err = %v", err)
		}

		peersA = pA.Peers(rx.Untracked())
		if len(peersA) != 2 || peersA[0].ID != "peer-b" || peersA[1].ID != "peer-c" {
			t.Fatalf("peersA with B and C = %+v, want sorted [peer-b, peer-c]", peersA)
		}

		// Clean leave via Owner.Dispose on B -> immediately evicted on A.
		ownerB.Dispose()
		if err := pB.SetState(wantUpdated); !errors.Is(err, ErrClosed) {
			t.Fatalf("SetState after Dispose err = %v, want ErrClosed", err)
		}
		peersA = pA.Peers(rx.Untracked())
		if len(peersA) != 1 || peersA[0].ID != "peer-c" {
			t.Fatalf("peersA after B dispose = %+v, want [peer-c]", peersA)
		}

		// Advance 200ms while C is alive -> heartbeats keep C active.
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		if got := pA.Count(rx.Untracked()); got != 1 {
			t.Fatalf("pA.Count while C heartbeating = %d, want 1", got)
		}

		// Simulate abrupt crash of C (close busC without sending leave frame).
		_ = busC.Close()

		// Advance past PeerTTL (300ms) -> C is evicted automatically on A.
		time.Sleep(400 * time.Millisecond)
		synctest.Wait()

		if got := pA.Count(rx.Untracked()); got != 0 {
			t.Fatalf("pA.Count after C TTL expiry = %d, want 0", got)
		}
		if len(pA.Peers(rx.Untracked())) != 0 {
			t.Fatalf("peersA after TTL expiry = %+v, want empty", pA.Peers(rx.Untracked()))
		}

		_ = pC.Close()
		ownerA.Dispose()
		synctest.Wait()
	})
}
