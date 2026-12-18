//go:build !js || !wasm

package main

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSiteAppRoutesAndAllDemosRenderWithoutPanic(t *testing.T) {
	pool := parallel.NewPool(siteParallelReg)
	t.Cleanup(func() { _ = pool.Close() })

	a := newSiteAppWithPool(pool)
	if a == nil {
		t.Fatal("got nil app, want non-nil *app.App")
	}

	routes := []string{
		"/",
		"/demos",
		"/benchmarks",
		"/architecture",
	}
	for _, d := range demoCatalog {
		routes = append(routes, "/demos/"+d.ID)
	}

	for _, path := range routes {
		t.Run(path, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			ctx = i18n.WithBundle(ctx, siteI18nBundle)
			ctx = pool.BindRuntime(ctx)

			res, err := a.Mux().Resolve(ctx, path)
			if err != nil {
				t.Fatalf("Resolve(%q) error: %v", path, err)
			}
			node, renderErr := res.Render(ctx)
			if renderErr != nil {
				t.Fatalf("Render(%q) error: %v", path, renderErr)
			}
			if node == nil {
				t.Fatalf("Render(%q) returned nil node", path)
			}
		})
	}
}

func TestPureSHA256MatchesNISTVectors(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"abc", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{"abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq", "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1"},
	}
	for _, tc := range tests {
		got := pureSHA256([]byte(tc.in))
		gotHex := hex.EncodeToString(got[:])
		if gotHex != tc.want {
			t.Fatalf("pureSHA256(%q) = %s, want %s", tc.in, gotHex, tc.want)
		}
	}
}

func TestSiteParallelTasksRunAndVerifyChecksum(t *testing.T) {
	pool := parallel.NewPool(siteParallelReg)
	t.Cleanup(func() { _ = pool.Close() })

	ctx := pool.BindRuntime(context.Background())

	limits := []int{5000, 10000, 15000, 20000}
	counts1, err := parallel.Map(ctx, limits, sitePrimeBatchDef, parallel.WithConcurrency(1))
	if err != nil {
		t.Fatalf("parallel.Map(1) error: %v", err)
	}
	countsN, err := parallel.Map(ctx, limits, sitePrimeBatchDef, parallel.WithConcurrency(4))
	if err != nil {
		t.Fatalf("parallel.Map(4) error: %v", err)
	}
	if formatSpeedupChecksum(counts1) != formatSpeedupChecksum(countsN) {
		t.Fatalf("checksum mismatch: %s vs %s", formatSpeedupChecksum(counts1), formatSpeedupChecksum(countsN))
	}
	wantPrimes := []int{669, 1229, 1754, 2262}
	for i, w := range wantPrimes {
		if countsN[i] != w {
			t.Fatalf("primes(%d) = %d, want %d", limits[i], countsN[i], w)
		}
	}

	chunk := make(parallel.Bytes, 1024)
	for i := range chunk {
		chunk[i] = byte(i*31 + 7)
	}
	digest, err := siteHashChunkDef.Run(ctx, chunk)
	if err != nil {
		t.Fatalf("siteHashChunkDef.Run error: %v", err)
	}
	if len(digest) != 64 {
		t.Fatalf("len(digest) = %d, want 64", len(digest))
	}
}

func TestDemo10WorkerTelemetryMatchesPoolWorkerCount(t *testing.T) {
	for _, wantWorkers := range []int{1, 3} {
		pool := parallel.NewPool(siteParallelReg, parallel.WithMaxWorkers(wantWorkers), parallel.WithWarmWorkers(wantWorkers))
		if got := pool.WorkerCount(); got != wantWorkers {
			_ = pool.Close()
			t.Fatalf("pool.WorkerCount() = %d, want %d", got, wantWorkers)
		}
		ctx, owner := rx.NewRootContext(context.Background())
		ctx = rx.Provide(ctx, sitePoolKey, pool)
		ctx = pool.BindRuntime(ctx)
		html := app.RenderNodeSSR(ctx, renderDemo10Parallel(ctx), nil, nil, nil)
		owner.Dispose()
		_ = pool.Close()

		for i := 0; i < wantWorkers; i++ {
			rowID := "worker-" + string(rune('0'+i))
			if !strings.Contains(html, rowID) {
				t.Fatalf("workers=%d: expected telemetry row %q in rendered HTML", wantWorkers, rowID)
			}
		}
		extraID := "worker-" + string(rune('0'+wantWorkers))
		if strings.Contains(html, extraID) {
			t.Fatalf("workers=%d: unexpected extra telemetry row %q in rendered HTML", wantWorkers, extraID)
		}
		if wantWorkers == 1 && strings.Contains(html, "4-Workers") {
			t.Fatalf("workers=1: rendered HTML still hardcodes 4-Workers")
		}
	}
}

func TestSiteStaticStrictCSPAndDocsURL(t *testing.T) {
	if !strings.HasSuffix(docsURL, "/tree/main/docs") {
		t.Fatalf("docsURL = %q, want suffix /tree/main/docs", docsURL)
	}

	htmlFiles := []string{
		filepath.Join("static", "index.html"),
		filepath.Join("static", "scale", "index.html"),
	}
	for _, p := range htmlFiles {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		s := string(raw)
		if strings.Contains(s, "<style") {
			t.Errorf("%s contains inline <style> tag", p)
		}
		if strings.Contains(s, "<script>") {
			t.Errorf("%s contains inline <script> tag", p)
		}
		if !strings.Contains(s, `href="./boot.css"`) || !strings.Contains(s, `src="./boot.js"`) {
			t.Errorf("%s missing external ./boot.css or ./boot.js", p)
		}
	}

	bootFiles := []string{
		filepath.Join("static", "boot.js"),
		filepath.Join("static", "scale", "boot.js"),
	}
	for _, p := range bootFiles {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		s := string(raw)
		if strings.Contains(s, "createObjectURL") || strings.Contains(s, "new Blob") {
			t.Errorf("%s still uses Blob URLs for workers", p)
		}
		if !strings.Contains(s, `"./worker.js"`) {
			t.Errorf("%s missing ./worker.js reference", p)
		}
	}
}
