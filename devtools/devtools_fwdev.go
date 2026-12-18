//go:build fwdev

// Package devtools provides structured reactive/error inspection hooks when built
// with -tags fwdev (and installs window.__FW_DEVTOOLS__ on js/wasm).
package devtools

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// SignalSnapshot describes a registered dev-keyed signal's current state.
type SignalSnapshot struct {
	Key     string `json:"key"`
	TypeTag string `json:"typeTag,omitempty"`
	Value   any    `json:"value"`
}

// CausalEvent records one step in a reactive transaction chain.
type CausalEvent struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

var (
	errMu     sync.RWMutex
	lastError []byte

	installPlatform func(ctx context.Context)
)

// Install attaches platform-specific devtools hooks (window.__FW_DEVTOOLS__ on js/wasm).
func Install(ctx context.Context) {
	if installPlatform != nil {
		installPlatform(ctx)
	}
}

// Signals returns a deterministic, key-sorted snapshot of all registered dev-keyed signals.
func Signals() []SignalSnapshot {
	entries := devhook.Signals()
	if len(entries) == 0 {
		return nil
	}
	out := make([]SignalSnapshot, 0, len(entries))
	for _, e := range entries {
		var val any
		if e.Get != nil {
			val = e.Get()
		}
		out = append(out, SignalSnapshot{
			Key:     e.Key,
			TypeTag: e.TypeTag,
			Value:   val,
		})
	}
	slices.SortFunc(out, func(a, b SignalSnapshot) int {
		return strings.Compare(a.Key, b.Key)
	})
	return out
}

// CausalTrace returns the recent reactive causal ring buffer entries.
func CausalTrace() []CausalEvent {
	raw := devhook.CausalSnapshot()
	if len(raw) == 0 {
		return nil
	}
	out := make([]CausalEvent, len(raw))
	for i, ev := range raw {
		out[i] = CausalEvent{
			Kind:   ev.Kind,
			Target: ev.Target,
			Detail: ev.Detail,
		}
	}
	return out
}

// RecordLastError stores a copy of the latest serialized error envelope JSON.
func RecordLastError(jsonBytes []byte) {
	errMu.Lock()
	if len(jsonBytes) == 0 {
		lastError = nil
	} else {
		cp := make([]byte, len(jsonBytes))
		copy(cp, jsonBytes)
		lastError = cp
	}
	errMu.Unlock()
}

// LastError returns a copy of the most recently recorded error envelope JSON.
func LastError() []byte {
	errMu.RLock()
	defer errMu.RUnlock()
	if len(lastError) == 0 {
		return nil
	}
	cp := make([]byte, len(lastError))
	copy(cp, lastError)
	return cp
}

// SetSignal updates a registered dev-keyed signal by key.
func SetSignal(key string, val any) bool {
	if key == "" {
		return false
	}
	for _, e := range devhook.Signals() {
		if e.Key == key && e.Set != nil {
			return e.Set(val)
		}
	}
	return false
}
