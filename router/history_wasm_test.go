//go:build js && wasm

package router

import (
	"context"
	"sync"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// pollUntil reports whether cond became true within d, checking every tick. The
// mock browser reports events through goroutines on the real js/wasm scheduler,
// so the tests poll under a deadline instead of sleeping.
func pollUntil(d, every time.Duration, cond func() bool) bool {
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if cond() {
			return true
		}
		select {
		case <-deadline.C:
			return cond()
		case <-tick.C:
		}
	}
}

// holdsFor reports whether cond stays true for the whole window d, returning
// false at the first violation.
func holdsFor(d, every time.Duration, cond func() bool) bool {
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if !cond() {
			return false
		}
		select {
		case <-deadline.C:
			return cond()
		case <-tick.C:
		}
	}
}

type mockBrowserEnv struct {
	mu           sync.Mutex
	listeners    map[string]js.Value
	hash         string
	pathname     string
	search       string
	scrollX      float64
	scrollY      float64
	scrollCalls  []scrollPos
	replaceCalls []struct {
		idx int
		url string
	}
	pushCalls []struct {
		idx int
		url string
	}
	funcs []js.Func
	prev  js.Value
}

func installMockWindow(t *testing.T, initialHash string) *mockBrowserEnv {
	t.Helper()
	env := &mockBrowserEnv{
		listeners: make(map[string]js.Value),
		hash:      initialHash,
		pathname:  "/",
		prev:      js.Global().Get("window"),
	}

	objCtor := js.Global().Get("Object")
	win := objCtor.New()
	loc := objCtor.New()
	hist := objCtor.New()

	loc.Set("pathname", env.pathname)
	loc.Set("search", env.search)
	loc.Set("hash", env.hash)

	addFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		env.mu.Lock()
		env.listeners[args[0].String()] = args[1]
		env.mu.Unlock()
		return nil
	})
	remFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		env.mu.Lock()
		delete(env.listeners, args[0].String())
		env.mu.Unlock()
		return nil
	})
	scrollFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		x, y := args[0].Float(), args[1].Float()
		env.mu.Lock()
		env.scrollX, env.scrollY = x, y
		env.scrollCalls = append(env.scrollCalls, scrollPos{x: x, y: y})
		env.mu.Unlock()
		win.Set("scrollX", x)
		win.Set("scrollY", y)
		return nil
	})
	pushFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		idx := args[0].Get("__fw_idx").Int()
		u := args[2].String()
		env.mu.Lock()
		env.pushCalls = append(env.pushCalls, struct {
			idx int
			url string
		}{idx: idx, url: u})
		if len(u) > 0 && u[0] == '#' {
			env.hash = u
			loc.Set("hash", u)
		} else {
			env.pathname = u
			loc.Set("pathname", u)
		}
		env.mu.Unlock()
		hist.Set("state", args[0])
		return nil
	})
	replaceFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		idx := args[0].Get("__fw_idx").Int()
		u := args[2].String()
		env.mu.Lock()
		env.replaceCalls = append(env.replaceCalls, struct {
			idx int
			url string
		}{idx: idx, url: u})
		if len(u) > 0 && u[0] == '#' {
			env.hash = u
			loc.Set("hash", u)
		} else {
			env.pathname = u
			loc.Set("pathname", u)
		}
		env.mu.Unlock()
		hist.Set("state", args[0])
		return nil
	})
	env.funcs = append(env.funcs, addFn, remFn, scrollFn, pushFn, replaceFn)

	win.Set("addEventListener", addFn)
	win.Set("removeEventListener", remFn)
	win.Set("scrollTo", scrollFn)
	win.Set("scrollX", 0.0)
	win.Set("scrollY", 0.0)
	win.Set("location", loc)
	hist.Set("pushState", pushFn)
	hist.Set("replaceState", replaceFn)
	hist.Set("state", js.Null())
	win.Set("history", hist)

	js.Global().Set("window", win)
	t.Cleanup(func() {
		js.Global().Set("window", env.prev)
		for _, fn := range env.funcs {
			fn.Release()
		}
	})
	return env
}

func (e *mockBrowserEnv) setScroll(x, y float64) {
	e.mu.Lock()
	e.scrollX, e.scrollY = x, y
	e.mu.Unlock()
	win := js.Global().Get("window")
	win.Set("scrollX", x)
	win.Set("scrollY", y)
}

func (e *mockBrowserEnv) setHash(h string) {
	e.mu.Lock()
	e.hash = h
	e.mu.Unlock()
	js.Global().Get("window").Get("location").Set("hash", h)
}

func (e *mockBrowserEnv) firePopState(idx int) {
	ev := js.Global().Get("Object").New()
	st := js.Global().Get("Object").New()
	st.Set("__fw_idx", idx)
	ev.Set("state", st)
	e.mu.Lock()
	fn := e.listeners["popstate"]
	e.mu.Unlock()
	if !fn.IsUndefined() && !fn.IsNull() {
		fn.Invoke(ev)
	}
}

func (e *mockBrowserEnv) fireHashChange() {
	e.mu.Lock()
	fn := e.listeners["hashchange"]
	e.mu.Unlock()
	if !fn.IsUndefined() && !fn.IsNull() {
		fn.Invoke()
	}
}

func TestWasmHashModePopStateDedupsHashChangeAndRestoresScroll(t *testing.T) {
	env := installMockWindow(t, "#/a")

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New(WithHashMode())
	var aCommits, bCommits int
	var mu sync.Mutex
	m.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
	m.Handle("/b", func(context.Context, *Context) h.Node { return h.T("b") })

	rc := m.Bind(ctx, "/a", func(res *MatchResult, _ h.Node) {
		mu.Lock()
		if res.Location.Path == "/a" {
			aCommits++
		} else if res.Location.Path == "/b" {
			bCommits++
		}
		mu.Unlock()
	})

	// Navigate from /a (idx=0) at scrollY=320 to /b (idx=1).
	env.setScroll(0, 320)
	rc.Navigate("/b")
	mu.Lock()
	if bCommits != 1 {
		mu.Unlock()
		t.Fatalf("bCommits=%d, want 1", bCommits)
	}
	mu.Unlock()

	// Scroll /b to y=900, then simulate browser Back in hash mode:
	// browser updates location.hash to "#/a", fires popstate(idx=0), then fires hashchange.
	env.setScroll(0, 900)
	env.setHash("#/a")
	env.firePopState(0)
	env.fireHashChange()

	pollUntil(2*time.Second, time.Millisecond, func() bool { return rc.Path(rx.Untracked()) == "/a" })
	// Give any duplicate goroutine a moment to settle if buggy: nothing marks the
	// end of a navigation that must not happen, so hold the count for a window.
	commitsOnce := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return aCommits == 1
	}
	if !holdsFor(20*time.Millisecond, time.Millisecond, commitsOnce) {
		mu.Lock()
		gotA := aCommits
		mu.Unlock()
		t.Fatalf("duplicate hashchange caused double navigation: aCommits=%d, want 1", gotA)
	}

	// Verify saved scroll for idx=0 (320) was NOT overwritten by /b's scroll (900) and was restored.
	env.mu.Lock()
	lastScroll := env.scrollCalls[len(env.scrollCalls)-1]
	env.mu.Unlock()
	if lastScroll.y != 320 {
		t.Fatalf("restored scrollY=%v, want 320 (hashchange overwrote saved scroll)", lastScroll.y)
	}
}

func TestWasmPopStateBlockedByLeaveGuardPreservesIdx(t *testing.T) {
	env := installMockWindow(t, "#/a")

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New(WithHashMode())
	m.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
	m.Handle("/b", func(context.Context, *Context) h.Node { return h.T("b") })

	rc := m.Bind(ctx, "/a", nil)
	rc.Navigate("/b") // idx becomes 1

	blockCtx, blockOwner := rx.NewRootContext(ctx)
	defer blockOwner.Dispose()
	OnBeforeLeave(WithContext(blockCtx, rc), func(Location) bool { return false })

	env.mu.Lock()
	prevReplaces := len(env.replaceCalls)
	env.mu.Unlock()

	// Simulate Back from /b (idx=1) to /a (idx=0) while blocked.
	env.setHash("#/a")
	env.firePopState(0)

	pollUntil(2*time.Second, time.Millisecond, func() bool {
		env.mu.Lock()
		defer env.mu.Unlock()
		return len(env.replaceCalls) > prevReplaces
	})

	env.mu.Lock()
	if len(env.replaceCalls) <= prevReplaces {
		env.mu.Unlock()
		t.Fatal("expected revertTo to call replaceState")
	}
	reverted := env.replaceCalls[len(env.replaceCalls)-1]
	env.mu.Unlock()

	if reverted.idx != 1 || reverted.url != "#/b" {
		t.Fatalf("revertTo replaceState = (%d, %q), want (1, #/b)", reverted.idx, reverted.url)
	}

	rc.mu.Lock()
	hc := rc.history
	rc.mu.Unlock()
	hc.mu.Lock()
	gotIdx := hc.idx
	hc.mu.Unlock()
	if gotIdx != 1 {
		t.Fatalf("hc.idx after blocked popstate = %d, want 1", gotIdx)
	}
}

func TestWasmHistorySecurityErrorDegradesToInMemory(t *testing.T) {
	_ = installMockWindow(t, "")

	// Replace pushState and replaceState with functions that throw SecurityError
	// (simulating a srcdoc iframe or Safari history rate limit).
	win := js.Global().Get("window")
	hist := win.Get("history")
	throwFn := js.Global().Get("Function").New(`throw new Error("SecurityError: blocked in srcdoc")`)
	hist.Set("pushState", throwFn)
	hist.Set("replaceState", throwFn)

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New()
	m.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
	m.Handle("/b", func(context.Context, *Context) h.Node { return h.T("b") })
	m.Handle("/c", func(context.Context, *Context) h.Node { return h.T("c") })

	// Must not panic during Bind (initial replaceState) or Navigate (pushState).
	rc := m.Bind(ctx, "/a", nil)
	rc.Navigate("/b")
	if got := rc.Path(rx.Untracked()); got != "/b" {
		t.Fatalf("path after Navigate(/b) = %q, want /b", got)
	}
	rc.Navigate("/c")
	if got := rc.Path(rx.Untracked()); got != "/c" {
		t.Fatalf("path after Navigate(/c) = %q, want /c", got)
	}
	rc.Back()
	if got := rc.Path(rx.Untracked()); got != "/b" {
		t.Fatalf("path after in-memory Back() = %q, want /b", got)
	}
	rc.Forward()
	if got := rc.Path(rx.Untracked()); got != "/c" {
		t.Fatalf("path after in-memory Forward() = %q, want /c", got)
	}
}
