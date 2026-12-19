//go:build !js || !wasm

package realtime

import (
	"bytes"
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

type tabEvent struct {
	Kind string
	Seq  int
}

type tabEventCodec struct {
	encodeErr error
	decodeErr error
}

func (c tabEventCodec) Encode(ev tabEvent) ([]byte, error) {
	if c.encodeErr != nil {
		return nil, c.encodeErr
	}
	return []byte(ev.Kind + ":" + strconv.Itoa(ev.Seq)), nil
}

func (c tabEventCodec) Decode(raw []byte) (tabEvent, error) {
	if c.decodeErr != nil {
		return tabEvent{}, c.decodeErr
	}
	parts := strings.Split(string(raw), ":")
	if len(parts) != 2 {
		return tabEvent{}, errors.New("invalid tab event frame")
	}
	seq, err := strconv.Atoi(parts[1])
	if err != nil {
		return tabEvent{}, err
	}
	return tabEvent{Kind: parts[0], Seq: seq}, nil
}

func TestTabTransportConstants(t *testing.T) {
	if TabTransportBroadcast != "broadcast-channel" {
		t.Fatalf("TabTransportBroadcast = %q, want %q", TabTransportBroadcast, "broadcast-channel")
	}
	if TabTransportStorage != "storage-event" {
		t.Fatalf("TabTransportStorage = %q, want %q", TabTransportStorage, "storage-event")
	}
	if TabTransportMemory != "memory-only" {
		t.Fatalf("TabTransportMemory = %q, want %q", TabTransportMemory, "memory-only")
	}
}

func TestTabBusMultiTabDeliveryNoSelfEcho(t *testing.T) {
	hub := NewBroadcastHub()
	ctxA := WithBroadcastHub(context.Background(), hub)
	ctxB := WithBroadcastHub(context.Background(), hub)
	ctxC := WithBroadcastHub(context.Background(), hub)

	var codec Codec[tabEvent] = tabEventCodec{}
	tabA := OpenTabBus(ctxA, "sync-events", codec)
	tabB := OpenTabBus(ctxB, "sync-events", codec)
	tabC := OpenTabBus(ctxC, "sync-events", codec)
	defer tabA.Close()
	defer tabB.Close()
	defer tabC.Close()

	if tabA.Transport() != TabTransportBroadcast {
		t.Fatalf("tabA.Transport() = %q, want %q", tabA.Transport(), TabTransportBroadcast)
	}

	var gotA, gotB1, gotB2, gotC []tabEvent
	tabA.Subscribe(func(ev tabEvent) { gotA = append(gotA, ev) })
	tabB.Subscribe(func(ev tabEvent) { gotB1 = append(gotB1, ev) })
	tabB.Subscribe(func(ev tabEvent) { gotB2 = append(gotB2, ev) })
	tabC.Subscribe(func(ev tabEvent) { gotC = append(gotC, ev) })

	want := tabEvent{Kind: "invalidate", Seq: 7}
	if err := tabA.Send(want); err != nil {
		t.Fatalf("tabA.Send err = %v", err)
	}

	if len(gotA) != 0 {
		t.Fatalf("sender tabA received self-echo: %+v", gotA)
	}
	if len(gotB1) != 1 || gotB1[0] != want {
		t.Fatalf("tabB sub1 got %+v, want [%+v]", gotB1, want)
	}
	if len(gotB2) != 1 || gotB2[0] != want {
		t.Fatalf("tabB sub2 got %+v, want [%+v]", gotB2, want)
	}
	if len(gotC) != 1 || gotC[0] != want {
		t.Fatalf("tabC got %+v, want [%+v]", gotC, want)
	}
}

func TestTabBusChannelAndHubIsolation(t *testing.T) {
	hub1 := NewBroadcastHub()
	hub2 := NewBroadcastHub()

	ctxHub1 := WithBroadcastHub(context.Background(), hub1)
	ctxHub2 := WithBroadcastHub(context.Background(), hub2)

	codec := tabEventCodec{}
	ch1A := OpenTabBus(ctxHub1, "channel-alpha", codec)
	ch1B := OpenTabBus(ctxHub1, "channel-alpha", codec)
	ch1Other := OpenTabBus(ctxHub1, "channel-beta", codec)
	ch2SameName := OpenTabBus(ctxHub2, "channel-alpha", codec)
	defer ch1A.Close()
	defer ch1B.Close()
	defer ch1Other.Close()
	defer ch2SameName.Close()

	var got1B, got1Other, got2 []tabEvent
	ch1B.Subscribe(func(ev tabEvent) { got1B = append(got1B, ev) })
	ch1Other.Subscribe(func(ev tabEvent) { got1Other = append(got1Other, ev) })
	ch2SameName.Subscribe(func(ev tabEvent) { got2 = append(got2, ev) })

	msg := tabEvent{Kind: "alpha-only", Seq: 1}
	if err := ch1A.Send(msg); err != nil {
		t.Fatalf("ch1A.Send err = %v", err)
	}

	if len(got1B) != 1 || got1B[0] != msg {
		t.Fatalf("ch1B got %+v, want [%+v]", got1B, msg)
	}
	if len(got1Other) != 0 {
		t.Fatalf("ch1Other received cross-channel event: %+v", got1Other)
	}
	if len(got2) != 0 {
		t.Fatalf("ch2SameName received cross-hub event: %+v", got2)
	}
}

func TestTabBusUnsubscribeAndCloseCleanup(t *testing.T) {
	hub := NewBroadcastHub()
	ctx := WithBroadcastHub(context.Background(), hub)
	codec := tabEventCodec{}

	sender := OpenTabBus(ctx, "unsub-room", codec)
	recv := OpenTabBus(ctx, "unsub-room", codec)
	defer sender.Close()

	var sub1, sub2 []tabEvent
	unsub1 := recv.Subscribe(func(ev tabEvent) { sub1 = append(sub1, ev) })
	recv.Subscribe(func(ev tabEvent) { sub2 = append(sub2, ev) })

	// Nil subscriber must be a safe no-op.
	nilUnsub := recv.Subscribe(nil)
	nilUnsub()

	if err := sender.Send(tabEvent{Kind: "m", Seq: 1}); err != nil {
		t.Fatalf("send 1 err = %v", err)
	}
	if len(sub1) != 1 || len(sub2) != 1 {
		t.Fatalf("after m1: sub1=%d sub2=%d, want 1, 1", len(sub1), len(sub2))
	}

	// Unsubscribe sub1 idempotently.
	unsub1()
	unsub1()

	if err := sender.Send(tabEvent{Kind: "m", Seq: 2}); err != nil {
		t.Fatalf("send 2 err = %v", err)
	}
	if len(sub1) != 1 || len(sub2) != 2 || sub2[1].Seq != 2 {
		t.Fatalf("after unsub1: sub1=%+v sub2=%+v", sub1, sub2)
	}

	// Close is idempotent, blocks further sends, and stops all deliveries.
	recv.Close()
	recv.Close()

	if err := recv.Send(tabEvent{Kind: "after-close", Seq: 3}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Send after Close err = %v, want ErrClosed", err)
	}

	var late []tabEvent
	lateUnsub := recv.Subscribe(func(ev tabEvent) { late = append(late, ev) })
	lateUnsub()

	if err := sender.Send(tabEvent{Kind: "m", Seq: 3}); err != nil {
		t.Fatalf("send 3 err = %v", err)
	}
	if len(sub2) != 2 || len(late) != 0 {
		t.Fatalf("closed recv still received messages: sub2=%+v late=%+v", sub2, late)
	}
}

func TestTabBusOwnerAndContextDisposalCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewBroadcastHub()

		ctxA, ownerA := rx.NewRootContext(WithBroadcastHub(context.Background(), hub))
		ctxB, cancelB := context.WithCancel(WithBroadcastHub(context.Background(), hub))
		ctxC := WithBroadcastHub(context.Background(), hub)

		codec := tabEventCodec{}
		tabA := OpenTabBus(ctxA, "lifecycle", codec)
		tabB := OpenTabBus(ctxB, "lifecycle", codec)
		tabC := OpenTabBus(ctxC, "lifecycle", codec)
		defer tabC.Close()

		var gotA, gotB atomic.Int32
		tabA.Subscribe(func(tabEvent) { gotA.Add(1) })
		tabB.Subscribe(func(tabEvent) { gotB.Add(1) })

		if err := tabC.Send(tabEvent{Kind: "ping", Seq: 1}); err != nil {
			t.Fatalf("send 1 err = %v", err)
		}
		if gotA.Load() != 1 || gotB.Load() != 1 {
			t.Fatalf("initial delivery gotA=%d gotB=%d, want 1, 1", gotA.Load(), gotB.Load())
		}

		// Disposing Owner A closes tabA synchronously.
		ownerA.Dispose()
		if err := tabA.Send(tabEvent{Kind: "after-dispose", Seq: 2}); !errors.Is(err, ErrClosed) {
			t.Fatalf("tabA.Send after Owner.Dispose err = %v, want ErrClosed", err)
		}

		// Canceling ctxB closes tabB via context.AfterFunc.
		cancelB()
		deadline := time.Now().Add(2 * time.Second)
		for {
			if err := tabB.Send(tabEvent{Kind: "after-cancel", Seq: 2}); errors.Is(err, ErrClosed) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("tabB did not close after ctx cancel")
			}
			time.Sleep(time.Millisecond)
		}

		if err := tabC.Send(tabEvent{Kind: "ping", Seq: 3}); err != nil {
			t.Fatalf("send 3 err = %v", err)
		}
		if gotA.Load() != 1 || gotB.Load() != 1 {
			t.Fatalf("closed tabs received messages: gotA=%d gotB=%d, want 1, 1", gotA.Load(), gotB.Load())
		}

		// Opening on an already-disposed owner or already-canceled context yields a closed bus.
		alreadyDisposed := OpenTabBus(ctxA, "lifecycle", codec)
		if alreadyDisposed.Transport() != TabTransportMemory {
			t.Fatalf("disposed owner transport = %q, want %q", alreadyDisposed.Transport(), TabTransportMemory)
		}
		if err := alreadyDisposed.Send(tabEvent{Kind: "x", Seq: 1}); !errors.Is(err, ErrClosed) {
			t.Fatalf("disposed owner Send err = %v, want ErrClosed", err)
		}

		alreadyCanceled := OpenTabBus(ctxB, "lifecycle", codec)
		if alreadyCanceled.Transport() != TabTransportMemory {
			t.Fatalf("canceled ctx transport = %q, want %q", alreadyCanceled.Transport(), TabTransportMemory)
		}
		if err := alreadyCanceled.Send(tabEvent{Kind: "x", Seq: 1}); !errors.Is(err, ErrClosed) {
			t.Fatalf("canceled ctx Send err = %v, want ErrClosed", err)
		}
	})
}

func TestTabBusCodecErrorHandlingAndValidation(t *testing.T) {
	hub := NewBroadcastHub()
	ctx := WithBroadcastHub(context.Background(), hub)

	// Empty channel name degrades gracefully without panicking.
	invalidCh := OpenTabBus(ctx, "", tabEventCodec{})
	if invalidCh.Transport() != TabTransportMemory {
		t.Fatalf("empty channel transport = %q, want %q", invalidCh.Transport(), TabTransportMemory)
	}
	if err := invalidCh.Send(tabEvent{Kind: "a", Seq: 1}); !errors.Is(err, ErrInvalidChannel) {
		t.Fatalf("empty channel Send err = %v, want ErrInvalidChannel", err)
	}
	invalidCh.Close()

	// Nil codec returns ErrInvalidCodec on Send and reports ErrInvalidCodec on incoming frames.
	nilCodecBus := OpenTabBus[tabEvent](ctx, "codec-room", nil)
	defer nilCodecBus.Close()
	if err := nilCodecBus.Send(tabEvent{Kind: "a", Seq: 1}); !errors.Is(err, ErrInvalidCodec) {
		t.Fatalf("nil codec Send err = %v, want ErrInvalidCodec", err)
	}
	var nilCodecErrs []error
	nilCodecBus.OnError(func(err error) { nilCodecErrs = append(nilCodecErrs, err) })

	// Encode error prevents transmission and returns the codec error.
	encodeBoom := errors.New("encode boom")
	badEnc := OpenTabBus(ctx, "codec-room", tabEventCodec{encodeErr: encodeBoom})
	goodRecv := OpenTabBus(ctx, "codec-room", tabEventCodec{})
	defer badEnc.Close()
	defer goodRecv.Close()

	var received []tabEvent
	var decodeErrs []error
	goodRecv.Subscribe(func(ev tabEvent) { received = append(received, ev) })
	goodRecv.OnError(func(err error) { decodeErrs = append(decodeErrs, err) })

	if err := badEnc.Send(tabEvent{Kind: "fail", Seq: 1}); !errors.Is(err, encodeBoom) {
		t.Fatalf("badEnc.Send err = %v, want %v", err, encodeBoom)
	}
	if len(received) != 0 {
		t.Fatalf("goodRecv received %+v after failed encode, want none", received)
	}

	// Corrupt incoming raw frame triggers OnError and does not invoke Subscribe callbacks.
	rawPeer, err := OpenChannelWithHub(context.Background(), hub, "codec-room")
	if err != nil {
		t.Fatalf("OpenChannelWithHub err = %v", err)
	}
	defer func() { _ = rawPeer.Close() }()

	if err := rawPeer.Post([]byte("not-a-valid-frame")); err != nil {
		t.Fatalf("rawPeer.Post err = %v", err)
	}
	if len(received) != 0 {
		t.Fatalf("corrupt frame invoked subscriber: %+v", received)
	}
	if len(decodeErrs) != 1 {
		t.Fatalf("goodRecv decodeErrs = %d, want 1", len(decodeErrs))
	}
	if len(nilCodecErrs) != 1 || !errors.Is(nilCodecErrs[0], ErrInvalidCodec) {
		t.Fatalf("nilCodecErrs = %v, want [ErrInvalidCodec]", nilCodecErrs)
	}

	// Nil receiver safety.
	var nilBus *TabBus[tabEvent]
	if nilBus.Transport() != TabTransportMemory {
		t.Fatalf("nilBus.Transport() = %q, want %q", nilBus.Transport(), TabTransportMemory)
	}
	if err := nilBus.Send(tabEvent{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("nilBus.Send err = %v, want ErrClosed", err)
	}
	nilBus.Subscribe(func(tabEvent) {})()
	nilBus.OnError(func(error) {})
	nilBus.Close()
}

func TestTabBusReentrancyAndConcurrentAccess(t *testing.T) {
	hub := NewBroadcastHub()
	ctx := WithBroadcastHub(context.Background(), hub)
	codec := tabEventCodec{}

	tabA := OpenTabBus(ctx, "reentrant", codec)
	tabB := OpenTabBus(ctx, "reentrant", codec)
	defer tabA.Close()
	defer tabB.Close()

	// Re-entrant reply inside Subscribe callback must not deadlock.
	var pongReceived atomic.Bool
	tabA.Subscribe(func(ev tabEvent) {
		if ev.Kind == "pong" && ev.Seq == 42 {
			pongReceived.Store(true)
		}
	})
	tabB.Subscribe(func(ev tabEvent) {
		if ev.Kind == "ping" {
			_ = tabB.Send(tabEvent{Kind: "pong", Seq: ev.Seq})
		}
	})

	if err := tabA.Send(tabEvent{Kind: "ping", Seq: 42}); err != nil {
		t.Fatalf("ping Send err = %v", err)
	}
	if !pongReceived.Load() {
		t.Fatal("re-entrant pong reply was not received")
	}

	// Concurrent sends, subscribes, and unsubscribes must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			unsub := tabB.Subscribe(func(tabEvent) {})
			defer unsub()
			for j := 0; j < 20; j++ {
				_ = tabA.Send(tabEvent{Kind: "burst", Seq: id*100 + j})
			}
		}(i)
	}
	wg.Wait()
}

func TestTabBusStorageEnvelopeRoundTrip(t *testing.T) {
	if got := tabBusStorageKey("orders"); got != "__gwf_tabbus__:orders" {
		t.Fatalf("tabBusStorageKey = %q, want %q", got, "__gwf_tabbus__:orders")
	}

	id1 := newTabSenderID()
	id2 := newTabSenderID()
	if id1 == "" || id2 == "" || id1 == id2 {
		t.Fatalf("sender IDs must be non-empty and distinct: %q vs %q", id1, id2)
	}

	cases := [][]byte{
		{},
		[]byte("hello world"),
		{0x00, '|', 0xFF, '|', '\n', 0x7f},
	}
	for _, payload := range cases {
		env := encodeTabEnvelope(id1, "n-1", payload)
		gotSender, gotNonce, gotPayload, ok := parseTabEnvelope(env)
		if !ok {
			t.Fatalf("parseTabEnvelope(%q) failed", env)
		}
		if gotSender != id1 || gotNonce != "n-1" || !bytes.Equal(gotPayload, payload) {
			t.Fatalf("round-trip mismatch: sender=%q nonce=%q payload=%v", gotSender, gotNonce, gotPayload)
		}
	}

	malformed := []string{
		"",
		"no-delimiters",
		"|nonce|YQ==",
		"sender||YQ==",
		"sender|nonce|***not-base64***",
	}
	for _, raw := range malformed {
		if _, _, _, ok := parseTabEnvelope(raw); ok {
			t.Fatalf("parseTabEnvelope(%q) succeeded, want false", raw)
		}
	}
}
