//go:build !js || !wasm

package rpcssr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type profileDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error)        { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, dst any) error { return json.Unmarshal(data, dst) }

func TestSSRBootReplayQueryNotRefetchedOnHydrate(t *testing.T) {
	t.Run("router_loaded_query_via_testkit_hydrate_no_refetch", func(t *testing.T) {
		t.Skip("BUG: testkit.HydrateSSR and app_wasm.go call SetBootData without SetCodec so router.Loaded refetches RPC query on hydrate (testkit/hydrate.go:238)")

		var serverCalls atomic.Int32
		reg := rpc.NewRegistry()
		getProfile := rpc.Query[string, profileDTO](reg, "profile.get")
		rpc.Handle(reg, getProfile, func(_ context.Context, id string) (profileDTO, error) {
			serverCalls.Add(1)
			return profileDTO{ID: id, Name: "Ada-" + id}, nil
		})

		mux := router.New()
		mux.Handle("/users/{id}", router.Loaded(
			func(ctx context.Context, rc *router.Context) (profileDTO, error) {
				return getProfile.Call(ctx, rc.PathValue("id"))
			},
			func(_ context.Context, _ *router.Context, data rx.Read[profileDTO]) h.Node {
				return h.Div(h.Attr("data-testid", "name"), h.BindText(func(tr *rx.Track) string {
					return data.Get(tr).Name
				}))
			},
		))

		a := app.New(mux, app.WithRPC(reg))
		env := testkit.New(t, testkit.WithApp(a))
		testkit.MockQuery(env, getProfile, func(_ context.Context, id string) (profileDTO, error) {
			serverCalls.Add(1)
			return profileDTO{ID: id, Name: "Ada-" + id}, nil
		})

		dom := env.HydrateSSR("/users/7")
		if got := dom.ByTestID("name").Text(); got != "Ada-7" {
			t.Fatalf("hydrated text got %q, want %q", got, "Ada-7")
		}
		if got := serverCalls.Load(); got != 1 {
			t.Fatalf("profile.get calls got %d, want 1 (SSR only, 0 client refetch)", got)
		}
		env.AssertNoLeaks()
	})

	t.Run("router_loaded_query_with_codec_replays_boot_zero_refetch", func(t *testing.T) {
		var ssrCalls, clientCalls atomic.Int32
		reg := rpc.NewRegistry()
		getProfile := rpc.Query[string, profileDTO](reg, "profile.get")
		rpc.Handle(reg, getProfile, func(_ context.Context, id string) (profileDTO, error) {
			ssrCalls.Add(1)
			return profileDTO{ID: id, Name: "Grace-" + id}, nil
		})

		mux := router.New()
		mux.Handle("/users/{id}", router.Loaded(
			func(ctx context.Context, rc *router.Context) (profileDTO, error) {
				return getProfile.Call(ctx, rc.PathValue("id"))
			},
			func(_ context.Context, _ *router.Context, data rx.Read[profileDTO]) h.Node {
				return h.Div(h.Attr("data-testid", "name"), h.T(data.Peek().Name))
			},
		))

		a := app.New(mux, app.WithRPC(reg))
		res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/users/42", nil))
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		if res.Status != http.StatusOK {
			t.Fatalf("SSR status got %d, want %d", res.Status, http.StatusOK)
		}
		if !strings.Contains(res.HTML, "Grace-42") {
			t.Fatalf("SSR HTML missing resolved query output: %s", res.HTML)
		}

		var boot struct {
			Route struct {
				Loaders map[string]json.RawMessage `json:"loaders"`
			} `json:"route"`
		}
		if err := json.Unmarshal(res.BootJSON, &boot); err != nil {
			t.Fatalf("unmarshal BootJSON: %v", err)
		}
		if len(boot.Route.Loaders) != 1 {
			t.Fatalf("boot.route.loaders len got %d, want 1", len(boot.Route.Loaders))
		}

		loaderBoot := make(map[string][]byte, len(boot.Route.Loaders))
		for k, v := range boot.Route.Loaders {
			loaderBoot[k] = v
		}

		clientCtx, clientOwner := rx.NewRootContext(context.Background())
		t.Cleanup(clientOwner.Dispose)
		clientCtx = rpc.WithTransport(clientCtx, func(context.Context, string, rpc.ProcedureKind, rpc.Codec, any, any) error {
			clientCalls.Add(1)
			return errors.New("unexpected client refetch")
		})
		matchRes, err := mux.Resolve(clientCtx, "/users/42")
		if err != nil {
			t.Fatalf("client Resolve error: %v", err)
		}
		matchRes.Context.SetCodec(jsonCodec{})
		matchRes.Context.SetBootData(loaderBoot)
		clientCtx = router.WithContext(clientCtx, matchRes.Context)

		node, err := matchRes.Render(clientCtx)
		if err != nil {
			t.Fatalf("client Render error: %v", err)
		}
		if node == nil {
			t.Fatal("client Render returned nil node")
		}
		if got := ssrCalls.Load(); got != 1 {
			t.Fatalf("SSR calls got %d, want 1", got)
		}
		if got := clientCalls.Load(); got != 0 {
			t.Fatalf("client refetch calls got %d, want 0", got)
		}
		htmlOut := app.RenderNodeSSR(clientCtx, node, nil, nil, nil)
		if !strings.Contains(htmlOut, "Grace-42") {
			t.Fatalf("hydrated node HTML got %q, want substring %q", htmlOut, "Grace-42")
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("ssr_resolved_resource_emitted_in_boot_json", func(t *testing.T) {
		t.Skip("BUG: buildBootJSON hardcodes empty Resources map so rx.Resource resolved via rpc.Query during SSR is not emitted for boot replay (app/ssr.go:1429)")

		reg := rpc.NewRegistry()
		getProfile := rpc.Query[string, profileDTO](reg, "profile.get")
		rpc.Handle(reg, getProfile, func(_ context.Context, id string) (profileDTO, error) {
			return profileDTO{ID: id, Name: "Linus-" + id}, nil
		})

		mux := router.New()
		mux.Handle("/res/{id}", func(ctx context.Context, rc *router.Context) h.Node {
			id := rc.PathValue("id")
			res := getProfile.Resource(
				ctx,
				func(*rx.Track) string { return id },
				rx.WithKey[profileDTO]("profile:"+id),
				rx.WithCodec[profileDTO](jsonCodec{}),
			)
			return h.Suspense(h.T("loading"), func(context.Context) h.Node {
				return h.Await(res, func(_ context.Context, v rx.Read[profileDTO]) h.Node {
					return h.P(h.T(v.Peek().Name))
				})
			})
		})

		a := app.New(mux, app.WithRPC(reg))
		res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/res/9", nil))
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		var boot struct {
			Resources map[string]json.RawMessage `json:"resources"`
		}
		if err := json.Unmarshal(res.BootJSON, &boot); err != nil {
			t.Fatalf("unmarshal BootJSON: %v", err)
		}
		if _, ok := boot.Resources["profile:9"]; !ok {
			t.Fatalf("boot.resources missing %q; got %v", "profile:9", boot.Resources)
		}
	})

	t.Run("streaming_ssr_resolved_resource_emitted_as_data_fw_res", func(t *testing.T) {
		t.Skip("BUG: awaitSuspenseChunk never populates chunkOutcome.res so streamed Suspense chunks never emit data-fw-res scripts (app/stream.go:413)")

		gate := make(chan struct{})
		reg := rpc.NewRegistry()
		getProfile := rpc.Query[string, profileDTO](reg, "profile.get")
		rpc.Handle(reg, getProfile, func(ctx context.Context, id string) (profileDTO, error) {
			select {
			case <-gate:
				return profileDTO{ID: id, Name: "Barbara-" + id}, nil
			case <-ctx.Done():
				return profileDTO{}, ctx.Err()
			}
		})

		mux := router.New()
		mux.Handle("/stream-res/{id}", func(ctx context.Context, rc *router.Context) h.Node {
			id := rc.PathValue("id")
			res := getProfile.Resource(
				ctx,
				func(*rx.Track) string { return id },
				rx.WithKey[profileDTO]("profile:"+id),
				rx.WithCodec[profileDTO](jsonCodec{}),
			)
			return h.Suspense(h.T("loading"), func(context.Context) h.Node {
				return h.Await(res, func(_ context.Context, v rx.Read[profileDTO]) h.Node {
					return h.P(h.T(v.Peek().Name))
				})
			})
		})

		a := app.New(mux, app.WithRPC(reg))
		rec := newFlushRecorder()
		errCh := make(chan error, 1)
		go func() {
			errCh <- a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/stream-res/3", nil))
		}()

		waitChan(t, rec.chunks, "initial shell flush")
		close(gate)
		if err := waitChan(t, errCh, "RenderToStream completion"); err != nil {
			t.Fatalf("RenderToStream error: %v", err)
		}

		body := rec.body()
		if !strings.Contains(body, `data-fw-res="profile:3"`) {
			t.Fatalf("streamed output missing data-fw-res script for profile:3; body=%s", body)
		}
	})
}

func TestSSRMiddlewareActionGuardAndHeaderFlushBoundary(t *testing.T) {
	t.Run("middleware_order_matches_across_ssr_and_http", func(t *testing.T) {
		var mu sync.Mutex
		var trace []string
		record := func(s string) {
			mu.Lock()
			trace = append(trace, s)
			mu.Unlock()
		}

		reg := rpc.NewRegistry()
		rpc.WithMiddleware(reg,
			func(next rpc.HandlerFunc) rpc.HandlerFunc {
				return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
					mode := "http"
					if call.IsSSR {
						mode = "ssr"
					}
					record("mw1:pre:" + mode)
					out, err := next(ctx, call, in)
					record("mw1:post:" + mode)
					return out, err
				}
			},
			func(next rpc.HandlerFunc) rpc.HandlerFunc {
				return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
					record("mw2:pre")
					out, err := next(ctx, call, in)
					record("mw2:post")
					return out, err
				}
			},
		)

		echo := rpc.Query[string, string](reg, "echo.get")
		rpc.Handle(reg, echo, func(_ context.Context, in string) (string, error) {
			record("handler:" + in)
			return "ok:" + in, nil
		})

		mux := router.New()
		mux.Handle("/mw", router.Loaded(
			func(ctx context.Context, _ *router.Context) (string, error) {
				return echo.Call(ctx, "ssr-val")
			},
			func(_ context.Context, _ *router.Context, v rx.Read[string]) h.Node {
				return h.P(h.T(v.Peek()))
			},
		))

		a := app.New(mux, app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler(app.WithSSRMode(app.SSRBuffered)))
		t.Cleanup(srv.Close)

		resp, err := srv.Client().Get(srv.URL + "/mw")
		if err != nil {
			t.Fatalf("SSR GET error: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("SSR status got %d, want %d", resp.StatusCode, http.StatusOK)
		}

		clientCtx := rpc.WithBaseURL(context.Background(), srv.URL)
		clientCtx = rpc.WithHTTPClient(clientCtx, srv.Client())
		got, err := echo.Call(clientCtx, "http-val")
		if err != nil {
			t.Fatalf("HTTP echo.Call error: %v", err)
		}
		if got != "ok:http-val" {
			t.Fatalf("HTTP echo.Call got %q, want %q", got, "ok:http-val")
		}

		want := []string{
			"mw1:pre:ssr", "mw2:pre", "handler:ssr-val", "mw2:post", "mw1:post:ssr",
			"mw1:pre:http", "mw2:pre", "handler:http-val", "mw2:post", "mw1:post:http",
		}
		mu.Lock()
		gotTrace := append([]string(nil), trace...)
		mu.Unlock()
		if !reflect.DeepEqual(gotTrace, want) {
			t.Fatalf("middleware trace got %v, want %v", gotTrace, want)
		}
	})

	t.Run("action_call_during_ssr_get_rejected", func(t *testing.T) {
		var actionCalled atomic.Bool
		var gotErr error

		reg := rpc.NewRegistry()
		mutate := rpc.Action[string, string](reg, "items.mutate")
		rpc.Handle(reg, mutate, func(_ context.Context, in string) (string, error) {
			actionCalled.Store(true)
			return in, nil
		})

		mux := router.New()
		mux.Handle("/action-ssr", func(ctx context.Context, _ *router.Context) h.Node {
			_, gotErr = mutate.Call(ctx, "boom")
			return h.P(h.T("done"))
		})

		a := app.New(mux, app.WithRPC(reg))
		res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/action-ssr", nil))
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		if res.Status != http.StatusOK {
			t.Fatalf("status got %d, want %d", res.Status, http.StatusOK)
		}
		if actionCalled.Load() {
			t.Fatal("rpc.Action handler must not execute during SSR GET")
		}
		code, ok := errcode.CodeOf(gotErr)
		if !ok || code != errcode.RPCActionInSSR {
			t.Fatalf("Action.Call in SSR error got %v (code=%q), want %q", gotErr, code, errcode.RPCActionInSSR)
		}
	})

	t.Run("cookie_and_header_flush_boundary_in_streaming_ssr", func(t *testing.T) {
		gate := make(chan struct{})
		lateErrCh := make(chan []error, 1)

		reg := rpc.NewRegistry()
		shellQ := rpc.Query[string, string](reg, "shell.hdr")
		lateQ := rpc.Query[string, string](reg, "late.hdr")

		rpc.Handle(reg, shellQ, func(ctx context.Context, _ string) (string, error) {
			if err := rpc.ResponseHeader(ctx, "X-SSR-Pre", "yes"); err != nil {
				return "", err
			}
			if err := rpc.SetCookie(ctx, &http.Cookie{Name: "sid", Value: "abc"}); err != nil {
				return "", err
			}
			return "shell-ok", nil
		})
		rpc.Handle(reg, lateQ, func(ctx context.Context, _ string) (string, error) {
			select {
			case <-gate:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			cErr := rpc.SetCookie(ctx, &http.Cookie{Name: "late", Value: "nope"})
			hErr := rpc.ResponseHeader(ctx, "X-SSR-Late", "nope")
			lateErrCh <- []error{cErr, hErr}
			return "late-ok", nil
		})

		mux := router.New()
		mux.Handle("/hdrs", router.Loaded(
			func(ctx context.Context, _ *router.Context) (string, error) {
				return shellQ.Call(ctx, "")
			},
			func(ctx context.Context, _ *router.Context, shell rx.Read[string]) h.Node {
				res := lateQ.Resource(ctx, func(*rx.Track) string { return "" })
				return h.Div(
					h.P(h.T(shell.Peek())),
					h.Suspense(h.Span(h.T("loading-late")), func(context.Context) h.Node {
						return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
							return h.Span(h.T(v.Peek()))
						})
					}),
				)
			},
		))

		a := app.New(mux, app.WithRPC(reg))
		rec := newFlushRecorder()
		errCh := make(chan error, 1)
		go func() {
			errCh <- a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/hdrs", nil))
		}()

		waitChan(t, rec.chunks, "shell flush before late query")
		if got := rec.Header().Get("X-SSR-Pre"); got != "yes" {
			t.Fatalf("X-SSR-Pre header got %q, want %q", got, "yes")
		}
		if got := rec.Header().Get("Set-Cookie"); !strings.Contains(got, "sid=abc") || !strings.Contains(got, "HttpOnly") {
			t.Fatalf("Set-Cookie header got %q, want sid=abc with HttpOnly", got)
		}

		close(gate)
		lateErrs := waitChan(t, lateErrCh, "late query header errors")
		if err := waitChan(t, errCh, "RenderToStream completion"); err != nil {
			t.Fatalf("RenderToStream error: %v", err)
		}

		for i, le := range lateErrs {
			code, ok := errcode.CodeOf(le)
			if !ok || code != errcode.SSRHeadersFlushed {
				t.Fatalf("late call[%d] err got %v (code=%q), want %q", i, le, code, errcode.SSRHeadersFlushed)
			}
		}
		if got := rec.Header().Get("X-SSR-Late"); got != "" {
			t.Fatalf("X-SSR-Late header should not be set after flush, got %q", got)
		}
		assertNoGoroutineLeaks(t)
	})
}
