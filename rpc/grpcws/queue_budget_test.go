//go:build !js || !wasm

package grpcws

import (
	"context"
	"testing"
)

func TestQueueBudgetSharedAcrossStreams(t *testing.T) {
	app := NewQueueBudget(10)
	socket := NewQueueBudget(8)
	fast := &proxyStream{maxQueueBytes: 10, budget: app, socketBudget: socket, notifyCh: make(chan struct{}, 1), cancel: func() {}}
	stalled := &proxyStream{maxQueueBytes: 10, budget: app, socketBudget: socket, notifyCh: make(chan struct{}, 1), cancel: func() {}}
	fast.enqueue([]byte("1234"))
	stalled.enqueue([]byte("5678"))
	if got := socket.QueuedBytes(); got != 8 {
		t.Fatalf("socket queued bytes got %v, want 8", got)
	}
	if got := app.QueuedBytes(); got != 8 {
		t.Fatalf("app queued bytes got %v, want 8", got)
	}
	stalled.enqueue([]byte("x"))
	if stalled.termErr == nil {
		t.Fatal("stalled stream was not rejected at socket cap")
	}
	buf := make([]byte, 4)
	if n, err := fast.Read(buf); n != 4 || err != nil {
		t.Fatalf("fast read got (%v, %v), want (4, nil)", n, err)
	}
	if got := socket.QueuedBytes(); got != 4 {
		t.Fatalf("socket queued bytes after read got %v, want 4", got)
	}
	fast.cancelAndClose(context.Canceled)
	stalled.cancelAndClose(context.Canceled)
	if got := socket.QueuedBytes(); got != 0 {
		t.Fatalf("socket queued bytes after close got %v, want 0", got)
	}
	if got := app.QueuedBytes(); got != 0 {
		t.Fatalf("app queued bytes after close got %v, want 0", got)
	}
}

func TestQueueBudgetSharedAcrossSockets(t *testing.T) {
	app := NewQueueBudget(6)
	socketA, socketB := NewQueueBudget(8), NewQueueBudget(8)
	a := &proxyStream{maxQueueBytes: 8, budget: app, socketBudget: socketA, notifyCh: make(chan struct{}, 1), cancel: func() {}}
	b := &proxyStream{maxQueueBytes: 8, budget: app, socketBudget: socketB, notifyCh: make(chan struct{}, 1), cancel: func() {}}
	a.enqueue([]byte("1234"))
	b.enqueue([]byte("5678"))
	if got := app.QueuedBytes(); got != 4 {
		t.Fatalf("app queued bytes got %v, want 4", got)
	}
	if b.termErr == nil || b.termErr.(*Status).Code != ResourceExhausted {
		t.Fatal("second socket stream was not rejected by shared budget")
	}
	a.cancelAndClose(context.Canceled)
	if got := app.QueuedBytes(); got != 0 {
		t.Fatalf("app queued bytes after close got %v, want 0", got)
	}
}
