// Package ui defines the shared SSR and Wasm-hydrated workbench UI for
// GoWebFrameWerks example 10 (Multi-Core Web Workers Compute Workbench).
package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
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
		css.MinHeightScreen(),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.Padding(css.Var("--space-lg")),
	)
	shellStyle = css.Style(
		css.MaxWidth(css.Px(960)),
		css.MarginX(css.Auto),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
	)
	headerStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
		css.Padding(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
	)
	headerBadgesStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
	)
	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Margin(css.Zero),
	)
	subtitleStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)
	badgeOkStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.Bg("var(--success-bg)"),
		css.Color("var(--success-fg)"),
		css.Border("1px solid var(--success-border)"),
	)
	badgeWarnStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.Bg("var(--warning-bg)"),
		css.Color("var(--warning-fg)"),
		css.Border("1px solid var(--warning-border)"),
	)
	monoBadgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border)"),
	)
	statusBannerStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--fg)"),
		css.Border("1px solid var(--accent)"),
		css.FontSizeSM(),
		css.FontMedium(),
	)
	gaugeCardStyle = css.Style(
		css.Padding(css.Var("--space-md")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--border)"),
		css.Bg("var(--surface)"),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)
	gaugeHeaderStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.FontSizeXS(),
		css.Color("var(--muted)"),
	)
	gaugeTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(8)),
		css.RadiusFull(),
		css.Bg("var(--surface-alt)"),
		css.Border("1px solid var(--border)"),
		css.Overflow("hidden"),
	)
	gaugeFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Var("--compute-progress")),
		css.Bg("var(--accent)"),
		css.RadiusFull(),
	)
	gridStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(2),
		css.Gap(css.Var("--space-md")),
	)
	cardStyle = css.Style(
		css.Padding(css.Var("--space-md")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--border)"),
		css.Bg("var(--surface)"),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
	)
	btnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--accent)"),
		css.Bg("var(--accent)"),
		css.Color("#ffffff"),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.CursorPointer(),
		css.Hover(css.Bg("var(--accent-hover)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
		css.Disabled(css.Opacity(0.6), css.CursorNotAllowed()),
	)
	secondaryBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border)"),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--fg)"),
		css.FontSizeXS(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.BorderColor("var(--accent)")),
	)
	monoStyle = css.Style(
		css.FontMono(),
		css.FontSizeSM(),
		css.Padding(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Bg("var(--surface-alt)"),
		css.Border("1px solid var(--border)"),
		css.Color("var(--fg)"),
	)
	tableStyle = css.Style(
		css.WidthFull(),
		css.FontSizeSM(),
	)
	thStyle = css.Style(
		css.TextAlign("left"),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border)"),
		css.Bg("var(--surface-alt)"),
	)
	tdStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Border("1px solid var(--border)"),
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
			css.RootVars(
				css.VarDecl{Name: "--bg", Value: "#f8fafc"},
				css.VarDecl{Name: "--surface", Value: "#ffffff"},
				css.VarDecl{Name: "--surface-alt", Value: "#f1f5f9"},
				css.VarDecl{Name: "--border", Value: "#cbd5e1"},
				css.VarDecl{Name: "--fg", Value: "#0f172a"},
				css.VarDecl{Name: "--muted", Value: "#475569"},
				css.VarDecl{Name: "--accent", Value: "#0ea5e9"},
				css.VarDecl{Name: "--accent-hover", Value: "#0284c7"},
				css.VarDecl{Name: "--success", Value: "#16a34a"},
				css.VarDecl{Name: "--success-bg", Value: "#dcfce7"},
				css.VarDecl{Name: "--success-fg", Value: "#166534"},
				css.VarDecl{Name: "--success-border", Value: "#86efac"},
				css.VarDecl{Name: "--warning-bg", Value: "#fef3c7"},
				css.VarDecl{Name: "--warning-fg", Value: "#92400e"},
				css.VarDecl{Name: "--warning-border", Value: "#fcd34d"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fef2f2"},
				css.VarDecl{Name: "--danger-fg", Value: "#991b1b"},
				css.VarDecl{Name: "--space-xs", Value: "0.25rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.65rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
				css.VarDecl{Name: "--radius-sm", Value: "6px"},
				css.VarDecl{Name: "--radius-md", Value: "10px"},
			),
			css.Theme(`[data-theme="dark"]`,
				css.VarDecl{Name: "--bg", Value: "#0b1120"},
				css.VarDecl{Name: "--surface", Value: "#111827"},
				css.VarDecl{Name: "--surface-alt", Value: "#1e293b"},
				css.VarDecl{Name: "--border", Value: "#334155"},
				css.VarDecl{Name: "--fg", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#38bdf8"},
				css.VarDecl{Name: "--accent-hover", Value: "#0ea5e9"},
				css.VarDecl{Name: "--success", Value: "#4ade80"},
				css.VarDecl{Name: "--success-bg", Value: "#052e16"},
				css.VarDecl{Name: "--success-fg", Value: "#86efac"},
				css.VarDecl{Name: "--success-border", Value: "#15803d"},
				css.VarDecl{Name: "--warning-bg", Value: "#451a03"},
				css.VarDecl{Name: "--warning-fg", Value: "#fde68a"},
				css.VarDecl{Name: "--warning-border", Value: "#b45309"},
				css.VarDecl{Name: "--danger", Value: "#f87171"},
				css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
				css.VarDecl{Name: "--danger-fg", Value: "#fecaca"},
			),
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
	theme := rx.New("light")
	reducedMotion := anim.MotionPreference(ctx)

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

	computeSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		pct := 15.0 + float64(metricsList.Len(t))*10.0
		if primeAction.Pending(t) || hashAction.Pending(t) {
			pct = 85.0
		} else {
			if _, ok := primeAction.Value(t); ok {
				pct += 25.0
			}
			if _, ok := hashAction.Value(t); ok {
				pct += 20.0
			}
		}
		if pct > 100.0 {
			return 100.0
		}
		return pct
	})

	bannerTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-6px)"},
			{"opacity": "1", "transform": "translateY(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px)"},
			{"opacity": "0", "transform": "translateY(-6px)"},
		},
		Duration: 180 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	workerBannerVisible := func(t *rx.Track) bool {
		return primeAction.Pending(t) || hashAction.Pending(t) || streamErr.Get(t) != ""
	}

	return h.Div(
		head.Title("10: Parallel Workers Compute Workbench"),
		pageStyle,
		h.BindAttr("data-theme", theme.Get),
		h.Div(
			shellStyle,
			h.Header(
				headerStyle,
				h.Div(
					h.H1(titleStyle, h.Text("Multi-Core Web Workers Compute Workbench")),
					h.P(subtitleStyle, h.Text("Same-binary Go/Wasm Web Workers, Transferable Bytes, parallel.Map, SyncList, and SharedRing.")),
				),
				h.Div(
					headerBadgesStyle,
					h.Span(
						monoBadgeStyle,
						h.TestID("motion-pref"),
						h.BindText(func(t *rx.Track) string {
							if reducedMotion.Get(t) {
								return "motion: reduced"
							}
							return "motion: full"
						}),
					),
					h.Span(
						badgeStyle,
						h.TestID("coi-badge"),
						h.Text(coiLabel),
					),
					h.Button(
						secondaryBtnStyle,
						h.Type("button"),
						h.OnClick(func(h.Event) {
							theme.Update(func(cur string) string {
								if cur == "dark" {
									return "light"
								}
								return "dark"
							})
						}),
						h.BindText(func(t *rx.Track) string {
							if theme.Get(t) == "dark" {
								return "Theme: Dark"
							}
							return "Theme: Light"
						}),
					),
				),
			),
			anim.Presence(workerBannerVisible, bannerTransition, func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
				return h.Div(
					statusBannerStyle,
					h.TestID("worker-status-banner"),
					css.When(
						func(t *rx.Track) bool { return streamErr.Get(t) != "" },
						css.Bg("var(--danger-bg)"),
						css.Color("var(--danger-fg)"),
						css.BorderColor("var(--danger)"),
					),
					h.Span(
						h.BindText(func(t *rx.Track) string {
							if errMsg := streamErr.Get(t); errMsg != "" {
								return "Worker stream error: " + errMsg
							}
							if primeAction.Pending(t) && hashAction.Pending(t) {
								return "Workers active: PrimeBatch fan-out + HashChunk transferable running..."
							}
							if primeAction.Pending(t) {
								return "Workers active: PrimeBatch fan-out across 4 cores..."
							}
							if hashAction.Pending(t) {
								return "Workers active: hashing zero-copy Transferable chunk..."
							}
							return "Workers idle"
						}),
					),
				)
			}),
			h.Section(
				gaugeCardStyle,
				h.Div(
					gaugeHeaderStyle,
					h.Span(h.Text("Compute Pool Progress")),
					h.Span(
						h.TestID("compute-progress-pct"),
						h.BindText(func(t *rx.Track) string {
							return strconv.Itoa(int(computeSpring.Get(t))) + "%"
						}),
					),
				),
				h.Div(
					gaugeTrackStyle,
					h.Div(
						gaugeFillStyle,
						css.When(
							func(t *rx.Track) bool { return primeAction.Pending(t) || hashAction.Pending(t) },
							css.Bg("var(--success)"),
						),
						css.BindPercent("--compute-progress", computeSpring.Get),
					),
				),
			),
			h.Div(
				gridStyle,
				h.Section(
					cardStyle,
					h.H2(h.Text("PrimeBatch Fan-Out (parallel.Map)")),
					h.P(subtitleStyle, h.Text("Distributes PrimeBatch across up to 4 cores while preserving slice order.")),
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
					h.P(subtitleStyle, h.Text("Transfers a 4 KiB ArrayBuffer zero-copy to a worker and zeroes caller ownership.")),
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
				h.P(subtitleStyle, h.Text("Streaming ListDelta updates directly from workers into keyed DOM rows via h.For.")),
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
							h.Th(thStyle, h.Text("Worker")),
							h.Th(thStyle, h.Text("Jobs")),
							h.Th(thStyle, h.Text("Primes")),
							h.Th(thStyle, h.Text("Ring Bytes")),
							h.Th(thStyle, h.Text("Status")),
						),
					),
					h.Tbody(
						h.For(metricsList, func(_ context.Context, item rx.Read[shared.MetricRow], _ rx.Read[int]) h.Node {
							return h.Tr(
								h.Td(tdStyle, h.BindText(func(t *rx.Track) string { return item.Get(t).WorkerID })),
								h.Td(tdStyle, h.BindInt(func(t *rx.Track) int { return item.Get(t).JobsDone })),
								h.Td(tdStyle, h.BindInt(func(t *rx.Track) int { return item.Get(t).Primes })),
								h.Td(tdStyle, h.BindInt(func(t *rx.Track) int { return item.Get(t).RingLen })),
								h.Td(tdStyle, h.BindText(func(t *rx.Track) string { return item.Get(t).Status })),
							)
						}),
					),
				),
			),
		),
	)
}
