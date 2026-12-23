//go:build !js || !wasm

package observers

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// captureStderr returns what fn writes to standard error.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	old := os.Stderr
	os.Stderr = w
	func() {
		defer func() { os.Stderr = old; w.Close() }()
		fn()
	}()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

type wrappedRef struct{ *h.ElRef }

type wrappedHandle struct{ view.ElementHandle }

func TestNativeRefusesWhatABrowserCannotObserve(t *testing.T) {
	tests := []struct {
		name string
		el   any
		ok   bool
		warn string // type named on standard error; empty for no line
	}{
		{name: "ElRef", el: new(h.ElRef), ok: true},
		{name: "embedded ElRef", el: wrappedRef{new(h.ElRef)}, ok: true},
		{name: "runtime handle", el: &wrappedHandle{}, ok: true},
		{name: "nil", el: nil},
		{name: "string", el: "row-1", warn: "a string"},
		{name: "pointer to ElRef pointer", el: new(*h.ElRef), warn: "a **h.ElRef"},
		{name: "node", el: h.Div(), warn: "a *view.ElementNode"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, m, _ := testObserverCtx(t)
			var seen, sized, grouped bool
			mutations := 0
			out := captureStderr(t, func() {
				inter := ObserveIntersection(ctx, tc.el, IntersectionOpts{})
				size := ObserveResize(ctx, tc.el)
				stop := ObserveMutation(ctx, tc.el, MutationOpts{ChildList: true}, func() { mutations++ })
				defer stop()
				g := ObserveResizeGroup(ctx, func([]ResizeGroupEntry) { grouped = true })
				if id := g.Observe(tc.el); (id != 0) != tc.ok {
					t.Errorf("ResizeGroup.Observe: got ID %d, want one: %v", id, tc.ok)
				}
				m.TriggerIntersection(tc.el, IntersectionEntry{IsIntersecting: true})
				m.TriggerResize(tc.el, SizeEntry{Width: 1})
				m.TriggerMutation(tc.el)
				seen = inter(rx.Untracked()).IsIntersecting
				sized = size(rx.Untracked()).Width == 1
			})
			if seen != tc.ok || sized != tc.ok || grouped != tc.ok || (mutations == 1) != tc.ok {
				t.Errorf("got intersection %v, resize %v, group %v, %d mutations, want all delivered: %v", seen, sized, grouped, mutations, tc.ok)
			}
			if tc.warn == "" {
				if out != "" {
					t.Errorf("standard error: got %q, want nothing", out)
				}
				return
			}
			for _, name := range []string{"ObserveIntersection", "ObserveResize", "ObserveMutation", "ResizeGroup.Observe", "Mocks.TriggerIntersection", "Mocks.TriggerResize", "Mocks.TriggerMutation"} {
				if n := strings.Count(out, "observers."+name+": the browser cannot observe "+tc.warn+";"); n != 1 {
					t.Errorf("got %d lines for %s, want 1, in:\n%s", n, name, out)
				}
			}
		})
	}
}

func TestNativeWarnsAboutRoot(t *testing.T) {
	ctx, m, _ := testObserverCtx(t)
	el := new(h.ElRef)
	var got bool
	out := captureStderr(t, func() {
		inter := ObserveIntersection(ctx, el, IntersectionOpts{Root: "#list"})
		m.TriggerIntersection(el, IntersectionEntry{IsIntersecting: true})
		got = inter(rx.Untracked()).IsIntersecting
	})
	if !got || strings.Count(out, "\n") != 1 || !strings.Contains(out, "ObserveIntersection Root") {
		t.Errorf("got delivered %v and %q, want true and one line about Root", got, out)
	}
}
