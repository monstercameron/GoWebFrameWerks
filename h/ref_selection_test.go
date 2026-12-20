package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// selectionHandle is a fake element handle with a text selection. It records the
// last range written so tests can see what reached the platform.
type selectionHandle struct {
	view.ElementHandle
	start, end int
	ok         bool
	setCalls   int
	replaced   string
}

func (s *selectionHandle) TextSelection() (int, int, bool) { return s.start, s.end, s.ok }

func (s *selectionHandle) SetTextSelection(start, end int) bool {
	s.setCalls++
	if !s.ok {
		return false
	}
	s.start, s.end = start, end
	return true
}

func (s *selectionHandle) ReplaceTextSelection(text string) bool {
	if !s.ok {
		return false
	}
	s.replaced = text
	return true
}

// plainHandle implements only ElementHandle, not the text selection extension.
type plainHandle struct{ view.ElementHandle }

func TestRefSelectionReadWrite(t *testing.T) {
	tests := []struct {
		name    string
		handle  view.ElementHandle
		wantSel TextSelection
		wantOK  bool
	}{
		{name: "selectable control reads range", handle: &selectionHandle{start: 1, end: 3, ok: true}, wantSel: TextSelection{Start: 1, End: 3}, wantOK: true},
		{name: "collapsed caret reads as equal offsets", handle: &selectionHandle{start: 2, end: 2, ok: true}, wantSel: TextSelection{Start: 2, End: 2}, wantOK: true},
		{name: "control without selection reads not ok", handle: &selectionHandle{ok: false}},
		{name: "handle without extension reads not ok", handle: plainHandle{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref := newElRef(tc.handle)
			got, ok := ref.Selection()
			if ok != tc.wantOK || got != tc.wantSel {
				t.Errorf("Selection() = %+v, %v; got %+v, %v, want %+v, %v", got, ok, got, ok, tc.wantSel, tc.wantOK)
			}
		})
	}
}

func TestRefSetSelectionRejectsInvalidRangeBeforePlatform(t *testing.T) {
	tests := []struct {
		name string
		sel  TextSelection
	}{
		{name: "negative start", sel: TextSelection{Start: -1, End: 0}},
		{name: "reversed range", sel: TextSelection{Start: 3, End: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &selectionHandle{ok: true}
			ref := newElRef(fake)
			if ref.SetSelection(tc.sel) {
				t.Errorf("SetSelection(%+v) = true, want false", tc.sel)
			}
			if fake.setCalls != 0 {
				t.Errorf("platform SetTextSelection calls = %d, want 0", fake.setCalls)
			}
		})
	}
}

func TestRefSelectionUnsupportedAndNilAreSafe(t *testing.T) {
	var nilRef *ElRef
	unmounted := &ElRef{}
	unsupported := newElRef(&selectionHandle{ok: false})
	plain := newElRef(plainHandle{})

	tests := []struct {
		name string
		ref  *ElRef
	}{
		{name: "nil ref", ref: nilRef},
		{name: "unmounted ref", ref: unmounted},
		{name: "unsupported control", ref: unsupported},
		{name: "handle without extension", ref: plain},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := tc.ref.Selection(); ok {
				t.Errorf("Selection() ok = true, want false")
			}
			if tc.ref.SetSelection(TextSelection{Start: 0, End: 0}) {
				t.Errorf("SetSelection() = true, want false")
			}
			if tc.ref.ReplaceSelection("x") {
				t.Errorf("ReplaceSelection() = true, want false")
			}
		})
	}
}

func TestRefReplaceSelectionForwardsText(t *testing.T) {
	fake := &selectionHandle{ok: true}
	ref := newElRef(fake)
	if !ref.ReplaceSelection("[v]") {
		t.Fatalf("ReplaceSelection() = false, want true")
	}
	if fake.replaced != "[v]" {
		t.Errorf("replaced text = %q, want %q", fake.replaced, "[v]")
	}
}
