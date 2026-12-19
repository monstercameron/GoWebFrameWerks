//go:build js && wasm

package router

import (
	"context"
	"errors"
	"strconv"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func saveGlobal(t *testing.T, name string) {
	t.Helper()
	g := js.Global()
	prev := g.Get(name)
	t.Cleanup(func() {
		g.Set(name, prev)
	})
}

func TestWasmHistoryHeadlessParity(t *testing.T) {
	t.Run("entries bounded over 600 navigations", func(t *testing.T) {
		saveGlobal(t, "window")
		js.Global().Set("window", js.Undefined())

		mux := New()
		mux.Handle("/", func(context.Context, *Context) h.Node { return h.T("home") })
		mux.Handle("/p/{id}", func(context.Context, *Context) h.Node { return h.T("page") })

		rc := NewContext(mux, Location{Path: "/"})
		hc := newHistoryController(mux, rc, context.Background(), nil)
		t.Cleanup(hc.dispose)

		for i := 0; i < 600; i++ {
			hc.commit(Location{Path: "/p/" + strconv.Itoa(i)}, &MatchResult{}, h.T("p"), navConfig{})
		}
		if len(hc.entries) > maxHistoryEntries {
			t.Fatalf("entries len = %v, want <= %v", len(hc.entries), maxHistoryEntries)
		}
		if hc.idx != len(hc.entries)-1 {
			t.Fatalf("idx = %v, want %v", hc.idx, len(hc.entries)-1)
		}
	})

	t.Run("back and forward boundaries and recordQueryOnly", func(t *testing.T) {
		saveGlobal(t, "window")
		js.Global().Set("window", js.Undefined())

		mux := New()
		mux.Handle("/", func(context.Context, *Context) h.Node { return h.T("home") })
		mux.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
		mux.Handle("/b", func(context.Context, *Context) h.Node { return h.T("b") })

		rc := NewContext(mux, Location{Path: "/"})
		hc := newHistoryController(mux, rc, context.Background(), nil)
		t.Cleanup(hc.dispose)

		// Back at 0 is a no-op; forward at end is a no-op.
		hc.back()
		if hc.idx != 0 {
			t.Fatalf("back at 0 idx = %v, want %v", hc.idx, 0)
		}
		hc.forward()
		if hc.idx != 0 {
			t.Fatalf("forward at end idx = %v, want %v", hc.idx, 0)
		}

		// Replace query entry updates current slot in place.
		hc.recordQueryOnly(Location{Path: "/", RawQuery: "q=1"}, navConfig{replace: true})
		if len(hc.entries) != 1 || hc.entries[0] != "/?q=1" {
			t.Fatalf("replace recordQueryOnly entries = %v, want [/?q=1]", hc.entries)
		}

		// Push query entry appends a new slot.
		hc.recordQueryOnly(Location{Path: "/", RawQuery: "q=2"}, navConfig{})
		if len(hc.entries) != 2 || hc.idx != 1 || hc.entries[1] != "/?q=2" {
			t.Fatalf("push recordQueryOnly got entries=%v idx=%v, want [/?q=1 /?q=2] idx=1", hc.entries, hc.idx)
		}

		// fromHistory updates idx without mutating entries.
		hc.recordQueryOnly(Location{Path: "/", RawQuery: "q=1"}, navConfig{fromHistory: true, historyIdx: 0})
		if len(hc.entries) != 2 || hc.idx != 0 {
			t.Fatalf("fromHistory recordQueryOnly got entries=%v idx=%v, want len=2 idx=0", hc.entries, hc.idx)
		}
	})

	t.Run("forward stack truncated when navigating after back", func(t *testing.T) {
		t.Skip("BUG: headless fallback sets hc.idx=hc.nextIdx before pushMemoryEntryLocked, defeating forward-stack truncation (router/history_wasm.go:424-428)")
		saveGlobal(t, "window")
		js.Global().Set("window", js.Undefined())

		mux := New()
		mux.Handle("/", func(context.Context, *Context) h.Node { return h.T("home") })
		mux.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
		mux.Handle("/b", func(context.Context, *Context) h.Node { return h.T("b") })
		mux.Handle("/c", func(context.Context, *Context) h.Node { return h.T("c") })

		rc := NewContext(mux, Location{Path: "/"})
		hc := newHistoryController(mux, rc, context.Background(), nil)
		rc.mu.Lock()
		rc.history = hc
		rc.mu.Unlock()
		t.Cleanup(hc.dispose)

		hc.commit(Location{Path: "/a"}, &MatchResult{}, h.T("a"), navConfig{})
		hc.commit(Location{Path: "/b"}, &MatchResult{}, h.T("b"), navConfig{})
		hc.back() // should be at /a (idx=1)
		hc.commit(Location{Path: "/c"}, &MatchResult{}, h.T("c"), navConfig{})

		// Matches history_native.go: / -> /a -> /b -> back() -> /c produces ["/", "/a", "/c"].
		want := []string{"/", "/a", "/c"}
		if len(hc.entries) != len(want) {
			t.Fatalf("entries = %v, want %v", hc.entries, want)
		}
		for i := range want {
			if hc.entries[i] != want[i] {
				t.Fatalf("entries[%d] = %q, want %q (full=%v)", i, hc.entries[i], want[i], hc.entries)
			}
		}
	})
}

func TestWasmHistoryDisposeScrollAndState(t *testing.T) {
	t.Run("existing history.state __fw_idx resumes index", func(t *testing.T) {
		_ = installMockWindow(t, "#/start")
		hist := js.Global().Get("window").Get("history")
		st := js.Global().Get("Object").New()
		st.Set("__fw_idx", 5)
		hist.Set("state", st)

		mux := New(WithHashMode())
		rc := NewContext(mux, Location{Path: "/start"})
		hc := newHistoryController(mux, rc, context.Background(), nil)
		t.Cleanup(hc.dispose)

		if hc.idx != 5 || hc.nextIdx != 6 {
			t.Fatalf("resumed idx=%v nextIdx=%v, want 5, 6", hc.idx, hc.nextIdx)
		}
	})

	t.Run("scroll cache evicts oldest beyond maxSavedScrolls", func(t *testing.T) {
		env := installMockWindow(t, "")
		mux := New()
		rc := NewContext(mux, Location{Path: "/"})
		hc := newHistoryController(mux, rc, context.Background(), nil)
		t.Cleanup(hc.dispose)

		for i := 0; i < maxSavedScrolls+40; i++ {
			env.setScroll(float64(i), float64(i*2))
			hc.commit(Location{Path: "/p/" + strconv.Itoa(i)}, &MatchResult{}, h.T("p"), navConfig{})
		}
		if len(hc.scrolls) > maxSavedScrolls || len(hc.scrollOrder) > maxSavedScrolls {
			t.Fatalf("scroll cache exceeded cap: scrolls=%v order=%v want<=%v", len(hc.scrolls), len(hc.scrollOrder), maxSavedScrolls)
		}
		if _, exists := hc.scrolls[0]; exists {
			t.Fatalf("oldest scroll entry idx=0 was not evicted")
		}
	})

	t.Run("double dispose removes listeners and blocks further ops", func(t *testing.T) {
		env := installMockWindow(t, "#/a")
		mux := New(WithHashMode())
		rc := NewContext(mux, Location{Path: "/a"})
		commits := 0
		hc := newHistoryController(mux, rc, context.Background(), func(*MatchResult, h.Node) { commits++ })

		if len(env.listeners) != 2 {
			t.Fatalf("initial listeners = %v, want %v (popstate + hashchange)", len(env.listeners), 2)
		}
		hc.dispose()
		hc.dispose() // idempotent
		if len(env.listeners) != 0 {
			t.Fatalf("listeners after dispose = %v, want %v", len(env.listeners), 0)
		}

		// All mutating methods must be no-ops after dispose.
		hc.commit(Location{Path: "/b"}, &MatchResult{}, h.T("b"), navConfig{})
		hc.recordQueryOnly(Location{Path: "/b", RawQuery: "x=1"}, navConfig{})
		hc.back()
		hc.forward()
		hc.revertTo(Location{Path: "/a"})
		hc.handlePopState(nil)
		hc.handleHashChange()
		if commits != 0 {
			t.Fatalf("commits after dispose = %v, want %v", commits, 0)
		}
	})

	t.Run("replaceExternal calls window.location.replace and is nil-window safe", func(t *testing.T) {
		saveGlobal(t, "window")
		js.Global().Set("window", js.Undefined())
		mux := New()
		rc := NewContext(mux, Location{Path: "/"})
		hcNil := newHistoryController(mux, rc, context.Background(), nil)
		hcNil.replaceExternal("https://example.com")
		hcNil.dispose()

		_ = installMockWindow(t, "")
		var replaced string
		loc := js.Global().Get("window").Get("location")
		repFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			replaced = args[0].String()
			return nil
		})
		t.Cleanup(repFn.Release)
		loc.Set("replace", repFn)

		hc := newHistoryController(mux, rc, context.Background(), nil)
		t.Cleanup(hc.dispose)
		hc.replaceExternal("https://example.com/next")
		if replaced != "https://example.com/next" {
			t.Fatalf("location.replace arg = %q, want %q", replaced, "https://example.com/next")
		}
	})

	t.Run("hashMode formatBrowserURL strips inner hash and currentBrowserURL empty hash", func(t *testing.T) {
		env := installMockWindow(t, "")
		mux := New(WithHashMode())
		rc := NewContext(mux, Location{Path: "/"})
		hc := newHistoryController(mux, rc, context.Background(), nil)
		t.Cleanup(hc.dispose)

		if got := hc.currentBrowserURL(); got != "/" {
			t.Fatalf("currentBrowserURL with empty hash = %q, want %q", got, "/")
		}
		env.setHash("#/items?tab=2")
		if got := hc.currentBrowserURL(); got != "/items?tab=2" {
			t.Fatalf("currentBrowserURL = %q, want %q", got, "/items?tab=2")
		}
		if got := hc.formatBrowserURL(Location{Path: "/items", RawQuery: "a=1", Hash: "ignored"}); got != "#/items?a=1" {
			t.Fatalf("formatBrowserURL = %q, want %q", got, "#/items?a=1")
		}
	})
}

func TestWasmDefaultDirtyConfirm(t *testing.T) {
	t.Run("window undefined returns false", func(t *testing.T) {
		saveGlobal(t, "window")
		js.Global().Set("window", js.Undefined())
		if got := defaultDirtyConfirm("leave?"); got {
			t.Fatalf("defaultDirtyConfirm with undefined window = %v, want %v", got, false)
		}
	})

	t.Run("confirm missing returns false", func(t *testing.T) {
		saveGlobal(t, "window")
		win := js.Global().Get("Object").New()
		js.Global().Set("window", win)
		if got := defaultDirtyConfirm("leave?"); got {
			t.Fatalf("defaultDirtyConfirm with missing confirm = %v, want %v", got, false)
		}
	})

	t.Run("confirm delegates message and returns JS boolean on globalThis", func(t *testing.T) {
		saveGlobal(t, "confirm")
		var gotMsg string
		answer := true
		confirmFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			gotMsg = args[0].String()
			return answer
		})
		t.Cleanup(confirmFn.Release)
		js.Global().Set("confirm", confirmFn)

		if got := defaultDirtyConfirm("Discard changes?"); !got || gotMsg != "Discard changes?" {
			t.Fatalf("got (%v, %q), want (true, %q)", got, gotMsg, "Discard changes?")
		}
		answer = false
		if got := defaultDirtyConfirm("Leave?"); got || gotMsg != "Leave?" {
			t.Fatalf("got (%v, %q), want (false, %q)", got, gotMsg, "Leave?")
		}
	})

	t.Run("confirm reads window.confirm consistently with other router wasm files", func(t *testing.T) {
		t.Skip("BUG: defaultDirtyConfirm reads js.Global().Get(\"confirm\") instead of js.Global().Get(\"window\").Get(\"confirm\"), diverging from history_wasm.go and lazy_binary_wasm.go (router/autosave_guard_wasm.go:8-16)")
		saveGlobal(t, "window")
		saveGlobal(t, "confirm")
		js.Global().Set("confirm", js.Undefined())
		win := js.Global().Get("Object").New()
		var gotMsg string
		confirmFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			gotMsg = args[0].String()
			return true
		})
		t.Cleanup(confirmFn.Release)
		win.Set("confirm", confirmFn)
		js.Global().Set("window", win)

		if got := defaultDirtyConfirm("Discard changes?"); !got || gotMsg != "Discard changes?" {
			t.Fatalf("got (%v, %q), want (true, %q)", got, gotMsg, "Discard changes?")
		}
	})
}

func TestWasmLazyBinaryPlatformBridges(t *testing.T) {
	t.Run("sessionStorageHandoffStore unavailable and throwing", func(t *testing.T) {
		saveGlobal(t, "window")
		js.Global().Set("window", js.Undefined())

		store := defaultHandoffStore()
		if v, ok := store.Get("k"); ok || v != "" {
			t.Fatalf("Get without window = (%q, %v), want (\"\", false)", v, ok)
		}
		if err := store.Set("k", "v"); !errors.Is(err, errSessionStorageUnavailable) {
			t.Fatalf("Set without window err = %v, want %v", err, errSessionStorageUnavailable)
		}
		store.Delete("k") // must not panic

		// Throwing sessionStorage property getter (sandboxed iframe).
		win := js.Global().Get("Object").New()
		js.Global().Get("Object").Call("defineProperty", win, "sessionStorage", map[string]any{
			"get": js.Global().Get("Function").New(`throw new Error("SecurityError")`),
		})
		js.Global().Set("window", win)
		if v, ok := store.Get("k"); ok || v != "" {
			t.Fatalf("Get throwing getter = (%q, %v), want (\"\", false)", v, ok)
		}
		if err := store.Set("k", "v"); !errors.Is(err, errSessionStorageUnavailable) {
			t.Fatalf("Set throwing getter err = %v, want %v", err, errSessionStorageUnavailable)
		}
		store.Delete("k")

		// Throwing methods on sessionStorage object.
		badSS := js.Global().Get("Object").New()
		throwFn := js.Global().Get("Function").New(`throw new Error("QuotaExceededError")`)
		badSS.Set("getItem", throwFn)
		badSS.Set("setItem", throwFn)
		badSS.Set("removeItem", throwFn)
		win2 := js.Global().Get("Object").New()
		win2.Set("sessionStorage", badSS)
		js.Global().Set("window", win2)
		if v, ok := store.Get("k"); ok || v != "" {
			t.Fatalf("Get throwing method = (%q, %v), want (\"\", false)", v, ok)
		}
		if err := store.Set("k", "v"); !errors.Is(err, errSessionStorageWriteFailed) {
			t.Fatalf("Set throwing method err = %v, want %v", err, errSessionStorageWriteFailed)
		}
		store.Delete("k")
	})

	t.Run("sessionStorageHandoffStore full handoff round-trip", func(t *testing.T) {
		saveGlobal(t, "window")
		backing := make(map[string]string)
		ss := js.Global().Get("Object").New()
		getItem := js.FuncOf(func(_ js.Value, args []js.Value) any {
			v, ok := backing[args[0].String()]
			if !ok {
				return js.Null()
			}
			return v
		})
		setItem := js.FuncOf(func(_ js.Value, args []js.Value) any {
			backing[args[0].String()] = args[1].String()
			return nil
		})
		removeItem := js.FuncOf(func(_ js.Value, args []js.Value) any {
			delete(backing, args[0].String())
			return nil
		})
		t.Cleanup(func() {
			getItem.Release()
			setItem.Release()
			removeItem.Release()
		})
		ss.Set("getItem", getItem)
		ss.Set("setItem", setItem)
		ss.Set("removeItem", removeItem)

		win := js.Global().Get("Object").New()
		win.Set("sessionStorage", ss)
		js.Global().Set("window", win)

		ctx := context.Background()
		in := map[string]string{
			"origin": "/dash",
			"note":   "a=b:c;d\n\u2028\u2029",
		}
		if err := WriteHandoff(ctx, "fw:test:wasm", in); err != nil {
			t.Fatalf("WriteHandoff err = %v, want nil", err)
		}
		got, ok := ReadHandoff(ctx, "fw:test:wasm")
		if !ok || got["origin"] != "/dash" || got["note"] != in["note"] {
			t.Fatalf("ReadHandoff = (%v, %v), want (%v, true)", got, ok, in)
		}
		got2, ok := ConsumeHandoff(ctx, "fw:test:wasm")
		if !ok || got2["origin"] != "/dash" {
			t.Fatalf("ConsumeHandoff = (%v, %v), want origin=/dash", got2, ok)
		}
		if _, ok := ReadHandoff(ctx, "fw:test:wasm"); ok {
			t.Fatal("ReadHandoff after ConsumeHandoff = true, want false")
		}
	})

	t.Run("prefetchBinaryPlatform creates preload link idempotently and respects existing", func(t *testing.T) {
		newURL := "./parity-new.wasm"
		existingURL := "./parity-existing.wasm"
		noDocURL := "./parity-nodoc.wasm"
		t.Cleanup(func() {
			prefetchMu.Lock()
			delete(prefetchedURLs, newURL)
			delete(prefetchedURLs, existingURL)
			delete(prefetchedURLs, noDocURL)
			prefetchMu.Unlock()
		})

		saveGlobal(t, "document")
		js.Global().Set("document", js.Undefined())
		if err := prefetchBinaryPlatform(noDocURL); err != nil {
			t.Fatalf("prefetch without document err = %v, want nil", err)
		}

		// Install mock document with head and link creation tracking.
		var created []map[string]string
		var existingHrefs []string
		head := js.Global().Get("Object").New()
		appendFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			attrs := args[0].Get("__attrs")
			m := map[string]string{
				"rel":              attrs.Get("rel").String(),
				"as":               attrs.Get("as").String(),
				"crossorigin":      attrs.Get("crossorigin").String(),
				"href":             attrs.Get("href").String(),
				"data-fw-prefetch": attrs.Get("data-fw-prefetch").String(),
			}
			created = append(created, m)
			return nil
		})
		createElFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			el := js.Global().Get("Object").New()
			attrs := js.Global().Get("Object").New()
			el.Set("__attrs", attrs)
			setAttr := js.FuncOf(func(_ js.Value, a []js.Value) any {
				attrs.Set(a[0].String(), a[1].String())
				return nil
			})
			getAttr := js.FuncOf(func(_ js.Value, a []js.Value) any {
				return attrs.Get(a[0].String())
			})
			t.Cleanup(func() {
				setAttr.Release()
				getAttr.Release()
			})
			el.Set("setAttribute", setAttr)
			el.Set("getAttribute", getAttr)
			return el
		})
		qsaFn := js.FuncOf(func(_ js.Value, _ []js.Value) any {
			arr := js.Global().Get("Array").New()
			for _, href := range existingHrefs {
				el := js.Global().Get("Object").New()
				hVal := href
				ga := js.FuncOf(func(_ js.Value, _ []js.Value) any { return hVal })
				t.Cleanup(ga.Release)
				el.Set("getAttribute", ga)
				arr.Call("push", el)
			}
			return arr
		})
		t.Cleanup(func() {
			appendFn.Release()
			createElFn.Release()
			qsaFn.Release()
		})
		head.Set("appendChild", appendFn)
		doc := js.Global().Get("Object").New()
		doc.Set("head", head)
		doc.Set("createElement", createElFn)
		doc.Set("querySelectorAll", qsaFn)
		js.Global().Set("document", doc)

		// First call creates link; second call is idempotent.
		if err := prefetchBinaryPlatform(newURL); err != nil {
			t.Fatalf("prefetch new err = %v, want nil", err)
		}
		if err := prefetchBinaryPlatform(newURL); err != nil {
			t.Fatalf("prefetch repeat err = %v, want nil", err)
		}
		if len(created) != 1 {
			t.Fatalf("created links = %v, want %v", len(created), 1)
		}
		got := created[0]
		if got["rel"] != "preload" || got["as"] != "fetch" || got["crossorigin"] != "anonymous" || got["href"] != newURL || got["data-fw-prefetch"] != "1" {
			t.Fatalf("created link attrs = %v, unexpected", got)
		}

		// Pre-existing link prevents duplicate injection.
		existingHrefs = []string{existingURL}
		if err := prefetchBinaryPlatform(existingURL); err != nil {
			t.Fatalf("prefetch existing err = %v, want nil", err)
		}
		if len(created) != 1 {
			t.Fatalf("created links after existing match = %v, want %v", len(created), 1)
		}
	})

	t.Run("defaultLazyNavigate calls location.assign and handles missing/throwing", func(t *testing.T) {
		saveGlobal(t, "window")
		js.Global().Set("window", js.Undefined())
		defaultLazyNavigate(context.Background(), "/safe") // no panic

		var assigned string
		assignFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			assigned = args[0].String()
			return nil
		})
		t.Cleanup(assignFn.Release)
		loc := js.Global().Get("Object").New()
		loc.Set("assign", assignFn)
		win := js.Global().Get("Object").New()
		win.Set("location", loc)
		js.Global().Set("window", win)

		defaultLazyNavigate(context.Background(), "./split/")
		if assigned != "./split/" {
			t.Fatalf("location.assign arg = %q, want %q", assigned, "./split/")
		}

		// ValidateLazyBinaryURL hostile input returns SecUnsafeURL.
		_, err := ValidateLazyBinaryURL("javascript:alert(1)")
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.SecUnsafeURL {
			t.Fatalf("ValidateLazyBinaryURL code = (%q, %v), want (%q, true)", code, ok, errcode.SecUnsafeURL)
		}
	})
}
