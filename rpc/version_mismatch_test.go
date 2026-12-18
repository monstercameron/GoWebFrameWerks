//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/buildskew"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBuildVersionMismatchDetection(t *testing.T) {
	reg := NewRegistry()
	ping := Query[string, string](reg, "ping")
	pingGET := Query[string, string](reg, "ping_get", AllowGET())
	Handle(reg, ping, func(_ context.Context, s string) (string, error) {
		return "pong:" + s, nil
	})
	Handle(reg, pingGET, func(_ context.Context, s string) (string, error) {
		return "get:" + s, nil
	})

	var (
		mu             sync.Mutex
		gotClientHdr   string
		respBuild      = "build-a"
		respReloadMax  = ""
		respStatusCode = http.StatusOK
	)

	inner := reg.HTTPHandler(WithBuildID(""))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotClientHdr = r.Header.Get(HeaderFWBuild)
		rb := respBuild
		rm := respReloadMax
		sc := respStatusCode
		mu.Unlock()

		if rb != "" {
			w.Header().Set(HeaderFWBuild, rb)
		}
		if rm != "" {
			w.Header().Set(HeaderFWReloadMax, rm)
		}
		if sc == http.StatusUpgradeRequired {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUpgradeRequired)
			_, _ = w.Write([]byte(`{"code":"FW-HYDRATE-VERSION-SKEW","message":"upgrade required"}`))
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer srv.Close()

	setResp := func(status int, build, reloadMax string) {
		mu.Lock()
		respStatusCode = status
		respBuild = build
		respReloadMax = reloadMax
		mu.Unlock()
	}

	var (
		cbMu       sync.Mutex
		clientHits []BuildUpdateInfo
		obsHits    []BuildUpdateInfo
	)
	client := NewClient(
		WithClientBuildVersion("build-a"),
		WithOnBuildUpdate(func(info BuildUpdateInfo) {
			cbMu.Lock()
			clientHits = append(clientHits, info)
			cbMu.Unlock()
		}),
	)

	rootCtx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	ctx := buildskew.WithHub(rootCtx, buildskew.NewHub())
	ctx = WithBaseURL(ctx, srv.URL)
	ctx = client.WithContext(ctx)

	stopObs := OnBuildUpdate(ctx, func(info BuildUpdateInfo) {
		cbMu.Lock()
		obsHits = append(obsHits, info)
		cbMu.Unlock()
	})
	defer stopObs()

	// 1. Matching build: X-FW-Build sent, 0 callbacks fired.
	res, err := ping.Call(ctx, "one")
	if err != nil || res != "pong:one" {
		t.Fatalf("matching ping: res=%q err=%v", res, err)
	}
	mu.Lock()
	hdr := gotClientHdr
	mu.Unlock()
	if hdr != "build-a" {
		t.Fatalf("outgoing X-FW-Build = %q, want build-a", hdr)
	}
	if len(clientHits) != 0 || len(obsHits) != 0 {
		t.Fatalf("expected 0 updates on matching build, got client=%d obs=%d", len(clientHits), len(obsHits))
	}

	// 2. GET query sends X-FW-Build and triggers graceful mismatch notification.
	setResp(http.StatusOK, "build-b", "45")
	resGET, err := pingGET.Call(ctx, "two")
	if err != nil || resGET != "get:two" {
		t.Fatalf("mismatched GET ping: res=%q err=%v", resGET, err)
	}
	if len(clientHits) != 1 || len(obsHits) != 1 {
		t.Fatalf("expected 1 update on mismatch, got client=%d obs=%d", len(clientHits), len(obsHits))
	}
	want := BuildUpdateInfo{
		ClientBuild:      "build-a",
		ServerBuild:      "build-b",
		ReloadMaxSeconds: 45,
		Required:         false,
		StatusCode:       http.StatusOK,
	}
	if clientHits[0] != want || obsHits[0] != want {
		t.Fatalf("mismatch info: client=%+v obs=%+v want=%+v", clientHits[0], obsHits[0], want)
	}

	// 3. 426 Upgrade Required fires Required: true before returning StatusError.
	setResp(http.StatusUpgradeRequired, "build-c", "1")
	_, err = ping.Call(ctx, "three")
	if err == nil {
		t.Fatalf("expected 426 error")
	}
	se, ok := err.(*StatusError)
	if !ok || se.Status != http.StatusUpgradeRequired {
		t.Fatalf("expected *StatusError(426), got %T %v", err, err)
	}
	if len(clientHits) != 2 || len(obsHits) != 2 {
		t.Fatalf("expected 2 updates after 426, got client=%d obs=%d", len(clientHits), len(obsHits))
	}
	want426 := BuildUpdateInfo{
		ClientBuild:      "build-a",
		ServerBuild:      "build-c",
		ReloadMaxSeconds: 1,
		Required:         true,
		StatusCode:       http.StatusUpgradeRequired,
	}
	if clientHits[1] != want426 || obsHits[1] != want426 {
		t.Fatalf("426 info: client=%+v obs=%+v want=%+v", clientHits[1], obsHits[1], want426)
	}

	// 4. Unsubscribing stops further observer notifications.
	stopObs()
	setResp(http.StatusOK, "build-d", "abc")
	if _, err := ping.Call(ctx, "four"); err != nil {
		t.Fatalf("ping four err=%v", err)
	}
	if len(clientHits) != 3 || len(obsHits) != 2 {
		t.Fatalf("after stopObs: client=%d obs=%d (want 3, 2)", len(clientHits), len(obsHits))
	}
	if clientHits[2].ReloadMaxSeconds != 0 || clientHits[2].ServerBuild != "build-d" {
		t.Fatalf("malformed reload max should parse as 0, got %+v", clientHits[2])
	}
}

func TestOnBuildUpdateScopedToOwnerAndContext(t *testing.T) {
	hub := buildskew.NewHub()
	rootCtx, owner := rx.NewRootContext(context.Background())
	ctx := buildskew.WithHub(rootCtx, hub)

	calls := 0
	_ = OnBuildUpdate(ctx, func(BuildUpdateInfo) { calls++ })

	hub.Notify(BuildUpdateInfo{ServerBuild: "v2"})
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}

	owner.Dispose()
	hub.Notify(BuildUpdateInfo{ServerBuild: "v3"})
	if calls != 1 {
		t.Fatalf("expected observer removed on owner.Dispose, calls = %d", calls)
	}

	cancelCtx, cancel := context.WithCancel(buildskew.WithHub(context.Background(), hub))
	cancelCalls := 0
	_ = OnBuildUpdate(cancelCtx, func(BuildUpdateInfo) { cancelCalls++ })
	cancel()
	hub.Notify(BuildUpdateInfo{ServerBuild: "v4"})
	if cancelCalls != 0 {
		t.Fatalf("expected observer removed on ctx cancel, cancelCalls = %d", cancelCalls)
	}
}

func TestBuildVersionMismatchStreamAndUpload(t *testing.T) {
	reg := NewRegistry()
	ev := Stream[string, string](reg, "events")
	HandleStream(reg, ev, func(_ context.Context, _ string, _ *StreamWriter[string]) error {
		return nil
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(HeaderFWBuild) != "v1" {
			t.Errorf("%s missing outgoing X-FW-Build=v1 (got %q)", r.URL.Path, r.Header.Get(HeaderFWBuild))
		}
		w.Header().Set(HeaderFWBuild, "v2")
		w.Header().Set(HeaderFWReloadMax, "12")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUpgradeRequired)
		_, _ = w.Write([]byte(`{"code":"FW-HYDRATE-VERSION-SKEW","message":"reload"}`))
	}))
	defer srv.Close()

	var (
		mu   sync.Mutex
		hits []BuildUpdateInfo
	)
	client := NewClient(
		WithClientBuildVersion("v1"),
		WithOnBuildUpdate(func(info BuildUpdateInfo) {
			mu.Lock()
			hits = append(hits, info)
			mu.Unlock()
		}),
	)
	ctx := buildskew.WithHub(context.Background(), buildskew.NewHub())
	ctx = WithBaseURL(ctx, srv.URL)
	ctx = client.WithContext(ctx)

	// Upload
	var out map[string]any
	_, err := Upload[map[string]any](ctx, "/upload", map[string]string{"k": "v"}, []MultipartFile{
		{Field: "f", Filename: "a.txt", ContentType: "text/plain", Body: strings.NewReader("hi")},
	}, nil)
	if err == nil {
		t.Fatalf("expected upload 426 error")
	}
	_ = out

	// Stream
	errCh := make(chan error, 1)
	subCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ev.Subscribe(subCtx, "hi", func(string) {}, func(e error) {
		errCh <- e
	})
	select {
	case e := <-errCh:
		if se, ok := e.(*StatusError); !ok || se.Status != http.StatusUpgradeRequired {
			t.Fatalf("expected stream 426 StatusError, got %T %v", e, e)
		}
	case <-subCtx.Done():
		t.Fatalf("timed out waiting for stream 426 error")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 2 {
		t.Fatalf("expected 2 build update hits (upload + stream), got %d", len(hits))
	}
	for i, h := range hits {
		if !h.Required || h.ServerBuild != "v2" || h.ClientBuild != "v1" || h.ReloadMaxSeconds != 12 {
			t.Fatalf("hit[%d] unexpected: %+v", i, h)
		}
	}
}
