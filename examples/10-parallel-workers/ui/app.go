// Package ui defines the shared SSR and Wasm-hydrated workbench UI for
// GoWebFrameWerks example 10 (Multi-Core Web Workers Compute Workbench).
package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/10-parallel-workers/shared"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	pageStyle = css.Style(
		css.FontSans(),
		css.MaxWidth(css.Px(960)),
		css.MarginX(css.Auto),
		css.Padding(css.Rem(1.5)),
		css.Color("#0f172a"),
	)
	headerStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Rem(0.75)),
		css.MarginY(css.Rem(1)),
	)
	badgeOkStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.25)),
		css.RadiusFull(),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.Bg("#dcfce7"),
		css.Color("#166534"),
		css.Border("1px solid #86efac"),
	)
	badgeWarnStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.25)),
		css.RadiusFull(),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.Bg("#fef3c7"),
		css.Color("#92400e"),
		css.Border("1px solid #fcd34d"),
	)
	gridStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(2),
		css.Gap(css.Rem(1)),
		css.MarginY(css.Rem(1)),
	)
	cardStyle = css.Style(
		css.Padding(css.Rem(1)),
		css.Radius(css.Px(10)),
		css.Border("1px solid #cbd5e1"),
		css.Bg("#ffffff"),
	)
	btnStyle = css.Style(
		css.PaddingX(css.Rem(0.9)),
		css.PaddingY(css.Rem(0.5)),
		css.Radius(css.Px(6)),
		css.Border("1px solid #0284c7"),
		css.Bg("#0ea5e9"),
		css.Color("#ffffff"),
		css.FontSemibold(),
		css.CursorPointer(),
	)
	monoStyle = css.Style(
		css.FontMono(),
		css.FontSizeSM(),
		css.Padding(css.Rem(0.5)),
		css.Radius(css.Px(6)),
		css.Bg("#f8fafc"),
		css.Border("1px solid #e2e8f0"),
		css.MarginY(css.Rem(0.5)),
	)
	tableStyle = css.Style(
		css.WidthFull(),
		css.MarginY(css.Rem(0.75)),
		css.FontSizeSM(),
	)
)

// NewApp constructs the shared full-stack GoWebFrameWerks application wired
// with a parallel worker Pool backed by shared.PoolReg.
func NewApp() *app.App {
	mux := router.New()
	mux.Handle("/", WorkbenchPage)

	return app.New(
		mux,
		app.WithParallel(parallel.NewPool(shared.PoolReg)),
		app.WithBuildHash("ex10-parallel-workers"),
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box")),
		),
	)
}

func probeSharedRingCOI() (label string, ok bool) {
	ring, err := parallel.NewSharedRing(256)
	if err != nil {
		if errors.Is(err, parallel.ErrCOIRequired) {
			return "COI Required: SharedArrayBuffer unavailable", false
		}
		return "SharedRing Error: " + err.Error(), false
	}
	if _, werr := ring.Write([]byte("coi-ok")); werr == nil {
		var buf [6]byte
		_, _ = ring.Read(buf[:])
	}
	return "COI Active: SharedRing " + strconv.Itoa(ring.Capacity()) + "B", true
}

// WorkbenchPage renders the multi-core Web Workers compute workbench.
func WorkbenchPage(ctx context.Context, _ *router.Context) h.Node {
	coiLabel, coiOK := probeSharedRingCOI()
	badgeStyle := badgeWarnStyle
	if coiOK {
		badgeStyle = badgeOkStyle
	}

	metricsList := rx.NewKeyedList[string, shared.MetricRow](
		nil,
		func(r shared.MetricRow) string { return r.WorkerID },
	)
	streamErr := rx.New("")

	rx.Effect(ctx, func(effCtx context.Context, _ *rx.Track) {
		stop := parallel.SyncList(effCtx, shared.LiveMetrics, 0, metricsList, func(err error) {
			if err != nil && !errors.Is(err, context.Canceled) {
				streamErr.Set(err.Error())
			}
		})
		rx.OnCleanup(effCtx, stop)
	})

	primeBatches := []int{2000, 4000, 6000, 8000}
	primeAction := rx.NewAction(ctx, func(actCtx context.Context, batches []int) (string, error) {
		counts, err := parallel.Map(actCtx, batches, shared.PrimeBatch, parallel.WithConcurrency(4))
		if err != nil {
			return "", err
		}
		var b strings.Builder
		total := 0
		for i, c := range counts {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(strconv.Itoa(c))
			total += c
		}
		return "counts=[" + b.String() + "] total=" + strconv.Itoa(total), nil
	}, rx.WithConcurrency(rx.ActionDrop))

	hashAction := rx.NewAction(ctx, func(actCtx context.Context, size int) (string, error) {
		chunk := make(parallel.Bytes, size)
		for i := range chunk {
			chunk[i] = byte(i*31 + 7)
		}
		digest, err := shared.HashChunk.Run(actCtx, chunk)
		if err != nil {
			return "", err
		}
		cleared := true
		for _, v := range chunk {
			if v != 0 {
				cleared = false
				break
			}
		}
		status := "cleared=false"
		if cleared {
			status = "cleared=true"
		}
		return digest + " (" + status + ")", nil
	}, rx.WithConcurrency(rx.ActionDrop))

	return h.Div(
		head.Title("10: Parallel Workers Compute Workbench"),
		pageStyle,
		h.Header(
			headerStyle,
			h.Div(
				h.H1(h.Text("Multi-Core Web Workers Compute Workbench")),
				h.P(h.Text("Same-binary Go/Wasm Web Workers, Transferable Bytes, parallel.Map, SyncList, and SharedRing.")),
			),
			h.Span(
				badgeStyle,
				h.TestID("coi-badge"),
				h.Text(coiLabel),
			),
		),
		h.Div(
			gridStyle,
			h.Section(
				cardStyle,
				h.H2(h.Text("PrimeBatch Fan-Out (parallel.Map)")),
				h.P(h.Text("Distributes PrimeBatch across up to 4 cores while preserving slice order.")),
				h.Button(
					btnStyle,
					h.TestID("btn-prime-map"),
					h.DisabledIf(primeAction.Pending),
					h.OnClick(func(h.Event) {
						primeAction.Submit(primeBatches)
					}),
					h.BindText(func(t *rx.Track) string {
						if primeAction.Pending(t) {
							return "Running PrimeBatch..."
						}
						return "Run PrimeBatch Fan-Out"
					}),
				),
				h.Div(
					monoStyle,
					h.TestID("prime-map-result"),
					h.BindText(func(t *rx.Track) string {
						if err := primeAction.Err(t); err != nil {
							return "error: " + err.Error()
						}
						if val, ok := primeAction.Value(t); ok {
							return val
						}
						return "idle (click to fan out across workers)"
					}),
				),
			),
			h.Section(
				cardStyle,
				h.H2(h.Text("HashChunk Transferable (parallel.Bytes)")),
				h.P(h.Text("Transfers a 4 KiB ArrayBuffer zero-copy to a worker and zeroes caller ownership.")),
				h.Button(
					btnStyle,
					h.TestID("btn-hash-chunk"),
					h.DisabledIf(hashAction.Pending),
					h.OnClick(func(h.Event) {
						hashAction.Submit(4096)
					}),
					h.BindText(func(t *rx.Track) string {
						if hashAction.Pending(t) {
							return "Hashing Chunk..."
						}
						return "Hash Transferable Chunk"
					}),
				),
				h.Div(
					monoStyle,
					h.TestID("hash-chunk-result"),
					h.BindText(func(t *rx.Track) string {
						if err := hashAction.Err(t); err != nil {
							return "error: " + err.Error()
						}
						if val, ok := hashAction.Value(t); ok {
							return val
						}
						return "idle (click to transfer chunk)"
					}),
				),
			),
		),
		h.Section(
			cardStyle,
			h.H2(h.Text("Live Worker Telemetry (parallel.SyncList -> rx.KeyedList)")),
			h.P(h.Text("Streaming ListDelta updates directly from workers into keyed DOM rows via h.For.")),
			h.If(
				func(t *rx.Track) bool { return streamErr.Get(t) != "" },
				func(_ context.Context) h.Node {
					return h.P(h.TestID("stream-error"), h.BindText(streamErr.Get))
				},
			),
			h.Table(
				tableStyle,
				h.TestID("metrics-table"),
				h.Thead(
					h.Tr(
						h.Th(h.Text("Worker")),
						h.Th(h.Text("Jobs")),
						h.Th(h.Text("Primes")),
						h.Th(h.Text("Ring Bytes")),
						h.Th(h.Text("Status")),
					),
				),
				h.Tbody(
					h.For(metricsList, func(_ context.Context, item rx.Read[shared.MetricRow], _ rx.Read[int]) h.Node {
						return h.Tr(
							h.Td(h.BindText(func(t *rx.Track) string { return item.Get(t).WorkerID })),
							h.Td(h.BindInt(func(t *rx.Track) int { return item.Get(t).JobsDone })),
							h.Td(h.BindInt(func(t *rx.Track) int { return item.Get(t).Primes })),
							h.Td(h.BindInt(func(t *rx.Track) int { return item.Get(t).RingLen })),
							h.Td(h.BindText(func(t *rx.Track) string { return item.Get(t).Status })),
						)
					}),
				),
			),
		),
	)
}
