//go:build !js || !wasm

package rpc

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// bindingContract is one shared application contract used by every binding test.
type bindingContract struct {
	reg    *Registry
	query  *QueryDef[string, string]
	action *ActionDef[string, string]
	stream *StreamDef[string, string]
	upload *UploadDef[string]
	form   FormProc[string, string]
	cached *QueryDef[string, string]
}

func newBindingContract() *bindingContract {
	reg := NewRegistry()
	return &bindingContract{
		reg:    reg,
		query:  Query[string, string](reg, "tag.get", AllowGET()),
		action: Action[string, string](reg, "tag.set"),
		stream: Stream[string, string](reg, "tag.stream"),
		upload: UploadProc[string](reg, "tag.up"),
		cached: Query[string, string](reg, "tag.public", AllowGET(), PublicCacheable()),
		form:   DefineForm[string, string]("tag.form"),
	}
}

// boundServer is one independently configured server over a shared contract.
type boundServer struct {
	label string
	b     *Binding
	hits  atomic.Int32
	ts    *httptest.Server
}

// newBoundServer binds c to handlers that answer with label and a middleware
// that counts the calls this server dispatches, then activates and serves it.
func newBoundServer(t *testing.T, c *bindingContract, label string) *boundServer {
	t.Helper()
	s := &boundServer{label: label, b: NewBinding(c.reg)}
	WithMiddleware(s.b, func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			s.hits.Add(1)
			return next(ctx, call, in)
		}
	})
	echo := func(_ context.Context, in string) (string, error) { return label + ":" + in, nil }
	Handle(s.b, c.query, echo)
	Handle(s.b, c.cached, echo)
	Handle(s.b, c.action, echo)
	HandleStream(s.b, c.stream, func(_ context.Context, in string, w *StreamWriter[string]) error {
		return w.Send(label + ":" + in)
	})
	HandleUpload(s.b, c.upload, func(context.Context, UploadedFile) (string, error) { return label, nil })
	formHandler := BindForm(s.b, c.form,
		func(values map[string][]string) (string, error) { return strings.Join(values["v"], ","), nil },
		echo)
	s.b.Protect("tag.set", "tag.get")
	s.b.Activate()

	mux := http.NewServeMux()
	mux.Handle("/_fw/rpc/", s.b.HTTPHandler())
	mux.Handle("/_fw/batch", s.b.BatchHandler(BatchOptions{}))
	mux.Handle(c.form.Endpoint, formHandler)
	s.ts = httptest.NewServer(mux)
	t.Cleanup(s.ts.Close)
	return s
}

func postJSON(t *testing.T, url, accept, body string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return doBody(t, req)
}

func doBody(t *testing.T, req *http.Request) string {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: got status %d body %q, want 200", req.Method, req.URL.Path, resp.StatusCode, b)
	}
	return string(b)
}

func TestBindingServersDispatchThroughOwnSnapshot(t *testing.T) {
	c := newBindingContract()
	labels := []string{"a", "b"}
	servers := make([]*boundServer, len(labels))
	var wg sync.WaitGroup
	for i, label := range labels {
		wg.Add(1)
		go func() {
			defer wg.Done()
			servers[i] = newBoundServer(t, c, label)
		}()
	}
	wg.Wait()

	for _, s := range servers {
		t.Run(s.label, func(t *testing.T) {
			ctx := context.Background()
			want := s.label + ":x"
			before := s.hits.Load()

			cases := []struct {
				name string
				got  func() string
				want string
			}{
				{"http post", func() string { return postJSON(t, s.ts.URL+"/_fw/rpc/tag.set", "", `"x"`) }, `"` + want + `"`},
				{"http get", func() string {
					req, _ := http.NewRequest(http.MethodGet, s.ts.URL+"/_fw/rpc/tag.get?in=%22x%22", nil)
					return doBody(t, req)
				}, `"` + want + `"`},
				{"batch", func() string {
					return postJSON(t, s.ts.URL+"/_fw/batch", "", `[{"id":"1","procedure":"tag.get","input":"x"}]`)
				}, want},
				{"sse", func() string { return postJSON(t, s.ts.URL+"/_fw/rpc/tag.stream", "", `"x"`) }, want},
				{"invoke", func() string {
					got, err := Invoke[string, string](ctx, s.b, c.action, "x")
					if err != nil {
						t.Fatal(err)
					}
					return got
				}, want},
				{"ssr", func() string {
					got, err := c.query.Call(WithSSRDispatch(ctx, s.b, nil), "x")
					if err != nil {
						t.Fatal(err)
					}
					return got
				}, want},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					if got := tc.got(); !strings.Contains(got, tc.want) {
						t.Fatalf("got %q, want it to contain %q", got, tc.want)
					}
				})
			}

			t.Run("form", func(t *testing.T) {
				req, _ := http.NewRequest(http.MethodPost, s.ts.URL+c.form.Endpoint, strings.NewReader("v=x"))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Accept", "application/json")
				if got := doBody(t, req); !strings.Contains(got, want) {
					t.Fatalf("got %q, want it to contain %q", got, want)
				}
			})

			// post, get, batch, sse, invoke, ssr and form each ran this
			// server's middleware exactly once.
			if got, want := s.hits.Load()-before, int32(7); got != want {
				t.Fatalf("got %d middleware calls on this server, want %d", got, want)
			}
		})
	}

	t.Run("shared declarations unchanged", func(t *testing.T) {
		c.reg.mu.RLock()
		defer c.reg.mu.RUnlock()
		if got, want := len(c.reg.order), 5; got != want {
			t.Fatalf("got %d shared procedures, want %d", got, want)
		}
		if len(c.reg.middlewares) != 0 {
			t.Fatalf("got %d shared middlewares, want 0", len(c.reg.middlewares))
		}
		for _, name := range c.reg.order {
			m := c.reg.procs[name]
			if m.handler != nil || m.decode != nil || m.encode != nil || m.stream != nil || m.streamFactory != nil || m.reg != c.reg {
				t.Fatalf("shared procedure %s was written by binding", name)
			}
		}
		if _, ok := c.reg.procs["tag.form"]; ok {
			t.Fatal("form was registered on the shared contract")
		}
	})
}

func TestBindingRejections(t *testing.T) {
	echo := func(_ context.Context, in string) (string, error) { return in, nil }
	t.Run("foreign handler", func(t *testing.T) {
		c := newBindingContract()
		other := newBindingContract()
		b := NewBinding(c.reg)
		assertPanicCode(t, errcode.RPCUnregistered, func() { Handle(b, other.query, echo) })
		assertPanicCode(t, errcode.RPCUnregistered, func() { Handle(b, other.action, echo) })
	})
	t.Run("declared after binding", func(t *testing.T) {
		c := newBindingContract()
		b := NewBinding(c.reg)
		late := Query[string, string](c.reg, "tag.late")
		assertPanicCode(t, errcode.RPCUnregistered, func() { Handle(b, late, echo) })
	})
	t.Run("handler bound twice", func(t *testing.T) {
		c := newBindingContract()
		b := NewBinding(c.reg)
		Handle(b, c.query, echo)
		assertPanicCode(t, errcode.RPCDupName, func() { Handle(b, c.query, echo) })
		HandleStream(b, c.stream, func(context.Context, string, *StreamWriter[string]) error { return nil })
		assertPanicCode(t, errcode.RPCDupName, func() {
			HandleStream(b, c.stream, func(context.Context, string, *StreamWriter[string]) error { return nil })
		})
	})
	t.Run("duplicate form name", func(t *testing.T) {
		c := newBindingContract()
		b := NewBinding(c.reg)
		decode := func(map[string][]string) (string, error) { return "", nil }
		BindForm(b, c.form, decode, echo)
		assertPanicCode(t, errcode.RPCDupName, func() { BindForm(b, c.form, decode, echo) })
		clash := DefineForm[string, string]("tag.get")
		assertPanicCode(t, errcode.RPCDupName, func() { BindForm(b, clash, decode, echo) })
	})
	t.Run("protected public cacheable", func(t *testing.T) {
		c := newBindingContract()
		b := NewBinding(c.reg)
		assertPanicCode(t, errcode.RPCUnregistered, func() { b.Protect("tag.get", "tag.public") })
		if len(b.protected) != 0 {
			t.Fatalf("got %d protected after failed Protect, want 0", len(b.protected))
		}
		assertPanicCode(t, errcode.RPCUnregistered, func() { b.Protect("nope") })
		b.Protect("tag.get")
	})
	t.Run("mutation after activation", func(t *testing.T) {
		c := newBindingContract()
		b := NewBinding(c.reg)
		Handle(b, c.query, echo)
		Handle(b, c.cached, echo)
		Handle(b, c.action, echo)
		HandleStream(b, c.stream, func(context.Context, string, *StreamWriter[string]) error { return nil })
		HandleUpload(b, c.upload, func(context.Context, UploadedFile) (string, error) { return "", nil })
		b.Activate()
		b.Activate() // idempotent
		mw := func(next HandlerFunc) HandlerFunc { return next }
		assertPanicCode(t, errcode.RPCUnregistered, func() { WithMiddleware(b, mw) })
		assertPanicCode(t, errcode.RPCUnregistered, func() { b.Protect("tag.get") })
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			BindForm(b, c.form, func(map[string][]string) (string, error) { return "", nil }, echo)
		})
		assertPanicCode(t, errcode.RPCUnregistered, func() { Handle(b, c.query, echo) })
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			HandleUpload(b, c.upload, func(context.Context, UploadedFile) (string, error) { return "", nil })
		})
	})
	t.Run("handlers before activation", func(t *testing.T) {
		c := newBindingContract()
		b := NewBinding(c.reg)
		assertPanicCode(t, errcode.RPCUnregistered, func() { b.HTTPHandler() })
		assertPanicCode(t, errcode.RPCUnregistered, func() { b.BatchHandler(BatchOptions{}) })
	})
}

func TestBindingFailedActivationIsCleanAndRetryable(t *testing.T) {
	c := newBindingContract()
	b := NewBinding(c.reg)
	var mwCalls atomic.Int32
	WithMiddleware(b, func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			mwCalls.Add(1)
			return next(ctx, call, in)
		}
	})
	echo := func(_ context.Context, in string) (string, error) { return "ok:" + in, nil }
	Handle(b, c.query, echo)
	Handle(b, c.cached, echo)
	Handle(b, c.action, echo)
	HandleStream(b, c.stream, func(context.Context, string, *StreamWriter[string]) error { return nil })
	// The upload handler is missing.

	// The handler is built before activation; it must stay inert until then.
	serve := b.live.HTTPHandler()
	assertPanicCode(t, errcode.RPCUnregistered, b.Activate)

	if b.Active() {
		t.Fatal("binding is active after a failed Activate")
	}
	if names := b.RPCRegistry().RPCNames(); len(names) != 0 {
		t.Fatalf("got callable procedures %v after failed Activate, want none", names)
	}
	b.live.mu.RLock()
	nMW := len(b.live.middlewares)
	b.live.mu.RUnlock()
	if nMW != 0 {
		t.Fatalf("got %d callable middlewares after failed Activate, want 0", nMW)
	}
	if _, err := Invoke[string, string](context.Background(), b, c.action, "x"); err == nil {
		t.Fatal("Invoke succeeded on an unactivated binding")
	}
	rec := httptest.NewRecorder()
	serve.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/_fw/rpc/tag.set", strings.NewReader(`"x"`)))
	if rec.Code != http.StatusNotFound || mwCalls.Load() != 0 {
		t.Fatalf("got status %d and %d middleware calls, want 404 and 0", rec.Code, mwCalls.Load())
	}

	HandleUpload(b, c.upload, func(context.Context, UploadedFile) (string, error) { return "up", nil })
	b.Activate()
	got, err := Invoke[string, string](context.Background(), b, c.action, "x")
	if err != nil || got != "ok:x" || mwCalls.Load() != 1 {
		t.Fatalf("got (%q, %v) with %d middleware calls, want (ok:x, nil) with 1", got, err, mwCalls.Load())
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/tag.set", strings.NewReader(`"y"`))
	req.Header.Set("Content-Type", "application/json")
	serve.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ok:y") {
		t.Fatalf("got status %d body %q, want 200 containing ok:y", rec.Code, rec.Body.String())
	}
}

// TestBindingActivationRace dispatches through every entry point while Activate
// runs on several goroutines. It is race-free by design: the staged procedures
// are written only before Activate, under the binding mutex; Activate publishes
// them under the registry write lock, which every dispatch path takes for
// reading; and the Active flag is stored after that publication.
func TestBindingActivationRace(t *testing.T) {
	c := newBindingContract()
	b := NewBinding(c.reg)
	echo := func(_ context.Context, in string) (string, error) { return "ok:" + in, nil }
	WithMiddleware(b, func(next HandlerFunc) HandlerFunc { return next })
	Handle(b, c.query, echo)
	Handle(b, c.cached, echo)
	Handle(b, c.action, echo)
	HandleStream(b, c.stream, func(context.Context, string, *StreamWriter[string]) error { return nil })
	HandleUpload(b, c.upload, func(context.Context, UploadedFile) (string, error) { return "", nil })
	serve := b.live.HTTPHandler()

	const dispatchers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range dispatchers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ok := 0
			for ok < 20 {
				got, err := Invoke[string, string](context.Background(), b, c.action, "x")
				ssr, ssrErr := c.query.Call(WithSSRDispatch(context.Background(), b, nil), "x")
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/tag.set", strings.NewReader(`"x"`))
				req.Header.Set("Content-Type", "application/json")
				serve.ServeHTTP(rec, req)
				switch {
				case err == nil && ssrErr == nil && got == "ok:x" && ssr == "ok:x" && rec.Code == http.StatusOK:
					ok++
				case err != nil && ssrErr != nil && rec.Code == http.StatusNotFound:
					// Not yet published: nothing partial may be callable.
				case err == nil || ssrErr == nil || rec.Code == http.StatusOK:
					// Activation completed between the three calls.
				default:
					t.Errorf("got err=%v ssr=%v status=%d, want a consistent unpublished or published state", err, ssrErr, rec.Code)
					return
				}
			}
		}()
	}
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			b.Activate()
		}()
	}
	close(start)
	wg.Wait()
	if !b.Active() {
		t.Fatal("binding is not active after Activate")
	}
}
