//go:build !js || !wasm

package parallelworkers_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/10-parallel-workers/shared"
	"github.com/monstercameron/GoWebFrameWerks/examples/10-parallel-workers/ui"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func assertNoGoroutineLeaks(t *testing.T) {
	t.Helper()
	if prof := pprof.Lookup("goroutineleak"); prof != nil && prof.Count() > 0 {
		var buf bytes.Buffer
		_ = prof.WriteTo(&buf, 2)
		t.Fatalf("got %d leaked goroutine(s), want 0:\n%s", prof.Count(), buf.String())
	}
}

func TestHashChunkTransferableOwnershipAndOutput(t *testing.T) {
	pool := parallel.NewPool(shared.PoolReg, parallel.WithMaxWorkers(2))
	t.Cleanup(func() { _ = pool.Close() })
	ctx := pool.BindRuntime(context.Background())

	raw := []byte("transferable-arraybuffer-benchmark-payload-12345")
	payload := make(parallel.Bytes, len(raw))
	copy(payload, raw)

	digest, err := shared.HashChunk.Run(ctx, payload)
	if err != nil {
		t.Fatalf("HashChunk.Run err: %v", err)
	}
	if len(digest) != 64 {
		t.Fatalf("got digest length %d (%q), want 64 hex chars", len(digest), digest)
	}
	for i, b := range payload {
		if b != 0 {
			t.Fatalf("caller payload[%d] = %d, want 0 (ownership cleared on send)", i, b)
		}
	}

	// Verify deterministic output for identical fresh input.
	payload2 := make(parallel.Bytes, len(raw))
	copy(payload2, raw)
	digest2, err := shared.HashChunk.Run(ctx, payload2)
	if err != nil {
		t.Fatalf("second HashChunk.Run err: %v", err)
	}
	if digest2 != digest {
		t.Fatalf("got digest2 %q, want %q", digest2, digest)
	}

	// Mutated payload must produce a different digest.
	payload3 := make(parallel.Bytes, len(raw))
	copy(payload3, raw)
	payload3[0] ^= 0xff
	digest3, err := shared.HashChunk.Run(ctx, payload3)
	if err != nil {
		t.Fatalf("third HashChunk.Run err: %v", err)
	}
	if digest3 == digest {
		t.Fatalf("mutated input produced identical digest %q", digest3)
	}

	_ = pool.Close()
	assertNoGoroutineLeaks(t)
}

func TestParallelMapOrderPreservingFanOut(t *testing.T) {
	pool := parallel.NewPool(shared.PoolReg, parallel.WithMaxWorkers(4))
	t.Cleanup(func() { _ = pool.Close() })
	ctx := pool.BindRuntime(context.Background())

	// Varying batch sizes ensure out-of-order completion while preserving output indices.
	inputs := []int{5000, 100, 2500, 10, 1000}
	want := []int{669, 25, 367, 4, 168}

	got, err := parallel.Map(ctx, inputs, shared.PrimeBatch, parallel.WithConcurrency(4))
	if err != nil {
		t.Fatalf("parallel.Map err: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got len %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %d, want %d", i, got[i], want[i])
		}
	}

	_ = pool.Close()
	assertNoGoroutineLeaks(t)
}

func TestSyncListFeedsKeyedList(t *testing.T) {
	pool := parallel.NewPool(shared.PoolReg, parallel.WithMaxWorkers(2))
	t.Cleanup(func() { _ = pool.Close() })

	rootCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	ctx := pool.BindRuntime(rootCtx)

	dst := rx.NewKeyedList[string, shared.MetricRow](
		nil,
		func(r shared.MetricRow) string { return r.WorkerID },
	)

	doneCh := make(chan struct{})
	var doneOnce sync.Once
	rx.WatchSync(ctx, func(tr *rx.Track) {
		rows := dst.All(tr)
		if len(rows) != 4 {
			return
		}
		for _, r := range rows {
			if r.Status != "active" || r.JobsDone < 2 {
				return
			}
		}
		doneOnce.Do(func() { close(doneCh) })
	})

	stop := parallel.SyncList(ctx, shared.LiveMetrics, 8, dst, func(err error) {
		t.Errorf("unexpected SyncList error: %v", err)
	})
	<-doneCh
	stop()

	rows := dst.PeekAll()
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4", len(rows))
	}
	if w0, ok := dst.PeekKey("worker-0"); !ok || w0.JobsDone != 2 || w0.Primes <= 0 {
		t.Fatalf("got worker-0=%+v (ok=%v), want JobsDone=2 and Primes>0", w0, ok)
	}

	owner.Dispose()
	_ = pool.Close()
	assertNoGoroutineLeaks(t)
}

func TestSharedRingBuffer(t *testing.T) {
	ring, err := parallel.NewSharedRing(16)
	if err != nil {
		t.Fatalf("NewSharedRing err: %v", err)
	}
	if ring.Capacity() != 16 || ring.Len() != 0 {
		t.Fatalf("got (cap=%d, len=%d), want (16, 0)", ring.Capacity(), ring.Len())
	}

	n, err := ring.Write([]byte("0123456789"))
	if err != nil || n != 10 {
		t.Fatalf("first Write got (%d, %v), want (10, nil)", n, err)
	}

	head := make([]byte, 6)
	n, err = ring.Read(head)
	if err != nil || n != 6 || string(head) != "012345" {
		t.Fatalf("first Read got (%d, %q, %v), want (6, 012345, nil)", n, string(head), err)
	}

	// Wrap-around write filling remaining 12 bytes to capacity 16.
	n, err = ring.Write([]byte("ABCDEFGHIJKL"))
	if err != nil || n != 12 || ring.Len() != 16 {
		t.Fatalf("wrap Write got (%d, len=%d, err=%v), want (12, 16, nil)", n, ring.Len(), err)
	}

	if _, err := ring.Write([]byte("X")); !errors.Is(err, parallel.ErrRejected) {
		t.Fatalf("full Write got %v, want parallel.ErrRejected", err)
	}

	all := make([]byte, 16)
	n, err = ring.Read(all)
	if err != nil || n != 16 || string(all) != "6789ABCDEFGHIJKL" {
		t.Fatalf("full Read got (%d, %q, %v), want (16, 6789ABCDEFGHIJKL, nil)", n, string(all), err)
	}

	ring.Reset()
	if ring.Len() != 0 {
		t.Fatalf("got len %d after Reset, want 0", ring.Len())
	}
}

func TestHandlerCrossOriginIsolationAndHealthChecks(t *testing.T) {
	a := ui.NewApp()
	hnd := a.Handler(
		app.WithCrossOriginIsolation(app.COEPCredentialless),
		app.WithHealthChecks("/healthz", "/readyz"),
	)

	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / got status %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Errorf("COOP = %q, want same-origin", got)
	}
	if got := rec.Header().Get("Cross-Origin-Embedder-Policy"); got != "credentialless" {
		t.Errorf("COEP = %q, want credentialless", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "worker-src 'self'") {
		t.Errorf("CSP missing worker-src 'self': %q", csp)
	}

	for _, tc := range []struct {
		path string
		body string
	}{
		{path: "/healthz", body: `{"status":"ok"}`},
		{path: "/readyz", body: `{"status":"ready"}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			hrec := httptest.NewRecorder()
			hnd.ServeHTTP(hrec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if hrec.Code != http.StatusOK {
				t.Fatalf("GET %s got status %d, want 200", tc.path, hrec.Code)
			}
			if hrec.Body.String() != tc.body {
				t.Fatalf("GET %s got body %q, want %q", tc.path, hrec.Body.String(), tc.body)
			}
		})
	}
	assertNoGoroutineLeaks(t)
}

func TestSSRRenderingAndZeroLeak(t *testing.T) {
	env := testkit.New(t, testkit.WithApp(ui.NewApp()))
	res := env.RenderSSR("/")
	if res.Status != http.StatusOK {
		t.Fatalf("SSR status = %d, want 200", res.Status)
	}
	if res.Title != "10: Parallel Workers Compute Workbench" {
		t.Fatalf("SSR title = %q, want %q", res.Title, "10: Parallel Workers Compute Workbench")
	}

	for _, want := range []string{
		`data-testid="coi-badge"`,
		`COI Active: SharedRing 256B`,
		`data-testid="btn-prime-map"`,
		`data-testid="btn-hash-chunk"`,
		`data-testid="metrics-table"`,
	} {
		if !strings.Contains(res.HTML, want) {
			t.Errorf("SSR HTML missing %q", want)
		}
	}

	env.AssertNoLeaks()
	assertNoGoroutineLeaks(t)
}

func BenchmarkParallelMap(b *testing.B) {
	pool := parallel.NewPool(shared.PoolReg, parallel.WithMaxWorkers(4), parallel.WithWarmWorkers(4))
	b.Cleanup(func() { _ = pool.Close() })
	ctx := pool.BindRuntime(context.Background())

	inputs := []int{1000, 1000, 1000, 1000}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, err := parallel.Map(ctx, inputs, shared.PrimeBatch, parallel.WithConcurrency(4))
		if err != nil {
			b.Fatalf("parallel.Map err: %v", err)
		}
		if len(out) != 4 || out[0] != 168 {
			b.Fatalf("unexpected output: %v", out)
		}
	}
}
