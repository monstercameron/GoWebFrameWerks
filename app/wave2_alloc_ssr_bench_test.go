//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

var (
	wave2SSRBenchStringSink string
	wave2SSRBenchIntSink    int64
)

func BenchmarkWave2AllocSSRRenderToString(b *testing.B) {
	sizes := []struct {
		name string
		n    int
	}{
		{name: "Small_10", n: 10},
		{name: "Rows_1k", n: 1000},
		{name: "Rows_10k", n: 10000},
	}

	for _, sz := range sizes {
		b.Run(sz.name, func(b *testing.B) {
			rows := makeAllocSSRRows(sz.n)
			a := newAllocSSRApp(rows, false, false)
			req := httptest.NewRequest(http.MethodGet, "/page", nil)

			warm, err := a.RenderToString(context.Background(), req)
			if err != nil {
				b.Fatalf("warmup RenderToString error: %v", err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(len(warm.HTML)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				res, err := a.RenderToString(context.Background(), req)
				if err != nil {
					b.Fatalf("RenderToString error: %v", err)
				}
				wave2SSRBenchStringSink = res.HTML
			}
			b.StopTimer()
			b.ReportMetric(float64(sz.n), "rows/op")
		})
	}
}

func BenchmarkWave2AllocSSRRenderToStream(b *testing.B) {
	sizes := []struct {
		name string
		n    int
	}{
		{name: "Small_10", n: 10},
		{name: "Rows_1k", n: 1000},
		{name: "Rows_10k", n: 10000},
	}

	for _, sz := range sizes {
		b.Run(sz.name, func(b *testing.B) {
			rows := makeAllocSSRRows(sz.n)
			a := newAllocSSRApp(rows, false, false)
			req := httptest.NewRequest(http.MethodGet, "/page", nil)
			w := newAllocDiscardWriter()

			w.reset(false)
			if err := a.RenderToStream(context.Background(), w, req); err != nil {
				b.Fatalf("warmup RenderToStream error: %v", err)
			}
			b.ReportAllocs()
			b.SetBytes(w.written)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w.reset(false)
				if err := a.RenderToStream(context.Background(), w, req); err != nil {
					b.Fatalf("RenderToStream error: %v", err)
				}
				wave2SSRBenchIntSink = w.written
			}
			b.StopTimer()
			b.ReportMetric(float64(sz.n), "rows/op")
		})
	}
}

func BenchmarkWave2AllocSSRRenderToStreamSuspense(b *testing.B) {
	sizes := []struct {
		name string
		n    int
	}{
		{name: "Small_10", n: 10},
		{name: "Rows_1k", n: 1000},
		{name: "Rows_10k", n: 10000},
	}

	for _, sz := range sizes {
		b.Run(sz.name, func(b *testing.B) {
			rows := makeAllocSSRRows(sz.n)
			a := newAllocSSRApp(rows, false, true)
			req := httptest.NewRequest(http.MethodGet, "/page", nil)
			w := newAllocDiscardWriter()

			w.reset(true)
			warmCtx := context.WithValue(context.Background(), allocStreamGateKey{}, w)
			if err := a.RenderToStream(warmCtx, w, req); err != nil {
				b.Fatalf("warmup RenderToStream(suspense) error: %v", err)
			}
			b.ReportAllocs()
			b.SetBytes(w.written)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w.reset(true)
				streamCtx := context.WithValue(context.Background(), allocStreamGateKey{}, w)
				if err := a.RenderToStream(streamCtx, w, req); err != nil {
					b.Fatalf("RenderToStream(suspense) error: %v", err)
				}
				wave2SSRBenchIntSink = w.written
			}
			b.StopTimer()
			b.ReportMetric(float64(sz.n), "rows/op")
		})
	}
}
