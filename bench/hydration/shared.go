package hydration

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// BuildHash identifies the hydration benchmark build for SSR/client parity.
const BuildHash = "hydrate-bench-v1"

var (
	shellStyle = css.Style(
		css.Padding(css.Px(16)),
		css.DisplayBlock(),
	)
	controlsStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Px(12)),
		css.Margin(css.Px(12)),
	)
	inputStyle = css.Style(
		css.Padding(css.Px(6)),
		css.Width(css.Px(280)),
	)
	tableStyle = css.Style(
		css.Width(css.Pct(100)),
	)
	cellStyle = css.Style(
		css.Padding(css.Px(4)),
	)
	activeRowDecl = css.Color("#047857")
)

type tableRow struct {
	ID       int
	Key      string
	Name     string
	Category string
	Status   string
	Score    int
	Active   bool
}

func parseRowCount(raw string) int {
	if raw == "" {
		return 100
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 100
	}
	if n > 10000 {
		return 10000
	}
	return n
}

func makeRows(n int) []tableRow {
	categories := [...]string{"platform", "runtime", "compiler", "security", "storage"}
	rows := make([]tableRow, n)
	for i := 0; i < n; i++ {
		id := i + 1
		idStr := strconv.Itoa(id)
		active := (i & 1) == 0
		status := "idle"
		if active {
			status = "active"
		}
		cat := categories[i%len(categories)]
		rows[i] = tableRow{
			ID:       id,
			Key:      idStr,
			Name:     cat + "-node-" + idStr,
			Category: cat,
			Status:   status,
			Score:    (id * 37) % 1000,
			Active:   active,
		}
	}
	return rows
}

// NewApp constructs the shared SSR + Wasm hydration benchmark application.
func NewApp(opts ...app.Option) *app.App {
	mux := router.New()
	mux.HandleIndex(hydratePage)
	mux.Handle("/hydrate", hydratePage)
	mux.Handle("/memory", memoryPage)

	baseOpts := []app.Option{
		app.WithBuildHash(BuildHash),
		app.WithDocument(app.DefaultDocument),
	}
	baseOpts = append(baseOpts, opts...)
	return app.New(mux, baseOpts...)
}

func hydratePage(_ context.Context, rc *router.Context) h.Node {
	rowCount := parseRowCount(rc.Query("rows"))
	rows := makeRows(rowCount)
	list := rx.NewKeyedList(rows, func(r tableRow) string { return r.Key })

	filterSig := rx.New("")
	keystrokes := rx.New(0)

	return h.Main(
		head.Title("GoWebFrameWerks Hydration Benchmark"),
		h.ID("hydrate-page"),
		shellStyle,
		h.H1(h.ID("hydrate-title"), h.T("Hydration & Keystroke Latency Benchmark")),
		h.Div(
			h.ID("controls"),
			controlsStyle,
			h.Input(
				h.ID("filter-input"),
				h.Type("text"),
				h.Attr("placeholder", "Filter rows..."),
				inputStyle,
				h.BindValue(filterSig),
				h.OnInput(func(_ h.Event) {
					keystrokes.Set(keystrokes.Peek() + 1)
				}),
			),
			h.Span(h.ID("filter-echo"), h.BindText(filterSig.Get)),
			h.Span(h.ID("filter-len"), h.BindInt(func(t *rx.Track) int {
				return len(filterSig.Get(t))
			})),
			h.Span(h.ID("keystroke-count"), h.BindInt(keystrokes.Get)),
			h.Span(h.ID("filter-summary"), h.BindText(func(t *rx.Track) string {
				q := filterSig.Get(t)
				k := keystrokes.Get(t)
				hits := len(rows)
				if q != "" {
					lq := strings.ToLower(q)
					hits = 0
					for i := range rows {
						if strings.Contains(rows[i].Name, lq) || strings.Contains(rows[i].Status, lq) {
							hits++
						}
					}
				}
				return "query=" + q + " len=" + strconv.Itoa(len(q)) + " hits=" + strconv.Itoa(hits) + " keys=" + strconv.Itoa(k)
			})),
		),
		h.Table(
			h.ID("data-table"),
			tableStyle,
			h.Attr("data-rows", strconv.Itoa(rowCount)),
			h.Thead(
				h.Tr(
					h.Th(cellStyle, h.T("ID")),
					h.Th(cellStyle, h.T("Name")),
					h.Th(cellStyle, h.T("Category")),
					h.Th(cellStyle, h.T("Status")),
					h.Th(cellStyle, h.T("Score")),
				),
			),
			h.Tbody(
				h.For(list, func(_ context.Context, item rx.Read[tableRow], _ rx.Read[int]) h.Node {
					r := item.Peek()
					return h.Tr(
						h.Attr("data-row-id", r.Key),
						h.BindAttr("data-status", func(t *rx.Track) string {
							return item.Get(t).Status
						}),
						css.When(func(t *rx.Track) bool {
							return item.Get(t).Active
						}, activeRowDecl),
						h.Td(cellStyle, h.BindInt(func(t *rx.Track) int {
							return item.Get(t).ID
						})),
						h.Td(cellStyle, h.BindText(func(t *rx.Track) string {
							return item.Get(t).Name
						})),
						h.Td(cellStyle, h.T(r.Category)),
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

func parseCycleCount(raw string) int {
	if raw == "" {
		return 100
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 100
	}
	if n > 2000 {
		return 2000
	}
	return n
}

func memoryPage(ctx context.Context, rc *router.Context) h.Node {
	targetCycles := parseCycleCount(rc.Query("cycles"))
	subtreeRows := makeRows(40)

	show := rx.New(false)
	status := rx.New("idle")
	cycles := rx.New(0)
	mounts := rx.New(0)
	cleanups := rx.New(0)
	mountCount := 0
	cleanupCount := 0

	return h.Main(
		head.Title("GoWebFrameWerks Memory Benchmark"),
		h.ID("memory-page"),
		shellStyle,
		h.H1(h.ID("memory-title"), h.T("Mount/Unmount Heap Benchmark")),
		h.Div(
			h.ID("memory-controls"),
			controlsStyle,
			h.Button(
				h.ID("mem-mount-btn"),
				h.Type("button"),
				h.T("Mount Subtree"),
				h.Click(func() {
					show.Set(true)
					mounts.Set(mountCount)
					status.Set("mounted")
				}),
			),
			h.Button(
				h.ID("mem-unmount-btn"),
				h.Type("button"),
				h.T("Unmount Subtree"),
				h.Click(func() {
					show.Set(false)
					runtime.GC()
					cleanups.Set(cleanupCount)
					status.Set("unmounted")
				}),
			),
			h.Button(
				h.ID("mem-cycle-btn"),
				h.Type("button"),
				h.T("Run Mount/Unmount Cycles"),
				h.Click(func() {
					status.Set("running")
					app.Go(ctx, func(context.Context) {
						for i := 0; i < targetCycles; i++ {
							show.Set(true)
							show.Set(false)
						}
						runtime.GC()
						time.Sleep(25 * time.Millisecond)
						runtime.GC()
						mounts.Set(mountCount)
						cleanups.Set(cleanupCount)
						cycles.Set(targetCycles)
						status.Set("done")
					})
				}),
			),
			h.Span(h.ID("mem-status"), h.BindText(status.Get)),
			h.Span(h.ID("mem-mounted"), h.BindText(func(t *rx.Track) string {
				if show.Get(t) {
					return "true"
				}
				return "false"
			})),
			h.Span(h.ID("mem-cycles"), h.BindInt(cycles.Get)),
			h.Span(h.ID("mem-mounts"), h.BindInt(mounts.Get)),
			h.Span(h.ID("mem-cleanups"), h.BindInt(cleanups.Get)),
		),
		h.If(show.Get, func(ifCtx context.Context) h.Node {
			list := rx.NewKeyedList(subtreeRows, func(r tableRow) string { return r.Key })
			localClicks := rx.New(0)
			rx.OnCleanup(ifCtx, func() {
				cleanupCount++
			})
			return h.Section(
				h.ID("mem-subtree"),
				h.OnMount(func(_ context.Context, _ *h.ElRef) {
					mountCount++
				}),
				h.Button(
					h.ID("mem-subtree-btn"),
					h.Type("button"),
					h.T("Ping"),
					h.Click(func() {
						localClicks.Set(localClicks.Peek() + 1)
					}),
				),
				h.Span(h.ID("mem-subtree-clicks"), h.BindInt(localClicks.Get)),
				h.Ul(
					h.ID("mem-subtree-list"),
					h.For(list, func(_ context.Context, item rx.Read[tableRow], _ rx.Read[int]) h.Node {
						r := item.Peek()
						return h.Li(
							h.Attr("data-item-id", r.Key),
							h.Span(h.BindText(func(t *rx.Track) string {
								return item.Get(t).Name
							})),
							h.Span(h.BindInt(func(t *rx.Track) int {
								return item.Get(t).Score
							})),
						)
					}),
				),
			)
		}),
	)
}
