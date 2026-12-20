//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

type lookupRaceStore struct {
	mu          sync.Mutex
	gets        int
	secondGet   chan struct{}
	continueGet chan struct{}
}

func (s *lookupRaceStore) Get(context.Context, string) (any, error, bool) {
	s.mu.Lock()
	s.gets++
	n := s.gets
	s.mu.Unlock()
	if n == 2 {
		close(s.secondGet)
		<-s.continueGet
	}
	return nil, nil, false
}

func (*lookupRaceStore) Set(context.Context, string, any, error, time.Duration) error { return nil }

func TestIdempotencyMiddlewareCoalescesLookupRace(t *testing.T) {
	store := &lookupRaceStore{secondGet: make(chan struct{}), continueGet: make(chan struct{})}
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls int
	var callsMu sync.Mutex
	next := func(context.Context, *Call, any) (any, error) {
		callsMu.Lock()
		calls++
		first := calls == 1
		callsMu.Unlock()
		if first {
			close(entered)
			<-release
		}
		return "ok", nil
	}
	mw := IdempotencyMiddleware(store, time.Minute)(next)
	call := &Call{Name: "lookup-race", Headers: http.Header{"Idempotency-Key": {"same"}}}
	firstDone := make(chan struct{})
	go func() { defer close(firstDone); _, _ = mw(context.Background(), call, nil) }()
	<-entered
	secondDone := make(chan struct{})
	go func() { defer close(secondDone); _, _ = mw(context.Background(), call, nil) }()
	select {
	case <-store.secondGet:
	case <-time.After(time.Second):
		// A coalesced duplicate does not need a second store lookup.
	}
	close(release)
	<-firstDone
	close(store.continueGet)
	<-secondDone
	callsMu.Lock()
	got := calls
	callsMu.Unlock()
	if got != 1 {
		t.Fatalf("handler calls got %d, want 1", got)
	}
}
