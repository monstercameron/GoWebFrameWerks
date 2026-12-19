//go:build !js || !wasm

package interop

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestCoverArgExtractors(t *testing.T) {
	t.Run("ArgString", func(t *testing.T) {
		tests := []struct {
			name   string
			args   []any
			idx    int
			want   string
			wantOK bool
		}{
			{"valid", []any{"hello"}, 0, "hello", true},
			{"negative_idx", []any{"hello"}, -1, "", false},
			{"out_of_bounds", []any{"hello"}, 1, "", false},
			{"wrong_type_int", []any{42}, 0, "", false},
			{"nil_value", []any{nil}, 0, "", false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := ArgString(tc.args, tc.idx)
				if got != tc.want || ok != tc.wantOK {
					t.Fatalf("got (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
				}
			})
		}
	})

	t.Run("ArgInt", func(t *testing.T) {
		tests := []struct {
			name   string
			args   []any
			idx    int
			want   int
			wantOK bool
		}{
			{"int", []any{7}, 0, 7, true},
			{"int64", []any{int64(-9)}, 0, -9, true},
			{"float64_finite", []any{12.8}, 0, 12, true},
			{"float64_nan", []any{math.NaN()}, 0, 0, false},
			{"float64_pos_inf", []any{math.Inf(1)}, 0, 0, false},
			{"float64_neg_inf", []any{math.Inf(-1)}, 0, 0, false},
			{"wrong_type_string", []any{"7"}, 0, 0, false},
			{"negative_idx", []any{7}, -1, 0, false},
			{"out_of_bounds", []any{7}, 2, 0, false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := ArgInt(tc.args, tc.idx)
				if got != tc.want || ok != tc.wantOK {
					t.Fatalf("got (%d, %v), want (%d, %v)", got, ok, tc.want, tc.wantOK)
				}
			})
		}
	})

	t.Run("ArgFloat", func(t *testing.T) {
		tests := []struct {
			name   string
			args   []any
			idx    int
			want   float64
			wantOK bool
		}{
			{"float64", []any{3.5}, 0, 3.5, true},
			{"int", []any{5}, 0, 5.0, true},
			{"int64", []any{int64(-4)}, 0, -4.0, true},
			{"nan", []any{math.NaN()}, 0, 0, false},
			{"inf", []any{math.Inf(1)}, 0, 0, false},
			{"wrong_type_bool", []any{true}, 0, 0, false},
			{"negative_idx", []any{3.5}, -1, 0, false},
			{"out_of_bounds", []any{3.5}, 1, 0, false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := ArgFloat(tc.args, tc.idx)
				if got != tc.want || ok != tc.wantOK {
					t.Fatalf("got (%v, %v), want (%v, %v)", got, ok, tc.want, tc.wantOK)
				}
			})
		}
	})

	t.Run("ArgBool", func(t *testing.T) {
		tests := []struct {
			name   string
			args   []any
			idx    int
			want   bool
			wantOK bool
		}{
			{"true", []any{true}, 0, true, true},
			{"false", []any{false}, 0, false, true},
			{"wrong_type_int", []any{1}, 0, false, false},
			{"negative_idx", []any{true}, -1, false, false},
			{"out_of_bounds", []any{true}, 1, false, false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := ArgBool(tc.args, tc.idx)
				if got != tc.want || ok != tc.wantOK {
					t.Fatalf("got (%v, %v), want (%v, %v)", got, ok, tc.want, tc.wantOK)
				}
			})
		}
	})
}

func TestCoverHTTPSOriginAndScriptLoaderValidation(t *testing.T) {
	tests := []struct {
		name    string
		policy  ScriptPolicy
		wantErr errcode.Code
	}{
		{
			name:    "valid_ipv6_origin",
			policy:  ScriptPolicy{Src: "https://[::1]:8443/widget.js", AllowedOrigins: []string{"https://[::1]:8443"}},
			wantErr: "",
		},
		{
			name:    "valid_default_443_normalized",
			policy:  ScriptPolicy{Src: "https://cdn.example.com:443/widget.js", AllowedOrigins: []string{"https://cdn.example.com"}},
			wantErr: "",
		},
		{
			name:    "invalid_ipv6_missing_close",
			policy:  ScriptPolicy{Src: "https://[::1/widget.js", AllowedOrigins: []string{"https://[::1]"}},
			wantErr: errcode.SecUnsafeURL,
		},
		{
			name:    "invalid_ipv6_trailing_junk",
			policy:  ScriptPolicy{Src: "https://[::1]foo/widget.js", AllowedOrigins: []string{"https://[::1]"}},
			wantErr: errcode.SecUnsafeURL,
		},
		{
			name:    "invalid_empty_port",
			policy:  ScriptPolicy{Src: "https://cdn.example.com:/widget.js", AllowedOrigins: []string{"https://cdn.example.com"}},
			wantErr: errcode.SecUnsafeURL,
		},
		{
			name:    "invalid_port_out_of_range",
			policy:  ScriptPolicy{Src: "https://cdn.example.com:70000/widget.js", AllowedOrigins: []string{"https://cdn.example.com"}},
			wantErr: errcode.SecUnsafeURL,
		},
		{
			name:    "invalid_port_non_digit",
			policy:  ScriptPolicy{Src: "https://cdn.example.com:abc/widget.js", AllowedOrigins: []string{"https://cdn.example.com"}},
			wantErr: errcode.SecUnsafeURL,
		},
		{
			name:    "invalid_userinfo_at_sign",
			policy:  ScriptPolicy{Src: "https://user@cdn.example.com/widget.js", AllowedOrigins: []string{"https://cdn.example.com"}},
			wantErr: errcode.SecUnsafeURL,
		},
		{
			name:    "invalid_wildcard_allowed_origin",
			policy:  ScriptPolicy{Src: "https://cdn.example.com/widget.js", AllowedOrigins: []string{"https://*"}},
			wantErr: errcode.SecCSPViolation,
		},
		{
			name:    "invalid_allowed_origin_with_path",
			policy:  ScriptPolicy{Src: "https://cdn.example.com/widget.js", AllowedOrigins: []string{"https://cdn.example.com/sub"}},
			wantErr: errcode.SecCSPViolation,
		},
		{
			name:    "fragment_only_src",
			policy:  ScriptPolicy{Src: "#only"},
			wantErr: errcode.SecCSPViolation,
		},
		{
			name:    "query_only_src",
			policy:  ScriptPolicy{Src: "?x=1"},
			wantErr: errcode.SecCSPViolation,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateScriptPolicy(tc.policy)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("got nil error, want code %s", tc.wantErr)
			}
			if code, ok := errcode.CodeOf(err); !ok || code != tc.wantErr {
				t.Fatalf("got error %v (code=%q), want code %s", err, code, tc.wantErr)
			}
		})
	}

	t.Run("LoadScript_native_paths", func(t *testing.T) {
		// Nil context falls back to background and hits loadScriptPlatform.
		//nolint:staticcheck // intentionally testing nil context guard
		if err := LoadScript(nil, ScriptPolicy{Src: "/static/ok.js"}); err != nil {
			t.Fatalf("LoadScript(nil) got %v, want nil", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := LoadScript(ctx, ScriptPolicy{Src: "/static/ok.js"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled LoadScript got %v, want context.Canceled", err)
		}

		// WithScriptLoader on nil ctx.
		var called bool
		//nolint:staticcheck // intentionally testing nil context guard
		lctx := WithScriptLoader(nil, func(_ context.Context, p ScriptPolicy) error {
			called = true
			if p.Src != "/static/chart.js" {
				t.Fatalf("got src %q, want /static/chart.js", p.Src)
			}
			return nil
		})
		if err := LoadScript(lctx, ScriptPolicy{Src: "/static/chart.js"}); err != nil {
			t.Fatalf("LoadScript with loader got %v, want nil", err)
		}
		if !called {
			t.Fatal("expected script loader to be called")
		}
	})
}

func TestCoverMockGlobalsAndSafeFuncEdgeCases(t *testing.T) {
	t.Run("SetMockGlobal_and_Call_guards", func(t *testing.T) {
		restoreEmpty := SetMockGlobal("", "ignored")
		restoreEmpty()
		if _, ok := JSGlobal(""); ok {
			t.Fatal("empty global name should not resolve")
		}

		r1 := SetMockGlobal("fwCoverObj", "first")
		r2 := SetMockGlobal("fwCoverObj", "second")
		if v, ok := JSGlobal("fwCoverObj"); !ok || v != "second" {
			t.Fatalf("got (%v, %v), want (second, true)", v, ok)
		}
		r2()
		r2() // idempotent
		if v, ok := JSGlobal("fwCoverObj"); !ok || v != "first" {
			t.Fatalf("after r2 got (%v, %v), want (first, true)", v, ok)
		}
		r1()
		if _, ok := JSGlobal("fwCoverObj"); ok {
			t.Fatal("expected fwCoverObj to be removed after r1")
		}

		if _, ok := Call(nil, "m"); ok {
			t.Fatal("Call on nil target should return false")
		}
		if _, ok := Call(map[string]func(...any) any{}, ""); ok {
			t.Fatal("Call with empty method should return false")
		}
		if _, ok := Call("not-callable", "m"); ok {
			t.Fatal("Call on plain string should return false")
		}
		m := map[string]func(...any) any{
			"add": func(args ...any) any {
				a, _ := ArgInt(args, 0)
				b, _ := ArgInt(args, 1)
				return a + b
			},
		}
		if got, ok := Call(m, "add", 3, 4); !ok || got != 7 {
			t.Fatalf("map Call got (%v, %v), want (7, true)", got, ok)
		}
	})

	t.Run("SafeFunc_and_ExposeFunc_guards_and_panics", func(t *testing.T) {
		// PanicError nil & non-error/non-string value.
		var nilPE *PanicError
		if nilPE.Error() != "" || nilPE.Unwrap() != nil {
			t.Fatalf("nil PanicError returned %q / %v", nilPE.Error(), nilPE.Unwrap())
		}
		intPE := recoverToPanicError(12345)
		if !strings.Contains(intPE.Error(), string(errcode.ConcPanic)) {
			t.Fatalf("got %q, want code %s", intPE.Error(), errcode.ConcPanic)
		}
		if intPE.Unwrap() != nil {
			t.Fatalf("expected nil unwrap for int panic, got %v", intPE.Unwrap())
		}
		if recoverToPanicError(nil) != nil {
			t.Fatal("recoverToPanicError(nil) should be nil")
		}
		if recoverToPanicError(intPE) != intPE {
			t.Fatal("recoverToPanicError should return existing *PanicError unchanged")
		}

		// SafeFunc with nil ctx and nil fn.
		//nolint:staticcheck // intentionally testing nil context guard
		cbNil, relNil := SafeFunc(nil, nil)
		if res := cbNil.(func(any, []any) any)(nil, nil); res != nil {
			t.Fatalf("nil SafeFunc returned %v, want nil", res)
		}
		relNil()

		// SafeFunc with already-disposed owner.
		ctx, owner := rx.NewRootContext(context.Background())
		var gotErr error
		owner.SetErrorHandler(func(err error) bool {
			gotErr = err
			return true
		})

		// Panic with sentinel error unwraps via errors.Is.
		sentinel := errors.New("boom")
		// Call through SafeFunc inside live owner.
		cb, rel := SafeFunc(ctx, func(_ any, args []any) any {
			panic(sentinel)
		})
		if res := cb.(func(any, []any) any)(nil, nil); res != nil {
			t.Fatalf("panicking SafeFunc returned %v, want nil", res)
		}
		if !errors.Is(gotErr, sentinel) {
			t.Fatalf("owner error got %v, want wrapping %v", gotErr, sentinel)
		}
		rel()
		// After release, callback must not execute.
		if res := cb.(func(any, []any) any)(nil, nil); res != nil {
			t.Fatalf("released SafeFunc returned %v, want nil", res)
		}

		// ExposeFunc guards.
		ExposeFunc(ctx, "", func([]any) any { return nil })()
		ExposeFunc(ctx, "fwCoverIgnored", nil)()
		//nolint:staticcheck // intentionally testing nil context guard
		relExp := ExposeFunc(nil, "fwCoverExposed", func(args []any) any {
			s, ok := ArgString(args, 0)
			if !ok {
				return "bad"
			}
			return "ok:" + s
		})
		g, ok := JSGlobal("fwCoverExposed")
		if !ok {
			t.Fatal("expected fwCoverExposed in mock globals")
		}
		if got := g.(func(any, []any) any)(nil, []any{"hi"}); got != "ok:hi" {
			t.Fatalf("got %v, want ok:hi", got)
		}
		if got := g.(func(any, []any) any)(nil, []any{99}); got != "bad" {
			t.Fatalf("got %v, want bad", got)
		}
		relExp()
		if _, ok := JSGlobal("fwCoverExposed"); ok {
			t.Fatal("expected fwCoverExposed to be deleted on release")
		}

		owner.Dispose()
		ExposeFunc(ctx, "fwCoverDisposed", func([]any) any { return 1 })()
		if _, ok := JSGlobal("fwCoverDisposed"); ok {
			t.Fatal("disposed owner must not register ExposeFunc")
		}
	})
}

func TestCoverCustomElementAndWidgetEdgeCases(t *testing.T) {
	t.Run("custom_element_context_and_edge_cases", func(t *testing.T) {
		var nilEl *TestCustomElement
		if nilEl.Context() == nil {
			t.Fatal("nil TestCustomElement.Context() returned nil")
		}
		nilEl.SetAttr("a", "b")
		if got := nilEl.Attr("a"); got != "" {
			t.Fatalf("nil Attr got %q, want empty", got)
		}
		if nilEl.Owner() != nil {
			t.Fatal("nil Owner should be nil")
		}
		nilEl.Disconnect()

		tag := coverCETag("fw-cover-ce-edge")
		var mountCtx context.Context
		err := DefineCustomElement(tag, CustomElementOptions{
			ObservedAttributes: []string{"  Title ", "title", "", "Count"},
			ShadowDOM:          true,
			ShadowMode:         "   ", // trims to empty -> defaults to "open"
		}, func(ctx context.Context, _ any, attrs func(string) rx.Read[string]) func() {
			mountCtx = ctx
			_ = attrs("title")
			return nil
		})
		if err != nil {
			t.Fatalf("DefineCustomElement failed: %v", err)
		}
		el, err := MountCustomElementForTest(tag, map[string]string{"  TITLE ": "hi", "": "skip", "extra": "v"})
		if err != nil {
			t.Fatalf("MountCustomElementForTest failed: %v", err)
		}
		t.Cleanup(el.Disconnect)

		if el.ShadowMode != "open" {
			t.Fatalf("ShadowMode got %q, want open", el.ShadowMode)
		}
		if el.Context() != mountCtx {
			t.Fatal("el.Context() did not match mount callback ctx")
		}
		if got := el.Attr("title"); got != "hi" {
			t.Fatalf("Attr(title) got %q, want hi", got)
		}
		if got := el.Attr("missing"); got != "" {
			t.Fatalf("Attr(missing) got %q, want empty", got)
		}
		el.SetAttr("   ", "ignored")
		el.SetAttr("dynamic", "one")
		if got := el.Attr("dynamic"); got != "one" {
			t.Fatalf("Attr(dynamic) got %q, want one", got)
		}
		el.Disconnect()
		// Updating after disconnect is a no-op.
		el.SetAttr("dynamic", "two")
		if got := el.Attr("dynamic"); got != "one" {
			t.Fatalf("Attr(dynamic) after disconnect got %q, want one", got)
		}
	})

	t.Run("widget_tag_and_context_helpers", func(t *testing.T) {
		var reported error
		node := Widget(context.Background(), WidgetConfig[int]{
			Tag: "script",
			OnError: func(err error) {
				reported = err
			},
		})
		code, ok := errcode.CodeOf(reported)
		if node == nil || !ok || code != errcode.SecUnsafeAttr {
			t.Fatalf("invalid widget tag got err %v (code=%q), want %s", reported, code, errcode.SecUnsafeAttr)
		}
		if isValidWidgetTag("") || isValidWidgetTag("1bad") || isValidWidgetTag("bad_tag") {
			t.Fatal("expected invalid widget tags to return false")
		}
		if !isValidWidgetTag("my-widget-2") {
			t.Fatal("expected my-widget-2 to be a valid widget tag")
		}

		// mergeWidgetContext with nil mountCtx falls back to renderCtx or background.
		rctx := WithScriptLoader(context.Background(), func(context.Context, ScriptPolicy) error { return nil })
		//nolint:staticcheck // intentionally testing nil guard
		if got := mergeWidgetContext(nil, rctx); got != rctx {
			t.Fatal("expected mergeWidgetContext(nil, rctx) to return rctx")
		}
		//nolint:staticcheck // intentionally testing nil guard
		if got := mergeWidgetContext(nil, nil); got == nil {
			t.Fatal("expected mergeWidgetContext(nil, nil) to return non-nil context")
		}
		// mergeWidgetContext inherits loader from renderCtx.
		mctx := mergeWidgetContext(context.Background(), rctx)
		if scriptLoaderFromContext(mctx) == nil {
			t.Fatal("expected merged context to inherit script loader")
		}

		// registerCleanup falls back to context.AfterFunc when no rx.Owner exists.
		cctx, cancel := context.WithCancel(context.Background())
		cleaned := make(chan struct{}, 1)
		registerCleanup(cctx, func() { cleaned <- struct{}{} })
		//nolint:staticcheck // intentionally testing nil guard
		registerCleanup(nil, nil)
		cancel()
		<-cleaned

		// Widget renders custom tags and ignores nil Attrs.
		customNode := Widget(context.Background(), WidgetConfig[int]{
			Name:  "panel",
			Tag:   "section",
			Attrs: []h.Item{nil, h.Attr("class", "box")},
		})
		if customNode == nil {
			t.Fatal("expected non-nil widget node for section tag")
		}
		canvasNode := Widget(context.Background(), WidgetConfig[int]{
			Tag: "canvas",
		})
		if canvasNode == nil {
			t.Fatal("expected non-nil widget node for canvas tag")
		}
	})
}

// coverCETagSeq makes custom element tags unique per test run, because the
// custom element registry is process-global and tests may run with -count > 1.
var coverCETagSeq atomic.Uint64

// coverCETag returns base with a unique numeric suffix.
func coverCETag(base string) string {
	return base + "-" + strconv.FormatUint(coverCETagSeq.Add(1), 10)
}
