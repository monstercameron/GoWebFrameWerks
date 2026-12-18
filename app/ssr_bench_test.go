//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	benchStringSink string
	benchIntSink    int

	benchTableStyle = css.Style(
		css.Width(css.Pct(100)),
		css.DisplayBlock(),
	)
	benchHeaderStyle = css.Style(
		css.Padding(css.Px(8)),
		css.Color("#111827"),
	)
	benchRowStyle = css.Style(
		css.Padding(css.Px(6)),
		css.Color("#1f2937"),
	)
	benchCellStyle = css.Style(
		css.Padding(css.Px(4)),
	)
	benchActiveDecl = css.Color("#047857")
)

type benchTableRow struct {
	ID     int
	Key    string
	Name   string
	Dept   string
	Status string
	Score  int
	Active bool
	Href   string
}

func makeBenchRows(n int) []benchTableRow {
	depts := [...]string{"Platform", "Runtime", "Compiler", "Security", "Storage"}
	rows := make([]benchTableRow, n)
	for i := 0; i < n; i++ {
		id := i + 1
		idStr := strconv.Itoa(id)
		active := (i & 1) == 0
		status := "idle"
		if active {
			status = "active"
		}
		rows[i] = benchTableRow{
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

func buildBenchTableNode(rows []benchTableRow) h.Node {
	titleSig := rx.New("Production Fleet Overview")
	totalSig := rx.New(len(rows))
	list := rx.NewKeyedList(rows, func(r benchTableRow) string { return r.Key })

	return h.Section(
		head.Title("SSR Benchmark Table"),
		head.Meta("description", "GoWebFrameWerks SSR throughput benchmark"),
		h.ID("bench-root"),
		h.H1(h.ID("bench-title"), h.BindText(titleSig.Get)),
		h.P(h.T("Rows: "), h.Span(h.ID("row-count"), h.BindInt(totalSig.Get))),
		h.Table(
			h.ID("bench-table"),
			benchTableStyle,
			h.Attr("data-rows", strconv.Itoa(len(rows))),
			h.Thead(
				h.Tr(
					h.Th(benchHeaderStyle, h.T("ID")),
					h.Th(benchHeaderStyle, h.T("Name")),
					h.Th(benchHeaderStyle, h.T("Department")),
					h.Th(benchHeaderStyle, h.T("Status")),
					h.Th(benchHeaderStyle, h.T("Score")),
				),
			),
			h.Tbody(
				h.For(list, func(_ context.Context, item rx.Read[benchTableRow], idx rx.Read[int]) h.Node {
					r := item.Peek()
					return h.Tr(
						benchRowStyle,
						h.Attr("data-row-id", r.Key),
						h.BindAttr("data-status", func(t *rx.Track) string {
							return item.Get(t).Status
						}),
						css.When(func(t *rx.Track) bool {
							return item.Get(t).Active
						}, benchActiveDecl),
						h.Td(benchCellStyle, h.BindInt(func(t *rx.Track) int {
							return idx.Get(t) + 1
						})),
						h.Td(benchCellStyle, h.A(
							h.Href(r.Href),
							h.BindText(func(t *rx.Track) string {
								return item.Get(t).Name
							}),
						)),
						h.Td(benchCellStyle, h.T(r.Dept)),
						h.Td(benchCellStyle, h.BindText(func(t *rx.Track) string {
							return item.Get(t).Status
						})),
						h.Td(benchCellStyle, h.BindInt(func(t *rx.Track) int {
							return item.Get(t).Score
						})),
					)
				}),
			),
		),
	)
}

func BenchmarkSSRRender100Rows(b *testing.B) {
	rows := makeBenchRows(100)

	b.Run("RenderNodeSSR", func(b *testing.B) {
		// Warm up once to determine deterministic byte size.
		ctx0, owner0 := rx.NewRootContext(context.Background())
		warmHTML := RenderNodeSSR(ctx0, buildBenchTableNode(rows), css.NewSink(), head.NewCollector(), nil)
		owner0.Dispose()
		if !strings.Contains(warmHTML, `data-rows="100"`) {
			b.Fatalf("unexpected SSR HTML output (len=%d)", len(warmHTML))
		}

		b.ReportAllocs()
		b.SetBytes(int64(len(warmHTML)))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			ctx, owner := rx.NewRootContext(context.Background())
			sink := css.NewSink()
			hc := head.NewCollector()
			html := RenderNodeSSR(ctx, buildBenchTableNode(rows), sink, hc, nil)
			benchStringSink = html
			owner.Dispose()
		}
	})

	b.Run("HTTPHandler", func(b *testing.B) {
		mux := router.New()
		mux.Handle("/table", func(_ context.Context, _ *router.Context) h.Node {
			return buildBenchTableNode(rows)
		})
		a := New(mux, WithBuildHash("bench-v1"))
		handler := a.Handler(WithSSRMode(SSRBuffered))

		warmReq := httptest.NewRequest(http.MethodGet, "/table", nil)
		warmRec := httptest.NewRecorder()
		handler.ServeHTTP(warmRec, warmReq)
		if warmRec.Code != http.StatusOK || !strings.Contains(warmRec.Body.String(), `data-rows="100"`) {
			b.Fatalf("unexpected handler response: status=%d len=%d", warmRec.Code, warmRec.Body.Len())
		}

		b.ReportAllocs()
		b.SetBytes(int64(warmRec.Body.Len()))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/table", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			benchIntSink = rec.Body.Len()
		}
	})
}

func BenchmarkSSRRender1000Rows(b *testing.B) {
	rows := makeBenchRows(1000)

	ctx0, owner0 := rx.NewRootContext(context.Background())
	warmHTML := RenderNodeSSR(ctx0, buildBenchTableNode(rows), css.NewSink(), head.NewCollector(), nil)
	owner0.Dispose()
	if !strings.Contains(warmHTML, `data-rows="1000"`) {
		b.Fatalf("unexpected SSR HTML output (len=%d)", len(warmHTML))
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(warmHTML)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctx, owner := rx.NewRootContext(context.Background())
		sink := css.NewSink()
		hc := head.NewCollector()
		html := RenderNodeSSR(ctx, buildBenchTableNode(rows), sink, hc, nil)
		benchStringSink = html
		owner.Dispose()
	}
}

type flushNotifyRecorder struct {
	*httptest.ResponseRecorder
	once    sync.Once
	flushed chan struct{}
	res     *rx.Resource[[]benchTableRow]
}

func newFlushNotifyRecorder() *flushNotifyRecorder {
	return &flushNotifyRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		flushed:          make(chan struct{}),
	}
}

func (f *flushNotifyRecorder) Flush() {
	f.ResponseRecorder.Flush()
	f.once.Do(func() {
		close(f.flushed)
		for f.res != nil && f.res.State(rx.Untracked()) != rx.ResourceReady {
			runtime.Gosched()
		}
	})
}

type streamGateKey struct{}

func BenchmarkSSRStreamingSuspense(b *testing.B) {
	rows := makeBenchRows(25)
	asyncStyle := css.Style(css.Color("#0369a1"), css.Padding(css.Px(8)))

	mux := router.New()
	mux.Handle("/stream", func(ctx context.Context, _ *router.Context) h.Node {
		rec, _ := ctx.Value(streamGateKey{}).(*flushNotifyRecorder)
		res := rx.NewResource(ctx, func(rctx context.Context) ([]benchTableRow, error) {
			if rec != nil {
				select {
				case <-rec.flushed:
				case <-rctx.Done():
					return nil, rctx.Err()
				}
			}
			return rows, nil
		})
		if rec != nil {
			rec.res = res
		}
		return h.Main(
			head.Title("Streaming Suspense Benchmark"),
			h.H1(h.T("Streaming SSR")),
			h.Suspense(
				h.Div(h.ID("stream-fallback"), h.T("Loading rows...")),
				func(context.Context) h.Node {
					return h.Await(res, func(_ context.Context, data rx.Read[[]benchTableRow]) h.Node {
						items := data.Peek()
						cells := make([]h.Item, 0, len(items)+2)
						cells = append(cells, h.ID("stream-resolved"), asyncStyle)
						for _, r := range items {
							cells = append(cells, h.Li(h.Attr("data-id", r.Key), h.T(r.Name)))
						}
						return h.Ul(cells...)
					})
				},
			),
		)
	})

	a := New(mux, WithBuildHash("bench-stream-v1"))
	handler := a.Handler(WithSSRMode(SSRStream), WithPreWasmStreamSwap())

	// Warm up and verify real out-of-order streaming chunk emission.
	warmRec := newFlushNotifyRecorder()
	warmReq := httptest.NewRequest(http.MethodGet, "/stream", nil)
	warmReq = warmReq.WithContext(context.WithValue(warmReq.Context(), streamGateKey{}, warmRec))
	handler.ServeHTTP(warmRec, warmReq)
	warmBody := warmRec.Body.String()
	if warmRec.Code != http.StatusOK ||
		!strings.Contains(warmBody, `data-fw-suspense="1"`) ||
		!strings.Contains(warmBody, `<template data-fw-chunk="1">`) ||
		!strings.Contains(warmBody, "Service Node #25") {
		b.Fatalf("unexpected streaming SSR output: status=%d len=%d", warmRec.Code, len(warmBody))
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(warmBody)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := newFlushNotifyRecorder()
		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		req = req.WithContext(context.WithValue(req.Context(), streamGateKey{}, rec))
		handler.ServeHTTP(rec, req)
		benchIntSink = rec.Body.Len()
	}
}

func BenchmarkSSREscapeBootJSON(b *testing.B) {
	payload := bootPayload{
		V:      1,
		Build:  "bench-v1",
		Config: bootConfig{ViewTransitions: true, HashMode: false},
		Route: bootRoute{
			Pattern: "/reports/{id}",
			Path:    "/reports/42",
			Status:  http.StatusOK,
			Params: map[string]string{
				"id":     "42",
				"filter": "a&b<c>d",
			},
			Loaders: map[string]any{
				"title":   "Quarterly Report </script><script>alert('xss')</script>",
				"notes":   "Line1\u2028Line2\u2029End & <tag attr=\"val\">",
				"snippet": "<!-- </script><img src=x onerror=alert(1)> --> & \u2028\u2029",
				"tags":    []string{"alpha&beta", "<script>", "prod>staging", "sep\u2028ok", "para\u2029ok"},
			},
		},
		Resources: map[string]any{
			"user": map[string]any{
				"name": "Ada <Lovelace> & Co.",
				"bio":  "Pioneer\u2028Mathematician\u2029</script>",
			},
		},
		CSS:    []string{"fw-a1b2c3", "fw-d4e5f6", "fw-112233", "fw-445566"},
		Locale: "en",
		Flags: map[string]bool{
			"streaming_ssr": true,
			"strict_csp":    true,
			"new_table":     false,
		},
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		b.Fatalf("marshal boot payload: %v", err)
	}
	// Go's json.Marshal escapes <, >, & by default; append raw unescaped XSS vectors
	// and raw UTF-8 U+2028 / U+2029 bytes to exercise every escape branch in EscapeBootJSON.
	rawWithVectors := append(
		raw[:len(raw)-1],
		[]byte(`,"xss":"</script><img src=x onerror=alert(1)>&a<b>c","sep":"`+"\u2028"+`mid`+"\u2029"+`"}`)...,
	)

	warm := EscapeBootJSON(rawWithVectors)
	if strings.Contains(warm, "</script>") || !strings.Contains(warm, `\u003c/script\u003e`) ||
		!strings.Contains(warm, `\u0026`) || !strings.Contains(warm, `\u2028`) || !strings.Contains(warm, `\u2029`) {
		b.Fatalf("EscapeBootJSON missed expected vectors: %s", warm)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(rawWithVectors)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchStringSink = EscapeBootJSON(rawWithVectors)
	}
}
