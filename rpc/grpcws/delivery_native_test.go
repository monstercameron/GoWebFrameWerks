//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

func newDeliveryStream(t *testing.T, ctx context.Context, cfg deliveryConfig, budget *QueueBudget) *serverStream {
	t.Helper()
	sctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	return &serverStream{
		id:              1,
		ctx:             sctx,
		cancel:          cancel,
		maxMessageBytes: DefaultMaxMessageBytes,
		budget:          budget,
		allowMultiple:   true,
		delivery:        cfg.guard(StreamInfo{FullMethod: "/t.S/Feed", IsClientStream: true}),
		sendFrame:       func(Frame) error { return nil },
		notifyCh:        make(chan struct{}, 1),
	}
}

func queueMessages(t *testing.T, s *serverStream, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		lpm, err := EncodeLPM([]byte("protected-payload"), false)
		if err != nil {
			t.Fatalf("EncodeLPM: %v", err)
		}
		s.enqueueData(lpm)
	}
}

func wantCode(t *testing.T, err error, want Code) {
	t.Helper()
	st, _ := FromError(err)
	if st == nil || st.Code != want {
		t.Fatalf("error = %v, want code %v", err, want)
	}
}

func TestDeliveryCheckAllowsAndConsultsEachMessage(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	budget := NewQueueBudget(0)
	s := newDeliveryStream(t, context.Background(), deliveryConfig{check: func(_ context.Context, info *StreamInfo) error {
		mu.Lock()
		calls++
		mu.Unlock()
		if info.FullMethod != "/t.S/Feed" {
			t.Errorf("FullMethod = %q, want /t.S/Feed", info.FullMethod)
		}
		return nil
	}}, budget)
	queueMessages(t, s, 3)
	for i := 0; i < 3; i++ {
		if _, err := s.recvRaw(); err != nil {
			t.Fatalf("recvRaw %d: %v", i, err)
		}
	}
	if err := s.sendRaw([]byte("out")); err != nil {
		t.Fatalf("sendRaw: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 4 {
		t.Fatalf("check calls = %d, want 4 (3 recv, 1 send)", calls)
	}
	if got := budget.QueuedBytes(); got != 0 {
		t.Fatalf("QueuedBytes = %d, want 0", got)
	}
}

func TestDeliveryCheckRevokesFullQueueAndReleasesCredits(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	budget := NewQueueBudget(1 << 20)
	s := newDeliveryStream(t, context.Background(), deliveryConfig{check: func(ctx context.Context, _ *StreamInfo) error {
		once.Do(func() { close(entered) })
		select {
		case <-release:
			return errors.New("session rotated")
		case <-ctx.Done():
			return ctx.Err()
		}
	}, bound: time.Minute}, budget)
	queueMessages(t, s, 5)
	if budget.QueuedBytes() == 0 {
		t.Fatalf("QueuedBytes = 0 before revocation, want queued credits")
	}
	done := make(chan error, 1)
	go func() { _, err := s.recvRaw(); done <- err }()
	<-entered
	close(release)

	wantCode(t, <-done, PermissionDenied)
	if got := budget.QueuedBytes(); got != 0 {
		t.Fatalf("QueuedBytes after revocation = %d, want 0 (credits released)", got)
	}
	if len(s.queue) != 0 {
		t.Fatalf("queued messages = %d, want 0", len(s.queue))
	}
	if s.ctx.Err() == nil {
		t.Fatalf("stream context not canceled after denial")
	}
	if st := s.getAbortErr(); st == nil || st.Code != PermissionDenied {
		t.Fatalf("abortErr = %v, want PermissionDenied", st)
	}
	// Late data after revocation neither queues nor reserves credits.
	queueMessages(t, s, 1)
	if got := budget.QueuedBytes(); got != 0 {
		t.Fatalf("QueuedBytes after late data = %d, want 0", got)
	}
	if err := s.sendRaw([]byte("out")); err == nil {
		t.Fatalf("sendRaw after denial = nil, want an error")
	}
}

func TestDeliveryCheckDeadline(t *testing.T) {
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	tests := []struct {
		name  string
		check DeliveryCheckFunc
	}{
		{"cooperative check", func(ctx context.Context, _ *StreamInfo) error { <-ctx.Done(); return nil }},
		{"check ignoring its context", func(context.Context, *StreamInfo) error { <-stuck; return nil }},
		{"check panics", func(context.Context, *StreamInfo) error { panic("boom") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			budget := NewQueueBudget(0)
			s := newDeliveryStream(t, context.Background(), deliveryConfig{check: tc.check, bound: 20 * time.Millisecond}, budget)
			queueMessages(t, s, 2)
			done := make(chan error, 1)
			go func() { _, err := s.recvRaw(); done <- err }()
			select {
			case err := <-done:
				wantCode(t, err, PermissionDenied)
			case <-time.After(5 * time.Second):
				t.Fatalf("recvRaw did not return within the bound")
			}
			if got := budget.QueuedBytes(); got != 0 {
				t.Fatalf("QueuedBytes = %d, want 0", got)
			}
		})
	}
}

func TestDeliveryCheckCancelWhilePending(t *testing.T) {
	entered := make(chan struct{})
	ctxErr := make(chan error, 1)
	budget := NewQueueBudget(0)
	s := newDeliveryStream(t, context.Background(), deliveryConfig{check: func(ctx context.Context, _ *StreamInfo) error {
		close(entered)
		<-ctx.Done()
		ctxErr <- ctx.Err()
		return nil
	}, bound: time.Minute}, budget)
	queueMessages(t, s, 1)
	done := make(chan error, 1)
	go func() { _, err := s.recvRaw(); done <- err }()
	<-entered
	s.cancel()

	wantCode(t, <-done, Canceled)
	if err := <-ctxErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("check context error = %v, want context.Canceled", err)
	}
	if st := s.getAbortErr(); st != nil {
		t.Fatalf("abortErr = %v, want nil: cancellation is not a denial", st)
	}
}

// TestDeliveryCheckStalledReader covers a client that stops reading: the
// outbound check runs, and a send blocked in the transport does not stop a
// different stream's denial.
func TestDeliveryCheckStalledReader(t *testing.T) {
	stall := make(chan struct{})
	t.Cleanup(func() { close(stall) })
	budget := NewQueueBudget(0)
	s := newDeliveryStream(t, context.Background(), deliveryConfig{check: func(context.Context, *StreamInfo) error { return nil }}, budget)
	s.sendFrame = func(Frame) error { <-stall; return nil }
	sent := make(chan struct{})
	go func() { _ = s.sendRaw([]byte("out")); close(sent) }()

	other := newDeliveryStream(t, context.Background(), deliveryConfig{check: func(context.Context, *StreamInfo) error { return errors.New("no") }, bound: time.Second}, budget)
	queueMessages(t, other, 2)
	_, err := other.recvRaw()
	wantCode(t, err, PermissionDenied)
	if got := budget.QueuedBytes(); got != 0 {
		t.Fatalf("QueuedBytes = %d, want 0", got)
	}
	select {
	case <-sent:
		t.Fatalf("stalled send completed unexpectedly")
	default:
	}
}

func TestDeliveryCheckEndToEndDeniesOneCall(t *testing.T) {
	var revoked sync.Map
	gate := make(chan struct{})
	srv := NewServer(WithDeliveryCheck(func(ctx context.Context, _ *StreamInfo) error {
		md, _ := IncomingMetadata(ctx)
		for _, sess := range md.Get("x-session") {
			if _, gone := revoked.Load(sess); gone {
				return errors.New("session rotated")
			}
		}
		return nil
	}, time.Second))
	RegisterServerStream(srv, "/t.S/Feed", StringCodec{}, StringCodec{}, func(ctx context.Context, req string, w *ServerStreamWriter[string]) error {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		for i := 0; i < 3; i++ {
			if err := w.Send("msg-" + req); err != nil {
				return err
			}
		}
		return nil
	})
	_, wsURL := startTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	open := func(sess string) *ServerStream[string] {
		octx := WithOutgoingMetadata(ctx, Pairs("x-session", sess))
		st, err := OpenServerStream(octx, client, "/t.S/Feed", sess, Codec[string](StringCodec{}), Codec[string](StringCodec{}))
		if err != nil {
			t.Fatalf("OpenServerStream %s: %v", sess, err)
		}
		return st
	}
	a, b := open("a"), open("b")
	// Rotate a's session on the same socket, then let both handlers send.
	revoked.Store("a", true)
	close(gate)

	if _, err := a.Recv(); err == nil {
		t.Fatalf("revoked call received a message, want PermissionDenied")
	} else {
		wantCode(t, err, PermissionDenied)
	}
	for i := 0; i < 3; i++ {
		got, err := b.Recv()
		if err != nil || got != "msg-b" {
			t.Fatalf("parallel call Recv %d = (%q, %v), want (msg-b, nil)", i, got, err)
		}
	}
	if _, err := b.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("parallel call end = %v, want io.EOF", err)
	}
}
