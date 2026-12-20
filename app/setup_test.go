//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestWithProvideAndWithSetupAcrossGuardLoaderLayoutPageSSRAndStream(t *testing.T) {
	type appConfig struct {
		Env string
	}
	cfgKey := rx.NewKey[appConfig]()
	tagKey := rx.NewKey[string]()

	var guardSeen atomic.Value
	var loaderSeen atomic.Value
	var layoutSeen atomic.Value
	var pageSeen atomic.Value
	gate := newFlushGate()

	mux := router.New()
	mux.Layout(
		func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
			cfg := rx.MustUse(ctx, cfgKey)
			tag := rx.MustUse(ctx, tagKey)
			layoutSeen.Store(cfg.Env + ":" + tag)
			return h.Div(
				h.Data("layout-env", cfg.Env),
				h.Data("layout-tag", tag),
				outlet,
			)
		},
		func(sub *router.Mux) {
			sub.Handle("/dashboard",
				router.Loaded(
					func(ctx context.Context, _ *router.Context) (string, error) {
						cfg := rx.MustUse(ctx, cfgKey)
						tag := rx.MustUse(ctx, tagKey)
						val := "loaded:" + cfg.Env + ":" + tag
						loaderSeen.Store(val)
						return val, nil
					},
					func(ctx context.Context, _ *router.Context, data rx.Read[string]) h.Node {
						cfg := rx.MustUse(ctx, cfgKey)
						tag := rx.MustUse(ctx, tagKey)
						pageSeen.Store(cfg.Env + ":" + tag)

						slow := rx.NewResource(ctx, gatedFetch(gate, "ready", nil))

						return h.Main(
							h.P(h.T(data.Peek())),
							h.Span(h.T("page:"+cfg.Env+":"+tag)),
							h.Suspense(h.Span(h.T("loading")), func(susCtx context.Context) h.Node {
								return h.Await(slow, func(awCtx context.Context, _ rx.Read[string]) h.Node {
									scfg := rx.MustUse(awCtx, cfgKey)
									stag := rx.MustUse(awCtx, tagKey)
									return h.Em(h.T("chunk:" + scfg.Env + ":" + stag))
								})
							}),
						)
					},
				),
				router.WithGuard(func(ctx context.Context, _ *router.Context) router.GuardResult {
					cfg, okCfg := rx.Use(ctx, cfgKey)
					tag, okTag := rx.Use(ctx, tagKey)
					if !okCfg || !okTag {
						return router.Deny(nil)
					}
					guardSeen.Store(cfg.Env + ":" + tag)
					return router.Allow()
				}),
			)
		},
	)

	a := New(
		mux,
		WithI18n(i18n.Config{DefaultLocale: "fr", Supported: []string{"en", "fr"}}),
		WithFlags(flags.NewStatic(map[string]bool{"beta": true}, nil)),
		WithProvide(cfgKey, appConfig{Env: "prod"}),
		WithSetup(func(ctx context.Context) context.Context {
			cfg := rx.MustUse(ctx, cfgKey)
			locale := i18n.Locale(ctx)(rx.Untracked())
			beta := flags.Enabled(ctx, "beta")
			return rx.Provide(ctx, tagKey, cfg.Env+"-"+locale+"-"+strconv.FormatBool(beta))
		}),
	)

	wantTag := "prod-fr-true"
	wantPair := "prod:" + wantTag

	t.Run("buffered_ssr", func(t *testing.T) {
		gate.release() // buffered SSR never flushes, so the fetch must not wait for it
		req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
		req.Header.Set("Accept-Language", "fr")
		res, err := a.RenderToString(context.Background(), req)
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		if res.Status != http.StatusOK {
			t.Fatalf("status = %d, want 200", res.Status)
		}
		if got, _ := guardSeen.Load().(string); got != wantPair {
			t.Fatalf("guard saw %q, want %q", got, wantPair)
		}
		if got, _ := loaderSeen.Load().(string); got != "loaded:"+wantPair {
			t.Fatalf("loader saw %q, want %q", got, "loaded:"+wantPair)
		}
		if got, _ := layoutSeen.Load().(string); got != wantPair {
			t.Fatalf("layout saw %q, want %q", got, wantPair)
		}
		if got, _ := pageSeen.Load().(string); got != wantPair {
			t.Fatalf("page saw %q, want %q", got, wantPair)
		}
		for _, sub := range []string{
			`data-layout-env="prod"`,
			`data-layout-tag="` + wantTag + `"`,
			"loaded:" + wantPair,
			"page:" + wantPair,
			"chunk:" + wantPair,
		} {
			if !strings.Contains(res.HTML, sub) {
				t.Fatalf("buffered SSR HTML missing %q:\n%s", sub, res.HTML)
			}
		}
	})

	t.Run("streaming_ssr", func(t *testing.T) {
		guardSeen.Store("")
		loaderSeen.Store("")
		layoutSeen.Store("")
		pageSeen.Store("")

		gate.reset()
		rec := gate
		req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
		req.Header.Set("Accept-Language", "fr")
		if err := a.RenderToStream(context.Background(), rec, req); err != nil {
			t.Fatalf("RenderToStream error: %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("stream status = %d, want 200", rec.Code)
		}
		if got, _ := guardSeen.Load().(string); got != wantPair {
			t.Fatalf("stream guard saw %q, want %q", got, wantPair)
		}
		if got, _ := loaderSeen.Load().(string); got != "loaded:"+wantPair {
			t.Fatalf("stream loader saw %q, want %q", got, "loaded:"+wantPair)
		}
		if got, _ := layoutSeen.Load().(string); got != wantPair {
			t.Fatalf("stream layout saw %q, want %q", got, wantPair)
		}
		if got, _ := pageSeen.Load().(string); got != wantPair {
			t.Fatalf("stream page saw %q, want %q", got, wantPair)
		}
		body := rec.Body.String()
		for _, sub := range []string{
			`data-layout-env="prod"`,
			`data-layout-tag="` + wantTag + `"`,
			"loaded:" + wantPair,
			"page:" + wantPair,
			`<template data-fw-chunk="1">`,
			"chunk:" + wantPair,
		} {
			if !strings.Contains(body, sub) {
				t.Fatalf("streaming SSR HTML missing %q:\n%s", sub, body)
			}
		}
	})
}

func TestWithSetupPerRequestIsolationAndCleanup(t *testing.T) {
	type reqState struct {
		id    int64
		count *rx.Signal[int]
	}
	stateKey := rx.NewKey[*reqState]()

	var nextID atomic.Int64
	var cleanedCount atomic.Int32
	var cleanedIDsMu sync.Mutex
	cleanedIDs := make(map[int64]int)

	// Rendezvous channels ensure both concurrent SSR requests are actively
	// executing inside their route handlers simultaneously.
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})

	mux := router.New()
	mux.Handle("/req/{tag}", func(ctx context.Context, rc *router.Context) h.Node {
		st := rx.MustUse(ctx, stateKey)
		tag := rc.PeekPathValue("tag")
		if tag == "a" {
			st.count.Set(101)
		} else {
			st.count.Set(202)
		}

		arrived <- struct{}{}
		<-release

		// After both requests have written to their own request-scoped signals
		// concurrently, each must observe only its own isolated value.
		return h.Div(h.T(tag + ":id=" + strconv.FormatInt(st.id, 10) + ":val=" + strconv.Itoa(st.count.Peek())))
	})

	a := New(mux, WithSetup(func(ctx context.Context) context.Context {
		id := nextID.Add(1)
		st := &reqState{
			id:    id,
			count: rx.New(0),
		}
		rx.OnCleanup(ctx, func() {
			cleanedCount.Add(1)
			cleanedIDsMu.Lock()
			cleanedIDs[id]++
			cleanedIDsMu.Unlock()
		})
		return rx.Provide(ctx, stateKey, st)
	}))

	var wg sync.WaitGroup
	wg.Add(2)

	var resA, resB RenderResult
	var errA, errB error

	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodGet, "/req/a", nil)
		resA, errA = a.RenderToString(context.Background(), req)
	}()
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodGet, "/req/b", nil)
		resB, errB = a.RenderToString(context.Background(), req)
	}()

	<-arrived
	<-arrived
	close(release)
	wg.Wait()

	if errA != nil {
		t.Fatalf("request A error: %v", errA)
	}
	if errB != nil {
		t.Fatalf("request B error: %v", errB)
	}
	if !strings.Contains(resA.HTML, "a:id=") || !strings.Contains(resA.HTML, ":val=101") {
		t.Fatalf("request A saw unexpected state: %s", resA.HTML)
	}
	if !strings.Contains(resB.HTML, "b:id=") || !strings.Contains(resB.HTML, ":val=202") {
		t.Fatalf("request B saw unexpected state: %s", resB.HTML)
	}
	if strings.Contains(resA.HTML, ":val=202") || strings.Contains(resB.HTML, ":val=101") {
		t.Fatalf("cross-request state leak detected:\nA=%s\nB=%s", resA.HTML, resB.HTML)
	}

	if got := nextID.Load(); got != 2 {
		t.Fatalf("expected 2 isolated setup invocations, got %d", got)
	}
	if got := cleanedCount.Load(); got != 2 {
		t.Fatalf("expected 2 rx.OnCleanup executions, got %d", got)
	}
	cleanedIDsMu.Lock()
	defer cleanedIDsMu.Unlock()
	if cleanedIDs[1] != 1 || cleanedIDs[2] != 1 {
		t.Fatalf("expected each request state cleaned up once, got %v", cleanedIDs)
	}
}

func TestMultipleWithSetupComposeInOrderAndPreserveContextOnNil(t *testing.T) {
	k1 := rx.NewKey[string]()
	k2 := rx.NewKey[string]()
	k3 := rx.NewKey[string]()

	var order []string
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		v1 := rx.MustUse(ctx, k1)
		v2 := rx.MustUse(ctx, k2)
		v3 := rx.MustUse(ctx, k3)
		return h.Div(h.T(v1 + "|" + v2 + "|" + v3))
	})

	a := New(
		mux,
		WithSetup(nil), // ignored safely
		WithSetup(func(ctx context.Context) context.Context {
			order = append(order, "first")
			return rx.Provide(ctx, k1, "one")
		}),
		WithSetup(func(ctx context.Context) context.Context {
			order = append(order, "nil-return")
			if rx.MustUse(ctx, k1) != "one" {
				t.Errorf("nil-return hook did not see earlier k1")
			}
			// Returning nil must preserve the previous context.
			return nil
		}),
		WithSetup(func(ctx context.Context) context.Context {
			order = append(order, "second")
			v1 := rx.MustUse(ctx, k1)
			return rx.Provide(ctx, k2, v1+"/two")
		}),
		WithProvide(k3, "three"),
		WithSetup(func(ctx context.Context) context.Context {
			order = append(order, "third")
			v2 := rx.MustUse(ctx, k2)
			v3 := rx.MustUse(ctx, k3)
			return rx.Provide(ctx, k3, v2+"/"+v3)
		}),
	)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}

	wantOrder := "first,nil-return,second,third"
	if gotOrder := strings.Join(order, ","); gotOrder != wantOrder {
		t.Fatalf("setup execution order = %q, want %q", gotOrder, wantOrder)
	}
	wantText := "one|one/two|one/two/three"
	if !strings.Contains(res.HTML, wantText) {
		t.Fatalf("HTML missing composed values %q:\n%s", wantText, res.HTML)
	}
}

func TestWithProvideFactoryOwnerMemoCleanupSSRAndMountContext(t *testing.T) {
	type store struct {
		count   *rx.Signal[int]
		doubled *rx.Memo[int]
	}
	storeKey := rx.NewKey[*store]()
	nilKey := rx.NewKey[string]()

	var (
		sawOwner atomic.Int32
		cleanups atomic.Int32
	)

	mux := router.New()
	mux.Handle("/factory", func(ctx context.Context, _ *router.Context) h.Node {
		st := rx.MustUse(ctx, storeKey)
		st.count.Set(21)
		return h.Div(h.T("doubled=" + strconv.Itoa(st.doubled.Peek())))
	})

	a := New(
		mux,
		WithProvideFactory(nilKey, nil), // safe no-op
		WithProvideFactory(storeKey, func(ctx context.Context) *store {
			if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil && !owner.Disposed() {
				sawOwner.Add(1)
			}
			count := rx.New(5)
			doubled := rx.NewMemo(ctx, func(tr *rx.Track) int {
				return count.Get(tr) * 2
			})
			rx.OnCleanup(ctx, func() {
				cleanups.Add(1)
			})
			return &store{count: count, doubled: doubled}
		}),
	)

	t.Run("ssr_route_and_cleanup", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/factory", nil)
		res, err := a.RenderToString(context.Background(), req)
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		if res.Status != http.StatusOK {
			t.Fatalf("status = %d, want 200", res.Status)
		}
		if !strings.Contains(res.HTML, "doubled=42") {
			t.Fatalf("SSR HTML missing factory memo value 'doubled=42':\n%s", res.HTML)
		}
		if got := sawOwner.Load(); got != 1 {
			t.Fatalf("factory saw active owner %d times, want 1", got)
		}
		if got := cleanups.Load(); got != 1 {
			t.Fatalf("SSR cleanup ran %d times, want 1", got)
		}
	})

	t.Run("client_root_owner_mount_context", func(t *testing.T) {
		rootCtx, rootOwner := rx.NewRootContext(context.Background())
		rootCtx = a.ApplySetup(rootCtx)

		st, ok := rx.Use(rootCtx, storeKey)
		if !ok || st == nil {
			t.Fatal("expected store provided on mounted root context")
		}
		if _, okNil := rx.Use(rootCtx, nilKey); okNil {
			t.Fatal("nil factory must be a no-op and not provide a value")
		}
		if got := st.doubled.Peek(); got != 10 {
			t.Fatalf("initial memo doubled = %d, want 10", got)
		}
		st.count.Set(7)
		if got := st.doubled.Peek(); got != 14 {
			t.Fatalf("updated memo doubled = %d, want 14", got)
		}
		if got := sawOwner.Load(); got != 2 {
			t.Fatalf("factory saw active owner %d times, want 2", got)
		}
		if got := cleanups.Load(); got != 1 {
			t.Fatalf("cleanup ran prematurely before rootOwner.Dispose(): %d", got)
		}

		rootOwner.Dispose()
		if got := cleanups.Load(); got != 2 {
			t.Fatalf("expected cleanup on rootOwner.Dispose(), got %d", got)
		}
	})
}
