package router

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// diffQueryKeys reports which keys changed between two raw queries. Equal
// queries short-circuit to nil; added, removed and changed keys are reported.
func TestDiffQueryKeys(t *testing.T) {
	tests := []struct {
		name    string
		oldRaw  string
		newRaw  string
		want    []string
		wantNil bool
	}{
		{name: "identical queries", oldRaw: "a=1", newRaw: "a=1", wantNil: true},
		{name: "changed value", oldRaw: "a=1&b=2", newRaw: "a=9&b=2", want: []string{"a"}},
		{name: "added key", oldRaw: "a=1", newRaw: "a=1&c=3", want: []string{"c"}},
		{name: "removed key", oldRaw: "a=1&b=2", newRaw: "a=1", want: []string{"b"}},
		{name: "empty to populated", oldRaw: "", newRaw: "q=go", want: []string{"q"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := diffQueryKeys(tc.oldRaw, tc.newRaw)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("diffQueryKeys(%q, %q) = %v, want nil", tc.oldRaw, tc.newRaw, got)
				}
				return
			}
			keys := make([]string, 0, len(got))
			for k := range got {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if !slices.Equal(keys, tc.want) {
				t.Fatalf("diffQueryKeys(%q, %q) = %v, want %v", tc.oldRaw, tc.newRaw, keys, tc.want)
			}
		})
	}
}

// hasAnyKey and shouldRevalidateQuery decide whether a loader that watches
// specific query keys must run again. Empty inputs never trigger a reload.
func TestShouldRevalidateQuery(t *testing.T) {
	tests := []struct {
		name  string
		old   string
		new   string
		watch []string
		want  bool
	}{
		{"watched key changed", "page=1", "page=2", []string{"page"}, true},
		{"unwatched key changed", "page=1&debug=0", "page=1&debug=1", []string{"page"}, false},
		{"no watch list", "page=1", "page=2", nil, false},
		{"no change at all", "page=1", "page=1", []string{"page"}, false},
		{"watched key added", "", "sort=asc", []string{"sort"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldRevalidateQuery(tc.old, tc.new, tc.watch); got != tc.want {
				t.Fatalf("shouldRevalidateQuery(%q, %q, %v) = %v, want %v", tc.old, tc.new, tc.watch, got, tc.want)
			}
		})
	}
	if hasAnyKey(map[string]struct{}{"a": {}}, nil) {
		t.Fatal("hasAnyKey with empty watch = true, want false")
	}
}

// defaultNotFoundNode must render for an empty path (it substitutes "/").
func TestDefaultNotFoundNodeHandlesEmptyPath(t *testing.T) {
	if defaultNotFoundNode("") == nil {
		t.Fatal("defaultNotFoundNode(\"\") = nil, want a 404 node")
	}
	if defaultNotFoundNode("/missing") == nil {
		t.Fatal("defaultNotFoundNode(\"/missing\") = nil, want a 404 node")
	}
}

// Bind with a nil context falls back to context.Background, which has no Owner.
// Bind attaches listeners to the owner, so the fallback fails with the coded
// rx owner panic. The test pins that coded failure; it does not assume success.
func TestMuxBindNilContextFailsWithCodedOwnerPanic(t *testing.T) {
	m := New()
	r := panicked(func() {
		//nolint:staticcheck // nil context is the case under test
		m.Bind(nil, "/a?x=1#top", func(*MatchResult, h.Node) {})
	})
	if r == nil {
		t.Fatal("Bind(nil, ...) did not panic, want the coded owner panic")
	}
	if got := fmt.Sprint(r); !strings.Contains(got, "FW-RX-NO-OWNER") {
		t.Fatalf("Bind(nil, ...) panic = %q, want FW-RX-NO-OWNER", got)
	}
}
