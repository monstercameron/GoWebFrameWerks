//go:build js && wasm

package app

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue25InvalidUTF8KeepsLaterOps checks that an invalid UTF-8
// string in one bound text does not shift the text written by a later op in
// the same bridge flush.
func TestBugfixIssue25InvalidUTF8KeepsLaterOps(t *testing.T) {
	tests := []struct {
		name   string
		first  string
		second string
		want   []string
	}{
		{
			name:   "truncated multi-byte sequence",
			first:  "x\xe2\x82",
			second: "second",
			want:   []string{"x�", "second"},
		},
		{
			name:   "lone continuation byte",
			first:  "a\x80b",
			second: "second",
			want:   []string{"a�b", "second"},
		},
		{
			name:   "valid non-BMP and BMP text is unchanged",
			first:  "hé \U0001F600",
			second: "second",
			want:   []string{"hé \U0001F600", "second"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newFakeDOM(t)
			d.installDOMBridge()
			ctx, _, rt := newTestWasmRuntime(t, nil)
			s1 := rx.New("start")
			s2 := rx.New("start")
			node := h.Div(
				h.Span(h.BindText(func(t *rx.Track) string { return s1.Get(t) })),
				h.Span(h.BindText(func(t *rx.Track) string { return s2.Get(t) })),
			)
			root := d.makeDiv("root")
			if _, err := mountRootNode(ctx, rt, root, node); err != nil {
				t.Fatal(err)
			}
			rt.flushDOMOps()
			rx.Batch(ctx, func() {
				s1.Set(tc.first)
				s2.Set(tc.second)
			})
			rt.flushDOMOps()
			got := childTexts(root.Get("firstChild"))
			if len(got) != len(tc.want) {
				t.Fatalf("child count: got %d, want %d (%q)", len(got), len(tc.want), got)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("text %d: got %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestBugfixIssue25UTF16UnitsValidity covers the helper that decides whether a
// bridge string needs replacement and how many UTF-16 units it occupies.
func TestBugfixIssue25UTF16UnitsValidity(t *testing.T) {
	tests := []struct {
		name      string
		s         string
		wantN     int
		wantValid bool
	}{
		{name: "ascii", s: "hello", wantN: 5, wantValid: true},
		{name: "bmp", s: "café", wantN: 4, wantValid: true},
		{name: "non-bmp", s: "\U0001F600", wantN: 2, wantValid: true},
		{name: "truncated sequence", s: "x\xe2\x82", wantN: 3, wantValid: false},
		{name: "surrogate encoding", s: "\xed\xa0\x80", wantN: 3, wantValid: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotN, gotValid := utf16Units(tc.s)
			if gotN != tc.wantN || gotValid != tc.wantValid {
				t.Fatalf("utf16Units(%q): got (%d, %v), want (%d, %v)", tc.s, gotN, gotValid, tc.wantN, tc.wantValid)
			}
			out, n := bridgeText(tc.s)
			if tc.wantValid && out != tc.s {
				t.Fatalf("bridgeText(%q) changed a valid string to %q", tc.s, out)
			}
			if n != utf16Len(out) {
				t.Fatalf("bridgeText(%q) length: got %d, want utf16Len(%q) = %d", tc.s, n, out, utf16Len(out))
			}
		})
	}
}
