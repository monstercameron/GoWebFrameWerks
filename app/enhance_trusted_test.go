//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestTrustedTypesPolicyNameAndCSP(t *testing.T) {
	if TrustedTypesPolicyName != "fw" {
		t.Fatalf("TrustedTypesPolicyName = %q, want fw", TrustedTypesPolicyName)
	}

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("ok"))
	})
	a := New(mux)

	// Opt-out (default): CSP header must NOT require Trusted Types.
	defaultReq := httptest.NewRequest(http.MethodGet, "/", nil)
	defaultRec := httptest.NewRecorder()
	a.Handler(WithSSRMode(SSRBuffered)).ServeHTTP(defaultRec, defaultReq)
	defaultCSP := defaultRec.Header().Get("Content-Security-Policy")
	if strings.Contains(defaultCSP, "require-trusted-types-for") || strings.Contains(defaultCSP, "trusted-types") {
		t.Fatalf("default CSP unexpectedly contained trusted types: %q", defaultCSP)
	}

	// Opt-in: appends require-trusted-types-for 'script'; trusted-types fw cleanly.
	ttReq := httptest.NewRequest(http.MethodGet, "/", nil)
	ttRec := httptest.NewRecorder()
	a.Handler(WithSSRMode(SSRBuffered), WithTrustedTypes()).ServeHTTP(ttRec, ttReq)
	ttCSP := ttRec.Header().Get("Content-Security-Policy")
	if !strings.Contains(ttCSP, "; require-trusted-types-for 'script'; trusted-types fw") {
		t.Fatalf("expected trusted types directives in CSP, got %q", ttCSP)
	}

	// Idempotency: calling appendTrustedTypesCSP twice does not duplicate directives.
	hdrs := http.Header{}
	hdrs.Set("Content-Security-Policy", ttCSP)
	appendTrustedTypesCSP(hdrs)
	if got := hdrs.Get("Content-Security-Policy"); got != ttCSP {
		t.Fatalf("appendTrustedTypesCSP was not idempotent:\ngot:  %q\nwant: %q", got, ttCSP)
	}

	// Empty CSP is left untouched (e.g. non-HTML /healthz or asset routes).
	empty := http.Header{}
	appendTrustedTypesCSP(empty)
	if got := empty.Get("Content-Security-Policy"); got != "" {
		t.Fatalf("expected empty CSP to remain empty, got %q", got)
	}

	// Streaming flush compatibility.
	streamRec := httptest.NewRecorder()
	tw := &trustedTypesResponseWriter{ResponseWriter: streamRec}
	tw.Header().Set("Content-Security-Policy", "default-src 'self'")
	tw.Flush()
	if got := streamRec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "trusted-types fw") {
		t.Fatalf("expected Flush to append trusted-types CSP, got %q", got)
	}
	if tw.Unwrap() != streamRec {
		t.Fatal("Unwrap did not return underlying ResponseWriter")
	}
}

type fakeEnhanceHandle struct {
	attrs     map[string]string
	classes   []string
	listeners map[string][]func(view.EventData)
}

func newFakeEnhanceHandle(attrs map[string]string) *fakeEnhanceHandle {
	return &fakeEnhanceHandle{
		attrs:     attrs,
		listeners: make(map[string][]func(view.EventData)),
	}
}

func (f *fakeEnhanceHandle) Focus()                         {}
func (f *fakeEnhanceHandle) Blur()                          {}
func (f *fakeEnhanceHandle) ScrollIntoView(view.ScrollOpts) {}
func (f *fakeEnhanceHandle) ShowModal()                     {}
func (f *fakeEnhanceHandle) Close()                         {}
func (f *fakeEnhanceHandle) Select()                        {}
func (f *fakeEnhanceHandle) BoundingRect() view.Rect        { return view.Rect{} }
func (f *fakeEnhanceHandle) IsConnected() bool              { return true }
func (f *fakeEnhanceHandle) RawJS() (any, bool)             { return nil, false }
func (f *fakeEnhanceHandle) AddClass(classes ...string)     { f.classes = append(f.classes, classes...) }
func (f *fakeEnhanceHandle) RemoveClass(...string)          {}
func (f *fakeEnhanceHandle) ToggleClass(string)             {}
func (f *fakeEnhanceHandle) HasClass(cls string) bool {
	for _, c := range f.classes {
		if c == cls {
			return true
		}
	}
	return false
}
func (f *fakeEnhanceHandle) GetAttr(name string) (string, bool) { v, ok := f.attrs[name]; return v, ok }
func (f *fakeEnhanceHandle) SetAttr(name, val string)           { f.attrs[name] = val }
func (f *fakeEnhanceHandle) Dataset() map[string]string {
	out := make(map[string]string)
	for k, v := range f.attrs {
		if strings.HasPrefix(k, "data-") {
			out[strings.TrimPrefix(k, "data-")] = v
		}
	}
	return out
}
func (f *fakeEnhanceHandle) Closest(string) view.ElementHandle   { return nil }
func (f *fakeEnhanceHandle) Matches(string) bool                 { return false }
func (f *fakeEnhanceHandle) Find(string) view.ElementHandle      { return nil }
func (f *fakeEnhanceHandle) FindAll(string) []view.ElementHandle { return nil }
func (f *fakeEnhanceHandle) AddListener(event string, fn func(view.EventData), _ bool) func() {
	idx := len(f.listeners[event])
	f.listeners[event] = append(f.listeners[event], fn)
	return func() {
		f.listeners[event][idx] = nil
	}
}
func (f *fakeEnhanceHandle) AddDelegatedListener(string, string, func(view.EventData, view.ElementHandle)) func() {
	return func() {}
}
func (f *fakeEnhanceHandle) trigger(event string) {
	for _, fn := range f.listeners[event] {
		if fn != nil {
			fn(view.EventData{Type: event})
		}
	}
}

type fakeEnhanceRoot struct {
	handles map[string][]view.ElementHandle
}

func (r fakeEnhanceRoot) QueryAllHandles(selector string) []view.ElementHandle {
	return r.handles[selector]
}

func TestEnhanceEagerAndDispose(t *testing.T) {
	w1 := newFakeEnhanceHandle(map[string]string{"data-id": "1"})
	w2 := newFakeEnhanceHandle(map[string]string{"data-id": "2"})
	root := fakeEnhanceRoot{handles: map[string][]view.ElementHandle{"[data-widget]": {w1, w2}}}

	ctx := WithEnhanceRoot(context.Background(), root)
	var seen []string
	var cleaned int
	var refs []*h.ElRef

	count, dispose := Enhance(ctx, "[data-widget]", func(elCtx context.Context, el *h.ElRef) {
		seen = append(seen, el.Data("id"))
		el.AddClass("enhanced")
		refs = append(refs, el)
		if o, ok := rx.OwnerFromContext(elCtx); ok {
			o.OnCleanup(func() { cleaned++ })
		}
	})
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	if len(seen) != 2 || seen[0] != "1" || seen[1] != "2" {
		t.Fatalf("unexpected seen IDs: %v", seen)
	}
	if !w1.HasClass("enhanced") || !w2.HasClass("enhanced") {
		t.Fatal("expected both elements to have enhanced class")
	}

	dispose()
	if cleaned != 2 {
		t.Fatalf("cleaned = %d, want 2", cleaned)
	}
	for i, r := range refs {
		if r.Data("id") != "" {
			t.Fatalf("expected ref[%d] to be cleared after dispose", i)
		}
	}
}

func TestEnhanceOnInteractionDefersAndFiresOnce(t *testing.T) {
	w1 := newFakeEnhanceHandle(map[string]string{"data-id": "a"})
	w2 := newFakeEnhanceHandle(map[string]string{"data-id": "b"})
	root := fakeEnhanceRoot{handles: map[string][]view.ElementHandle{".lazy": {w1, w2}}}

	ctx := WithEnhanceRoot(context.Background(), root)
	var calls []string
	count, dispose := Enhance(ctx, ".lazy", func(_ context.Context, el *h.ElRef) {
		calls = append(calls, el.Data("id"))
	}, EnhanceOnInteraction("click", "focusin"))

	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	if len(calls) != 0 {
		t.Fatalf("expected lazy enhance not to run eagerly, got %v", calls)
	}

	// First interaction on w1 triggers activation once; second event is ignored.
	w1.trigger("click")
	w1.trigger("focusin")
	if len(calls) != 1 || calls[0] != "a" {
		t.Fatalf("expected single activation for w1, got %v", calls)
	}

	// Dispose before interacting with w2 prevents w2 from ever activating.
	dispose()
	w2.trigger("click")
	if len(calls) != 1 {
		t.Fatalf("expected disposed w2 not to activate, got %v", calls)
	}
}

func TestEnhanceMissingRootAndViewportFallback(t *testing.T) {
	// No EnhanceRoot in context -> safe no-op returning (0, noop).
	count, dispose := Enhance(context.Background(), ".x", func(context.Context, *h.ElRef) {})
	if count != 0 {
		t.Fatalf("expected count=0 without root, got %d", count)
	}
	dispose()

	// EnhanceOnViewport on native falls back cleanly to eager activation.
	w1 := newFakeEnhanceHandle(map[string]string{"data-id": "vp"})
	ctx := WithEnhanceRoot(context.Background(), fakeEnhanceRoot{
		handles: map[string][]view.ElementHandle{".vp": {w1}},
	})
	var ran bool
	count, dispose = Enhance(ctx, ".vp", func(_ context.Context, el *h.ElRef) {
		ran = el.Data("id") == "vp"
	}, EnhanceOnViewport("200px"))
	defer dispose()
	if count != 1 || !ran {
		t.Fatalf("expected viewport fallback to run eagerly, count=%d ran=%v", count, ran)
	}
}
