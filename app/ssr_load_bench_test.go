//go:build !js || !wasm

package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	loadResetStyle = css.BoxSizing("border-box")
	loadShellStyle = css.Style(
		css.DisplayBlock(),
		css.Padding(css.Px(16)),
		css.Color("#111827"),
	)
	loadNavStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Px(12)),
		css.Padding(css.Px(8)),
	)
	loadKpiGridStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Px(12)),
		css.Margin(css.Px(8)),
	)
	loadKpiCardStyle = css.Style(
		css.Padding(css.Px(10)),
		css.Color("#0f172a"),
	)
	loadFooterStyle = css.Style(
		css.Padding(css.Px(8)),
		css.Color("#475569"),
	)
)

type loadStreamGateKey struct{}

// discardResponseWriter is a lightweight http.ResponseWriter + http.Flusher
// used to benchmark full SSR HTTP handler throughput without allocating an
// unbounded httptest.ResponseRecorder body buffer per request.
type discardResponseWriter struct {
	header  http.Header
	status  int
	written int64
	flushes int
	flushed chan struct{}
	once    sync.Once
	res     *rx.Resource[[]benchTableRow]
}

func newDiscardResponseWriter() *discardResponseWriter {
	return &discardResponseWriter{
		header: make(http.Header, 8),
	}
}

func (w *discardResponseWriter) reset(streaming bool) {
	for k := range w.header {
		delete(w.header, k)
	}
	w.status = 0
	w.written = 0
	w.flushes = 0
	w.res = nil
	w.once = sync.Once{}
	if streaming {
		w.flushed = make(chan struct{})
	} else {
		w.flushed = nil
	}
}

func (w *discardResponseWriter) Header() http.Header {
	return w.header
}

func (w *discardResponseWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

func (w *discardResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := io.Discard.Write(p)
	w.written += int64(n)
	return n, err
}

func (w *discardResponseWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.flushes++
	if w.flushed != nil {
		w.once.Do(func() {
			close(w.flushed)
			for w.res != nil && w.res.State(rx.Untracked()) != rx.ResourceReady {
				runtime.Gosched()
			}
		})
	}
}

func newRealisticSSRHandler(rows []benchTableRow, mode SSRMode) http.Handler {
	mux := router.New()
	mux.Layout(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.ID("app-shell"),
			loadShellStyle,
			head.TitleTemplate("%s | GoWebFrameWerks Fleet"),
			head.Robots("index,follow"),
			h.Header(
				h.Nav(
					loadNavStyle,
					h.A(h.Href("/"), h.T("Overview")),
					h.A(h.Href("/fleet"), h.T("Fleet")),
					h.A(h.Href("/reports"), h.T("Reports")),
					h.A(h.Href("/settings"), h.T("Settings")),
				),
			),
			h.Main(
				h.ID("main-outlet"),
				outlet,
			),
			h.Footer(
				loadFooterStyle,
				h.T("GoWebFrameWerks SSR Load Benchmark"),
			),
		)
	}, func(r *router.Mux) {
		r.Handle("/fleet", func(ctx context.Context, _ *router.Context) h.Node {
			activeCount := 0
			totalScore := 0
			for i := range rows {
				if rows[i].Active {
					activeCount++
				}
				totalScore += rows[i].Score
			}
			activeSig := rx.New(activeCount)
			scoreSig := rx.New(totalScore)
			regionSig := rx.New("us-east-1")

			kpiSection := h.Div(
				h.ID("kpi-grid"),
				loadKpiGridStyle,
				h.Div(loadKpiCardStyle, h.T("Active: "), h.Span(h.ID("kpi-active"), h.BindInt(activeSig.Get))),
				h.Div(loadKpiCardStyle, h.T("Score: "), h.Span(h.ID("kpi-score"), h.BindInt(scoreSig.Get))),
				h.Div(loadKpiCardStyle, h.T("Region: "), h.Span(h.ID("kpi-region"), h.BindText(regionSig.Get))),
			)

			var tableBody h.Node
			if mode == SSRStream {
				gate, _ := ctx.Value(loadStreamGateKey{}).(*discardResponseWriter)
				res := rx.NewResource(ctx, func(rctx context.Context) ([]benchTableRow, error) {
					if gate != nil && gate.flushed != nil {
						select {
						case <-gate.flushed:
						case <-rctx.Done():
							return nil, rctx.Err()
						}
					}
					return rows, nil
				})
				if gate != nil {
					gate.res = res
				}
				tableBody = h.Suspense(
					h.Div(h.ID("fleet-fallback"), h.T("Loading fleet table...")),
					func(_ context.Context) h.Node {
						return h.Await(res, func(_ context.Context, data rx.Read[[]benchTableRow]) h.Node {
							return buildBenchTableNode(data.Peek())
						})
					},
				)
			} else {
				tableBody = buildBenchTableNode(rows)
			}

			return h.Section(
				head.Title("Production Fleet"),
				head.Meta("description", "Realistic SSR load benchmark with layout, 100-row reactive table, CSS sheet, and head tags"),
				head.Property("og:title", "Production Fleet"),
				head.Canonical("https://bench.example.com/fleet"),
				h.ID("fleet-page"),
				kpiSection,
				tableBody,
			)
		})
	})

	a := New(
		mux,
		WithBuildHash("ssr-load-v1"),
		WithGlobalCSS(css.Reset(loadResetStyle)),
		WithDocument(DefaultDocument),
	)
	opts := []HandlerOption{WithSSRMode(mode)}
	if mode == SSRStream {
		opts = append(opts, WithPreWasmStreamSwap())
	}
	return a.Handler(opts...)
}

func percentileDurationNs(sorted []int64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * (p / 100.0))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return float64(sorted[idx])
}

// BenchmarkSSRThroughputRealistic benchmarks realistic full-document SSR
// throughput and tail latency (layout + 100-row reactive table + CSS sheet +
// head tags) across buffered and streaming modes, serially and in parallel.
func BenchmarkSSRThroughputRealistic(b *testing.B) {
	rows := makeBenchRows(100)

	cases := []struct {
		name string
		mode SSRMode
	}{
		{name: "Buffered", mode: SSRBuffered},
		{name: "Stream", mode: SSRStream},
	}

	for _, tc := range cases {
		handler := newRealisticSSRHandler(rows, tc.mode)

		// Verify realistic HTML, layout, CSS, head tags, and 100 rows once up front.
		warmReq := httptest.NewRequest(http.MethodGet, "https://bench.example.com/fleet", nil)
		warmRec := httptest.NewRecorder()
		handler.ServeHTTP(warmRec, warmReq)
		warmBody := warmRec.Body.String()
		if warmRec.Code != http.StatusOK ||
			!strings.Contains(warmBody, `id="app-shell"`) ||
			!strings.Contains(warmBody, `data-rows="100"`) ||
			!strings.Contains(warmBody, `<style`) ||
			!strings.Contains(warmBody, `| GoWebFrameWerks Fleet</title>`) ||
			!strings.Contains(warmBody, `rel="canonical"`) {
			b.Fatalf("%s warmup check failed: status=%d len=%d", tc.name, warmRec.Code, len(warmBody))
		}
		warmBytes := int64(len(warmBody))

		b.Run(tc.name+"/Serial", func(b *testing.B) {
			w := newDiscardResponseWriter()
			latencies := make([]int64, 0, b.N)
			streaming := tc.mode == SSRStream

			b.ReportAllocs()
			b.SetBytes(warmBytes)
			b.ResetTimer()
			start := time.Now()
			for i := 0; i < b.N; i++ {
				w.reset(streaming)
				req := httptest.NewRequest(http.MethodGet, "https://bench.example.com/fleet", nil)
				if streaming {
					req = req.WithContext(context.WithValue(req.Context(), loadStreamGateKey{}, w))
				}
				t0 := time.Now()
				handler.ServeHTTP(w, req)
				latencies = append(latencies, time.Since(t0).Nanoseconds())
				if w.status != http.StatusOK {
					b.Fatalf("unexpected status %d", w.status)
				}
				benchIntSink = int(w.written)
			}
			elapsed := time.Since(start)
			b.StopTimer()

			sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
			if elapsed > 0 {
				b.ReportMetric(float64(b.N)/elapsed.Seconds(), "req/s")
			}
			b.ReportMetric(percentileDurationNs(latencies, 50)/1000.0, "p50-us")
			b.ReportMetric(percentileDurationNs(latencies, 95)/1000.0, "p95-us")
			b.ReportMetric(percentileDurationNs(latencies, 99)/1000.0, "p99-us")
		})

		b.Run(tc.name+"/Parallel", func(b *testing.B) {
			var (
				mu        sync.Mutex
				latencies = make([]int64, 0, b.N)
			)
			streaming := tc.mode == SSRStream

			b.ReportAllocs()
			b.SetBytes(warmBytes)
			b.ResetTimer()
			start := time.Now()
			b.RunParallel(func(pb *testing.PB) {
				w := newDiscardResponseWriter()
				local := make([]int64, 0, 256)
				for pb.Next() {
					w.reset(streaming)
					req := httptest.NewRequest(http.MethodGet, "https://bench.example.com/fleet", nil)
					if streaming {
						req = req.WithContext(context.WithValue(req.Context(), loadStreamGateKey{}, w))
					}
					t0 := time.Now()
					handler.ServeHTTP(w, req)
					local = append(local, time.Since(t0).Nanoseconds())
					if w.status != http.StatusOK {
						b.Errorf("unexpected status %d", w.status)
					}
				}
				mu.Lock()
				latencies = append(latencies, local...)
				mu.Unlock()
			})
			elapsed := time.Since(start)
			b.StopTimer()

			sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
			if elapsed > 0 {
				b.ReportMetric(float64(b.N)/elapsed.Seconds(), "req/s")
			}
			b.ReportMetric(percentileDurationNs(latencies, 50)/1000.0, "p50-us")
			b.ReportMetric(percentileDurationNs(latencies, 95)/1000.0, "p95-us")
			b.ReportMetric(percentileDurationNs(latencies, 99)/1000.0, "p99-us")
		})
	}
}

// Sanity test to ensure realistic SSR handler passes standard `go test ./app`.
func TestRealisticSSRHandlerSmoke(t *testing.T) {
	rows := makeBenchRows(10)
	for _, mode := range []SSRMode{SSRBuffered, SSRStream} {
		handler := newRealisticSSRHandler(rows, mode)
		req := httptest.NewRequest(http.MethodGet, "https://bench.example.com/fleet", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("mode=%v status=%d", mode, rec.Code)
		}
		if !strings.Contains(body, `data-rows="`+strconv.Itoa(len(rows))+`"`) {
			t.Fatalf("mode=%v missing data-rows attribute", mode)
		}
	}
}
