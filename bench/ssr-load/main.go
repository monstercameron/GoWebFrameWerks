//go:build !js || !wasm

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	resetStyle = css.BoxSizing("border-box")
	shellStyle = css.Style(
		css.DisplayBlock(),
		css.Padding(css.Px(16)),
		css.Color("#111827"),
	)
	navStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Px(12)),
		css.Padding(css.Px(8)),
	)
	kpiGridStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Px(12)),
		css.Margin(css.Px(8)),
	)
	kpiCardStyle = css.Style(
		css.Padding(css.Px(10)),
		css.Color("#0f172a"),
	)
	tableStyle = css.Style(
		css.Width(css.Pct(100)),
		css.DisplayBlock(),
	)
	headerStyle = css.Style(
		css.Padding(css.Px(8)),
		css.Color("#111827"),
	)
	rowStyle = css.Style(
		css.Padding(css.Px(6)),
		css.Color("#1f2937"),
	)
	cellStyle = css.Style(
		css.Padding(css.Px(4)),
	)
	footerStyle = css.Style(
		css.Padding(css.Px(8)),
		css.Color("#475569"),
	)
	activeDecl = css.Color("#047857")
)

type fleetRow struct {
	ID     int
	Key    string
	Name   string
	Dept   string
	Status string
	Score  int
	Active bool
	Href   string
}

func makeFleetRows(n int) []fleetRow {
	depts := [...]string{"Platform", "Runtime", "Compiler", "Security", "Storage"}
	rows := make([]fleetRow, n)
	for i := 0; i < n; i++ {
		id := i + 1
		idStr := strconv.Itoa(id)
		active := (i & 1) == 0
		status := "idle"
		if active {
			status = "active"
		}
		rows[i] = fleetRow{
			ID:     id,
			Key:    idStr,
			Name:   "Service Node #" + idStr + " <prod&v1>",
			Dept:   depts[i%len(depts)],
			Status: status,
			Score:  (id * 37) % 1000,
			Active: active,
			Href:   "/nodes/" + idStr,
		}
	}
	return rows
}

func buildFleetTable(rows []fleetRow) h.Node {
	titleSig := rx.New("Production Fleet Overview")
	totalSig := rx.New(len(rows))
	list := rx.NewKeyedList(rows, func(r fleetRow) string { return r.Key })

	return h.Section(
		h.ID("fleet-table-section"),
		h.H1(h.ID("fleet-title"), h.BindText(titleSig.Get)),
		h.P(h.T("Rows: "), h.Span(h.ID("row-count"), h.BindInt(totalSig.Get))),
		h.Table(
			h.ID("fleet-table"),
			tableStyle,
			h.Attr("data-rows", strconv.Itoa(len(rows))),
			h.Thead(
				h.Tr(
					h.Th(headerStyle, h.T("ID")),
					h.Th(headerStyle, h.T("Name")),
					h.Th(headerStyle, h.T("Department")),
					h.Th(headerStyle, h.T("Status")),
					h.Th(headerStyle, h.T("Score")),
				),
			),
			h.Tbody(
				h.For(list, func(_ context.Context, item rx.Read[fleetRow], idx rx.Read[int]) h.Node {
					r := item.Peek()
					return h.Tr(
						rowStyle,
						h.Attr("data-row-id", r.Key),
						h.BindAttr("data-status", func(t *rx.Track) string {
							return item.Get(t).Status
						}),
						css.When(func(t *rx.Track) bool {
							return item.Get(t).Active
						}, activeDecl),
						h.Td(cellStyle, h.BindInt(func(t *rx.Track) int {
							return idx.Get(t) + 1
						})),
						h.Td(cellStyle, h.A(
							h.Href(r.Href),
							h.BindText(func(t *rx.Track) string {
								return item.Get(t).Name
							}),
						)),
						h.Td(cellStyle, h.T(r.Dept)),
						h.Td(cellStyle, h.BindText(func(t *rx.Track) string {
							return item.Get(t).Status
						})),
						h.Td(cellStyle, h.BindInt(func(t *rx.Track) int {
							return item.Get(t).Score
						})),
					)
				}),
			),
		),
	)
}

func newHandler(rows []fleetRow, mode app.SSRMode) http.Handler {
	mux := router.New()
	mux.Layout(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.ID("app-shell"),
			shellStyle,
			head.TitleTemplate("%s | GoWebFrameWerks Fleet"),
			head.Robots("index,follow"),
			h.Header(
				h.Nav(
					navStyle,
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
				footerStyle,
				h.T("GoWebFrameWerks PERF-6 SSR Load Benchmark"),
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
				kpiGridStyle,
				h.Div(kpiCardStyle, h.T("Active: "), h.Span(h.ID("kpi-active"), h.BindInt(activeSig.Get))),
				h.Div(kpiCardStyle, h.T("Score: "), h.Span(h.ID("kpi-score"), h.BindInt(scoreSig.Get))),
				h.Div(kpiCardStyle, h.T("Region: "), h.Span(h.ID("kpi-region"), h.BindText(regionSig.Get))),
			)

			var tableBody h.Node
			if mode == app.SSRStream {
				gate, _ := ctx.Value(streamGateKey{}).(*benchResponseWriter)
				res := rx.NewResource(ctx, func(rctx context.Context) ([]fleetRow, error) {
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
						return h.Await(res, func(_ context.Context, data rx.Read[[]fleetRow]) h.Node {
							return buildFleetTable(data.Peek())
						})
					},
				)
			} else {
				tableBody = buildFleetTable(rows)
			}

			return h.Section(
				head.Title("Production Fleet"),
				head.Meta("description", "GoWebFrameWerks SSR load & tail-latency benchmark"),
				head.Property("og:title", "Production Fleet"),
				head.Canonical("https://bench.example.com/fleet"),
				h.ID("fleet-page"),
				kpiSection,
				tableBody,
			)
		})
	})

	a := app.New(
		mux,
		app.WithBuildHash("ssr-load-v1"),
		app.WithGlobalCSS(css.Reset(resetStyle)),
		app.WithDocument(app.DefaultDocument),
	)
	opts := []app.HandlerOption{app.WithSSRMode(mode)}
	if mode == app.SSRStream {
		opts = append(opts, app.WithPreWasmStreamSwap())
	}
	return a.Handler(opts...)
}

type streamGateKey struct{}

type benchResponseWriter struct {
	header  http.Header
	status  int
	written int64
	flushes int
	flushed chan struct{}
	once    sync.Once
	res     *rx.Resource[[]fleetRow]
}

func newBenchResponseWriter() *benchResponseWriter {
	return &benchResponseWriter{header: make(http.Header, 8)}
}

func (w *benchResponseWriter) reset(streaming bool) {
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

func (w *benchResponseWriter) Header() http.Header { return w.header }

func (w *benchResponseWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

func (w *benchResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := io.Discard.Write(p)
	w.written += int64(n)
	return n, err
}

func (w *benchResponseWriter) Flush() {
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

type loadReport struct {
	Timestamp        string         `json:"timestamp"`
	GoVersion        string         `json:"goVersion"`
	GOOS             string         `json:"goos"`
	GOARCH           string         `json:"goarch"`
	NumCPU           int            `json:"numCPU"`
	GOMAXPROCS       int            `json:"gomaxprocs"`
	Mode             string         `json:"mode"`
	Concurrency      int            `json:"concurrency"`
	Requests         int            `json:"requests"`
	Warmup           int            `json:"warmup"`
	Rows             int            `json:"rows"`
	ElapsedMs        float64        `json:"elapsedMs"`
	RPS              float64        `json:"rps"`
	ResponseBytes    int64          `json:"responseBytes"`
	AvgFlushesPerReq float64        `json:"avgFlushesPerReq"`
	AllocBytesPerReq float64        `json:"allocBytesPerReq"`
	AllocsPerReq     float64        `json:"allocsPerReq"`
	Errors           int64          `json:"errors"`
	LatencyMs        latencySummary `json:"latencyMs"`
}

type latencySummary struct {
	Min  float64 `json:"min"`
	Mean float64 `json:"mean"`
	P50  float64 `json:"p50"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	Max  float64 `json:"max"`
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func pctNs(sorted []int64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil((p/100.0)*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return float64(sorted[idx]) / 1e6
}

func main() {
	concurrency := flag.Int("concurrency", 16, "number of concurrent worker goroutines")
	requests := flag.Int("requests", 2000, "total measured SSR requests")
	warmup := flag.Int("warmup", 50, "warmup SSR requests before measurement")
	rowsFlag := flag.Int("rows", 100, "number of table rows in the SSR page")
	modeFlag := flag.String("mode", "buffered", "SSR mode: buffered or stream")
	formatFlag := flag.String("format", "both", "output format: both, table, or json")
	outPath := flag.String("out", "", "optional path to write JSON report")
	flag.Parse()

	if *concurrency < 1 {
		fmt.Fprintln(os.Stderr, "-concurrency must be >= 1")
		os.Exit(2)
	}
	if *requests < 1 {
		fmt.Fprintln(os.Stderr, "-requests must be >= 1")
		os.Exit(2)
	}
	if *rowsFlag < 1 {
		fmt.Fprintln(os.Stderr, "-rows must be >= 1")
		os.Exit(2)
	}

	var mode app.SSRMode
	switch strings.ToLower(strings.TrimSpace(*modeFlag)) {
	case "buffered":
		mode = app.SSRBuffered
	case "stream":
		mode = app.SSRStream
	default:
		fmt.Fprintf(os.Stderr, "invalid -mode %q (expected buffered or stream)\n", *modeFlag)
		os.Exit(2)
	}

	rows := makeFleetRows(*rowsFlag)
	handler := newHandler(rows, mode)

	// Verify realistic output once before warming up.
	verifyReq := httptest.NewRequest(http.MethodGet, "https://bench.example.com/fleet", nil)
	verifyRec := httptest.NewRecorder()
	handler.ServeHTTP(verifyRec, verifyReq)
	verifyBody := verifyRec.Body.String()
	if verifyRec.Code != http.StatusOK ||
		!strings.Contains(verifyBody, `id="app-shell"`) ||
		!strings.Contains(verifyBody, `data-rows="`+strconv.Itoa(*rowsFlag)+`"`) ||
		!strings.Contains(verifyBody, `<style`) ||
		!strings.Contains(verifyBody, `<title>Production Fleet | GoWebFrameWerks Fleet</title>`) {
		fmt.Fprintf(os.Stderr, "SSR verification failed: status=%d len=%d\n", verifyRec.Code, len(verifyBody))
		os.Exit(1)
	}

	// Warm up caches, goroutine stacks, and pools.
	streaming := mode == app.SSRStream
	warmWriter := newBenchResponseWriter()
	for i := 0; i < *warmup; i++ {
		warmWriter.reset(streaming)
		req := httptest.NewRequest(http.MethodGet, "https://bench.example.com/fleet", nil)
		if streaming {
			req = req.WithContext(context.WithValue(req.Context(), streamGateKey{}, warmWriter))
		}
		handler.ServeHTTP(warmWriter, req)
	}

	runtime.GC()
	var memBefore, memAfter runtime.MemStats
	runtime.ReadMemStats(&memBefore)

	latencies := make([]int64, *requests)
	var (
		nextIdx      atomic.Int64
		totalBytes   atomic.Int64
		totalFlushes atomic.Int64
		errCount     atomic.Int64
		wg           sync.WaitGroup
	)

	start := time.Now()
	wg.Add(*concurrency)
	for w := 0; w < *concurrency; w++ {
		go func() {
			defer wg.Done()
			rw := newBenchResponseWriter()
			for {
				idx := int(nextIdx.Add(1) - 1)
				if idx >= *requests {
					return
				}
				rw.reset(streaming)
				req := httptest.NewRequest(http.MethodGet, "https://bench.example.com/fleet", nil)
				if streaming {
					req = req.WithContext(context.WithValue(req.Context(), streamGateKey{}, rw))
				}
				t0 := time.Now()
				handler.ServeHTTP(rw, req)
				latencies[idx] = time.Since(t0).Nanoseconds()
				if rw.status != http.StatusOK {
					errCount.Add(1)
				}
				totalBytes.Add(rw.written)
				totalFlushes.Add(int64(rw.flushes))
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	runtime.ReadMemStats(&memAfter)

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	var sumNs int64
	for _, ns := range latencies {
		sumNs += ns
	}

	n := float64(*requests)
	allocBytesPerReq := float64(memAfter.TotalAlloc-memBefore.TotalAlloc) / n
	allocsPerReq := float64(memAfter.Mallocs-memBefore.Mallocs) / n
	rps := n / elapsed.Seconds()

	report := loadReport{
		Timestamp:        time.Now().UTC().Format(time.RFC3339),
		GoVersion:        runtime.Version(),
		GOOS:             runtime.GOOS,
		GOARCH:           runtime.GOARCH,
		NumCPU:           runtime.NumCPU(),
		GOMAXPROCS:       runtime.GOMAXPROCS(0),
		Mode:             strings.ToLower(*modeFlag),
		Concurrency:      *concurrency,
		Requests:         *requests,
		Warmup:           *warmup,
		Rows:             *rowsFlag,
		ElapsedMs:        round3(float64(elapsed.Nanoseconds()) / 1e6),
		RPS:              round3(rps),
		ResponseBytes:    totalBytes.Load() / int64(*requests),
		AvgFlushesPerReq: round3(float64(totalFlushes.Load()) / n),
		AllocBytesPerReq: round3(allocBytesPerReq),
		AllocsPerReq:     round3(allocsPerReq),
		Errors:           errCount.Load(),
		LatencyMs: latencySummary{
			Min:  round3(float64(latencies[0]) / 1e6),
			Mean: round3((float64(sumNs) / n) / 1e6),
			P50:  round3(pctNs(latencies, 50)),
			P95:  round3(pctNs(latencies, 95)),
			P99:  round3(pctNs(latencies, 99)),
			Max:  round3(float64(latencies[len(latencies)-1]) / 1e6),
		},
	}

	jsonBytes, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "marshal report: %v\n", err)
		os.Exit(1)
	}

	if *outPath != "" {
		if err := os.WriteFile(*outPath, append(jsonBytes, '\n'), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write %s: %v\n", *outPath, err)
			os.Exit(1)
		}
	}

	format := strings.ToLower(strings.TrimSpace(*formatFlag))
	if format == "table" || format == "both" {
		fmt.Printf("\n=== PERF-6 SSR Load & Tail-Latency Benchmark (%s, concurrency=%d, requests=%d, rows=%d) ===\n",
			report.Mode, report.Concurrency, report.Requests, report.Rows)
		fmt.Printf("%-24s %14s\n", "Metric", "Value")
		fmt.Println(strings.Repeat("-", 40))
		fmt.Printf("%-24s %14.1f req/s\n", "Throughput (RPS)", report.RPS)
		fmt.Printf("%-24s %14.3f ms\n", "Latency p50", report.LatencyMs.P50)
		fmt.Printf("%-24s %14.3f ms\n", "Latency p95", report.LatencyMs.P95)
		fmt.Printf("%-24s %14.3f ms\n", "Latency p99", report.LatencyMs.P99)
		fmt.Printf("%-24s %14.3f ms\n", "Latency mean", report.LatencyMs.Mean)
		fmt.Printf("%-24s %14.3f ms\n", "Latency min", report.LatencyMs.Min)
		fmt.Printf("%-24s %14.3f ms\n", "Latency max", report.LatencyMs.Max)
		fmt.Printf("%-24s %14d B\n", "Response size", report.ResponseBytes)
		fmt.Printf("%-24s %14.0f B/req\n", "Allocated bytes/req", report.AllocBytesPerReq)
		fmt.Printf("%-24s %14.1f allocs/req\n", "Allocations/req", report.AllocsPerReq)
		fmt.Printf("%-24s %14d\n", "HTTP non-200 errors", report.Errors)
		fmt.Println()
	}
	if format == "json" || format == "both" {
		fmt.Println(string(jsonBytes))
	}

	if report.Errors > 0 {
		os.Exit(1)
	}
}
