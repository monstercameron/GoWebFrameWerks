//go:build !js || !wasm

package testkit_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// slowAnswer mounts a Save button that an answer on another goroutine draws
// anew. The second drawing says on drawing that it runs, and goes on once
// proceed is closed.
type slowAnswer struct {
	dom              *testkit.TestDOM
	answer           *rx.Signal[int]
	drawing, proceed chan struct{}
	drawn            chan struct{}
	presses          int
}

func newSlowAnswer(t *testing.T) *slowAnswer {
	t.Helper()
	s := &slowAnswer{answer: rx.New(0), drawing: make(chan struct{}), proceed: make(chan struct{}), drawn: make(chan struct{})}
	s.dom = testkit.Mount(t, func(context.Context) h.Node {
		return h.Main(h.Key(s.answer.Get, func(_ context.Context, n int) h.Node {
			if n == 1 {
				close(s.drawing)
				<-s.proceed
			}
			return h.Button(h.OnClick(func(h.Event) { s.presses++ }), h.T("Save"))
		}))
	})
	return s
}

// deliver sends the answer and returns while it is being drawn. The drawing
// ends a moment later.
func (s *slowAnswer) deliver() {
	go func() { s.answer.Set(1); close(s.drawn) }()
	<-s.drawing
	time.AfterFunc(30*time.Millisecond, func() { close(s.proceed) })
}

func (s *slowAnswer) checkDrawn(t *testing.T, what string) {
	t.Helper()
	select {
	case <-s.drawn:
	case <-time.After(5 * time.Second):
		t.Errorf("%s returned while the page was still being drawn", what)
	}
}

// Issue #236: a browser has one thread, so a drawing is over before a test can
// look at the page or press something on it.
func TestIssue236TestWaitsForDrawings(t *testing.T) {
	t.Run("Flush", func(t *testing.T) {
		s := newSlowAnswer(t)
		s.deliver()
		s.dom.Flush()
		select {
		case <-s.proceed:
		default:
			t.Error("Flush returned while the page was still being drawn")
		}
		s.dom.QueryAll("button")[0].Click()
		if s.presses != 1 {
			t.Errorf("presses got %d, want 1", s.presses)
		}
		s.checkDrawn(t, "Flush")
	})
	t.Run("a query", func(t *testing.T) {
		s := newSlowAnswer(t)
		s.deliver()
		s.dom.ByRole("button", "Save").Click()
		if s.presses != 1 {
			t.Errorf("presses got %d, want 1", s.presses)
		}
		s.checkDrawn(t, "ByRole")
	})
	t.Run("a press on an element found before the drawing", func(t *testing.T) {
		s := newSlowAnswer(t)
		button := s.dom.ByText("Save")
		s.deliver()
		button.Click()
		if s.presses != 1 {
			t.Errorf("presses got %d, want 1", s.presses)
		}
		s.checkDrawn(t, "Click")
	})
}

// An element that the test itself had replaced stays the old one: it is a
// mistake in the test to press it, in a browser too.
func TestIssue236OwnDrawingLeavesElementStale(t *testing.T) {
	s := newSlowAnswer(t)
	old := s.dom.ByText("Save")
	s.answer.Set(2)
	s.dom.Flush()
	old.Click()
	if s.presses != 0 {
		t.Errorf("presses on a replaced element got %d, want 0", s.presses)
	}
}

// A drawing may look at the page itself, and a handler may wait for an answer
// that draws. Neither may stop for good.
func TestIssue236NoDeadlock(t *testing.T) {
	t.Run("a drawing queries the page", func(t *testing.T) {
		n := rx.New(0)
		var dom *testkit.TestDOM
		seen := 0
		dom = testkit.Mount(t, func(ctx context.Context) h.Node {
			rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
				if n.Get(tr) == 1 {
					dom.Flush()
					seen = len(dom.QueryAll("button"))
				}
			})
			return h.Main(h.Button(h.T("Save")))
		})
		done := make(chan struct{})
		go func() { n.Set(1); close(done) }()
		<-done
		dom.Flush()
		if seen != 1 {
			t.Errorf("buttons seen from the drawing got %d, want 1", seen)
		}
	})
	t.Run("a handler waits for an answer that draws", func(t *testing.T) {
		n := rx.New(0)
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Main(
				h.Button(h.T("Load"), h.OnClick(func(h.Event) {
					var wg sync.WaitGroup
					wg.Go(func() { n.Set(1) })
					wg.Wait()
				})),
				h.P(h.TextInt(n.Get)),
			)
		})
		dom.ByText("Load").Click()
		dom.Flush()
		if got := dom.QueryAll("p")[0].Text(); got != "1" {
			t.Errorf("text got %q, want %q", got, "1")
		}
	})
}
