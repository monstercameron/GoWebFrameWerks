package interop_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

type mockElHandle struct {
	connected bool
	rect      h.Rect
}

func (m *mockElHandle) Focus()                      {}
func (m *mockElHandle) Blur()                       {}
func (m *mockElHandle) ScrollIntoView(h.ScrollOpts) {}
func (m *mockElHandle) ShowModal()                  {}
func (m *mockElHandle) Close()                      {}
func (m *mockElHandle) Select()                     {}
func (m *mockElHandle) BoundingRect() h.Rect        { return m.rect }
func (m *mockElHandle) IsConnected() bool           { return m.connected }
func (m *mockElHandle) RawJS() (any, bool)          { return nil, false }

func mountElementNode(t *testing.T, ctx context.Context, node h.Node, handle view.ElementHandle) *view.ElementNode {
	t.Helper()
	el, ok := node.(*view.ElementNode)
	if !ok || el == nil {
		t.Fatalf("expected *view.ElementNode, got %T", node)
	}
	for _, item := range el.Items {
		if mh, ok := item.(view.MountHook); ok && mh.Fn != nil {
			mh.Fn(ctx, handle)
		}
	}
	return el
}

func hasAttr(el *view.ElementNode, name, want string) bool {
	for _, item := range el.Items {
		if a, ok := item.(view.Attr); ok && a.Name == name && a.Value == want {
			return true
		}
	}
	return false
}

func TestValidateScriptPolicy(t *testing.T) {
	tests := []struct {
		name    string
		policy  interop.ScriptPolicy
		wantErr bool
	}{
		{
			name:    "same_origin_root_relative",
			policy:  interop.ScriptPolicy{Src: "/static/chart.js"},
			wantErr: false,
		},
		{
			name:    "same_origin_dot_relative",
			policy:  interop.ScriptPolicy{Src: "./chart_widget.js", Module: true, Nonce: "abc123", Integrity: "sha384-xyz"},
			wantErr: false,
		},
		{
			name:    "same_origin_parent_relative",
			policy:  interop.ScriptPolicy{Src: "../vendor/chart.js"},
			wantErr: false,
		},
		{
			name:    "same_origin_plain_relative",
			policy:  interop.ScriptPolicy{Src: "assets/chart.js"},
			wantErr: false,
		},
		{
			name:    "empty_src_rejected",
			policy:  interop.ScriptPolicy{Src: "   "},
			wantErr: true,
		},
		{
			name:    "javascript_scheme_rejected",
			policy:  interop.ScriptPolicy{Src: "javascript:alert(1)"},
			wantErr: true,
		},
		{
			name:    "javascript_tab_obfuscated_rejected",
			policy:  interop.ScriptPolicy{Src: "java\tscript:alert(1)"},
			wantErr: true,
		},
		{
			name:    "data_scheme_rejected",
			policy:  interop.ScriptPolicy{Src: "data:text/javascript,alert(1)"},
			wantErr: true,
		},
		{
			name:    "vbscript_scheme_rejected",
			policy:  interop.ScriptPolicy{Src: "vbscript:msgbox(1)"},
			wantErr: true,
		},
		{
			name:    "blob_scheme_rejected",
			policy:  interop.ScriptPolicy{Src: "blob:https://example.com/1234"},
			wantErr: true,
		},
		{
			name:    "protocol_relative_rejected",
			policy:  interop.ScriptPolicy{Src: "//evil.com/x.js"},
			wantErr: true,
		},
		{
			name:    "backslash_relative_rejected",
			policy:  interop.ScriptPolicy{Src: `/\evil.com/x.js`},
			wantErr: true,
		},
		{
			name:    "http_scheme_rejected_even_if_allowlisted",
			policy:  interop.ScriptPolicy{Src: "http://cdn.example.com/chart.js", AllowedOrigins: []string{"http://cdn.example.com"}},
			wantErr: true,
		},
		{
			name:    "unlisted_https_origin_rejected",
			policy:  interop.ScriptPolicy{Src: "https://cdn.example.com/chart.js"},
			wantErr: true,
		},
		{
			name:    "wildcard_allowed_origin_rejected",
			policy:  interop.ScriptPolicy{Src: "https://evil.com/chart.js", AllowedOrigins: []string{"*"}},
			wantErr: true,
		},
		{
			name:    "userinfo_spoof_rejected",
			policy:  interop.ScriptPolicy{Src: "https://cdn.example.com@evil.com/chart.js", AllowedOrigins: []string{"https://cdn.example.com"}},
			wantErr: true,
		},
		{
			name:    "allowlisted_https_origin_allowed",
			policy:  interop.ScriptPolicy{Src: "https://cdn.example.com/v1/chart.js", AllowedOrigins: []string{"https://cdn.example.com"}},
			wantErr: false,
		},
		{
			name:    "allowlisted_https_case_and_default_port_normalized",
			policy:  interop.ScriptPolicy{Src: "https://CDN.EXAMPLE.COM:443/v1/chart.js", AllowedOrigins: []string{"https://cdn.example.com/"}},
			wantErr: false,
		},
		{
			name:    "allowlisted_https_port_mismatch_rejected",
			policy:  interop.ScriptPolicy{Src: "https://cdn.example.com:8443/chart.js", AllowedOrigins: []string{"https://cdn.example.com"}},
			wantErr: true,
		},
		{
			name:    "allowlisted_https_custom_port_allowed",
			policy:  interop.ScriptPolicy{Src: "https://cdn.example.com:8443/chart.js", AllowedOrigins: []string{"https://cdn.example.com:8443"}},
			wantErr: false,
		},
		{
			name:    "control_char_in_nonce_rejected",
			policy:  interop.ScriptPolicy{Src: "/chart.js", Nonce: "abc\ndef"},
			wantErr: true,
		},
		{
			name:    "fragment_only_rejected",
			policy:  interop.ScriptPolicy{Src: "#chart"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := interop.ValidateScriptPolicy(tc.policy)
			if tc.wantErr && err == nil {
				t.Fatalf("ValidateScriptPolicy(%+v) = nil, want error", tc.policy)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("ValidateScriptPolicy(%+v) unexpected error: %v", tc.policy, err)
			}
		})
	}
}

func TestLoadScriptValidationAndCustomLoader(t *testing.T) {
	called := 0
	var gotPolicy interop.ScriptPolicy
	ctx := interop.WithScriptLoader(context.Background(), func(_ context.Context, p interop.ScriptPolicy) error {
		called++
		gotPolicy = p
		return nil
	})

	// Invalid policy must fail before invoking the loader.
	if err := interop.LoadScript(ctx, interop.ScriptPolicy{Src: "javascript:alert(1)"}); err == nil {
		t.Fatal("expected error for javascript: src")
	}
	if called != 0 {
		t.Fatalf("loader called %d times on invalid policy, want 0", called)
	}

	wantPolicy := interop.ScriptPolicy{
		Src:            "https://cdn.example.com/chart.mjs",
		Module:         true,
		Integrity:      "sha384-abc",
		Nonce:          "nonce-42",
		AllowedOrigins: []string{"https://cdn.example.com"},
	}
	if err := interop.LoadScript(ctx, wantPolicy); err != nil {
		t.Fatalf("LoadScript unexpected error: %v", err)
	}
	if called != 1 {
		t.Fatalf("loader called %d times, want 1", called)
	}
	if gotPolicy.Src != wantPolicy.Src || !gotPolicy.Module || gotPolicy.Integrity != wantPolicy.Integrity || gotPolicy.Nonce != wantPolicy.Nonce {
		t.Fatalf("loader received %+v, want %+v", gotPolicy, wantPolicy)
	}

	// Canceled context must return ctx.Err() without invoking loader.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := interop.LoadScript(cctx, wantPolicy); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if called != 1 {
		t.Fatalf("loader called on canceled context: count=%d", called)
	}
}

func TestWidgetLifecycleMountUpdateEqualUnmount(t *testing.T) {
	type chartProps struct {
		Theme string
		Count int
	}

	type widgetInst struct {
		id      string
		updates []chartProps
	}

	ctx, owner := rx.NewRootContext(context.Background())

	var events []string
	ctx = interop.WithScriptLoader(ctx, func(_ context.Context, p interop.ScriptPolicy) error {
		events = append(events, "load:"+p.Src)
		return nil
	})

	// Use always-false signal equality to prove WidgetConfig.Equal cuts off redundant updates.
	propsSig := rx.NewEqual(chartProps{Theme: "dark", Count: 1}, func(_, _ chartProps) bool { return false })

	var mountedInst *widgetInst
	unmountCount := 0
	var unmountedTarget any

	node := interop.Widget(ctx, interop.WidgetConfig[chartProps]{
		Name: "telemetry-chart",
		Tag:  "canvas",
		Script: &interop.ScriptPolicy{
			Src: "./chart_widget.js",
		},
		Props: propsSig.Get,
		Equal: func(a, b chartProps) bool {
			return a.Theme == b.Theme && a.Count == b.Count
		},
		Attrs: []h.Item{
			h.TestID("chart-canvas"),
			h.Aria("label", "Telemetry chart"),
		},
		Mount: func(_ context.Context, el *h.ElRef, initial chartProps) (any, error) {
			if el == nil || !el.IsConnected() {
				t.Error("expected connected *h.ElRef in Mount")
			}
			events = append(events, "mount:"+initial.Theme)
			inst := &widgetInst{id: "inst-1"}
			mountedInst = inst
			return inst, nil
		},
		Update: func(inst any, next chartProps) {
			wi := inst.(*widgetInst)
			wi.updates = append(wi.updates, next)
			events = append(events, "update:"+next.Theme)
		},
		Unmount: func(inst any) {
			unmountCount++
			unmountedTarget = inst
			events = append(events, "unmount")
		},
	})

	el := mountElementNode(t, ctx, node, &mockElHandle{connected: true})
	if el.Tag != "canvas" {
		t.Fatalf("host tag = %q, want canvas", el.Tag)
	}
	if !hasAttr(el, "data-fw-widget", "telemetry-chart") {
		t.Fatal("missing data-fw-widget attribute")
	}
	if !hasAttr(el, "data-testid", "chart-canvas") {
		t.Fatal("missing data-testid attribute from Attrs")
	}

	if mountedInst == nil {
		t.Fatal("Mount was not invoked")
	}
	if len(mountedInst.updates) != 0 {
		t.Fatalf("expected 0 redundant Update calls on initial mount, got %d", len(mountedInst.updates))
	}
	if len(events) != 2 || events[0] != "load:./chart_widget.js" || events[1] != "mount:dark" {
		t.Fatalf("unexpected mount order: %v", events)
	}

	// Equal props must be skipped by WidgetConfig.Equal.
	propsSig.Set(chartProps{Theme: "dark", Count: 1})
	if len(mountedInst.updates) != 0 {
		t.Fatalf("expected Equal cutoff to skip update, got %+v", mountedInst.updates)
	}

	// Distinct props must invoke Update once.
	propsSig.Set(chartProps{Theme: "light", Count: 2})
	if len(mountedInst.updates) != 1 || mountedInst.updates[0] != (chartProps{Theme: "light", Count: 2}) {
		t.Fatalf("unexpected updates: %+v", mountedInst.updates)
	}

	// Disposing the owner must invoke Unmount exactly once.
	owner.Dispose()
	owner.Dispose()
	if unmountCount != 1 {
		t.Fatalf("unmountCount = %d, want 1", unmountCount)
	}
	if unmountedTarget != mountedInst {
		t.Fatalf("unmount received %v, want %v", unmountedTarget, mountedInst)
	}

	// Signal updates after disposal must not invoke Update.
	propsSig.Set(chartProps{Theme: "dark", Count: 3})
	if len(mountedInst.updates) != 1 {
		t.Fatalf("Update called after owner disposal: %+v", mountedInst.updates)
	}
}

func TestWidgetErrorHandlingAndTagValidation(t *testing.T) {
	t.Run("invalid_tag_rejected", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var gotErr error
		node := interop.Widget(ctx, interop.WidgetConfig[struct{}]{
			Tag: "script",
			OnError: func(err error) {
				gotErr = err
			},
		})
		if _, isNone := node.(view.NoneNode); !isNone {
			t.Fatalf("expected h.None() for blocked tag, got %T", node)
		}
		if code, ok := errcode.CodeOf(gotErr); !ok || code != errcode.SecUnsafeAttr {
			t.Fatalf("got error %v (code=%q), want %q", gotErr, code, errcode.SecUnsafeAttr)
		}
	})

	t.Run("invalid_script_policy_calls_OnError_and_skips_mount", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var gotErr error
		mountCalled := false
		unmountCalled := false

		node := interop.Widget(ctx, interop.WidgetConfig[struct{}]{
			Script: &interop.ScriptPolicy{Src: "https://evil.example/widget.js"},
			Mount: func(_ context.Context, _ *h.ElRef, _ struct{}) (any, error) {
				mountCalled = true
				return "inst", nil
			},
			Unmount: func(_ any) {
				unmountCalled = true
			},
			OnError: func(err error) {
				gotErr = err
			},
		})

		el := mountElementNode(t, ctx, node, &mockElHandle{connected: true})
		if el.Tag != "div" {
			t.Fatalf("default host tag = %q, want div", el.Tag)
		}
		if gotErr == nil {
			t.Fatal("expected OnError to receive script policy error")
		}
		if mountCalled {
			t.Fatal("Mount should not run after policy failure")
		}
		owner.Dispose()
		if unmountCalled {
			t.Fatal("Unmount should not run when Mount never succeeded")
		}
	})

	t.Run("mount_error_calls_OnError_and_skips_unmount", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		wantErr := errors.New("canvas context unavailable")
		var gotErr error
		unmountCalled := false

		node := interop.Widget(ctx, interop.WidgetConfig[int]{
			Mount: func(_ context.Context, _ *h.ElRef, _ int) (any, error) {
				return nil, wantErr
			},
			Unmount: func(_ any) {
				unmountCalled = true
			},
			OnError: func(err error) {
				gotErr = err
			},
		})
		mountElementNode(t, ctx, node, &mockElHandle{connected: true})
		if !errors.Is(gotErr, wantErr) {
			t.Fatalf("gotErr = %v, want %v", gotErr, wantErr)
		}
		owner.Dispose()
		if unmountCalled {
			t.Fatal("Unmount must not be called when Mount returned an error")
		}
	})

	t.Run("error_escalates_to_owner_when_OnError_nil", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var escalated error
		owner.SetErrorHandler(func(err error) bool {
			escalated = err
			return true
		})

		wantErr := errors.New("script 404")
		ctx = interop.WithScriptLoader(ctx, func(_ context.Context, _ interop.ScriptPolicy) error {
			return wantErr
		})

		node := interop.Widget(ctx, interop.WidgetConfig[int]{
			Script: &interop.ScriptPolicy{Src: "/missing.js"},
		})
		mountElementNode(t, ctx, node, &mockElHandle{connected: true})
		if !errors.Is(escalated, wantErr) {
			t.Fatalf("escalated = %v, want %v", escalated, wantErr)
		}
	})
}

type mockBridge struct {
	calls []string
}

func (b *mockBridge) Call(method string, args ...any) (any, bool) {
	b.calls = append(b.calls, method)
	if method == "ping" {
		return "pong", true
	}
	return nil, false
}

func TestJSGlobalAndCallMocks(t *testing.T) {
	bridge := &mockBridge{}
	restore := interop.SetMockGlobal("__FW_TEST_BRIDGE__", bridge)
	defer restore()

	got, ok := interop.JSGlobal("__FW_TEST_BRIDGE__")
	if !ok || got != bridge {
		t.Fatalf("JSGlobal returned (%v, %v), want (%v, true)", got, ok, bridge)
	}

	res, ok := interop.Call(got, "ping")
	if !ok || res != "pong" {
		t.Fatalf("Call(ping) returned (%v, %v), want (pong, true)", res, ok)
	}

	mapBridge := map[string]func(args ...any) any{
		"double": func(args ...any) any {
			return args[0].(int) * 2
		},
	}
	if v, ok := interop.Call(mapBridge, "double", 21); !ok || v != 42 {
		t.Fatalf("Call(double) returned (%v, %v), want (42, true)", v, ok)
	}

	restore()
	if _, ok := interop.JSGlobal("__FW_TEST_BRIDGE__"); ok {
		t.Fatal("expected global to be removed after restore")
	}
}
