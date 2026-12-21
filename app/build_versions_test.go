//go:build !js || !wasm

package app

import (
	"slices"
	"testing"
)

func TestAppBuildVersions(t *testing.T) {
	a := New(nil)
	if cur, tol := a.BuildVersions(); cur != "" || len(tol) != 0 {
		t.Fatalf("got (%q, %v) before Handler, want empty", cur, tol)
	}
	_ = a.Handler(WithBuildVersion(" b2 "), WithToleratedBuildVersions("b1", " ", "b0"))
	cur, tol := a.BuildVersions()
	if cur != "b2" || !slices.Equal(tol, []string{"b1", "b0"}) {
		t.Fatalf("got (%q, %v), want (b2, [b1 b0])", cur, tol)
	}
	tol[0] = "mutated"
	if _, again := a.BuildVersions(); again[0] != "b1" {
		t.Fatalf("BuildVersions returned shared storage: %v", again)
	}
	_ = a.Handler()
	if cur, tol := a.BuildVersions(); cur != "" || len(tol) != 0 {
		t.Fatalf("got (%q, %v) after a Handler without a build, want empty", cur, tol)
	}
}
