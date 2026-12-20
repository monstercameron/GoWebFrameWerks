package anim

import (
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestFLIPDisableMove(t *testing.T) {
	enter := &Transition{Enter: []Keyframe{{"opacity": "0"}, {"opacity": "1"}}, Duration: 50 * time.Millisecond}
	exit := &Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}, Duration: 50 * time.Millisecond}

	tests := []struct {
		name        string
		opts        FLIPOpts
		reduced     bool
		wantMoves   bool
		wantReads   bool
		wantEnter   bool
		wantExitAsy bool
	}{
		{name: "default moves", opts: FLIPOpts{Enter: enter, Exit: exit}, wantMoves: true, wantReads: true, wantEnter: true, wantExitAsy: true},
		{name: "zero duration still moves", opts: FLIPOpts{Duration: 0}, wantMoves: true, wantReads: true},
		{name: "moves off keeps enter and exit", opts: FLIPOpts{DisableMove: true, Enter: enter, Exit: exit}, wantEnter: true, wantExitAsy: true},
		{name: "all off", opts: FLIPOpts{DisableMove: true}},
		{name: "reduced motion wins", opts: FLIPOpts{Enter: enter, Exit: exit}, reduced: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := newFLIPState(tc.opts)
			st.reduced = tc.reduced
			a := newMockElHandle(view.Rect{Top: 0, Left: 0, Width: 100, Height: 40})
			b := newMockElHandle(view.Rect{Top: 40, Left: 0, Width: 100, Height: 40})
			st.onRowMount("a", a)
			st.onRowMount("b", b)
			st.mu.Lock()
			gotEnter := len(st.activeAnims) > 0
			st.mu.Unlock()
			if gotEnter != tc.wantEnter {
				t.Fatalf("enter animations: got %v, want %v", gotEnter, tc.wantEnter)
			}
			for _, k := range []string{"a", "b"} {
				st.cancelActive(k)
			}

			st.beforeReorder()
			if got := a.rectReads > 0; got != tc.wantReads {
				t.Fatalf("rect reads: got %v, want %v", got, tc.wantReads)
			}
			a.SetRect(view.Rect{Top: 40, Left: 0, Width: 100, Height: 40})
			b.SetRect(view.Rect{Top: 0, Left: 0, Width: 100, Height: 40})
			st.afterReorder()
			st.mu.Lock()
			gotMoves := len(st.activeAnims) > 0
			st.mu.Unlock()
			if gotMoves != tc.wantMoves {
				t.Fatalf("move animations: got %v, want %v", gotMoves, tc.wantMoves)
			}

			async := st.onRowExit("a", a, func() {})
			if async != tc.wantExitAsy {
				t.Fatalf("async exit: got %v, want %v", async, tc.wantExitAsy)
			}
		})
	}
}
