//go:build !js || !wasm

package rendermodes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func postAuto(h http.Handler, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://app.example"+app.AutoEndpointPath, strings.NewReader(body))
	req.Host = "app.example"
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAutoEndpointRoundTripFromModeAutoSSR(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return app.Render(app.ModeAuto, "counter", func(_ context.Context) h.Node {
			return h.Form(
				h.Data(app.RenderActionAttr, "increment"),
				h.Button(h.Type("submit"), h.T("+1")),
			)
		})
	})

	ssrRec := doGet(app.New(mux).Handler(app.WithSSRMode(app.SSRBuffered), fixedNonce("autoRT1")), "/")
	if ssrRec.Code != http.StatusOK {
		t.Fatalf("SSR status = %v, want %v", ssrRec.Code, http.StatusOK)
	}
	ssrHTML := ssrRec.Body.String()
	assertStrictCSPScriptsAndStyles(t, ssrRec.Header().Get("Content-Security-Policy"), ssrHTML, "autoRT1")

	var component, action string
	for _, tag := range extractTags(ssrHTML, "div") {
		if m, ok := tag.attr(app.RenderModeAttr); ok && m == "auto" {
			component, _ = tag.attr(app.RenderComponentAttr)
		}
	}
	for _, tag := range extractTags(ssrHTML, "form") {
		if a, ok := tag.attr(app.RenderActionAttr); ok {
			action = a
		}
	}
	if component != "counter" || action != "increment" {
		t.Fatalf("extracted (component=%q, action=%q), want (\"counter\", \"increment\")", component, action)
	}

	autoHandler := app.NewAutoServerHandler(map[string]app.AutoHandlerFunc{
		"counter": func(_ context.Context, req app.AutoActionRequest) (h.Node, error) {
			return h.Div(
				h.Data("comp", req.Component),
				h.Data("act", req.Action),
				h.Span(h.T("count="+req.Values["step"])),
			), nil
		},
	})
	payload, err := json.Marshal(map[string]any{
		"component": component,
		"action":    action,
		"formData":  map[string]string{"step": "5"},
		"state":     "n=0",
	})
	if err != nil {
		t.Fatalf("marshal auto request: %v", err)
	}
	rec := postAuto(autoHandler, string(payload), map[string]string{
		"Origin":         "http://app.example",
		"Sec-Fetch-Site": "same-origin",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("auto POST status = %v, want %v (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/html; charset=utf-8")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want %q", cc, "no-store")
	}
	if xcto := rec.Header().Get("X-Content-Type-Options"); xcto != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want %q", xcto, "nosniff")
	}
	got := rec.Body.String()
	for _, want := range []string{`data-comp="counter"`, `data-act="increment"`, `<span>count=5</span>`} {
		if !strings.Contains(got, want) {
			t.Errorf("response %q missing %q", got, want)
		}
	}
}

func TestAutoEndpointMatrix(t *testing.T) {
	handlers := map[string]app.AutoHandlerFunc{
		"echo": func(_ context.Context, req app.AutoActionRequest) (h.Node, error) {
			var items []h.Item
			items = append(items, h.Data("action", req.Action), h.Data("state", req.State))
			if v, ok := req.Values["q"]; ok {
				items = append(items, h.P(h.T(v)))
			}
			if href, ok := req.Values["href"]; ok {
				items = append(items, h.A(h.Href(href), h.T("link")))
			}
			if raw, ok := req.Values["__proto__"]; ok {
				items = append(items, h.Data("proto", raw))
			}
			if c, ok := req.Values["constructor"]; ok {
				items = append(items, h.Data("ctor", c))
			}
			return h.Div(items...), nil
		},
		"empty": func(_ context.Context, _ app.AutoActionRequest) (h.Node, error) {
			return nil, nil
		},
		"boom": func(_ context.Context, _ app.AutoActionRequest) (h.Node, error) {
			return nil, errors.New("internal-secret-stacktrace")
		},
		"ignored-nil": nil,
		"": func(_ context.Context, _ app.AutoActionRequest) (h.Node, error) {
			return h.T("should-not-run"), nil
		},
	}
	srv := app.NewAutoServerHandler(handlers)
	// Mutating caller map after construction must not affect dispatch.
	delete(handlers, "echo")
	handlers["injected"] = func(_ context.Context, _ app.AutoActionRequest) (h.Node, error) {
		return h.T("injected"), nil
	}

	// Build exact MaxAutoRequestBytes valid payload.
	prefix := `{"component":"echo","action":"`
	suffix := `"}`
	exactBody := prefix + strings.Repeat("a", app.MaxAutoRequestBytes-len(prefix)-len(suffix)) + suffix
	if len(exactBody) != app.MaxAutoRequestBytes {
		t.Fatalf("exactBody len = %v, want %v", len(exactBody), app.MaxAutoRequestBytes)
	}
	// Trailing whitespace pushing a valid JSON object past MaxAutoRequestBytes.
	trailingOver := `{"component":"echo","action":"ok"}` + strings.Repeat(" ", app.MaxAutoRequestBytes)

	cases := []struct {
		name         string
		method       string
		body         string
		headers      map[string]string
		wantStatus   int
		wantAllow    string
		wantContains []string
		wantAbsent   []string
	}{
		// Valid actions.
		{
			name:         "valid_form_data",
			method:       http.MethodPost,
			body:         `{"component":"echo","action":"save","formData":{"q":"hello"},"state":"v=1"}`,
			headers:      map[string]string{"Origin": "http://app.example", "Sec-Fetch-Site": "same-origin"},
			wantStatus:   http.StatusOK,
			wantContains: []string{`data-action="save"`, `data-state="v=1"`, `<p>hello</p>`},
		},
		{
			name:         "valid_values_overrides_form_data",
			method:       http.MethodPost,
			body:         `{"component":"echo","action":"merge","formData":{"q":"fromForm"},"values":{"q":"fromValues"}}`,
			wantStatus:   http.StatusOK,
			wantContains: []string{`<p>fromValues</p>`},
			wantAbsent:   []string{`fromForm`},
		},
		{
			name:         "valid_component_whitespace_trimmed",
			method:       http.MethodPost,
			body:         `{"component":"  echo  ","action":"trim"}`,
			wantStatus:   http.StatusOK,
			wantContains: []string{`data-action="trim"`},
		},
		{
			name:       "valid_nil_node_returns_200_empty",
			method:     http.MethodPost,
			body:       `{"component":"empty","action":"noop"}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "valid_exact_max_body_bytes",
			method:     http.MethodPost,
			body:       exactBody,
			wantStatus: http.StatusOK,
		},
		// Unknown / missing components.
		{
			name:       "unknown_component_404",
			method:     http.MethodPost,
			body:       `{"component":"does-not-exist","action":"go"}`,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "unknown_injected_after_new_404",
			method:     http.MethodPost,
			body:       `{"component":"injected","action":"go"}`,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "unknown_case_sensitive_404",
			method:     http.MethodPost,
			body:       `{"component":"Echo","action":"go"}`,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "unknown_nil_handler_404",
			method:     http.MethodPost,
			body:       `{"component":"ignored-nil","action":"go"}`,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "missing_component_400",
			method:     http.MethodPost,
			body:       `{"action":"go"}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "whitespace_only_component_400",
			method:     http.MethodPost,
			body:       `{"component":"   ","action":"go"}`,
			wantStatus: http.StatusBadRequest,
		},
		// Oversized bodies.
		{
			name:       "oversized_by_one_byte_413",
			method:     http.MethodPost,
			body:       prefix + strings.Repeat("a", app.MaxAutoRequestBytes-len(prefix)-len(suffix)+1) + suffix,
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		{
			name:       "oversized_form_data_value_413",
			method:     http.MethodPost,
			body:       `{"component":"echo","formData":{"q":"` + strings.Repeat("z", app.MaxAutoRequestBytes) + `"}}`,
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		{
			name:       "oversized_trailing_whitespace_413",
			method:     http.MethodPost,
			body:       trailingOver,
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		// Wrong HTTP methods.
		{name: "method_get_405", method: http.MethodGet, wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodPost},
		{name: "method_head_405", method: http.MethodHead, wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodPost},
		{name: "method_put_405", method: http.MethodPut, wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodPost},
		{name: "method_delete_405", method: http.MethodDelete, wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodPost},
		{name: "method_patch_405", method: http.MethodPatch, wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodPost},
		// CSRF enforcement.
		{
			name:       "csrf_cross_site_403",
			method:     http.MethodPost,
			body:       `{"component":"echo"}`,
			headers:    map[string]string{"Sec-Fetch-Site": "cross-site"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "csrf_mismatched_origin_403",
			method:     http.MethodPost,
			body:       `{"component":"echo"}`,
			headers:    map[string]string{"Origin": "https://attacker.example"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "csrf_null_origin_403",
			method:     http.MethodPost,
			body:       `{"component":"echo"}`,
			headers:    map[string]string{"Origin": "null"},
			wantStatus: http.StatusForbidden,
		},
		// Hostile formData & malformed JSON.
		{
			name:         "hostile_xss_and_javascript_url_sanitized",
			method:       http.MethodPost,
			body:         `{"component":"echo","action":"x","formData":{"q":"<script>alert(1)</script>","href":"javascript:alert(1)"}}`,
			wantStatus:   http.StatusOK,
			wantContains: []string{`&lt;script&gt;alert(1)&lt;/script&gt;`},
			wantAbsent:   []string{`<script>alert(1)</script>`, `javascript:alert(1)`},
		},
		{
			name:         "hostile_proto_pollution_keys_safe",
			method:       http.MethodPost,
			body:         `{"component":"echo","formData":{"__proto__":"polluted","constructor":"bad","prototype":"x"}}`,
			wantStatus:   http.StatusOK,
			wantContains: []string{`data-proto="polluted"`, `data-ctor="bad"`},
		},
		{
			name:         "hostile_null_and_bidi_chars_escaped",
			method:       http.MethodPost,
			body:         `{"component":"echo","formData":{"q":"a\u0000b\u202ec\r\n<b>"}}`,
			wantStatus:   http.StatusOK,
			wantContains: []string{`&lt;b&gt;`},
			wantAbsent:   []string{`<b>`},
		},
		{
			name:       "hostile_form_data_array_type_confusion_400",
			method:     http.MethodPost,
			body:       `{"component":"echo","formData":["a","b"]}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "hostile_form_data_number_value_400",
			method:     http.MethodPost,
			body:       `{"component":"echo","formData":{"q":123}}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "hostile_form_data_nested_object_400",
			method:     http.MethodPost,
			body:       `{"component":"echo","formData":{"q":{"nested":true}}}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "hostile_empty_body_400",
			method:     http.MethodPost,
			body:       ``,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "hostile_trailing_json_400",
			method:     http.MethodPost,
			body:       `{"component":"echo"}{"component":"boom"}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "hostile_handler_error_500_no_leak",
			method:     http.MethodPost,
			body:       `{"component":"boom","action":"go"}`,
			wantStatus: http.StatusInternalServerError,
			wantAbsent: []string{"internal-secret-stacktrace"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://app.example"+app.AutoEndpointPath, strings.NewReader(tc.body))
			req.Host = "app.example"
			if tc.method == http.MethodPost {
				req.Header.Set("Content-Type", "application/json")
			}
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %v, want %v (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantAllow != "" && rec.Header().Get("Allow") != tc.wantAllow {
				t.Errorf("Allow = %q, want %q", rec.Header().Get("Allow"), tc.wantAllow)
			}
			respBody := rec.Body.String()
			for _, w := range tc.wantContains {
				if !strings.Contains(respBody, w) {
					t.Errorf("body %q missing %q", respBody, w)
				}
			}
			for _, bad := range tc.wantAbsent {
				if strings.Contains(respBody, bad) {
					t.Errorf("body %q unexpectedly contained %q", respBody, bad)
				}
			}
		})
	}
}

func TestAutoBridgeHandlerCachingAndMethods(t *testing.T) {
	bh := app.AutoBridgeHandler()

	recGet := doGet(bh, app.AutoBridgePath)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET status = %v, want %v", recGet.Code, http.StatusOK)
	}
	if recGet.Body.String() != app.AutoBridgeScript {
		t.Fatal("AutoBridgeHandler body != app.AutoBridgeScript")
	}
	if ct := recGet.Header().Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Errorf("Content-Type = %q, want %q", ct, "application/javascript; charset=utf-8")
	}
	etag := recGet.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag header")
	}

	cases := []struct {
		name       string
		method     string
		inm        string
		wantStatus int
		wantLen    int
	}{
		{name: "conditional_exact_etag", method: http.MethodGet, inm: etag, wantStatus: http.StatusNotModified, wantLen: 0},
		{name: "conditional_weak_etag", method: http.MethodGet, inm: "W/" + etag, wantStatus: http.StatusNotModified, wantLen: 0},
		{name: "conditional_mismatch", method: http.MethodGet, inm: `"other"`, wantStatus: http.StatusOK, wantLen: len(app.AutoBridgeScript)},
		{name: "head_ok_empty", method: http.MethodHead, wantStatus: http.StatusOK, wantLen: 0},
		{name: "post_rejected_405", method: http.MethodPost, wantStatus: http.StatusMethodNotAllowed, wantLen: len("Method Not Allowed\n")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, app.AutoBridgePath, nil)
			if tc.inm != "" {
				req.Header.Set("If-None-Match", tc.inm)
			}
			rec := httptest.NewRecorder()
			bh.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %v, want %v", rec.Code, tc.wantStatus)
			}
			if rec.Body.Len() != tc.wantLen {
				t.Errorf("body len = %v, want %v", rec.Body.Len(), tc.wantLen)
			}
			if tc.wantStatus == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("Allow = %q, want %q", rec.Header().Get("Allow"), "GET, HEAD")
			}
		})
	}
}
