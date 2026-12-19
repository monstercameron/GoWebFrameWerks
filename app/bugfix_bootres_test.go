//go:build !js || !wasm

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type bugfixBootResDTO struct {
	Name string `json:"name"`
}

type bugfixBootResCodec struct{}

func (bugfixBootResCodec) Marshal(v any) ([]byte, error)        { return json.Marshal(v) }
func (bugfixBootResCodec) Unmarshal(data []byte, dst any) error { return json.Unmarshal(data, dst) }

// bugfixBootResApp serves /r/{id} with a keyed, codec-bearing resource whose
// fetcher returns name(id) or fails when name returns an error.
func bugfixBootResApp(calls *atomic.Int32, opts func(id string) []rx.ResourceOption[bugfixBootResDTO], name func(id string) (string, error)) *app.App {
	mux := router.New()
	mux.Handle("/r/{id}", func(ctx context.Context, rc *router.Context) h.Node {
		id := rc.PeekPathValue("id")
		res := rx.NewResource(ctx, func(context.Context) (bugfixBootResDTO, error) {
			calls.Add(1)
			n, err := name(id)
			return bugfixBootResDTO{Name: n}, err
		}, opts(id)...)
		return h.Suspense(h.T("loading"), func(context.Context) h.Node {
			return h.Await(res, func(_ context.Context, v rx.Read[bugfixBootResDTO]) h.Node {
				return h.P(h.Attr("data-testid", "name"), h.T(v.Peek().Name))
			})
		})
	})
	return app.New(mux)
}

func bugfixBootResKeyed(id string) []rx.ResourceOption[bugfixBootResDTO] {
	return []rx.ResourceOption[bugfixBootResDTO]{
		rx.WithKey[bugfixBootResDTO]("item:" + id),
		rx.WithCodec[bugfixBootResDTO](bugfixBootResCodec{}),
	}
}

func bugfixBootResBoot(t *testing.T, a *app.App, path string) map[string]json.RawMessage {
	t.Helper()
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, path, nil))
	if err != nil {
		t.Fatalf("RenderToString(%q) error: %v", path, err)
	}
	var boot struct {
		Resources map[string]json.RawMessage `json:"resources"`
	}
	if err := json.Unmarshal(res.BootJSON, &boot); err != nil {
		t.Fatalf("unmarshal BootJSON: %v", err)
	}
	return boot.Resources
}

func TestBugfixBootResRoundTripFetchesOnce(t *testing.T) {
	var calls atomic.Int32
	a := bugfixBootResApp(&calls, bugfixBootResKeyed, func(id string) (string, error) { return "Ada-" + id, nil })
	env := testkit.New(t, testkit.WithApp(a))

	dom := env.HydrateSSR("/r/7")
	if got := dom.ByTestID("name").Text(); got != "Ada-7" {
		t.Fatalf("hydrated text got %q, want %q", got, "Ada-7")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("fetcher calls got %d, want 1 (SSR only, no client refetch)", got)
	}
	env.AssertNoLeaks()
}

func TestBugfixBootResNotEmitted(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name string
		opts func(id string) []rx.ResourceOption[bugfixBootResDTO]
		fn   func(id string) (string, error)
	}{
		{"failed_resource", bugfixBootResKeyed, func(string) (string, error) { return "", boom }},
		{"no_key", func(string) []rx.ResourceOption[bugfixBootResDTO] {
			return []rx.ResourceOption[bugfixBootResDTO]{rx.WithCodec[bugfixBootResDTO](bugfixBootResCodec{})}
		}, func(id string) (string, error) { return id, nil }},
		{"no_codec", func(id string) []rx.ResourceOption[bugfixBootResDTO] {
			return []rx.ResourceOption[bugfixBootResDTO]{rx.WithKey[bugfixBootResDTO]("item:" + id)}
		}, func(id string) (string, error) { return id, nil }},
		{"codec_rejects_value", func(id string) []rx.ResourceOption[bugfixBootResDTO] {
			return []rx.ResourceOption[bugfixBootResDTO]{
				rx.WithKey[bugfixBootResDTO]("item:" + id),
				rx.WithCodec[bugfixBootResDTO](bugfixBootResBadCodec{}),
			}
		}, func(id string) (string, error) { return id, nil }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			a := bugfixBootResApp(&calls, tc.opts, tc.fn)
			if got := bugfixBootResBoot(t, a, "/r/1"); len(got) != 0 {
				t.Fatalf("boot.resources got %v, want empty", got)
			}
		})
	}
}

type bugfixBootResBadCodec struct{ bugfixBootResCodec }

func (bugfixBootResBadCodec) Marshal(any) ([]byte, error) { return []byte("not json"), nil }

func TestBugfixBootResPayloadEscapedInDocument(t *testing.T) {
	var calls atomic.Int32
	evil := `</script><script>alert(1)</script>&"`
	a := bugfixBootResApp(&calls, bugfixBootResKeyed, func(string) (string, error) { return evil, nil })
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/r/1", nil))
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}
	if strings.Contains(res.HTML, "<script>alert(1)") || strings.Contains(res.HTML, "</script><script>") {
		t.Fatalf("document contains unescaped resource payload: %s", res.HTML)
	}
	if !strings.Contains(res.HTML, `</script>`) {
		t.Fatalf("document missing escaped payload in __fw_boot")
	}
}

// TestBugfixBootResConcurrentRequestsIsolated checks that simultaneous requests
// that share a resource key never see each other's payloads.
func TestBugfixBootResConcurrentRequestsIsolated(t *testing.T) {
	var calls atomic.Int32
	opts := func(string) []rx.ResourceOption[bugfixBootResDTO] {
		return []rx.ResourceOption[bugfixBootResDTO]{
			rx.WithKey[bugfixBootResDTO]("shared"),
			rx.WithCodec[bugfixBootResDTO](bugfixBootResCodec{}),
		}
	}
	a := bugfixBootResApp(&calls, opts, func(id string) (string, error) { return "v" + id, nil })

	const n = 8
	var wg sync.WaitGroup
	got := make([]map[string]json.RawMessage, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/r/"+strconv.Itoa(i), nil))
			if err != nil {
				return
			}
			var boot struct {
				Resources map[string]json.RawMessage `json:"resources"`
			}
			if json.Unmarshal(res.BootJSON, &boot) == nil {
				got[i] = boot.Resources
			}
		}()
	}
	wg.Wait()
	for i := range n {
		want := `{"name":"v` + strconv.Itoa(i) + `"}`
		if g := string(got[i]["shared"]); g != want {
			t.Errorf("request %d payload got %s, want %s", i, g, want)
		}
	}
}

type bugfixBootResFlushWriter struct {
	httptest.ResponseRecorder
	mu      sync.Mutex
	flushed chan struct{}
	once    sync.Once
}

func (w *bugfixBootResFlushWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseRecorder.Write(p)
}

func (w *bugfixBootResFlushWriter) Flush() { w.once.Do(func() { close(w.flushed) }) }

// TestBugfixBootResPendingNotEmittedWhileStreaming checks that a resource that has
// not resolved when the shell flushes contributes nothing to __fw_boot or data-fw-res.
func TestBugfixBootResPendingNotEmittedWhileStreaming(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	mux := router.New()
	mux.Handle("/p", func(ctx context.Context, _ *router.Context) h.Node {
		res := rx.NewResource(ctx, func(fctx context.Context) (bugfixBootResDTO, error) {
			<-fctx.Done()
			return bugfixBootResDTO{}, fctx.Err()
		}, bugfixBootResKeyed("p")...)
		return h.Suspense(h.T("loading"), func(context.Context) h.Node {
			return h.Await(res, func(_ context.Context, v rx.Read[bugfixBootResDTO]) h.Node {
				return h.P(h.T(v.Peek().Name))
			})
		})
	})
	a := app.New(mux)
	w := &bugfixBootResFlushWriter{ResponseRecorder: *httptest.NewRecorder(), flushed: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = a.RenderToStream(ctx, w, httptest.NewRequest(http.MethodGet, "/p", nil))
	}()
	<-w.flushed
	cancel()
	<-done

	w.mu.Lock()
	body := w.Body.String()
	w.mu.Unlock()
	if strings.Contains(body, "data-fw-res") || strings.Contains(body, `"item:p"`) {
		t.Fatalf("pending resource leaked into output: %s", body)
	}
}
