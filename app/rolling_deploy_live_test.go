//go:build !js || !wasm

package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/buildskew"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestRollingDeployOpenTabLifecycle(t *testing.T) {
	assetsA := fstest.MapFS{
		"dist/fw-manifest.json": {Data: []byte(`{
			"schemaVersion": 1,
			"buildHash": "buildA",
			"assets": {"wasm": "app.buildA.wasm", "wasmExec": "wasm_exec.buildA.js", "loader": "loader.buildA.js"}
		}`)},
		"dist/app.buildA.wasm": {Data: []byte("wasm-bytes-buildA")},
	}
	assetsB := fstest.MapFS{
		"dist/fw-manifest.json": {Data: []byte(`{
			"schemaVersion": 1,
			"buildHash": "buildB",
			"assets": {"wasm": "app.buildB.wasm", "wasmExec": "wasm_exec.buildB.js", "loader": "loader.buildB.js"}
		}`)},
		"dist/app.buildB.wasm": {Data: []byte("wasm-bytes-buildB")},
	}
	assetsC := fstest.MapFS{
		"dist/fw-manifest.json": {Data: []byte(`{
			"schemaVersion": 1,
			"buildHash": "buildC",
			"assets": {"wasm": "app.buildC.wasm", "wasmExec": "wasm_exec.buildC.js", "loader": "loader.buildC.js"}
		}`)},
		"dist/app.buildC.wasm": {Data: []byte("wasm-bytes-buildC")},
	}

	reg := rpc.NewRegistry()
	greet := rpc.Query[string, string](reg, "greet")
	rpc.Handle(reg, greet, func(_ context.Context, name string) (string, error) {
		return "hello:" + name, nil
	})

	makeReplica := func(build string, curFS, prevFS fstest.MapFS, tolerated ...string) http.Handler {
		mux := router.New()
		mux.Handle("/", func(context.Context, *router.Context) h.Node {
			return h.T("replica:" + build)
		})
		a := New(mux, WithRPC(reg), WithBuildHash(build))
		opts := []HandlerOption{
			WithAssets(curFS),
			WithBuildVersion(build),
		}
		if prevFS != nil {
			opts = append(opts, WithPreviousAssets(prevFS))
		}
		if len(tolerated) > 0 {
			opts = append(opts, WithToleratedBuildVersions(tolerated...))
		}
		return a.Handler(opts...)
	}

	var activeLB atomic.Pointer[http.Handler]
	replicaA := makeReplica("buildA", assetsA, nil)
	activeLB.Store(&replicaA)

	lbServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hnd := *activeLB.Load()
		hnd.ServeHTTP(w, r)
	}))
	defer lbServer.Close()

	// Simulated open browser tab running buildA with isolated handoff store and buildskew hub.
	store := router.NewMemoryHandoffStore()
	rootCtx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	tabCtx := buildskew.WithHub(rootCtx, buildskew.NewHub())
	tabCtx = router.WithHandoffStore(tabCtx, store)
	tabCtx = rpc.WithBaseURL(tabCtx, lbServer.URL)

	var (
		mu      sync.Mutex
		updates []rpc.BuildUpdateInfo
		draft   = "unsaved-invoice-42"
	)

	client := rpc.NewClient(rpc.WithClientBuildVersion("buildA"))
	tabCtx = client.WithContext(tabCtx)

	stopObs := rpc.OnBuildUpdate(tabCtx, func(info rpc.BuildUpdateInfo) {
		mu.Lock()
		updates = append(updates, info)
		mu.Unlock()
	})
	defer stopObs()

	const storageKey = "fw:test-update-state"
	stopPrompt := EnableUpdatePrompt(tabCtx, "buildA", UpdatePromptOptions{
		StorageKey:         storageKey,
		AutoReloadAfterMax: false,
		SaveState: func() map[string]string {
			mu.Lock()
			defer mu.Unlock()
			return map[string]string{
				"draft": draft,
				"route": "/invoices/42",
			}
		},
		OnUpdate: func(info rpc.BuildUpdateInfo) bool {
			return true
		},
	})
	defer stopPrompt()

	// Phase 1 (Build A live): SSR HTML returns X-FW-Build: buildA, RPC succeeds with 0 update notifications.
	ssrResp, err := lbServer.Client().Get(lbServer.URL + "/")
	if err != nil {
		t.Fatalf("Phase 1 SSR GET failed: %v", err)
	}
	_, _ = io.ReadAll(ssrResp.Body)
	ssrResp.Body.Close()
	if ssrResp.StatusCode != http.StatusOK || ssrResp.Header.Get("X-FW-Build") != "buildA" {
		t.Fatalf("Phase 1 SSR unexpected: status=%d X-FW-Build=%q", ssrResp.StatusCode, ssrResp.Header.Get("X-FW-Build"))
	}

	got, err := greet.Call(tabCtx, "alice")
	if err != nil || got != "hello:alice" {
		t.Fatalf("Phase 1 RPC failed: got=%q err=%v", got, err)
	}
	mu.Lock()
	if len(updates) != 0 {
		mu.Unlock()
		t.Fatalf("Phase 1 expected 0 update notifications, got %d", len(updates))
	}
	mu.Unlock()

	// Phase 2 (Rolling deploy to Build B with WithPreviousAssets + WithToleratedBuildVersions("buildA")).
	rawReplicaB := makeReplica("buildB", assetsB, assetsA, "buildA")
	var replicaB http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-FW-Build") == "buildA" && r.URL.Path == "/_fw/rpc/greet" {
			w.Header().Set("X-FW-Reload-Max", "300")
		}
		rawReplicaB.ServeHTTP(w, r)
	})
	activeLB.Store(&replicaB)

	// Old tab fetches its old app.buildA.wasm asset -> still 200 OK from WithPreviousAssets!
	wasmResp, err := lbServer.Client().Get(lbServer.URL + "/_fw/assets/app.buildA.wasm")
	if err != nil {
		t.Fatalf("Phase 2 old asset GET failed: %v", err)
	}
	wasmBody, _ := io.ReadAll(wasmResp.Body)
	wasmResp.Body.Close()
	if wasmResp.StatusCode != http.StatusOK || string(wasmBody) != "wasm-bytes-buildA" {
		t.Fatalf("Phase 2 old asset unexpected: status=%d body=%q", wasmResp.StatusCode, string(wasmBody))
	}

	// Old tab makes an RPC call -> still 200 OK, receives X-FW-Build: buildB + X-FW-Reload-Max: 300.
	got, err = greet.Call(tabCtx, "bob")
	if err != nil || got != "hello:bob" {
		t.Fatalf("Phase 2 RPC failed: got=%q err=%v", got, err)
	}
	mu.Lock()
	if len(updates) != 1 {
		mu.Unlock()
		t.Fatalf("Phase 2 expected 1 update notification, got %d", len(updates))
	}
	u2 := updates[0]
	mu.Unlock()
	if u2.ClientBuild != "buildA" || u2.ServerBuild != "buildB" || u2.ReloadMaxSeconds != 300 || u2.Required || u2.StatusCode != http.StatusOK {
		t.Fatalf("Phase 2 update info unexpected: %+v", u2)
	}

	// Verify unsaved tab state was persisted by SaveState.
	savedRaw, exists := store.Get(storageKey)
	if !exists || savedRaw == "" {
		t.Fatalf("Phase 2 expected SaveState to persist unsaved tab state")
	}

	// Phase 3 (Build C drops tolerance for Build A).
	replicaC := makeReplica("buildC", assetsC, assetsB)
	activeLB.Store(&replicaC)

	_, err = greet.Call(tabCtx, "carol")
	if err == nil {
		t.Fatalf("Phase 3 expected 426 Upgrade Required error")
	}
	se, ok := err.(*rpc.StatusError)
	if !ok || se.Status != http.StatusUpgradeRequired {
		t.Fatalf("Phase 3 expected *rpc.StatusError(426), got %T %v", err, err)
	}

	mu.Lock()
	if len(updates) != 2 {
		mu.Unlock()
		t.Fatalf("Phase 3 expected 2 update notifications, got %d", len(updates))
	}
	u3 := updates[1]
	mu.Unlock()
	if u3.ClientBuild != "buildA" || u3.ServerBuild != "buildC" || !u3.Required || u3.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("Phase 3 update info unexpected: %+v", u3)
	}

	// Simulate post-reload state restore (one-shot read + clear).
	restored, ok := RestoreUpdateState(tabCtx, storageKey)
	if !ok {
		t.Fatalf("Phase 3 RestoreUpdateState returned ok=false")
	}
	if restored["draft"] != "unsaved-invoice-42" || restored["route"] != "/invoices/42" {
		t.Fatalf("Phase 3 restored state unexpected: %+v", restored)
	}
	if _, again := RestoreUpdateState(tabCtx, storageKey); again {
		t.Fatalf("Phase 3 expected RestoreUpdateState to clear saved state after first read")
	}
}

func TestUpdatePromptOnUpdateSuppressesDefaultAndStateSurvives(t *testing.T) {
	hub := buildskew.NewHub()
	store := router.NewMemoryHandoffStore()
	ctx := buildskew.WithHub(context.Background(), hub)
	ctx = router.WithHandoffStore(ctx, store)

	var seen rpc.BuildUpdateInfo
	stop := EnableUpdatePrompt(ctx, "v1", UpdatePromptOptions{
		SaveState: func() map[string]string {
			return map[string]string{"note": "hello=world;len:1"}
		},
		OnUpdate: func(info rpc.BuildUpdateInfo) bool {
			seen = info
			return false
		},
	})
	defer stop()

	hub.Notify(rpc.BuildUpdateInfo{
		ClientBuild:      "v1",
		ServerBuild:      "v2",
		ReloadMaxSeconds: 10,
		Required:         false,
		StatusCode:       http.StatusOK,
	})

	if seen.ServerBuild != "v2" || seen.ReloadMaxSeconds != 10 {
		t.Fatalf("unexpected seen info: %+v", seen)
	}
	got, ok := RestoreUpdateState(ctx, "")
	if !ok || got["note"] != "hello=world;len:1" {
		t.Fatalf("RestoreUpdateState default key failed: ok=%v got=%+v", ok, got)
	}
}
