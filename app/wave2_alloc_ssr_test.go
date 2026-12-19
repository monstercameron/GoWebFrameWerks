//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	wave2SSRTableStyle  = css.Style(css.Width(css.Pct(100)), css.DisplayBlock())
	wave2SSRHeaderStyle = css.Style(css.Padding(css.Px(8)), css.Color("#111827"))
	wave2SSRRowStyle    = css.Style(css.Padding(css.Px(6)), css.Color("#1f2937"))
	wave2SSRCellStyle   = css.Style(css.Padding(css.Px(4)))
	wave2SSRActiveDecl  = css.Color("#047857")
)

type allocSSRRow struct {
	ID     int
	Key    string
	Name   string
	Dept   string
	Status string
	Score  int
	Active bool
	Href   string
}

func makeAllocSSRRows(n int) []allocSSRRow {
	depts := [...]string{"Platform", "Runtime", "Compiler", "Security", "Storage"}
	rows := make([]allocSSRRow, n)
	for i := 0; i < n; i++ {
		id := i + 1
		idStr := strconv.Itoa(id)
		active := (i & 1) == 0
		status := "idle"
		if active {
			status = "active"
		}
		rows[i] = allocSSRRow{
			ID:     id,
			Key:    idStr,
			Name:   "Node #" + idStr + " <prod&v1>",
			Dept:   depts[i%len(depts)],
			Status: status,
			Score:  (id * 37) % 1000,
			Active: active,
			Href:   "/nodes/" + idStr,
		}
	}
	return rows
}

func buildAllocSSRDynamicPage(rows []allocSSRRow) h.Node {
	titleSig := rx.New("Fleet Overview")
	totalSig := rx.New(len(rows))
	list := rx.NewKeyedList(rows, func(r allocSSRRow) string { return r.Key })

	return h.Section(
		head.Title("Wave2 Alloc SSR Table"),
		head.Meta("description", "Allocation and scaling guard table"),
		h.ID("w2-root"),
		h.H1(h.ID("w2-title"), h.BindText(titleSig.Get)),
		h.P(h.T("Rows: "), h.Span(h.ID("w2-row-count"), h.BindInt(totalSig.Get))),
		h.Table(
			h.ID("w2-table"),
			wave2SSRTableStyle,
			h.Attr("data-rows", strconv.Itoa(len(rows))),
			h.Thead(
				h.Tr(
					h.Th(wave2SSRHeaderStyle, h.T("ID")),
					h.Th(wave2SSRHeaderStyle, h.T("Name")),
					h.Th(wave2SSRHeaderStyle, h.T("Dept")),
					h.Th(wave2SSRHeaderStyle, h.T("Status")),
					h.Th(wave2SSRHeaderStyle, h.T("Score")),
				),
			),
			h.Tbody(
				h.For(list, func(_ context.Context, item rx.Read[allocSSRRow], idx rx.Read[int]) h.Node {
					r := item.Peek()
					return h.Tr(
						wave2SSRRowStyle,
						h.Attr("data-row-id", r.Key),
						h.BindAttr("data-status", func(t *rx.Track) string {
							return item.Get(t).Status
						}),
						css.When(func(t *rx.Track) bool {
							return item.Get(t).Active
						}, wave2SSRActiveDecl),
						h.Td(wave2SSRCellStyle, h.BindInt(func(t *rx.Track) int {
							return idx.Get(t) + 1
						})),
						h.Td(wave2SSRCellStyle, h.A(
							h.Href(r.Href),
							h.BindText(func(t *rx.Track) string {
								return item.Get(t).Name
							}),
						)),
						h.Td(wave2SSRCellStyle, h.T(r.Dept)),
						h.Td(wave2SSRCellStyle, h.BindText(func(t *rx.Track) string {
							return item.Get(t).Status
						})),
						h.Td(wave2SSRCellStyle, h.BindInt(func(t *rx.Track) int {
							return item.Get(t).Score
						})),
					)
				}),
			),
		),
	)
}

func buildAllocSSRStaticPage(rows []allocSSRRow) h.Node {
	items := make([]h.Item, 0, len(rows)+2)
	items = append(items, h.ID("w2-static-list"), h.Attr("data-rows", strconv.Itoa(len(rows))))
	for i := range rows {
		r := rows[i]
		items = append(items, h.Li(
			h.Attr("data-row-id", r.Key),
			h.A(h.Href(r.Href), h.T(r.Name)),
			h.Span(h.T(r.Dept)),
			h.Span(h.T(r.Status)),
		))
	}
	return h.Section(
		head.Title("Wave2 Alloc SSR Static"),
		h.ID("w2-root"),
		h.Ul(items...),
	)
}

type allocStreamGateKey struct{}

// allocDiscardWriter is a lightweight ResponseWriter + Flusher that discards
// bytes and releases a channel-gated deferred Suspense resource on first Flush
// without using time.Sleep.
type allocDiscardWriter struct {
	header  http.Header
	status  int
	written int64
	flushes int
	flushed chan struct{}
	once    sync.Once
	res     *rx.Resource[[]allocSSRRow]
}

func newAllocDiscardWriter() *allocDiscardWriter {
	return &allocDiscardWriter{
		header: make(http.Header, 8),
	}
}

func (w *allocDiscardWriter) reset(streaming bool) {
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

func (w *allocDiscardWriter) Header() http.Header { return w.header }

func (w *allocDiscardWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

func (w *allocDiscardWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := io.Discard.Write(p)
	w.written += int64(n)
	return n, err
}

func (w *allocDiscardWriter) Flush() {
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

type allocStreamGateRecorder struct {
	*httptest.ResponseRecorder
	flushed chan struct{}
	once    sync.Once
	res     *rx.Resource[[]allocSSRRow]
}

func newAllocStreamGateRecorder() *allocStreamGateRecorder {
	return &allocStreamGateRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		flushed:          make(chan struct{}),
	}
}

func (r *allocStreamGateRecorder) Flush() {
	r.ResponseRecorder.Flush()
	r.once.Do(func() {
		close(r.flushed)
		for r.res != nil && r.res.State(rx.Untracked()) != rx.ResourceReady {
			runtime.Gosched()
		}
	})
}

type allocStreamGate interface {
	flushedChan() <-chan struct{}
	setResource(*rx.Resource[[]allocSSRRow])
}

func (w *allocDiscardWriter) flushedChan() <-chan struct{}              { return w.flushed }
func (w *allocDiscardWriter) setResource(r *rx.Resource[[]allocSSRRow]) { w.res = r }
func (r *allocStreamGateRecorder) flushedChan() <-chan struct{}         { return r.flushed }
func (r *allocStreamGateRecorder) setResource(res *rx.Resource[[]allocSSRRow]) {
	r.res = res
}

func newAllocSSRApp(rows []allocSSRRow, static bool, suspense bool) *App {
	mux := router.New()
	mux.Handle("/page", func(ctx context.Context, _ *router.Context) h.Node {
		if !suspense {
			if static {
				return buildAllocSSRStaticPage(rows)
			}
			return buildAllocSSRDynamicPage(rows)
		}
		gate, _ := ctx.Value(allocStreamGateKey{}).(allocStreamGate)
		res := rx.NewResource(ctx, func(rctx context.Context) ([]allocSSRRow, error) {
			if gate != nil && gate.flushedChan() != nil {
				select {
				case <-gate.flushedChan():
				case <-rctx.Done():
					return nil, rctx.Err()
				}
			}
			return rows, nil
		})
		if gate != nil {
			gate.setResource(res)
		}
		return h.Main(
			head.Title("Wave2 Alloc SSR Stream"),
			h.H1(h.T("Streaming")),
			h.Suspense(
				h.Div(h.ID("w2-fallback"), h.T("Loading...")),
				func(_ context.Context) h.Node {
					return h.Await(res, func(_ context.Context, data rx.Read[[]allocSSRRow]) h.Node {
						if static {
							return buildAllocSSRStaticPage(data.Peek())
						}
						return buildAllocSSRDynamicPage(data.Peek())
					})
				},
			),
		)
	})
	return New(mux, WithBuildHash("w2-alloc-ssr-v1"), WithDocument(DefaultDocument))
}

func measureAllocsAndBytes(runs int, fn func()) (allocsPerRun float64, bytesPerRun float64) {
	fn() // Warm up caches, lazy init, and one-time allocations.
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < runs; i++ {
		fn()
	}
	runtime.ReadMemStats(&after)
	allocsPerRun = float64(after.Mallocs-before.Mallocs) / float64(runs)
	bytesPerRun = float64(after.TotalAlloc-before.TotalAlloc) / float64(runs)
	return allocsPerRun, bytesPerRun
}

func assertNoGoroutineLeak(t *testing.T, before int) {
	t.Helper()
	// Give just-finished worker/chunk goroutines a chance to finish unwinding.
	deadline := time.Now().Add(500 * time.Millisecond)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if prof := pprof.Lookup("goroutineleak"); prof != nil && prof.Count() > 0 {
		var buf bytes.Buffer
		_ = prof.WriteTo(&buf, 2)
		t.Fatalf("goroutineleak profile reported %d leaked goroutines:\n%s", prof.Count(), buf.String())
	}
	if got := runtime.NumGoroutine(); got > before {
		stack := make([]byte, 64*1024)
		n := runtime.Stack(stack, true)
		t.Fatalf("goroutine count got %d, want <= %d\n%s", got, before, string(stack[:n]))
	}
}

func gunzipAll(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip.NewReader error: %v", err)
	}
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip read error: %v", err)
	}
	return string(out)
}

func TestWave2AllocSSRAllocsPerRunCeilings(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	rows10 := makeAllocSSRRows(10)
	rows1k := makeAllocSSRRows(1000)
	rows10k := makeAllocSSRRows(10000)

	cases := []struct {
		name        string
		rows        []allocSSRRow
		mode        string // "string", "stream", "stream-suspense"
		static      bool
		runs        int
		maxAllocs   float64
		wantMarkers []string
	}{
		{
			name:        "RenderToString_Dynamic_10",
			rows:        rows10,
			mode:        "string",
			runs:        20,
			maxAllocs:   1800, // baseline ~879 allocs/run
			wantMarkers: []string{`data-rows="10"`, `data-row-id="1"`, `data-row-id="10"`},
		},
		{
			name:        "RenderToString_Dynamic_1k",
			rows:        rows1k,
			mode:        "string",
			runs:        5,
			maxAllocs:   110000, // baseline ~67050 allocs/run
			wantMarkers: []string{`data-rows="1000"`, `data-row-id="1"`, `data-row-id="1000"`},
		},
		{
			name:        "RenderToString_Dynamic_10k",
			rows:        rows10k,
			mode:        "string",
			runs:        2,
			maxAllocs:   1100000, // baseline ~669191 allocs/run
			wantMarkers: []string{`data-rows="10000"`, `data-row-id="1"`, `data-row-id="10000"`},
		},
		{
			name:        "RenderToString_Static_1k",
			rows:        rows1k,
			mode:        "string",
			static:      true,
			runs:        5,
			maxAllocs:   28000, // baseline ~16160 allocs/run
			wantMarkers: []string{`data-rows="1000"`, `data-row-id="1"`, `data-row-id="1000"`},
		},
		{
			name:        "RenderToString_Static_10k",
			rows:        rows10k,
			mode:        "string",
			static:      true,
			runs:        2,
			maxAllocs:   260000, // baseline ~160183 allocs/run
			wantMarkers: []string{`data-rows="10000"`, `data-row-id="1"`, `data-row-id="10000"`},
		},
		{
			name:        "RenderToStream_NoSuspense_10",
			rows:        rows10,
			mode:        "stream",
			runs:        20,
			maxAllocs:   1800, // baseline ~884 allocs/run
			wantMarkers: []string{`data-rows="10"`, `data-row-id="1"`, `data-row-id="10"`},
		},
		{
			name:        "RenderToStream_NoSuspense_1k",
			rows:        rows1k,
			mode:        "stream",
			runs:        5,
			maxAllocs:   110000, // baseline ~67058 allocs/run
			wantMarkers: []string{`data-rows="1000"`, `data-row-id="1"`, `data-row-id="1000"`},
		},
		{
			name:        "RenderToStream_NoSuspense_10k",
			rows:        rows10k,
			mode:        "stream",
			runs:        2,
			maxAllocs:   1100000, // baseline ~669201 allocs/run
			wantMarkers: []string{`data-rows="10000"`, `data-row-id="1"`, `data-row-id="10000"`},
		},
		{
			name:        "RenderToStream_Suspense_10",
			rows:        rows10,
			mode:        "stream-suspense",
			runs:        10,
			maxAllocs:   2000, // baseline ~995 allocs/run
			wantMarkers: []string{`data-fw-suspense="1"`, `<template data-fw-chunk="1">`, `data-rows="10"`, `data-row-id="10"`},
		},
		{
			name:        "RenderToStream_Suspense_1k",
			rows:        rows1k,
			mode:        "stream-suspense",
			runs:        4,
			maxAllocs:   115000, // baseline ~67174 allocs/run
			wantMarkers: []string{`data-fw-suspense="1"`, `<template data-fw-chunk="1">`, `data-rows="1000"`, `data-row-id="1000"`},
		},
		{
			name:        "RenderToStream_Suspense_10k",
			rows:        rows10k,
			mode:        "stream-suspense",
			runs:        2,
			maxAllocs:   1100000, // baseline ~669328 allocs/run
			wantMarkers: []string{`data-fw-suspense="1"`, `<template data-fw-chunk="1">`, `data-rows="10000"`, `data-row-id="10000"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			suspense := tc.mode == "stream-suspense"
			a := newAllocSSRApp(tc.rows, tc.static, suspense)
			req := httptest.NewRequest(http.MethodGet, "/page", nil)
			baseGoroutines := runtime.NumGoroutine()

			// Verify observable output before measuring allocations.
			var outHTML string
			switch tc.mode {
			case "string":
				res, err := a.RenderToString(context.Background(), req)
				if err != nil {
					t.Fatalf("RenderToString error: %v", err)
				}
				if res.Status != http.StatusOK {
					t.Fatalf("status got %d, want %d", res.Status, http.StatusOK)
				}
				outHTML = res.HTML
			case "stream":
				rec := httptest.NewRecorder()
				if err := a.RenderToStream(context.Background(), rec, req); err != nil {
					t.Fatalf("RenderToStream error: %v", err)
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("status got %d, want %d", rec.Code, http.StatusOK)
				}
				outHTML = rec.Body.String()
			case "stream-suspense":
				rec := newAllocStreamGateRecorder()
				streamCtx := context.WithValue(context.Background(), allocStreamGateKey{}, rec)
				if err := a.RenderToStream(streamCtx, rec, req); err != nil {
					t.Fatalf("RenderToStream(suspense) error: %v", err)
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("status got %d, want %d", rec.Code, http.StatusOK)
				}
				outHTML = rec.Body.String()
			}
			for _, m := range tc.wantMarkers {
				if !strings.Contains(outHTML, m) {
					t.Fatalf("output missing marker %q (len=%d)", m, len(outHTML))
				}
			}

			w := newAllocDiscardWriter()
			var gotAllocs float64
			switch tc.mode {
			case "string":
				gotAllocs = testing.AllocsPerRun(tc.runs, func() {
					res, err := a.RenderToString(context.Background(), req)
					if err != nil || len(res.HTML) == 0 {
						t.Fatalf("RenderToString failed: err=%v len=%d", err, len(res.HTML))
					}
				})
			case "stream":
				gotAllocs = testing.AllocsPerRun(tc.runs, func() {
					w.reset(false)
					if err := a.RenderToStream(context.Background(), w, req); err != nil || w.written == 0 {
						t.Fatalf("RenderToStream failed: err=%v written=%d", err, w.written)
					}
				})
			case "stream-suspense":
				gotAllocs = testing.AllocsPerRun(tc.runs, func() {
					w.reset(true)
					streamCtx := context.WithValue(context.Background(), allocStreamGateKey{}, w)
					if err := a.RenderToStream(streamCtx, w, req); err != nil || w.written == 0 {
						t.Fatalf("RenderToStream(suspense) failed: err=%v written=%d", err, w.written)
					}
				})
			}

			t.Logf("%s: allocs/run=%.1f (%.2f allocs/row, ceiling=%.0f)",
				tc.name, gotAllocs, gotAllocs/float64(len(tc.rows)), tc.maxAllocs)

			if gotAllocs > tc.maxAllocs {
				t.Fatalf("AllocsPerRun got %.1f, want <= %.1f", gotAllocs, tc.maxAllocs)
			}
			assertNoGoroutineLeak(t, baseGoroutines)
		})
	}
}

func TestWave2AllocSSRLinearScaling(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	rows1k := makeAllocSSRRows(1000)
	rows10k := makeAllocSSRRows(10000)

	cases := []struct {
		name           string
		render         func(rows []allocSSRRow) func()
		maxRatio       float64
		minBytesPerRow float64
		maxBytesPerRow float64
	}{
		{
			name: "RenderNodeSSR_Dynamic",
			render: func(rows []allocSSRRow) func() {
				return func() {
					ctx, owner := rx.NewRootContext(context.Background())
					out := RenderNodeSSR(ctx, buildAllocSSRDynamicPage(rows), css.NewSink(), head.NewCollector(), nil)
					owner.Dispose()
					if len(out) == 0 {
						t.Fatal("RenderNodeSSR returned empty output")
					}
				}
			},
			maxRatio:       1.35,
			minBytesPerRow: 500,
			maxBytesPerRow: 9000,
		},
		{
			name: "RenderToString_Dynamic",
			render: func(rows []allocSSRRow) func() {
				a := newAllocSSRApp(rows, false, false)
				req := httptest.NewRequest(http.MethodGet, "/page", nil)
				return func() {
					res, err := a.RenderToString(context.Background(), req)
					if err != nil || len(res.HTML) == 0 {
						t.Fatalf("RenderToString failed: err=%v len=%d", err, len(res.HTML))
					}
				}
			},
			maxRatio:       1.35,
			minBytesPerRow: 500,
			maxBytesPerRow: 10000,
		},
		{
			name: "RenderToString_Static",
			render: func(rows []allocSSRRow) func() {
				a := newAllocSSRApp(rows, true, false)
				req := httptest.NewRequest(http.MethodGet, "/page", nil)
				return func() {
					res, err := a.RenderToString(context.Background(), req)
					if err != nil || len(res.HTML) == 0 {
						t.Fatalf("RenderToString(static) failed: err=%v len=%d", err, len(res.HTML))
					}
				}
			},
			maxRatio:       1.35,
			minBytesPerRow: 200,
			maxBytesPerRow: 3000,
		},
		{
			name: "RenderToStream_NoSuspense",
			render: func(rows []allocSSRRow) func() {
				a := newAllocSSRApp(rows, false, false)
				req := httptest.NewRequest(http.MethodGet, "/page", nil)
				w := newAllocDiscardWriter()
				return func() {
					w.reset(false)
					if err := a.RenderToStream(context.Background(), w, req); err != nil || w.written == 0 {
						t.Fatalf("RenderToStream failed: err=%v written=%d", err, w.written)
					}
				}
			},
			maxRatio:       1.35,
			minBytesPerRow: 500,
			maxBytesPerRow: 11000,
		},
		{
			name: "RenderToStream_Suspense",
			render: func(rows []allocSSRRow) func() {
				a := newAllocSSRApp(rows, false, true)
				req := httptest.NewRequest(http.MethodGet, "/page", nil)
				w := newAllocDiscardWriter()
				return func() {
					w.reset(true)
					streamCtx := context.WithValue(context.Background(), allocStreamGateKey{}, w)
					if err := a.RenderToStream(streamCtx, w, req); err != nil || w.written == 0 {
						t.Fatalf("RenderToStream(suspense) failed: err=%v written=%d", err, w.written)
					}
				}
			},
			maxRatio:       1.35,
			minBytesPerRow: 500,
			maxBytesPerRow: 12000,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allocs1k, bytes1k := measureAllocsAndBytes(5, tc.render(rows1k))
			allocs10k, bytes10k := measureAllocsAndBytes(2, tc.render(rows10k))

			allocsPerRow1k := allocs1k / 1000.0
			allocsPerRow10k := allocs10k / 10000.0
			bytesPerRow1k := bytes1k / 1000.0
			bytesPerRow10k := bytes10k / 10000.0

			allocRatio := allocsPerRow10k / allocsPerRow1k
			byteRatio := bytesPerRow10k / bytesPerRow1k

			t.Logf("%s: 1k=%.1f B/row (%.2f allocs/row), 10k=%.1f B/row (%.2f allocs/row), ratio B=%.3fx alloc=%.3fx",
				tc.name, bytesPerRow1k, allocsPerRow1k, bytesPerRow10k, allocsPerRow10k, byteRatio, allocRatio)

			if bytesPerRow10k < tc.minBytesPerRow || bytesPerRow10k > tc.maxBytesPerRow {
				t.Fatalf("10k bytes/row got %.1f, want in [%.1f, %.1f]", bytesPerRow10k, tc.minBytesPerRow, tc.maxBytesPerRow)
			}
			if byteRatio > tc.maxRatio {
				t.Fatalf("bytes/row scaling ratio (10k/1k) got %.3fx, want <= %.3fx (1k=%.1f B/row, 10k=%.1f B/row)",
					byteRatio, tc.maxRatio, bytesPerRow1k, bytesPerRow10k)
			}
			if allocRatio > tc.maxRatio {
				t.Fatalf("allocs/row scaling ratio (10k/1k) got %.3fx, want <= %.3fx (1k=%.2f, 10k=%.2f)",
					allocRatio, tc.maxRatio, allocsPerRow1k, allocsPerRow10k)
			}
		})
	}
}

type poolIsolationFixture struct {
	id         string
	path       string
	secretHTML string
	secretHead string
	secretBoot string
	secretCSS  string
	secretBag  string
	secretHdr  string
	extraPad   int
	withBag    bool
	suspense   bool
}

func (f poolIsolationFixture) markers() []string {
	m := []string{f.secretHTML, f.secretHead, f.secretBoot, f.secretCSS, f.secretHdr}
	if f.withBag {
		m = append(m, f.secretBag)
	}
	return m
}

type poolStreamGateKey struct{}

type poolStreamGate struct {
	*httptest.ResponseRecorder
	flushed chan struct{}
	once    sync.Once
	res     *rx.Resource[string]
}

func newPoolStreamGate() *poolStreamGate {
	return &poolStreamGate{
		ResponseRecorder: httptest.NewRecorder(),
		flushed:          make(chan struct{}),
	}
}

func (g *poolStreamGate) Flush() {
	g.ResponseRecorder.Flush()
	g.once.Do(func() {
		close(g.flushed)
		for g.res != nil && g.res.State(rx.Untracked()) != rx.ResourceReady {
			runtime.Gosched()
		}
	})
}

func newPoolIsolationApp(fixtures map[string]poolIsolationFixture) *App {
	reg := rpc.NewRegistry()
	metaQ := rpc.Query[string, string](reg, "tenant_meta")
	rpc.Handle(reg, metaQ, func(ctx context.Context, id string) (string, error) {
		fx := fixtures[id]
		_ = rpc.ResponseHeader(ctx, "X-Tenant-Token", fx.secretHdr)
		return fx.secretBoot, nil
	})

	mux := router.New()
	mux.Handle("/doc/{id}", router.Loaded(
		func(ctx context.Context, rc *router.Context) (string, error) {
			id := rc.PathValue("id")
			return metaQ.Call(ctx, id)
		},
		func(ctx context.Context, rc *router.Context, bootData rx.Read[string]) h.Node {
			id := rc.PathValue("id")
			fx, ok := fixtures[id]
			if !ok {
				return h.Div(h.T("unknown"))
			}
			if fx.withBag {
				if bag, hasBag := rx.PersistBagFromContext(ctx); hasBag {
					bag.SetRaw("tenant_state", fx.secretBag)
				}
			}
			pad := strings.Repeat("p", fx.extraPad)
			content := h.Section(
				head.Title(fx.secretHead),
				head.Meta("description", fx.secretHead),
				h.ID("tenant-"+fx.id),
				css.BindProp("--tenant-marker", func(*rx.Track) string { return `"` + fx.secretCSS + `"` }),
				h.Attr("data-boot-len", strconv.Itoa(len(bootData.Peek()))),
				h.P(h.T(fx.secretHTML)),
				h.P(h.T(pad)),
			)
			if !fx.suspense {
				return content
			}
			gate, _ := ctx.Value(poolStreamGateKey{}).(*poolStreamGate)
			res := rx.NewResource(ctx, func(rctx context.Context) (string, error) {
				if gate != nil {
					select {
					case <-gate.flushed:
					case <-rctx.Done():
						return "", rctx.Err()
					}
				}
				return fx.secretHTML + "-chunk", nil
			})
			if gate != nil {
				gate.res = res
			}
			return h.Main(
				head.Title(fx.secretHead),
				h.Div(h.ID("shell-"+fx.id), h.T("shell-"+fx.id)),
				h.Suspense(
					h.Div(h.T("loading-"+fx.id)),
					func(context.Context) h.Node {
						return h.Await(res, func(_ context.Context, val rx.Read[string]) h.Node {
							return h.Section(
								css.BindProp("--tenant-marker", func(*rx.Track) string { return `"` + fx.secretCSS + `"` }),
								h.P(h.T(val.Peek())),
								h.P(h.T(pad)),
							)
						})
					},
				),
			)
		},
	))
	mux.Handle("/short", func(_ context.Context, _ *router.Context) h.Node {
		return h.P(h.T("SHORT_TINY_OK"))
	})

	return New(mux, WithRPC(reg), WithBuildHash("w2-pool-v1"), WithDocument(DefaultDocument))
}

func assertNoMarkers(t *testing.T, label, haystack string, forbidden []string) {
	t.Helper()
	for _, tok := range forbidden {
		if tok != "" && strings.Contains(haystack, tok) {
			t.Fatalf("%s leaked forbidden marker %q", label, tok)
		}
	}
}

func assertAllMarkers(t *testing.T, label, haystack string, want []string) {
	t.Helper()
	for _, tok := range want {
		if tok != "" && !strings.Contains(haystack, tok) {
			t.Fatalf("%s missing expected marker %q", label, tok)
		}
	}
}

func TestWave2AllocSSRBufferPoolingNoLeak(t *testing.T) {
	makeFX := func(id string, pad int, withBag, suspense bool) poolIsolationFixture {
		return poolIsolationFixture{
			id:         id,
			path:       "/doc/" + id,
			secretHTML: "SECRET_HTML_" + id + "_9f8e7d6c",
			secretHead: "SECRET_HEAD_" + id + "_1a2b3c4d",
			secretBoot: "SECRET_BOOT_" + id + "_5e6f7a8b",
			secretCSS:  "SECRET_CSS_" + id + "_c0ffee42",
			secretBag:  "SECRET_BAG_" + id + "_deadbeef",
			secretHdr:  "SECRET_HDR_" + id + "_feedface",
			extraPad:   pad,
			withBag:    withBag,
			suspense:   suspense,
		}
	}

	t.Run("RenderToString_SequentialABAB", func(t *testing.T) {
		fxA := makeFX("ALPHA", 4096, true, false)
		fxB := makeFX("BETA", 32, false, false)
		a := newPoolIsolationApp(map[string]poolIsolationFixture{"ALPHA": fxA, "BETA": fxB})

		seq := []struct {
			cur, other poolIsolationFixture
		}{
			{fxA, fxB},
			{fxB, fxA},
			{fxA, fxB},
			{fxB, fxA},
		}
		for i, step := range seq {
			req := httptest.NewRequest(http.MethodGet, step.cur.path, nil)
			res, err := a.RenderToString(context.Background(), req)
			if err != nil {
				t.Fatalf("step %d (%s) error: %v", i, step.cur.id, err)
			}
			assertAllMarkers(t, step.cur.id+" HTML", res.HTML, []string{step.cur.secretHTML, step.cur.secretHead, step.cur.secretBoot, step.cur.secretCSS})
			assertNoMarkers(t, step.cur.id+" HTML", res.HTML, step.other.markers())
			assertNoMarkers(t, step.cur.id+" CSS", res.CSS, step.other.markers())
			assertNoMarkers(t, step.cur.id+" BootJSON", string(res.BootJSON), step.other.markers())
			if got := res.Headers.Get("X-Tenant-Token"); got != step.cur.secretHdr {
				t.Fatalf("step %d header got %q, want %q", i, got, step.cur.secretHdr)
			}
			if step.cur.withBag {
				if !strings.Contains(res.HTML, "__fw_persist__") || !strings.Contains(res.HTML, step.cur.secretBag) {
					t.Fatalf("step %d (%s) missing persist bag payload", i, step.cur.id)
				}
			} else {
				if strings.Contains(res.HTML, "__fw_persist__") || strings.Contains(res.HTML, fxA.secretBag) {
					t.Fatalf("step %d (%s) leaked persist bag from prior request", i, step.cur.id)
				}
			}
		}
	})

	t.Run("RenderToString_BootJSONMutationIsolation", func(t *testing.T) {
		fxA := makeFX("MUTA", 512, false, false)
		fxB := makeFX("MUTB", 512, false, false)
		a := newPoolIsolationApp(map[string]poolIsolationFixture{"MUTA": fxA, "MUTB": fxB})

		resA, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, fxA.path, nil))
		if err != nil {
			t.Fatalf("render A error: %v", err)
		}
		for i := range resA.BootJSON {
			resA.BootJSON[i] = 'X'
		}
		resB, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, fxB.path, nil))
		if err != nil {
			t.Fatalf("render B error: %v", err)
		}
		assertAllMarkers(t, "B BootJSON", string(resB.BootJSON), []string{fxB.secretBoot})
		assertNoMarkers(t, "B BootJSON", string(resB.BootJSON), []string{fxA.secretBoot, "XXXXXXXX"})
	})

	t.Run("RenderToStream_NoSuspense_AB", func(t *testing.T) {
		fxA := makeFX("STRA", 4096, false, false)
		fxB := makeFX("STRB", 32, false, false)
		a := newPoolIsolationApp(map[string]poolIsolationFixture{"STRA": fxA, "STRB": fxB})

		for _, step := range []struct{ cur, other poolIsolationFixture }{{fxA, fxB}, {fxB, fxA}} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, step.cur.path, nil)
			if err := a.RenderToStream(context.Background(), rec, req); err != nil {
				t.Fatalf("%s stream error: %v", step.cur.id, err)
			}
			body := rec.Body.String()
			assertAllMarkers(t, step.cur.id, body, []string{step.cur.secretHTML, step.cur.secretHead, step.cur.secretBoot, step.cur.secretCSS})
			assertNoMarkers(t, step.cur.id, body, step.other.markers())
			if got := rec.Header().Get("X-Tenant-Token"); got != step.cur.secretHdr {
				t.Fatalf("%s header got %q, want %q", step.cur.id, got, step.cur.secretHdr)
			}
		}
	})

	t.Run("RenderToStream_Suspense_AB", func(t *testing.T) {
		fxA := makeFX("SUSA", 4096, false, true)
		fxB := makeFX("SUSB", 32, false, true)
		a := newPoolIsolationApp(map[string]poolIsolationFixture{"SUSA": fxA, "SUSB": fxB})

		for _, step := range []struct{ cur, other poolIsolationFixture }{{fxA, fxB}, {fxB, fxA}} {
			rec := newPoolStreamGate()
			req := httptest.NewRequest(http.MethodGet, step.cur.path, nil)
			streamCtx := context.WithValue(context.Background(), poolStreamGateKey{}, rec)
			if err := a.RenderToStream(streamCtx, rec, req); err != nil {
				t.Fatalf("%s suspense stream error: %v", step.cur.id, err)
			}
			body := rec.Body.String()
			assertAllMarkers(t, step.cur.id, body, []string{`data-fw-suspense="1"`, `<template data-fw-chunk="1">`, step.cur.secretHTML, step.cur.secretHead, step.cur.secretBoot, step.cur.secretCSS})
			assertNoMarkers(t, step.cur.id, body, step.other.markers())
			if got := rec.Header().Get("X-Tenant-Token"); got != step.cur.secretHdr {
				t.Fatalf("%s header got %q, want %q", step.cur.id, got, step.cur.secretHdr)
			}
		}
	})

	t.Run("GzipPool_BufferedAndStream_AB", func(t *testing.T) {
		for _, mode := range []SSRMode{SSRBuffered, SSRStream} {
			modeName := "Buffered"
			susp := false
			if mode == SSRStream {
				modeName = "Stream"
				susp = true
			}
			t.Run(modeName, func(t *testing.T) {
				fxA := makeFX("GZA", 8192, false, susp)
				fxB := makeFX("GZB", 1024, false, susp)
				a := newPoolIsolationApp(map[string]poolIsolationFixture{"GZA": fxA, "GZB": fxB})
				handler := NewGzipMiddleware(128)(a.Handler(
					WithSSRMode(mode),
					WithCSPNonce(func(*http.Request) string { return "fixed-w2-nonce" }),
				))

				for _, step := range []struct{ cur, other poolIsolationFixture }{{fxA, fxB}, {fxB, fxA}, {fxA, fxB}} {
					rec := httptest.NewRecorder()
					req := httptest.NewRequest(http.MethodGet, step.cur.path, nil)
					req.Header.Set("Accept-Encoding", "gzip")
					handler.ServeHTTP(rec, req)
					if rec.Code != http.StatusOK {
						t.Fatalf("status got %d, want %d", rec.Code, http.StatusOK)
					}
					if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
						t.Fatalf("Content-Encoding got %q, want %q", got, "gzip")
					}
					body := gunzipAll(t, rec.Body.Bytes())
					assertAllMarkers(t, step.cur.id, body, []string{step.cur.secretHTML, step.cur.secretHead, step.cur.secretBoot, step.cur.secretCSS})
					assertNoMarkers(t, step.cur.id, body, step.other.markers())
					if got := rec.Header().Get("X-Tenant-Token"); got != step.cur.secretHdr {
						t.Fatalf("header got %q, want %q", got, step.cur.secretHdr)
					}
				}
			})
		}
	})

	t.Run("GzipPool_LargeCompressedThenSmallUncompressed", func(t *testing.T) {
		fxA := makeFX("BIGA", 16384, false, false)
		a := newPoolIsolationApp(map[string]poolIsolationFixture{"BIGA": fxA})
		handler := NewGzipMiddleware(4096)(a.Handler(WithSSRMode(SSRBuffered)))

		recA := httptest.NewRecorder()
		reqA := httptest.NewRequest(http.MethodGet, fxA.path, nil)
		reqA.Header.Set("Accept-Encoding", "gzip")
		handler.ServeHTTP(recA, reqA)
		if recA.Code != http.StatusOK || recA.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("large response got status=%d encoding=%q, want 200 gzip", recA.Code, recA.Header().Get("Content-Encoding"))
		}
		_ = gunzipAll(t, recA.Body.Bytes())

		recShort := httptest.NewRecorder()
		reqShort := httptest.NewRequest(http.MethodGet, "/short", nil)
		reqShort.Header.Set("Accept-Encoding", "gzip")
		handler.ServeHTTP(recShort, reqShort)
		if recShort.Code != http.StatusOK {
			t.Fatalf("short response status got %d, want %d", recShort.Code, http.StatusOK)
		}
		shortBody := recShort.Body.String()
		if recShort.Header().Get("Content-Encoding") == "gzip" {
			shortBody = gunzipAll(t, recShort.Body.Bytes())
		}
		assertAllMarkers(t, "short body", shortBody, []string{"SHORT_TINY_OK"})
		assertNoMarkers(t, "short body", shortBody, fxA.markers())
	})
}

func TestWave2AllocSSRConcurrentIsolation(t *testing.T) {
	const numTenants = 12
	fixtures := make(map[string]poolIsolationFixture, numTenants)
	streamFixtures := make(map[string]poolIsolationFixture, numTenants)
	tenantIDs := make([]string, numTenants)

	for i := 0; i < numTenants; i++ {
		id := "T" + strconv.Itoa(i)
		tenantIDs[i] = id
		pad := 64 + (i * 257)
		withBag := (i % 2) == 0
		fixtures[id] = poolIsolationFixture{
			id:         id,
			path:       "/doc/" + id,
			secretHTML: "CONC_HTML_" + id + "_sig" + strconv.Itoa(i*97+13),
			secretHead: "CONC_HEAD_" + id + "_sig" + strconv.Itoa(i*89+7),
			secretBoot: "CONC_BOOT_" + id + "_sig" + strconv.Itoa(i*71+5),
			secretCSS:  "CONC_CSS_" + id + "_sig" + strconv.Itoa(i*61+3),
			secretBag:  "CONC_BAG_" + id + "_sig" + strconv.Itoa(i*53+11),
			secretHdr:  "CONC_HDR_" + id + "_sig" + strconv.Itoa(i*43+19),
			extraPad:   pad,
			withBag:    withBag,
			suspense:   false,
		}
		sf := fixtures[id]
		sf.suspense = true
		sf.withBag = false
		streamFixtures[id] = sf
	}

	forbiddenByTenant := func(src map[string]poolIsolationFixture) map[string][]string {
		out := make(map[string][]string, len(src))
		for id := range src {
			var list []string
			for otherID, ofx := range src {
				if otherID == id {
					continue
				}
				list = append(list, ofx.markers()...)
			}
			out[id] = list
		}
		return out
	}

	t.Run("RenderToString_GoldenByteForByte", func(t *testing.T) {
		a := newPoolIsolationApp(fixtures)
		goldens := make(map[string]RenderResult, numTenants)
		for _, id := range tenantIDs {
			res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, fixtures[id].path, nil))
			if err != nil {
				t.Fatalf("golden render %s error: %v", id, err)
			}
			goldens[id] = res
		}
		baseGoroutines := runtime.NumGoroutine()

		const workers = 24
		const iters = 8
		bootPtrs := make(map[*byte]struct{}, workers*iters)
		var ptrMu sync.Mutex
		errCh := make(chan string, workers*iters)
		var wg sync.WaitGroup
		start := make(chan struct{})

		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(workerID int) {
				defer wg.Done()
				<-start
				for j := 0; j < iters; j++ {
					id := tenantIDs[(workerID+j)%numTenants]
					want := goldens[id]
					got, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, fixtures[id].path, nil))
					if err != nil {
						errCh <- id + ": err=" + err.Error()
						return
					}
					if got.Status != want.Status ||
						got.HTML != want.HTML ||
						got.CSS != want.CSS ||
						!bytes.Equal(got.BootJSON, want.BootJSON) ||
						got.Headers.Get("X-Tenant-Token") != want.Headers.Get("X-Tenant-Token") {
						errCh <- id + ": output diverged from golden"
						return
					}
					if len(got.BootJSON) > 0 {
						p := &got.BootJSON[0]
						ptrMu.Lock()
						if _, dup := bootPtrs[p]; dup {
							ptrMu.Unlock()
							errCh <- id + ": BootJSON backing buffer was shared across renders"
							return
						}
						bootPtrs[p] = struct{}{}
						ptrMu.Unlock()
					}
				}
			}(w)
		}
		close(start)
		wg.Wait()
		close(errCh)

		for msg := range errCh {
			t.Fatalf("concurrent RenderToString mismatch: %s", msg)
		}
		assertNoGoroutineLeak(t, baseGoroutines)
	})

	t.Run("RenderToStream_Suspense_ConcurrentIsolation", func(t *testing.T) {
		a := newPoolIsolationApp(streamFixtures)
		forbidden := forbiddenByTenant(streamFixtures)
		baseGoroutines := runtime.NumGoroutine()

		const workers = 24
		const iters = 5
		errCh := make(chan string, workers*iters)
		var wg sync.WaitGroup
		start := make(chan struct{})

		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(workerID int) {
				defer wg.Done()
				<-start
				for j := 0; j < iters; j++ {
					id := tenantIDs[(workerID+j)%numTenants]
					fx := streamFixtures[id]
					rec := newPoolStreamGate()
					req := httptest.NewRequest(http.MethodGet, fx.path, nil)
					streamCtx := context.WithValue(context.Background(), poolStreamGateKey{}, rec)
					if err := a.RenderToStream(streamCtx, rec, req); err != nil {
						errCh <- id + ": stream err=" + err.Error()
						return
					}
					body := rec.Body.String()
					if !strings.HasPrefix(body, "<!DOCTYPE html>") || !strings.HasSuffix(body, "</body></html>") {
						errCh <- id + ": malformed stream envelope"
						return
					}
					for _, tok := range []string{`data-fw-suspense="1"`, `<template data-fw-chunk="1">`, fx.secretHTML, fx.secretHead, fx.secretBoot, fx.secretCSS} {
						if !strings.Contains(body, tok) {
							errCh <- id + ": missing " + tok
							return
						}
					}
					for _, bad := range forbidden[id] {
						if strings.Contains(body, bad) {
							errCh <- id + ": leaked " + bad
							return
						}
					}
					if gotHdr := rec.Header().Get("X-Tenant-Token"); gotHdr != fx.secretHdr {
						errCh <- id + ": header got " + gotHdr + ", want " + fx.secretHdr
						return
					}
				}
			}(w)
		}
		close(start)
		wg.Wait()
		close(errCh)

		for msg := range errCh {
			t.Fatalf("concurrent RenderToStream isolation failure: %s", msg)
		}
		assertNoGoroutineLeak(t, baseGoroutines)
	})

	t.Run("GzipPool_Concurrent_BufferedAndStream", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			mode SSRMode
			src  map[string]poolIsolationFixture
		}{
			{name: "Buffered", mode: SSRBuffered, src: fixtures},
			{name: "Stream", mode: SSRStream, src: streamFixtures},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if tc.mode == SSRStream {
				}
				a := newPoolIsolationApp(tc.src)
				handler := NewGzipMiddleware(128)(a.Handler(
					WithSSRMode(tc.mode),
					WithCSPNonce(func(*http.Request) string { return "fixed-w2-nonce" }),
				))
				forbidden := forbiddenByTenant(tc.src)

				goldens := make(map[string]string, numTenants)
				for _, id := range tenantIDs {
					rec := httptest.NewRecorder()
					req := httptest.NewRequest(http.MethodGet, tc.src[id].path, nil)
					req.Header.Set("Accept-Encoding", "gzip")
					req.Header.Set(HeaderFWRequestID, "w2-req-"+id)
					handler.ServeHTTP(rec, req)
					if rec.Code != http.StatusOK {
						t.Fatalf("golden %s status got %d, want %d", id, rec.Code, http.StatusOK)
					}
					goldens[id] = gunzipAll(t, rec.Body.Bytes())
				}

				baseGoroutines := runtime.NumGoroutine()
				const workers = 16
				const iters = 4
				errCh := make(chan string, workers*iters)
				var wg sync.WaitGroup
				start := make(chan struct{})

				for w := 0; w < workers; w++ {
					wg.Add(1)
					go func(workerID int) {
						defer wg.Done()
						<-start
						for j := 0; j < iters; j++ {
							id := tenantIDs[(workerID+j)%numTenants]
							fx := tc.src[id]
							rec := httptest.NewRecorder()
							req := httptest.NewRequest(http.MethodGet, fx.path, nil)
							req.Header.Set("Accept-Encoding", "gzip")
							req.Header.Set(HeaderFWRequestID, "w2-req-"+id)
							handler.ServeHTTP(rec, req)
							if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
								errCh <- id + ": unexpected status/encoding"
								return
							}
							zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
							if err != nil {
								errCh <- id + ": gzip open err=" + err.Error()
								return
							}
							raw, err := io.ReadAll(zr)
							_ = zr.Close()
							if err != nil {
								errCh <- id + ": gzip read err=" + err.Error()
								return
							}
							body := string(raw)
							if tc.mode == SSRBuffered && body != goldens[id] {
								at := 0
								for at < len(body) && at < len(goldens[id]) && body[at] == goldens[id][at] {
									at++
								}
								lo := max(0, at-40)
								errCh <- id + ": gzipped buffered body diverged at byte " + strconv.Itoa(at) +
									" (gotLen=" + strconv.Itoa(len(body)) + " wantLen=" + strconv.Itoa(len(goldens[id])) +
									") got=" + strconv.Quote(body[lo:min(len(body), at+60)]) +
									" want=" + strconv.Quote(goldens[id][lo:min(len(goldens[id]), at+60)])
								return
							}
							for _, tok := range []string{fx.secretHTML, fx.secretHead, fx.secretBoot, fx.secretCSS} {
								if !strings.Contains(body, tok) {
									errCh <- id + ": missing " + tok
									return
								}
							}
							for _, bad := range forbidden[id] {
								if strings.Contains(body, bad) {
									errCh <- id + ": leaked " + bad
									return
								}
							}
							if gotHdr := rec.Header().Get("X-Tenant-Token"); gotHdr != fx.secretHdr {
								errCh <- id + ": header mismatch"
								return
							}
						}
					}(w)
				}
				close(start)
				wg.Wait()
				close(errCh)

				for msg := range errCh {
					t.Fatalf("concurrent gzip %s failure: %s", tc.name, msg)
				}
				assertNoGoroutineLeak(t, baseGoroutines)
			})
		}
	})
}
