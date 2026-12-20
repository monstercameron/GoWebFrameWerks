//go:build !js || !wasm

package pagelife

import (
	"context"
	"testing"
)

type recordingRegistrar struct {
	hides   int
	unloads int
}

func (r *recordingRegistrar) AddPageHide(context.Context, func()) { r.hides++ }

func (r *recordingRegistrar) AddBeforeUnload(context.Context, func() bool) { r.unloads++ }

// Registrations reach only the Registrar carried by their own context: there is
// no process-wide default, so two contexts never see each other's hooks.
func TestRegistrationIsScopedToContext(t *testing.T) {
	a, b := &recordingRegistrar{}, &recordingRegistrar{}
	ctxA := WithRegistrar(context.Background(), a)
	ctxB := WithRegistrar(context.Background(), b)

	tests := []struct {
		name         string
		ctx          context.Context
		wantA, wantB [2]int
	}{
		{"context A", ctxA, [2]int{1, 1}, [2]int{0, 0}},
		{"context B", ctxB, [2]int{1, 1}, [2]int{1, 1}},
		{"no registrar drops the hooks", context.Background(), [2]int{1, 1}, [2]int{1, 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			OnPageHide(tc.ctx, func() {})
			OnBeforeUnload(tc.ctx, func() bool { return false })
			if got := [2]int{a.hides, a.unloads}; got != tc.wantA {
				t.Errorf("registrar A got %v, want %v", got, tc.wantA)
			}
			if got := [2]int{b.hides, b.unloads}; got != tc.wantB {
				t.Errorf("registrar B got %v, want %v", got, tc.wantB)
			}
		})
	}
}
