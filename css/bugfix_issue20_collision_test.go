//go:build !production

package css

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// bugfixIssue20CollisionCode is the coded error a dev build must report for a
// hash hit whose CSS text differs from the stored rule.
const bugfixIssue20CollisionCode errcode.Code = "FW-CSS-CLASS-COLLISION"

// bugfixIssue20Recover runs fn and returns what it panicked with, or nil.
func bugfixIssue20Recover(fn func()) (recovered any) {
	defer func() { recovered = recover() }()
	fn()
	return nil
}

func TestBugfixIssue20CollisionDevPanicsWithCode(t *testing.T) {
	const hash = "fw-0123456789abcdef"
	first := view.StyleRuleEntry{Hash: hash, Layer: "fw-base", CSS: ".fw-0123456789abcdef{color:red}"}
	second := view.StyleRuleEntry{Hash: hash, Layer: "fw-base", CSS: ".fw-0123456789abcdef{color:blue}"}

	tests := []struct {
		name    string
		batches [][]view.StyleRuleEntry
	}{
		{
			name:    "same call",
			batches: [][]view.StyleRuleEntry{{first, second}},
		},
		{
			name:    "separate calls",
			batches: [][]view.StyleRuleEntry{{first}, {second}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSink()
			got := bugfixIssue20Recover(func() {
				for _, b := range tc.batches {
					s.AddEntries(b)
				}
			})
			err, ok := got.(error)
			if !ok {
				t.Fatalf("panic value = %v (%T), want an error carrying %s", got, got, bugfixIssue20CollisionCode)
			}
			code, ok := errcode.CodeOf(err)
			if !ok || code != bugfixIssue20CollisionCode {
				t.Fatalf("errcode.CodeOf() = %q, %v, want %q", code, ok, bugfixIssue20CollisionCode)
			}
			msg := err.Error()
			for _, want := range []string{hash, first.CSS, second.CSS} {
				if !strings.Contains(msg, want) {
					t.Errorf("error message %q does not contain %q", msg, want)
				}
			}
		})
	}
}

func TestBugfixIssue20CollisionDevMessageIsBounded(t *testing.T) {
	const hash = "fw-fedcba9876543210"
	long := ".fw-fedcba9876543210{content:\"" + strings.Repeat("x", 10000) + "\"}"
	other := ".fw-fedcba9876543210{content:\"y\"}"
	s := NewSink()
	got := bugfixIssue20Recover(func() {
		s.AddEntries([]view.StyleRuleEntry{{Hash: hash, Layer: "fw-base", CSS: long}})
		s.AddEntries([]view.StyleRuleEntry{{Hash: hash, Layer: "fw-base", CSS: other}})
	})
	err, ok := got.(error)
	if !ok {
		t.Fatalf("panic value = %v (%T), want a collision error", got, got)
	}
	if n := len(err.Error()); n > 1024 {
		t.Errorf("len(error) = %d, want <= 1024 so a huge rule cannot flood the log", n)
	}
	if !strings.Contains(err.Error(), hash) {
		t.Errorf("error message %q does not name the class %q", err.Error(), hash)
	}
}

func TestBugfixIssue20CollisionDevIdenticalIsSilentAndAllocFree(t *testing.T) {
	rule := view.StyleRuleEntry{Hash: "fw-00000000000000aa", Layer: "fw-base", CSS: ".fw-00000000000000aa{color:red}"}
	entries := []view.StyleRuleEntry{rule}
	s := NewSink()
	if got := bugfixIssue20Recover(func() { s.AddEntries(entries) }); got != nil {
		t.Fatalf("first AddEntries panicked: %v", got)
	}
	if got := bugfixIssue20Recover(func() { s.AddEntries(entries) }); got != nil {
		t.Fatalf("identical duplicate panicked: %v", got)
	}
	if got := s.Hashes(); len(got) != 1 {
		t.Fatalf("Hashes() = %v, want one deduplicated hash", got)
	}
	if n := testing.AllocsPerRun(100, func() { s.AddEntries(entries) }); n != 0 {
		t.Errorf("AllocsPerRun(identical dedupe hit) = %v, want 0", n)
	}
}
