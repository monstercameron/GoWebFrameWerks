//go:build !js || !wasm

package main

import (
	"context"
	"encoding/hex"
	"testing"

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
