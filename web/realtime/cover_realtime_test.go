//go:build !js || !wasm

package realtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type coverStringCodec struct {
	encErr error
	decErr error
}

func (c coverStringCodec) Encode(s string) ([]byte, error) {
	if c.encErr != nil {
		return nil, c.encErr
	}
	return []byte(s), nil
}

func (c coverStringCodec) Decode(b []byte) (string, error) {
	if c.decErr != nil {
		return "", c.decErr
	}
	return string(b), nil
}

func TestCoverWSOptionsBackoffAndNativeClients(t *testing.T) {
	t.Run("normalizeWSOptions_and_BackoffDelay", func(t *testing.T) {
		norm := normalizeWSOptions(WebSocketOptions{InitialBackoff: 0, MaxBackoff: 0, JitterFactor: 2.5})
		if norm.InitialBackoff != 250*time.Millisecond || norm.MaxBackoff != 30*time.Second || norm.JitterFactor != 1 {
			t.Fatalf("unexpected normalized opts: %+v", norm)
		}
		normClamp := normalizeWSOptions(WebSocketOptions{InitialBackoff: 5 * time.Second, MaxBackoff: time.Second, JitterFactor: -1})
		if normClamp.MaxBackoff != 5*time.Second || normClamp.JitterFactor != 0.2 {
			t.Fatalf("unexpected clamped opts: %+v", normClamp)
		}

		if got := BackoffDelay(0, time.Second, 10*time.Second, 0.2, 0.5); got != 0 {
			t.Fatalf("attempt 0 got %v, want 0", got)
		}
		if got := BackoffDelay(1, 0, 10*time.Second, 0.2, 0.5); got != 0 {
			t.Fatalf("initial 0 got %v, want 0", got)
		}
		if got := BackoffDelay(10, time.Second, 5*time.Second, 0, 0.5); got != 5*time.Second {
			t.Fatalf("no-jitter cap got %v, want 5s", got)
		}
		if got := BackoffDelay(1, 5*time.Second, 2*time.Second, 2, -1); got != 0 {
			t.Fatalf("clamped randUnit=-1 jitter=1 got %v, want 0", got)
		}
		if got := BackoffDelay(1, 5*time.Second, 2*time.Second, 2, 2); got != 5*time.Second {
			t.Fatalf("clamped randUnit=2 jitter=1 got %v, want 5s", got)
		}
		if got := strings.ToLower("JaVaScRiPt"); got != "javascript" {
			t.Fatalf("strings.ToLower got %q, want javascript", got)
		}
	})

	t.Run("DialWebSocket_and_EventSource_guards", func(t *testing.T) {
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := DialWebSocket(cctx, "wss://example.com/ws", WebSocketOptions{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled DialWebSocket got %v, want context.Canceled", err)
		}
		if _, err := DialWebSocket(context.Background(), "javascript:alert(1)", WebSocketOptions{}); !errors.Is(err, ErrInvalidURL) {
			t.Fatalf("invalid URL DialWebSocket got %v, want ErrInvalidURL", err)
		}
		ws, err := DialWebSocket(context.Background(), "wss://example.com/ws", WebSocketOptions{MaxRetries: 1})
		if err != nil {
			t.Fatalf("DialWebSocket failed: %v", err)
		}
		var states []ConnState
		ws.OnStateChange(func(s ConnState) { states = append(states, s) })
		if err := ws.Send(cctx, []byte("x")); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Send got %v, want context.Canceled", err)
		}
		_ = ws.SimulateDisconnect(0.5)
		if err := ws.Send(context.Background(), []byte("x")); !errors.Is(err, ErrNotOpen) {
			t.Fatalf("reconnecting Send got %v, want ErrNotOpen", err)
		}
		// Exceeding MaxRetries transitions to Closed.
		_ = ws.SimulateDisconnect(0.5)
		if ws.State() != Closed {
			t.Fatalf("state got %v, want Closed", ws.State())
		}
		if err := ws.Send(context.Background(), []byte("x")); !errors.Is(err, ErrClosed) {
			t.Fatalf("closed Send got %v, want ErrClosed", err)
		}
		ws.SimulateReconnect() // no-op when closed
		if ws.State() != Closed {
			t.Fatalf("SimulateReconnect revived closed socket: %v", ws.State())
		}
		_ = ws.Close() // idempotent

		// EventSource guards.
		if _, err := OpenEventSource(cctx, "https://example.com/sse", EventSourceOptions{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled OpenEventSource got %v, want context.Canceled", err)
		}
		es, err := OpenEventSource(context.Background(), "https://example.com/sse", EventSourceOptions{})
		if err != nil {
			t.Fatalf("OpenEventSource failed: %v", err)
		}
		var gotEv Event
		es.OnEvent("", func(ev Event) { gotEv = ev })
		es.Emit(Event{Data: "hello", ID: "42"})
		if gotEv.Type != "message" || es.LastEventID() != "42" {
			t.Fatalf("unexpected event/id: %+v / %q", gotEv, es.LastEventID())
		}
		_ = es.Close()
		es.Emit(Event{Data: "ignored", ID: "99"})
		if es.LastEventID() != "42" {
			t.Fatalf("closed EventSource updated LastEventID to %q", es.LastEventID())
		}
	})
}

func TestCoverBroadcastHubTabBusAndTypedChannel(t *testing.T) {
	t.Run("hub_and_opener_context_helpers", func(t *testing.T) {
		//nolint:staticcheck // intentionally testing nil ctx guards
		if BroadcastHubFromContext(nil) != nil {
			t.Fatal("expected nil hub from nil ctx")
		}
		hub := NewBroadcastHub()
		//nolint:staticcheck // intentionally testing nil ctx guards
		hctx := WithBroadcastHub(nil, hub)
		if BroadcastHubFromContext(hctx) != hub {
			t.Fatal("expected attached hub")
		}
		cctx, cancel := context.WithCancel(hctx)
		cancel()
		if _, err := OpenChannelWithHub(cctx, hub, "ch"); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled OpenChannelWithHub got %v, want context.Canceled", err)
		}
		if _, err := OpenChannelWithHub(hctx, hub, ""); !errors.Is(err, ErrInvalidChannel) {
			t.Fatalf("empty channel got %v, want ErrInvalidChannel", err)
		}
		// nil hub falls back to defaultHub.
		b, err := OpenChannelWithHub(context.Background(), nil, "cover-default-hub-ch")
		if err != nil {
			t.Fatalf("OpenChannelWithHub(nil hub) failed: %v", err)
		}
		_ = b.Close()

		// BusOpener helpers.
		//nolint:staticcheck // intentionally testing nil ctx guards
		if _, ok := BusOpenerFromContext(nil); ok {
			t.Fatal("expected false for nil ctx")
		}
		sentinel := errors.New("open boom")
		//nolint:staticcheck // intentionally testing nil ctx guards
		octx := WithBusOpener(nil, func(context.Context, string) (*BroadcastBus, error) {
			return nil, sentinel
		})
		if _, _, err := openBus(octx, "x", nil, nil); !errors.Is(err, sentinel) {
			t.Fatalf("openBus got %v, want %v", err, sentinel)
		}
		if id := nextCollabID("p-"); !strings.HasPrefix(id, "p-") {
			t.Fatalf("unexpected collab ID %q", id)
		}
	})

	t.Run("TabBus_guards_and_errors", func(t *testing.T) {
		var nilBus *TabBus[string]
		if nilBus.Transport() != TabTransportMemory || !errors.Is(nilBus.Send("x"), ErrClosed) {
			t.Fatal("nil TabBus guards failed")
		}
		nilBus.Subscribe(func(string) {})()
		nilBus.OnError(func(error) {})
		nilBus.Close()

		// Empty channel sets initErr.
		//nolint:staticcheck // intentionally testing nil ctx guard
		emptyCh := OpenTabBus(nil, "", coverStringCodec{})
		if !errors.Is(emptyCh.Send("x"), ErrInvalidChannel) {
			t.Fatalf("empty channel Send got %v, want ErrInvalidChannel", emptyCh.Send("x"))
		}
		emptyCh.Subscribe(func(string) {})()
		emptyCh.Close()

		// Disposed owner.
		dctx, owner := rx.NewRootContext(context.Background())
		owner.Dispose()
		disp := OpenTabBus(dctx, "ch-disp", coverStringCodec{})
		if !errors.Is(disp.Send("x"), ErrClosed) {
			t.Fatalf("disposed TabBus Send got %v, want ErrClosed", disp.Send("x"))
		}

		// Nil codec & encode/decode error handling.
		hub := NewBroadcastHub()
		hctx := WithBroadcastHub(context.Background(), hub)
		noCodec := OpenTabBus[string](hctx, "ch-err", nil)
		t.Cleanup(noCodec.Close)
		if !errors.Is(noCodec.Send("x"), ErrInvalidCodec) {
			t.Fatalf("nil codec Send got %v, want ErrInvalidCodec", noCodec.Send("x"))
		}
		var gotErr error
		noCodec.OnError(func(err error) { gotErr = err })
		noCodec.handleIncomingRaw([]byte("raw"))
		if !errors.Is(gotErr, ErrInvalidCodec) {
			t.Fatalf("nil codec handleIncomingRaw got %v, want ErrInvalidCodec", gotErr)
		}
		if n := noCodec.nextNonce(); n == "" {
			t.Fatal("nextNonce returned empty string")
		}

		encErr := errors.New("encode fail")
		badEnc := OpenTabBus(hctx, "ch-enc", coverStringCodec{encErr: encErr})
		t.Cleanup(badEnc.Close)
		if !errors.Is(badEnc.Send("x"), encErr) {
			t.Fatalf("bad encoder Send got %v, want %v", badEnc.Send("x"), encErr)
		}
	})

	t.Run("TypedChannel_options_and_errors", func(t *testing.T) {
		hub := NewBroadcastHub()
		hctx := WithBroadcastHub(context.Background(), hub)
		if _, err := NewTypedChannel[string](hctx, nil, coverStringCodec{}.Encode, coverStringCodec{}.Decode); !errors.Is(err, ErrClosed) {
			t.Fatalf("nil bus NewTypedChannel got %v, want ErrClosed", err)
		}
		bus, err := OpenChannelWithHub(hctx, hub, "typed-cover")
		if err != nil {
			t.Fatalf("OpenChannelWithHub failed: %v", err)
		}
		t.Cleanup(func() { _ = bus.Close() })

		var gotErr error
		ch, err := NewTypedChannel(hctx, bus, coverStringCodec{}.Encode, coverStringCodec{decErr: errors.New("bad frame")}.Decode,
			WithTypedBusOpener(func(ctx context.Context, name string) (*BroadcastBus, error) {
				return OpenChannelWithHub(ctx, hub, name)
			}),
		)
		if err != nil {
			t.Fatalf("NewTypedChannel failed: %v", err)
		}
		if ch.Bus() != bus {
			t.Fatal("ch.Bus() did not return injected bus")
		}
		ch.OnError(func(err error) { gotErr = err })
		ch.handleRaw([]byte("corrupt"))
		if gotErr == nil {
			t.Fatal("expected decode error callback")
		}
		_ = ch.Close()
		_ = ch.Close() // idempotent
		if err := ch.Post("after-close"); !errors.Is(err, ErrClosed) {
			t.Fatalf("closed Post got %v, want ErrClosed", err)
		}
	})
}

func TestCoverLeaderElectionAndPresenceEdgeCases(t *testing.T) {
	t.Run("leader_frames_and_election_edges", func(t *testing.T) {
		// Invalid leader frames & cutLengthPrefixed edge cases.
		badFrames := [][]byte{
			{},
			[]byte("L1|X|1:a"),
			[]byte("L1|H|x:a"),
			[]byte("L1|H|5:a"),
			[]byte("L1|H|-1:a"),
			[]byte("L1|H|1:a!extra"),
			[]byte("L1|H|1:a|1:b!trailing"),
		}
		for _, raw := range badFrames {
			if _, _, _, ok := decodeLeaderFrame(raw); ok {
				t.Fatalf("expected decodeLeaderFrame(%q) to fail", raw)
			}
		}

		// Canceled ctx & disposed owner.
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := NewLeaderElection(cctx, "le-c"); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled NewLeaderElection got %v, want context.Canceled", err)
		}
		dctx, owner := rx.NewRootContext(context.Background())
		owner.Dispose()
		if _, err := NewLeaderElection(dctx, "le-d"); !errors.Is(err, context.Canceled) {
			t.Fatalf("disposed NewLeaderElection got %v, want context.Canceled", err)
		}

		// Deterministic lease expiry failover & tie-break without sleeps.
		now := time.Unix(1000, 0)
		hub := NewBroadcastHub()
		hctx := WithBroadcastHub(context.Background(), hub)
		leB, err := NewLeaderElection(hctx, "le-edge", LeaderOptions{
			TabID:             "tab-b",
			HeartbeatInterval: 10 * time.Second,
			LeaseDuration:     5 * time.Second, // <= hb, clamped to 2*hb (20s)
			Now:               func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("NewLeaderElection tab-b failed: %v", err)
		}
		t.Cleanup(func() { _ = leB.Close() })
		leB.OnBecomeLeader(nil)
		leB.OnLoseLeader(nil)
		var lost, became int
		leB.OnLoseLeader(func() { lost++ })
		leB.OnBecomeLeader(func() { became++ })

		// Lower TabID "tab-a" takes leadership.
		leB.handleRaw(encodeLeaderFrame(leaderMsgHeartbeat, "tab-a", ""))
		if leB.IsLeader(rx.Untracked()) || leB.LeaderID(rx.Untracked()) != "tab-a" || lost != 1 {
			t.Fatalf("after tab-a beat: isLeader=%v leader=%q lost=%d", leB.IsLeader(rx.Untracked()), leB.LeaderID(rx.Untracked()), lost)
		}

		// Resign from unrelated peer "tab-z" is ignored.
		leB.handleRaw(encodeLeaderFrame(leaderMsgResign, "tab-z", ""))
		if leB.LeaderID(rx.Untracked()) != "tab-a" {
			t.Fatalf("unrelated resign changed leader to %q", leB.LeaderID(rx.Untracked()))
		}

		// Malformed & self frames are ignored.
		leB.handleRaw([]byte("garbage"))
		leB.handleRaw(encodeLeaderFrame(leaderMsgHeartbeat, "tab-b", ""))

		// Lease expires: tick promotes tab-b back to leader.
		now = now.Add(25 * time.Second)
		leB.tick()
		if !leB.IsLeader(rx.Untracked()) || leB.LeaderID(rx.Untracked()) != "tab-b" || became != 1 {
			t.Fatalf("after expiry tick: isLeader=%v leader=%q became=%d", leB.IsLeader(rx.Untracked()), leB.LeaderID(rx.Untracked()), became)
		}

		_ = leB.Close()
		leB.tick() // no-op when closed
	})

	t.Run("presence_frames_getters_and_eviction", func(t *testing.T) {
		badFrames := [][]byte{
			{},
			[]byte("P1|X|1:a"),
			[]byte("P1|J|bad"),
		}
		for _, raw := range badFrames {
			if _, _, _, ok := decodePresenceFrame(raw); ok {
				t.Fatalf("expected decodePresenceFrame(%q) to fail", raw)
			}
		}

		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := NewPresence(cctx, "pr-c", PresenceOptions[string]{Codec: coverStringCodec{}}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled NewPresence got %v, want context.Canceled", err)
		}
		dctx, owner := rx.NewRootContext(context.Background())
		owner.Dispose()
		if _, err := NewPresence(dctx, "pr-d", PresenceOptions[string]{Codec: coverStringCodec{}}); !errors.Is(err, context.Canceled) {
			t.Fatalf("disposed NewPresence got %v, want context.Canceled", err)
		}
		if _, err := NewPresence(context.Background(), "pr-nocodec", PresenceOptions[string]{}); !errors.Is(err, ErrInvalidCodec) {
			t.Fatalf("nil codec NewPresence got %v, want ErrInvalidCodec", err)
		}
		if _, err := NewPresence(context.Background(), "pr-encerr", PresenceOptions[string]{
			Codec: coverStringCodec{encErr: errors.New("enc")},
		}); err == nil {
			t.Fatal("expected initial encode error")
		}

		now := time.Unix(2000, 0)
		hub := NewBroadcastHub()
		hctx := WithBroadcastHub(context.Background(), hub)
		var decodeErrs int
		p, err := NewPresence(hctx, "pr-edge", PresenceOptions[string]{
			PeerID:            "p1",
			InitialState:      "idle",
			HeartbeatInterval: 10 * time.Second,
			PeerTTL:           15 * time.Second,
			Codec:             coverStringCodec{},
			OnError:           func(error) { decodeErrs++ },
			Now:               func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("NewPresence failed: %v", err)
		}
		t.Cleanup(func() { _ = p.Close() })

		if p.PeerID() != "p1" || p.State() != "idle" {
			t.Fatalf("got PeerID=%q State=%q, want p1/idle", p.PeerID(), p.State())
		}
		if err := p.SetState("typing"); err != nil || p.State() != "typing" {
			t.Fatalf("SetState got (%q, %v)", p.State(), err)
		}

		// Malformed, self, unknown leave frames ignored.
		p.handleRaw([]byte("bad"))
		p.handleRaw(encodePresenceFrame(presenceMsgJoin, "p1", []byte("self")))
		p.handleRaw(encodePresenceFrame(presenceMsgLeave, "ghost", nil))

		// Remote peer joins, then duplicate payload updates lastSeen without change.
		p.handleRaw(encodePresenceFrame(presenceMsgJoin, "p2", []byte("online")))
		if p.Count(rx.Untracked()) != 1 {
			t.Fatalf("got count %d, want 1", p.Count(rx.Untracked()))
		}
		now = now.Add(10 * time.Second)
		p.handleRaw(encodePresenceFrame(presenceMsgUpdate, "p2", []byte("online")))
		// Advance past TTL relative to refreshed lastSeen -> evicts p2.
		now = now.Add(16 * time.Second)
		p.tick()
		if p.Count(rx.Untracked()) != 0 {
			t.Fatalf("after TTL tick got count %d, want 0", p.Count(rx.Untracked()))
		}

		_ = p.Close()
		if err := p.SetState("late"); !errors.Is(err, ErrClosed) {
			t.Fatalf("closed SetState got %v, want ErrClosed", err)
		}
		if decodeErrs != 0 {
			t.Fatalf("unexpected decode errors: %d", decodeErrs)
		}
	})
}
