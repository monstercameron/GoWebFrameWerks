//go:build !js || !wasm

package main

import (
	"strings"
	"testing"
)

func TestDiffAPISnapshotsStructFields(t *testing.T) {
	tests := []struct {
		name         string
		oldSig       string
		newSig       string
		oldExtra     map[string]string
		newExtra     map[string]string
		wantBreaking string // substring; empty means none
		wantAdded    string // substring; empty means none
	}{
		{name: "identical", oldSig: "type T struct { A int }", newSig: "type T struct { A int }"},
		{name: "added exported field", oldSig: "type T struct { A int }", newSig: "type T struct { A int; B string }", wantAdded: "ADDED T.B"},
		{name: "added exported func field to func-bearing struct", oldSig: "type T struct { F func() }", newSig: "type T struct { F func(); G func() }", wantAdded: "ADDED T.G"},
		{name: "unexported fields never reach the snapshot, so adding one is ignored", oldSig: "type T struct { A int }", newSig: "type T struct { A int }"},
		{name: "field order change is ignored", oldSig: "type T struct { A int; B string }", newSig: "type T struct { B string; A int }"},
		{name: "removed field", oldSig: "type T struct { A int; B string }", newSig: "type T struct { A int }", wantBreaking: "field B removed"},
		{name: "retyped field", oldSig: "type T struct { A int }", newSig: "type T struct { A int64 }", wantBreaking: "field A changed"},
		{name: "retagged field", oldSig: "type T struct { A int `json:\"a\"` }", newSig: "type T struct { A int `json:\"b\"` }", wantBreaking: "field A changed"},
		{name: "embedded field removed", oldSig: "type T struct { Base; A int }", newSig: "type T struct { A int }", wantBreaking: "embedded field Base"},
		{name: "embedded field changed", oldSig: "type T struct { Base; A int }", newSig: "type T struct { *Base; A int }", wantBreaking: "embedded field"},
		{name: "embedded field added", oldSig: "type T struct { A int }", newSig: "type T struct { Base; A int }", wantBreaking: "embedded field Base added"},
		{name: "comparable becomes incomparable with slice", oldSig: "type T struct { A int }", newSig: "type T struct { A int; S []string }", wantBreaking: "incomparable", wantAdded: "ADDED T.S"},
		{name: "comparable becomes incomparable with map", oldSig: "type T struct { A int }", newSig: "type T struct { A int; M map[string]int }", wantBreaking: "incomparable", wantAdded: "ADDED T.M"},
		{name: "comparable becomes incomparable with func", oldSig: "type T struct { A int }", newSig: "type T struct { A int; F func() }", wantBreaking: "incomparable", wantAdded: "ADDED T.F"},
		{name: "comparable becomes incomparable through named type", oldSig: "type T struct { A int }", newSig: "type T struct { A int; I Inner }",
			oldExtra: map[string]string{"type Inner": "type Inner struct { N int }"}, newExtra: map[string]string{"type Inner": "type Inner struct { N int; L []int }"},
			wantBreaking: "incomparable", wantAdded: "ADDED T.I"},
		{name: "array of comparable stays comparable", oldSig: "type T struct { A int }", newSig: "type T struct { A int; B [4]int }", wantAdded: "ADDED T.B"},
		{name: "already incomparable stays additive", oldSig: "type T struct { S []int }", newSig: "type T struct { S []int; M map[string]int }", wantAdded: "ADDED T.M"},
		{name: "type parameters changed", oldSig: "type T[K comparable] struct { A K }", newSig: "type T[K any] struct { A K }", wantBreaking: "type parameters"},
		{name: "interface method added stays breaking", oldSig: "type I interface { A() }", newSig: "type I interface { A(); B() }", wantBreaking: "CHANGED type I"},
		{name: "struct to other type is breaking", oldSig: "type T struct { A int }", newSig: "type T int", wantBreaking: "CHANGED type T"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mk := func(sig string, extra map[string]string) apiSnapshot {
				syms := map[string]string{"type " + sigName(sig): sig}
				for k, v := range extra {
					syms[k] = v
				}
				return apiSnapshot{Packages: map[string]map[string]string{"./p": syms}}
			}
			breaking, added := diffAPISnapshots(mk(tc.oldSig, tc.oldExtra), mk(tc.newSig, tc.newExtra))
			checkContains(t, "breaking", breaking, tc.wantBreaking)
			checkContains(t, "added", added, tc.wantAdded)
		})
	}
}

func sigName(sig string) string {
	rest := strings.TrimPrefix(sig, "type ")
	end := strings.IndexAny(rest, " [")
	return rest[:end]
}

func checkContains(t *testing.T, label string, got []string, want string) {
	t.Helper()
	joined := strings.Join(got, "\n")
	if want == "" {
		if len(got) != 0 {
			t.Errorf("%s = %q, want none", label, got)
		}
		return
	}
	if !strings.Contains(joined, want) {
		t.Errorf("%s = %q, want substring %q", label, got, want)
	}
}
