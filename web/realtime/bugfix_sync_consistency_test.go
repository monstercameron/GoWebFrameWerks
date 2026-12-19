//go:build !js || !wasm

package realtime

import (
	"context"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type bugfixPresenceStrCodec struct{}

func (bugfixPresenceStrCodec) Encode(s string) ([]byte, error) { return []byte(s), nil }
func (bugfixPresenceStrCodec) Decode(b []byte) (string, error) { return string(b), nil }

type bugfixGatedRelay struct {
	mu          sync.Mutex
	partitioned bool
	queuedAtoB  [][]byte
	queuedBtoA  [][]byte
	busA        *BroadcastBus
	busB        *BroadcastBus
}

func newBugfixGatedRelay(t *testing.T, ctx context.Context, hubA, hubB *BroadcastHub, channel string) *bugfixGatedRelay {
	t.Helper()
	busA, err := OpenChannelWithHub(ctx, hubA, channel)
	if err != nil {
		t.Fatalf("OpenChannelWithHub(hubA): got %v, want nil", err)
	}
	busB, err := OpenChannelWithHub(ctx, hubB, channel)
	if err != nil {
		_ = busA.Close()
		t.Fatalf("OpenChannelWithHub(hubB): got %v, want nil", err)
	}
	r := &bugfixGatedRelay{busA: busA, busB: busB}
	busA.OnMessage(func(raw []byte) {
		r.mu.Lock()
		if r.partitioned {
			r.queuedAtoB = append(r.queuedAtoB, slices.Clone(raw))
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		_ = busB.Post(raw)
	})
	busB.OnMessage(func(raw []byte) {
		r.mu.Lock()
		if r.partitioned {
			r.queuedBtoA = append(r.queuedBtoA, slices.Clone(raw))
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

func (r *bugfixGatedRelay) setPartitioned(p bool) {
	r.mu.Lock()
	r.partitioned = p
	r.mu.Unlock()
}

func (r *bugfixGatedRelay) healAndDrain() {
	for {
		r.mu.Lock()
		r.partitioned = false
		qAB := r.queuedAtoB
		qBA := r.queuedBtoA
		r.queuedAtoB = nil
		r.queuedBtoA = nil
		r.mu.Unlock()
		if len(qAB) == 0 && len(qBA) == 0 {
			return
		}
		for _, m := range qAB {
			_ = r.busB.Post(m)
		}
		for _, m := range qBA {
			_ = r.busA.Post(m)
		}
	}
}

func TestBugfixPresenceDelayedUpdateAfterLeave(t *testing.T) {
	t.Run("legacy_p1_leave_blocks_delayed_p2_update", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hubA := NewBroadcastHub()
			hubB := NewBroadcastHub()
			ctxA, ownerA := rx.NewRootContext(context.Background())
			ctxB, ownerB := rx.NewRootContext(context.Background())
			defer ownerA.Dispose()
			defer ownerB.Dispose()

			relay := newBugfixGatedRelay(t, ctxA, hubA, hubB, "bugfix-pres-p1")

			pA, err := NewPresence(ctxA, "bugfix-pres-p1", PresenceOptions[string]{
				PeerID:            "peer-a",
				InitialState:      "watching",
				HeartbeatInterval: time.Second,
				PeerTTL:           5 * time.Second,
				Codec:             bugfixPresenceStrCodec{},
				OpenBus: func(ctx context.Context, name string) (*BroadcastBus, error) {
					return OpenChannelWithHub(ctx, hubA, name)
				},
			})
			if err != nil {
				t.Fatalf("NewPresence A: got %v, want nil", err)
			}
			pB, err := NewPresence(ctxB, "bugfix-pres-p1", PresenceOptions[string]{
				PeerID:            "peer-b",
				InitialState:      "online",
				HeartbeatInterval: time.Second,
				PeerTTL:           5 * time.Second,
				Codec:             bugfixPresenceStrCodec{},
				OpenBus: func(ctx context.Context, name string) (*BroadcastBus, error) {
					return OpenChannelWithHub(ctx, hubB, name)
				},
			})
			if err != nil {
				t.Fatalf("NewPresence B: got %v, want nil", err)
			}
			if got := pA.Count(rx.Untracked()); got != 1 {
				t.Fatalf("initial count: got %d, want 1", got)
			}

			relay.setPartitioned(true)
			if err := pB.SetState("stale-update"); err != nil {
				t.Fatalf("SetState: got %v, want nil", err)
			}

			directLeave, err := OpenChannelWithHub(ctxB, hubA, "bugfix-pres-p1")
			if err != nil {
				t.Fatalf("OpenChannelWithHub(directLeave): got %v, want nil", err)
			}
			_ = directLeave.Post([]byte("P1|L|6:peer-b"))
			_ = directLeave.Close()

			if got := pA.Count(rx.Untracked()); got != 0 {
				t.Fatalf("count after leave: got %d, want 0", got)
			}

			relay.healAndDrain()
			if got := pA.Count(rx.Untracked()); got != 0 {
				t.Fatalf("count after delayed update: got %d (%+v), want 0", got, pA.Peers(rx.Untracked()))
			}

			_ = pB.Close()
			_ = pA.Close()
			synctest.Wait()
		})
	})

	t.Run("sequenced_p2_leave_blocks_stale_update_and_allows_new_epoch_rejoin", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hub := NewBroadcastHub()
			ctxA, ownerA := rx.NewRootContext(context.Background())
			defer ownerA.Dispose()

			pA, err := NewPresence(ctxA, "bugfix-pres-p2", PresenceOptions[string]{
				PeerID:            "peer-a",
				InitialState:      "host",
				HeartbeatInterval: time.Second,
				PeerTTL:           5 * time.Second,
				Codec:             bugfixPresenceStrCodec{},
				OpenBus: func(ctx context.Context, name string) (*BroadcastBus, error) {
					return OpenChannelWithHub(ctx, hub, name)
				},
			})
			if err != nil {
				t.Fatalf("NewPresence A: got %v, want nil", err)
			}
			defer func() { _ = pA.Close() }()

			rawBus, err := OpenChannelWithHub(ctxA, hub, "bugfix-pres-p2")
			if err != nil {
				t.Fatalf("OpenChannelWithHub(rawBus): got %v, want nil", err)
			}
			defer func() { _ = rawBus.Close() }()

			// Join epoch=10 seq=1, update seq=3, then stale update seq=2 must be ignored.
			_ = rawBus.Post(encodePresenceFrameSeq(presenceMsgJoin, "peer-b", 10, 1, []byte("v1")))
			_ = rawBus.Post(encodePresenceFrameSeq(presenceMsgUpdate, "peer-b", 10, 3, []byte("v3")))
			_ = rawBus.Post(encodePresenceFrameSeq(presenceMsgUpdate, "peer-b", 10, 2, []byte("v2-stale")))

			peers := pA.Peers(rx.Untracked())
			if len(peers) != 1 || peers[0].State != "v3" {
				t.Fatalf("peers after out-of-order update: got %+v, want [peer-b/v3]", peers)
			}

			// Leave epoch=10 seq=4, then replay delayed update seq=5 and delayed join seq=1 from same epoch=10.
			_ = rawBus.Post(encodePresenceFrameSeq(presenceMsgLeave, "peer-b", 10, 4, nil))
			if got := pA.Count(rx.Untracked()); got != 0 {
				t.Fatalf("count after P2 leave: got %d, want 0", got)
			}
			_ = rawBus.Post(encodePresenceFrameSeq(presenceMsgUpdate, "peer-b", 10, 5, []byte("late-same-epoch")))
			_ = rawBus.Post(encodePresenceFrameSeq(presenceMsgJoin, "peer-b", 10, 1, []byte("late-join-same-epoch")))
			if got := pA.Count(rx.Untracked()); got != 0 {
				t.Fatalf("count after same-epoch late frames: got %d, want 0", got)
			}

			// Genuine rejoin on new epoch=11 seq=1 must succeed immediately.
			_ = rawBus.Post(encodePresenceFrameSeq(presenceMsgJoin, "peer-b", 11, 1, []byte("rejoined")))
			peers = pA.Peers(rx.Untracked())
			if len(peers) != 1 || peers[0].ID != "peer-b" || peers[0].State != "rejoined" {
				t.Fatalf("peers after new-epoch rejoin: got %+v, want [peer-b/rejoined]", peers)
			}

			_ = pA.Close()
			synctest.Wait()
		})
	})

	t.Run("p2_frame_decode_rejects_malformed_and_overflow", func(t *testing.T) {
		maxStr := strconv.FormatInt(math.MaxInt64, 10)
		bad := [][]byte{
			[]byte("P2|"),
			[]byte("P2|X|1:1|1:a"),
			[]byte("P2|J|1|1:a"),
			[]byte("P2|J|:1|1:a"),
			[]byte("P2|J|1:|1:a"),
			[]byte("P2|J|abc:1|1:a"),
			[]byte("P2|J|1:abc|1:a"),
			[]byte("P2|J|1:1|" + maxStr + ":a"),
		}
		for i, raw := range bad {
			if _, _, _, _, _, _, ok := decodePresenceFrameSeq(raw); ok {
				t.Errorf("decodePresenceFrameSeq[%d](%q): got ok=true, want false", i, raw)
			}
		}
	})
}

func TestBugfixBroadcastBusFIFOCausalTrampoline(t *testing.T) {
	t.Run("reentrant_reply_preserves_causal_order_at_third_tab", func(t *testing.T) {
		hub := NewBroadcastHub()
		ctx := context.Background()
		busA, err := OpenChannelWithHub(ctx, hub, "fifo-causal")
		if err != nil {
			t.Fatalf("OpenChannelWithHub A: got %v, want nil", err)
		}
		busB, err := OpenChannelWithHub(ctx, hub, "fifo-causal")
		if err != nil {
			t.Fatalf("OpenChannelWithHub B: got %v, want nil", err)
		}
		busC, err := OpenChannelWithHub(ctx, hub, "fifo-causal")
		if err != nil {
			t.Fatalf("OpenChannelWithHub C: got %v, want nil", err)
		}
		t.Cleanup(func() {
			_ = busA.Close()
			_ = busB.Close()
			_ = busC.Close()
		})

		busB.OnMessage(func(b []byte) {
			if string(b) == "ping" {
				_ = busB.Post([]byte("pong"))
			}
		})

		var observedC []string
		busC.OnMessage(func(b []byte) {
			observedC = append(observedC, string(b))
		})

		if err := busA.Post([]byte("ping")); err != nil {
			t.Fatalf("busA.Post: got %v, want nil", err)
		}
		want := []string{"ping", "pong"}
		if !slices.Equal(observedC, want) {
			t.Fatalf("observedC: got %v, want %v", observedC, want)
		}
	})

	t.Run("multi_hop_reentrant_chain_strict_fifo", func(t *testing.T) {
		hub := NewBroadcastHub()
		ctx := context.Background()
		buses := make([]*BroadcastBus, 4)
		for i := range buses {
			b, err := OpenChannelWithHub(ctx, hub, "fifo-chain")
			if err != nil {
				t.Fatalf("OpenChannelWithHub(%d): got %v, want nil", i, err)
			}
			buses[i] = b
			t.Cleanup(func() { _ = b.Close() })
		}

		buses[1].OnMessage(func(b []byte) {
			if string(b) == "m1" {
				_ = buses[1].Post([]byte("m2"))
			}
		})
		buses[2].OnMessage(func(b []byte) {
			if string(b) == "m2" {
				_ = buses[2].Post([]byte("m3"))
			}
		})

		var observed []string
		buses[3].OnMessage(func(b []byte) {
			observed = append(observed, string(b))
		})

		if err := buses[0].Post([]byte("m1")); err != nil {
			t.Fatalf("Post(m1): got %v, want nil", err)
		}
		want := []string{"m1", "m2", "m3"}
		if !slices.Equal(observed, want) {
			t.Fatalf("observer chain order: got %v, want %v", observed, want)
		}
	})

	t.Run("leader_election_5_tab_cascade_zero_spurious_flaps", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hub := NewBroadcastHub()
			opener := func(ctx context.Context, name string) (*BroadcastBus, error) {
				return OpenChannelWithHub(ctx, hub, name)
			}
			ids := []string{"tab-e", "tab-d", "tab-c", "tab-b", "tab-a"}
			elections := make([]*LeaderElection, len(ids))
			becomes := make([]atomic.Int32, len(ids))
			for i, id := range ids {
				e, err := NewLeaderElection(context.Background(), "fifo-leader-cascade", LeaderOptions{
					TabID:             id,
					HeartbeatInterval: 100 * time.Millisecond,
					LeaseDuration:     300 * time.Millisecond,
					OpenBus:           opener,
				})
				if err != nil {
					t.Fatalf("NewLeaderElection(%s): got %v, want nil", id, err)
				}
				idx := i
				e.OnBecomeLeader(func() { becomes[idx].Add(1) })
				elections[i] = e
			}

			// Close tab-a: only tab-b (index 3) should become leader, never c/d/e.
			if err := elections[4].Close(); err != nil {
				t.Fatalf("Close(tab-a): got %v, want nil", err)
			}
			if !elections[3].IsLeader(rx.Untracked()) {
				t.Fatalf("tab-b IsLeader: got false, want true")
			}
			for i := 0; i < 3; i++ {
				if got := becomes[i].Load(); got != 0 {
					t.Errorf("%s spuriously became leader: got %d, want 0", ids[i], got)
				}
			}

			for i := 0; i < 4; i++ {
				_ = elections[i].Close()
			}
			synctest.Wait()
		})
	})
}
