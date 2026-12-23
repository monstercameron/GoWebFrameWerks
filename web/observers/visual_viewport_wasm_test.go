//go:build js && wasm

package observers

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// fakeViewportJS is a page of 400x800 with real event targets. tick runs the
// callbacks of one frame.
const fakeViewportJS = `
const s = { frames: new Map(), next: 0, asked: 0, listeners: 0 };
const target = (props) => { const t = new EventTarget(); const add = t.addEventListener, remove = t.removeEventListener;
  t.addEventListener = function (...a) { s.listeners++; return add.apply(t, a); };
  t.removeEventListener = function (...a) { s.listeners--; return remove.apply(t, a); };
  return Object.assign(t, props); };
s.win = target({});
s.vv = target({ width: 400, height: 800, offsetTop: 0, offsetLeft: 0, scale: 1 });
s.document = { compatMode: "CSS1Compat", documentElement: { clientWidth: 400, clientHeight: 800 } };
s.raf = (cb) => { s.asked++; s.frames.set(++s.next, cb); return s.next; };
s.caf = (id) => { s.frames.delete(id); };
s.tick = () => { const due = [...s.frames.values()]; s.frames.clear(); for (const cb of due) cb(0); };
s.change = (props, type) => { Object.assign(s.vv, props); s.vv.dispatchEvent(new Event(type)); };
return s;`

func fakeViewport(t *testing.T) js.Value {
	t.Helper()
	s := js.Global().Get("Function").New(fakeViewportJS).Invoke()
	for name, val := range map[string]any{
		"innerWidth": 400, "innerHeight": 800, "document": s.Get("document"), "visualViewport": s.Get("vv"),
		"addEventListener": s.Get("win").Get("addEventListener"), "removeEventListener": s.Get("win").Get("removeEventListener"),
		"requestAnimationFrame": s.Get("raf"), "cancelAnimationFrame": s.Get("caf"),
	} {
		setGlobal(t, name, val)
	}
	return s
}

func TestVisualViewportFollowsTheBrowser(t *testing.T) {
	s := fakeViewport(t)
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	view := VisualViewport(ctx)
	var got VisualViewportEntry
	runs := 0
	rx.WatchSync(ctx, func(tr *rx.Track) { got = view(tr); runs++ })
	if want := (VisualViewportEntry{Width: 400, Height: 800, Scale: 1}); got != want {
		t.Fatalf("initial: got %+v, want %+v", got, want)
	}

	// The keyboard opens and the page moves, in many events within one frame.
	for _, h := range []int{700, 600, 500} {
		s.Call("change", map[string]any{"height": h}, "resize")
	}
	s.Call("change", map[string]any{"offsetTop": 100, "offsetLeft": 5}, "scroll")
	if runs != 1 {
		t.Errorf("got %d runs before the frame, want 1", runs)
	}
	s.Call("tick")
	want := VisualViewportEntry{Width: 400, Height: 500, OffsetTop: 100, OffsetLeft: 5, Scale: 1, Covered: 200}
	if got != want || runs != 2 {
		t.Errorf("keyboard: got %+v in %d runs, want %+v in 2", got, runs, want)
	}
	if n := s.Get("asked").Int(); n != 1 {
		t.Errorf("got %d frames asked for, want 1", n)
	}

	s.Call("change", map[string]any{"offsetTop": 0}, "scroll") // scroll alone counts too
	s.Call("tick")
	if got.Covered != 300 {
		t.Errorf("after a scroll: got Covered %v, want 300", got.Covered)
	}

	// The page itself becomes smaller, so nothing is covered any more.
	s.Get("document").Get("documentElement").Set("clientHeight", 500)
	js.Global().Set("innerHeight", 500)
	s.Get("win").Call("dispatchEvent", js.Global().Get("Event").New("resize"))
	s.Call("tick")
	if got.Covered != 0 {
		t.Errorf("after the page got smaller: got Covered %v, want 0", got.Covered)
	}

	before := runs
	s.Call("change", map[string]any{"height": 300}, "resize")
	owner.Dispose()
	s.Call("tick")
	s.Call("change", map[string]any{"height": 200}, "resize")
	s.Call("tick")
	if view(rx.Untracked()).Height != 500 || runs != before {
		t.Errorf("after disposal: got height %v and %d new runs, want 500 and 0", view(rx.Untracked()).Height, runs-before)
	}
	if n := s.Get("listeners").Int(); n != 0 {
		t.Errorf("got %d listeners after disposal, want 0", n)
	}
}

func TestVisualViewportFallsBack(t *testing.T) {
	s := fakeViewport(t)
	setGlobal(t, "visualViewport", js.Undefined())
	setGlobal(t, "requestAnimationFrame", js.Undefined())
	ctx, owner := rx.NewRootContext(context.Background())
	view := VisualViewport(ctx)
	if got, want := view(rx.Untracked()), (VisualViewportEntry{Width: 400, Height: 800, Scale: 1}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	root := s.Get("document").Get("documentElement")
	root.Set("clientHeight", 380)
	root.Set("clientWidth", 800)
	js.Global().Set("innerWidth", 800)
	js.Global().Set("innerHeight", 380)
	s.Get("win").Call("dispatchEvent", js.Global().Get("Event").New("resize"))
	if got, want := view(rx.Untracked()), (VisualViewportEntry{Width: 800, Height: 380, Scale: 1}); got != want {
		t.Errorf("after a rotation: got %+v, want %+v", got, want)
	}
	owner.Dispose()
	if n := s.Get("listeners").Int(); n != 0 {
		t.Errorf("got %d listeners after disposal, want 0", n)
	}
}

func TestVisualViewportQuirksMode(t *testing.T) {
	s := fakeViewport(t)
	s.Get("document").Set("compatMode", "BackCompat")
	s.Get("document").Get("documentElement").Set("clientHeight", 5000)
	s.Get("document").Get("documentElement").Set("clientWidth", 402)
	s.Get("vv").Set("height", 500)
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	if got := VisualViewport(ctx)(rx.Untracked()).Covered; got != 300 {
		t.Errorf("got Covered %v, want 300", got)
	}
}
