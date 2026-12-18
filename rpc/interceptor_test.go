//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientInterceptorOrderAndBothRegistrationAPIs(t *testing.T) {
	reg := NewRegistry()
	echo := Query[string, string](reg, "echo")
	Handle(reg, echo, func(_ context.Context, s string) (string, error) {
		return "ok:" + s, nil
	})

	var (
		mu    sync.Mutex
		order []string
	)
	record := func(step string) {
		mu.Lock()
		order = append(order, step)
		mu.Unlock()
	}

	inner := reg.HTTPHandler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("transport")
		inner.ServeHTTP(w, r)
	}))
	defer srv.Close()

	makeIC := func(name string) ClientInterceptor {
		return func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
			record(name + ":before")
			if req.Procedure != "echo" || req.Kind != "query" || req.Method != http.MethodPost {
				t.Errorf("%s saw unexpected request: %+v", name, req)
			}
			resp, err := next(ctx, req)
			record(name + ":after")
			return resp, err
		}
	}

	client := NewClient(WithClientInterceptor(makeIC("outer")))
	client.Use(makeIC("inner"))

	ctx := client.WithContext(WithBaseURL(context.Background(), srv.URL))
	got, err := echo.Call(ctx, "hello")
	if err != nil || got != "ok:hello" {
		t.Fatalf("echo.Call = (%q, %v), want (ok:hello, nil)", got, err)
	}

	wantOrder := []string{
		"outer:before",
		"inner:before",
		"transport",
		"inner:after",
		"outer:after",
	}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Fatalf("order = %v, want %v", order, wantOrder)
	}
}

func TestClientInterceptorHeaderAndAuthInjection(t *testing.T) {
	reg := NewRegistry()
	whoami := Query[struct{}, string](reg, "whoami")
	mutate := Action[string, string](reg, "mutate")
	Handle(reg, whoami, func(_ context.Context, _ struct{}) (string, error) {
		return "user", nil
	})
	Handle(reg, mutate, func(_ context.Context, s string) (string, error) {
		return "saved:" + s, nil
	})

	type seenHdrs struct {
		auth   string
		tenant string
		custom string
		build  string
		kind   string
	}
	var (
		mu   sync.Mutex
		seen []seenHdrs
	)

	inner := reg.HTTPHandler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, seenHdrs{
			auth:   r.Header.Get("Authorization"),
			tenant: r.Header.Get("X-Tenant"),
			custom: r.Header.Get("X-Custom"),
			build:  r.Header.Get(HeaderFWBuild),
			kind:   r.URL.Path,
		})
		mu.Unlock()
		inner.ServeHTTP(w, r)
	}))
	defer srv.Close()

	staticHdrs := map[string]string{
		"X-Tenant": "acme",
		"X-Custom": "v1",
	}
	client := NewClient(
		WithClientBuildVersion("build-42"),
		WithClientInterceptor(
			AuthHeaderInterceptor(func(ctx context.Context) string {
				if tok, ok := ctx.Value(struct{ k string }{"tok"}).(string); ok {
					return tok
				}
				return ""
			}),
			HeaderInterceptor(staticHdrs),
		),
	)
	// Mutating caller map after registration must not affect interceptor headers.
	staticHdrs["X-Tenant"] = "mutated"

	ctx := client.WithContext(WithBaseURL(context.Background(), srv.URL))

	// Without token: Authorization header omitted, static + build headers present.
	if _, err := whoami.Call(ctx, struct{}{}); err != nil {
		t.Fatalf("whoami failed: %v", err)
	}
	// With token: Authorization: Bearer secret-tok sent on Action too.
	authCtx := context.WithValue(ctx, struct{ k string }{"tok"}, "secret-tok")
	if got, err := mutate.Call(authCtx, "item"); err != nil || got != "saved:item" {
		t.Fatalf("mutate = (%q, %v), want (saved:item, nil)", got, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("seen = %d requests, want 2", len(seen))
	}
	if seen[0].auth != "" || seen[0].tenant != "acme" || seen[0].custom != "v1" || seen[0].build != "build-42" {
		t.Fatalf("request[0] headers unexpected: %+v", seen[0])
	}
	if seen[1].auth != "Bearer secret-tok" || seen[1].tenant != "acme" || seen[1].custom != "v1" || seen[1].build != "build-42" {
		t.Fatalf("request[1] headers unexpected: %+v", seen[1])
	}
}

func TestClientInterceptorShortCircuitInspectErrorWrapAndRetry(t *testing.T) {
	reg := NewRegistry()
	flaky := Query[string, string](reg, "flaky")
	Handle(reg, flaky, func(_ context.Context, s string) (string, error) {
		return "ok:" + s, nil
	})

	// 1. Short-circuit without hitting server.
	var serverHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit := serverHits.Add(1)
		if hit == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"FW-RPC-INTERNAL","message":"temp unavailable"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Resp-Tag", "from-server")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`"recovered"`))
	}))
	defer srv.Close()

	shortClient := NewClient(WithClientInterceptor(
		func(_ context.Context, _ *ClientRequest, _ ClientInvoker) (*ClientResponse, error) {
			return &ClientResponse{
				StatusCode: http.StatusOK,
				Headers:    map[string]string{"x-fw-build": "build-short"},
				Body:       []byte(`"from-cache"`),
			}, nil
		},
	))
	var sawBuildUpdate BuildUpdateInfo
	shortClient2 := NewClient(
		WithClientBuildVersion("build-local"),
		WithOnBuildUpdate(func(info BuildUpdateInfo) { sawBuildUpdate = info }),
		WithClientInterceptor(func(_ context.Context, _ *ClientRequest, _ ClientInvoker) (*ClientResponse, error) {
			return &ClientResponse{
				StatusCode: http.StatusOK,
				Headers:    map[string]string{"x-fw-build": "build-short"},
				Body:       []byte(`"from-cache"`),
			}, nil
		}),
	)

	ctx1 := shortClient.WithContext(WithBaseURL(context.Background(), srv.URL))
	got, err := flaky.Call(ctx1, "x")
	if err != nil || got != "from-cache" {
		t.Fatalf("short-circuit = (%q, %v), want (from-cache, nil)", got, err)
	}
	if serverHits.Load() != 0 {
		t.Fatalf("short-circuit hit server %d times", serverHits.Load())
	}

	ctx2 := shortClient2.WithContext(WithBaseURL(context.Background(), srv.URL))
	if _, err := flaky.Call(ctx2, "x"); err != nil {
		t.Fatalf("short-circuit build-skew call err: %v", err)
	}
	if sawBuildUpdate.ServerBuild != "build-short" || sawBuildUpdate.ClientBuild != "build-local" {
		t.Fatalf("expected build-skew detection on short-circuit response, got %+v", sawBuildUpdate)
	}

	// 2. Client-side retry and response header inspection.
	var inspectedTag string
	retryClient := NewClient(WithClientInterceptor(
		func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
			resp, err := next(ctx, req)
			if err == nil && resp != nil && resp.StatusCode == http.StatusServiceUnavailable {
				resp, err = next(ctx, req)
			}
			if resp != nil {
				inspectedTag = headerGetFold(resp.Headers, "X-Resp-Tag")
			}
			return resp, err
		},
	))
	ctx3 := retryClient.WithContext(WithBaseURL(context.Background(), srv.URL))
	got, err = flaky.Call(ctx3, "y")
	if err != nil || got != "recovered" {
		t.Fatalf("retry = (%q, %v), want (recovered, nil)", got, err)
	}
	if serverHits.Load() != 2 {
		t.Fatalf("retry hits = %d, want 2", serverHits.Load())
	}
	if inspectedTag != "from-server" {
		t.Fatalf("inspectedTag = %q, want from-server", inspectedTag)
	}

	// 3. Error wrapping.
	sentinel := errors.New("wrapped transport failure")
	wrapClient := NewClient(WithClientInterceptor(
		func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
			return nil, sentinel
		},
	))
	ctx4 := wrapClient.WithContext(WithBaseURL(context.Background(), srv.URL))
	if _, err := flaky.Call(ctx4, "z"); !errors.Is(err, sentinel) {
		t.Fatalf("error wrap = %v, want %v", err, sentinel)
	}
}

func TestClientInterceptorStreamHeadersAndRetry(t *testing.T) {
	reg := NewRegistry()
	ev := Stream[string, string](reg, "events")
	HandleStream(reg, ev, func(_ context.Context, _ string, w *StreamWriter[string]) error {
		return w.Send("hello-sse")
	})

	var (
		mu      sync.Mutex
		hits    int
		gotAuth string
		gotKind string
	)
	inner := reg.HTTPHandler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		h := hits
		gotAuth = r.Header.Get("Authorization")
		mu.Unlock()
		if h == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"code":"FW-RPC-INTERNAL","message":"retry"}`))
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer srv.Close()

	client := NewClient(
		WithClientInterceptor(
			func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
				mu.Lock()
				gotKind = req.Kind
				mu.Unlock()
				resp, err := next(ctx, req)
				if err == nil && resp != nil && resp.StatusCode == http.StatusBadGateway {
					resp, err = next(ctx, req)
				}
				return resp, err
			},
			AuthHeaderInterceptor(func(context.Context) string { return "stream-tok" }),
		),
	)

	ctx, cancel := context.WithTimeout(client.WithContext(WithBaseURL(context.Background(), srv.URL)), 2*time.Second)
	defer cancel()

	msgCh := make(chan string, 1)
	errCh := make(chan error, 1)
	ev.Subscribe(ctx, "in", func(m string) { msgCh <- m }, func(e error) { errCh <- e })

	select {
	case m := <-msgCh:
		if m != "hello-sse" {
			t.Fatalf("stream msg = %q, want hello-sse", m)
		}
	case e := <-errCh:
		t.Fatalf("unexpected stream error: %v", e)
	case <-ctx.Done():
		t.Fatalf("timed out waiting for stream message")
	}

	mu.Lock()
	defer mu.Unlock()
	if hits != 2 {
		t.Fatalf("stream hits = %d, want 2", hits)
	}
	if gotAuth != "Bearer stream-tok" {
		t.Fatalf("stream Authorization = %q, want Bearer stream-tok", gotAuth)
	}
	if gotKind != "stream" {
		t.Fatalf("stream Kind = %q, want stream", gotKind)
	}
}
