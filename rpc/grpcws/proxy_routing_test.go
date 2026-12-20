//go:build !js || !wasm

package grpcws

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestRoutedProxyAdmissionAndCompletion(t *testing.T) {
	var leftCalls, rightCalls, deniedCalls atomic.Int32
	backend := func(calls *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.Method != http.MethodPost {
				t.Errorf("got method %q, want POST", r.Method)
			}
			w.Header().Set("Grpc-Status", "0")
		}))
	}
	left, right, denied := backend(&leftCalls), backend(&rightCalls), backend(&deniedCalls)
	t.Cleanup(left.Close)
	t.Cleanup(right.Close)
	t.Cleanup(denied.Close)

	var completions atomic.Int32
	proxy := NewRoutedUpstreamProxy(denied.URL, &http.Client{},
		WithProxyRoutes(map[string]string{"/svc.Left/Call": left.URL, "/svc.Right/Call": right.URL}, true),
		WithProxyAdmission(func(ctx context.Context, call ProxyCall) error {
			if call.FullMethod == "/svc.Left/Call" {
				if got := call.Metadata["trace"][0]; got != "left" {
					t.Errorf("got metadata %q, want left", got)
				}
				if call.Deadline.IsZero() {
					t.Error("got zero deadline, want a deadline")
				}
			}
			return nil
		}, func(_ context.Context, _ ProxyCall, _ ProxyResult) { completions.Add(1) }),
	).(*UpstreamProxy)

	for _, method := range []string{"/svc.Left/Call", "/svc.Right/Call", "/svc.Unknown/Call"} {
		ctx, cancel := context.WithCancel(context.Background())
		ps := &proxyStream{id: 1, ctx: ctx, cancel: cancel, halfClosed: true, notifyCh: make(chan struct{}, 1)}
		open := OpenPayload{Method: method, DeadlineMs: 1000}
		if method == "/svc.Left/Call" {
			open.Metadata = Metadata{"trace": {"left"}}
		}
		var code Code
		proxy.forwardStream(ps, open, func(f Frame) error {
			if f.Type == FrameTrailers {
				tp, err := DecodeTrailersPayload(f.Payload)
				if err != nil {
					t.Error(err)
				} else {
					code = tp.Code
				}
			}
			return nil
		})
		cancel()
		if code != OK && method != "/svc.Unknown/Call" {
			t.Errorf("%s got status %v, want OK", method, code)
		}
		if method == "/svc.Unknown/Call" && code != Unimplemented {
			t.Errorf("got status %v, want Unimplemented", code)
		}
	}
	if got := leftCalls.Load(); got != 1 {
		t.Errorf("got left calls %d, want 1", got)
	}
	if got := rightCalls.Load(); got != 1 {
		t.Errorf("got right calls %d, want 1", got)
	}
	if got := deniedCalls.Load(); got != 0 {
		t.Errorf("got denied calls %d, want 0", got)
	}
	if got := completions.Load(); got != 3 {
		t.Errorf("got completions %d, want 3", got)
	}
}

func TestRoutedProxyAdmissionRejectsBeforeDial(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1) }))
	t.Cleanup(backend.Close)
	var result ProxyResult
	proxy := NewRoutedUpstreamProxy("", &http.Client{},
		WithProxyRoutes(map[string]string{"/svc/Call": backend.URL}, true),
		WithProxyAdmission(func(context.Context, ProxyCall) error { return NewStatus(PermissionDenied, "denied") },
			func(_ context.Context, _ ProxyCall, got ProxyResult) { result = got }),
	).(*UpstreamProxy)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps := &proxyStream{id: 1, ctx: ctx, cancel: cancel, halfClosed: true, notifyCh: make(chan struct{}, 1)}
	proxy.forwardStream(ps, OpenPayload{Method: "/svc/Call"}, func(f Frame) error {
		if f.Type == FrameTrailers {
			_, err := DecodeTrailersPayload(f.Payload)
			return err
		}
		return nil
	})
	if got := calls.Load(); got != 0 {
		t.Errorf("got upstream calls %d, want 0", got)
	}
	if result.Code != PermissionDenied {
		t.Errorf("got terminal status %v, want PermissionDenied", result.Code)
	}
	_ = io.EOF
}
