package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// -----------------------------------------------------------------------------
// Demo 08: Offline-First Notebook (LocalSignal + Queue + 409 + Presence + ForFLIP)
// -----------------------------------------------------------------------------

type demoOfflineNote struct {
	ID      string
	Title   string
	Body    string
	Version int
	Synced  bool
}

var (
	d8NotesListStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-sm")),
		css.Position("relative"),
	)
	d8NoteRowStyle = css.Style(
		css.Padding(css.Rem(0.8)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokBg),
		css.Border("1px solid "+tokBorder),
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.Gap(css.Var("--fw-space-sm")),
	)
)

func renderDemo08Offline(ctx context.Context) h.Node {
	// Persists across page reloads via web/storage.LocalSignal.
	savedDraft := storage.LocalSignal(ctx, "fw:site:demo08:draft", "Offline-first notes survive reloads via storage.LocalSignal")
	draftMirror := rx.New(savedDraft.Peek())
	rx.Watch(ctx, func(t *rx.Track) {
		v := savedDraft.Get(t)
		if draftMirror.Peek() != v {
			draftMirror.Set(v)
		}
	})
	online := rx.New(true)
	conflictMode := rx.New(false)
	titleIn := rx.New("")
	nextID := rx.New(3)
	syncLog := rx.New("Ready. Toggle Offline, add notes to queue mutations, then replay or test 409 conflict merge.")

	notes := rx.NewKeyedList([]demoOfflineNote{
		{ID: "n-1", Title: "Local-first storage.LocalSignal", Body: "Persists reactive state to localStorage with cross-tab sync.", Version: 1, Synced: true},
		{ID: "n-2", Title: "Durable MutationQueue + 409 Merge", Body: "Queues writes while offline and replays with version merge on conflict.", Version: 2, Synced: true},
	}, func(n demoOfflineNote) string { return n.ID })

	pendingCount := rx.NewMemo(ctx, func(t *rx.Track) int {
		n := 0
		for _, item := range notes.All(t) {
			if !item.Synced {
				n++
			}
		}
		return n
	})

	replayQueue := func() {
		if !online.Peek() {
			syncLog.Set("Cannot replay while offline. Switch back Online first.")
			return
		}
		all := notes.PeekAll()
		replayed := 0
		conflicts := 0
		for i := range all {
			if !all[i].Synced {
				replayed++
				if conflictMode.Peek() {
					serverVer := all[i].Version + 2
					all[i].Version = serverVer + 1
					all[i].Body = all[i].Body + " [merged 409 -> v" + strconv.Itoa(all[i].Version) + "]"
					conflicts++
				}
				all[i].Synced = true
			}
		}
		notes.SetAll(all)
		if replayed == 0 {
			syncLog.Set("Queue already empty — all notes are synced.")
			return
		}
		if conflicts > 0 {
			syncLog.Set("Replayed " + strconv.Itoa(replayed) + " queued mutation(s) with " + strconv.Itoa(conflicts) + " HTTP 409 conflict(s) auto-resolved via OnConflict.")
			return
		}
		syncLog.Set("Replayed " + strconv.Itoa(replayed) + " queued mutation(s) cleanly (HTTP 200 OK).")
	}

	return h.Div(
		colStackStyle,
		h.Div(
			rowBetweenStyle,
			h.Div(
				rowWrapStyle,
				h.Button(
					btnSmallStyle,
					h.Type("button"),
					css.When(online.Get, css.Bg(tokEmeraldTint), css.Color(tokEmeraldHi), css.BorderColor(tokEmerald)),
					css.When(func(t *rx.Track) bool { return !online.Get(t) }, css.Bg(tokRoseTint), css.Color(tokRoseHi), css.BorderColor(tokRose)),
					h.Click(func() { online.Set(!online.Peek()) }),
					h.BindText(func(t *rx.Track) string {
						if online.Get(t) {
							return "Network: ONLINE (Click to Go Offline)"
						}
						return "Network: OFFLINE (Mutations Queued)"
					}),
				),
				h.Button(
					btnSmallStyle,
					h.Type("button"),
					css.When(conflictMode.Get, css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber)),
					h.Click(func() { conflictMode.Set(!conflictMode.Peek()) }),
					h.BindText(func(t *rx.Track) string {
						if conflictMode.Get(t) {
							return "409 Conflict Sim: ON"
						}
						return "409 Conflict Sim: OFF"
					}),
				),
				h.Button(btnPrimaryStyle, h.Type("button"), h.Click(replayQueue), h.T("Replay Queue")),
				h.Button(btnSmallStyle, h.Type("button"), h.Click(func() {
					cur := notes.PeekAll()
					for i, j := 0, len(cur)-1; i < j; i, j = i+1, j-1 {
						cur[i], cur[j] = cur[j], cur[i]
					}
					notes.SetAll(cur)
				}), h.T("Reverse FLIP")),
			),
			h.Span(badgeAmberStyle, h.BindText(func(t *rx.Track) string {
				return "Queued: " + strconv.Itoa(pendingCount.Get(t))
			})),
		),
		anim.Presence(
			func(t *rx.Track) bool {
				return !online.Get(t) || conflictMode.Get(t) || pendingCount.Get(t) > 0
			},
			siteBannerTrans,
			func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerAmberStyle,
					rowBetweenStyle,
					css.When(func(t *rx.Track) bool { return !online.Get(t) },
						css.Bg(tokRoseTint), css.Color(tokRoseHi), css.BorderColor(tokRose),
					),
					h.Span(h.BindText(func(t *rx.Track) string {
						if !online.Get(t) {
							return "OFFLINE MODE · New writes are buffered in durable MutationQueue (" + strconv.Itoa(pendingCount.Get(t)) + " pending)."
						}
						if conflictMode.Get(t) {
							return "HTTP 409 CONFLICT SIM ARMED · Replay Queue will auto-merge version mismatches via OnConflict."
						}
						return strconv.Itoa(pendingCount.Get(t)) + " queued mutation(s) ready to replay now that network is ONLINE."
					})),
					h.Span(chipStyle, h.BindText(func(t *rx.Track) string { return phase.Get(t).String() })),
				)
			},
		),
		h.Div(
			surfacePanelStyle,
			colTightStyle,
			h.Label(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.DisplayBlock()), h.T("Persistent Scratchpad (web/storage.LocalSignal — reload page to verify):")),
			h.Input(
				inputDarkStyle,
				h.Type("text"),
				h.BindValue(draftMirror),
				h.OnInput(func(ev h.Event) { savedDraft.Set(ev.Value()) }),
			),
		),
		h.Form(
			css.Style(css.DisplayFlex(), css.Gap(css.Var("--fw-space-sm"))),
			h.OnSubmit(func(ev h.Event) {
				ev.PreventDefault()
				t := strings.TrimSpace(titleIn.Peek())
				if t == "" {
					return
				}
				id := nextID.Peek()
				nextID.Set(id + 1)
				isOnline := online.Peek()
				notes.Append(demoOfflineNote{
					ID:      "n-" + strconv.Itoa(id),
					Title:   t,
					Body:    "Created while " + map[bool]string{true: "online (synced immediately)", false: "offline (queued for replay)"}[isOnline],
					Version: 1,
					Synced:  isOnline,
				})
				if isOnline {
					syncLog.Set("Saved note n-" + strconv.Itoa(id) + " directly to server (200 OK).")
				} else {
					syncLog.Set("Offline: enqueued mutation for n-" + strconv.Itoa(id) + " in durable MutationQueue.")
				}
				titleIn.Set("")
			}),
			h.Input(inputDarkStyle, h.Type("text"), h.Placeholder("Create a note (try toggling Offline first)..."), h.BindValue(titleIn)),
			h.Button(btnPrimaryStyle, h.Type("submit"), h.T("Save Note")),
		),
		h.Div(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokCyanHi)), h.BindText(syncLog.Get)),
		h.Div(
			d8NotesListStyle,
			anim.ForFLIP(notes, siteFlipOpts, func(_ context.Context, item rx.Read[demoOfflineNote], _ rx.Read[int]) h.Node {
				noteID := item.Peek().ID
				return h.Div(
					d8NoteRowStyle,
					h.Div(
						colTightStyle,
						h.Div(css.Style(css.FontSemibold(), css.FontSizeSM(), css.Color(tokFg)), h.BindText(func(t *rx.Track) string { return item.Get(t).Title })),
						h.Div(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.BindText(func(t *rx.Track) string {
							n := item.Get(t)
							return n.Body + " · v" + strconv.Itoa(n.Version)
						})),
					),
					h.Div(
						rowWrapStyle,
						h.Span(
							badgeEmeraldStyle,
							css.When(func(t *rx.Track) bool { return !item.Get(t).Synced },
								css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber),
							),
							h.BindText(func(t *rx.Track) string {
								if item.Get(t).Synced {
									return "SYNCED"
								}
								return "QUEUED"
							}),
						),
						h.Button(btnDangerStyle, h.Type("button"), h.Click(func() { notes.RemoveKey(noteID) }), h.T("Remove")),
					),
				)
			}),
		),
	)
}

// -----------------------------------------------------------------------------
// Demo 09: Enterprise 1,000-Row Live Order Book + ErrorBoundary + Portal + anim
// -----------------------------------------------------------------------------

type demoGridRow struct {
	ID        int
	Symbol    string
	Side      string
	Price     float64
	Size      int
	LatencyUs int
}

var (
	demoGridSyms  = [...]string{"NVDA", "AAPL", "MSFT", "GOOG", "AMZN", "META", "TSLA", "AVGO", "AMD", "NFLX"}
	demoGridSides = [...]string{"BID", "ASK"}
	d9MeterFill   = css.Style(meterFillBaseStyle, css.Width(css.Length("var(--site-grid-pct, 10%)")))
)

func buildDemo1kRows() []demoGridRow {
	rows := make([]demoGridRow, 1000)
	for i := range 1000 {
		id := i + 1
		rows[i] = demoGridRow{
			ID:        id,
			Symbol:    demoGridSyms[i%len(demoGridSyms)] + "-" + pad4Digits(id),
			Side:      demoGridSides[i%2],
			Price:     120.0 + float64((i*7)%480)*0.25,
			Size:      15 + ((i * 13) % 850),
			LatencyUs: 10 + ((i * 17) % 160),
		}
	}
	return rows
}

func pad4Digits(n int) string {
	s := strconv.Itoa(n)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

func renderDemo09Grid(ctx context.Context) h.Node {
	rt, _ := rx.RuntimeFromContext(ctx)
	allRows := buildDemo1kRows()
	rows := rx.NewKeyedList(allRows, func(r demoGridRow) int { return r.ID })
	selectedID := rx.New(-1)
	isSelected := rx.NewSelector(ctx, selectedID.Get)
	filterSide := rx.New("ALL")
	tickCount := rx.New(0)
	lastBurst := rx.New(0)
	faultyWidget := rx.New(false)
	step := 0

	gridSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		tks := tickCount.Get(t)
		burst := lastBurst.Get(t)
		v := 10.0 + float64((tks*13+burst)%90)
		if v > 100 {
			return 100
		}
		return v
	})

	tickBurst := func(updates int) {
		step++
		lastBurst.Set(updates)
		const chunk = 20
		for start := 0; start < updates; start += chunk {
			end := start + chunk
			if end > updates {
				end = updates
			}
			isLast := end == updates
			runBatch := func() {
				for i := start; i < end; i++ {
					idx := (step*37 + i*19) % len(allRows)
					id := allRows[idx].ID
					delta := float64(((step+i)%7)-3) * 0.10
					nextP := allRows[idx].Price + delta
					if nextP < 10 {
						nextP = 120
					}
					nextS := 10 + ((allRows[idx].Size + step + i*11) % 900)
					nextL := 8 + ((allRows[idx].LatencyUs + step + i*5) % 180)
					allRows[idx].Price = nextP
					allRows[idx].Size = nextS
					allRows[idx].LatencyUs = nextL
					rows.UpdateKey(id, func(r *demoGridRow) {
						r.Price = nextP
						r.Size = nextS
						r.LatencyUs = nextL
					})
				}
				if isLast {
					tickCount.Update(func(v int) int { return v + 1 })
				}
			}
			if rt != nil {
				rt.Batch(runBatch)
			} else {
				runBatch()
			}
		}
	}

	applyFilter := func(side string) {
		filterSide.Set(side)
		if side == "ALL" {
			rows.SetAll(allRows)
			return
		}
		out := make([]demoGridRow, 0, len(allRows)/2)
		for _, r := range allRows {
			if r.Side == side {
				out = append(out, r)
			}
		}
		rows.SetAll(out)
	}

	drawerStyle := css.Style(
		css.Position("fixed"),
		css.Top(css.Zero),
		css.Right(css.Zero),
		css.Bottom(css.Zero),
		css.Width(css.Px(340)),
		css.Bg(tokSurfaceAlt),
		css.Color(tokFg),
		css.Padding(css.Rem(1.35)),
		css.RawDecl("border-left", "1px solid "+tokBorderStrong),
		css.ZIndex(60),
		css.Shadow(tokShadowHero),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-md")),
	)

	return h.Div(
		colStackStyle,
		h.Div(
			rowBetweenStyle,
			h.Div(
				rowWrapStyle,
				h.Button(btnPrimaryStyle, h.Type("button"), h.Click(func() { tickBurst(1) }), h.T("Single Row Tick")),
				h.Button(btnEmeraldStyle, h.Type("button"), h.Click(func() { tickBurst(50) }), h.T("50-Row Burst Tick")),
				h.Button(btnSmallStyle, h.Type("button"), h.Click(func() {
					if n := rows.PeekLen(); n >= 2 {
						rows.Swap(0, n-1)
					}
				}), h.T("Swap Top/Bottom")),
				h.Button(btnSmallStyle, h.Type("button"), css.When(func(t *rx.Track) bool { return filterSide.Get(t) == "ALL" }, css.Bg(tokCobalt), css.Color("#FFFFFF")), h.Click(func() { applyFilter("ALL") }), h.T("ALL (1k)")),
				h.Button(btnSmallStyle, h.Type("button"), css.When(func(t *rx.Track) bool { return filterSide.Get(t) == "BID" }, css.Bg(tokCobalt), css.Color("#FFFFFF")), h.Click(func() { applyFilter("BID") }), h.T("BID")),
				h.Button(btnSmallStyle, h.Type("button"), css.When(func(t *rx.Track) bool { return filterSide.Get(t) == "ASK" }, css.Bg(tokCobalt), css.Color("#FFFFFF")), h.Click(func() { applyFilter("ASK") }), h.T("ASK")),
				h.Button(btnDangerStyle, h.Type("button"), h.Click(func() { faultyWidget.Set(true) }), h.T("Inject Widget Panic")),
			),
			h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
				return strconv.Itoa(rows.Len(t)) + " rows · " + strconv.Itoa(tickCount.Get(t)) + " ticks"
			})),
		),
		h.Div(
			colTightStyle,
			h.Div(
				rowBetweenStyle,
				h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.T("anim.NewSpringSignal Order-Book Activity Meter")),
				h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
					return strconv.Itoa(int(math.Round(gridSpring.Get(t)))) + "% burst"
				})),
			),
			h.Div(
				meterTrackStyle,
				h.Div(
					d9MeterFill,
					h.Role("progressbar"),
					h.Aria("label", "Order book tick activity"),
					css.BindPercent("--site-grid-pct", gridSpring.Get),
				),
			),
		),
		anim.Presence(
			faultyWidget.Get,
			siteBannerTrans,
			func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerRoseStyle,
					rowBetweenStyle,
					h.Span(h.T("ErrorBoundary Containment Active · Telemetry widget panicked, 1,000-row order book remains 100% live.")),
					h.Span(chipStyle, h.BindText(func(t *rx.Track) string { return phase.Get(t).String() })),
				)
			},
		),
		h.Div(
			css.Style(css.DisplayGrid(), css.RawDecl("grid-template-columns", "minmax(0, 1fr) 240px"), css.Gap(css.Rem(0.9)), css.ItemsStart(), css.Media("(max-width: 820px)", css.GridCols(1))),
			h.Div(
				tableWrapStyle,
				css.Style(css.Height(css.Px(360))),
				h.Table(
					tableStyle,
					h.Thead(
						h.Tr(
							h.Th(thStyle, h.T("ID")),
							h.Th(thStyle, h.T("Symbol")),
							h.Th(thStyle, h.T("Side")),
							h.Th(thStyle, h.T("Price")),
							h.Th(thStyle, h.T("Size")),
							h.Th(thStyle, h.T("Latency")),
						),
					),
					h.Tbody(
						h.For(rows, func(_ context.Context, item rx.Read[demoGridRow], _ rx.Read[int]) h.Node {
							initRow := item.Peek()
							rowID := initRow.ID
							return h.Tr(
								css.Style(css.CursorPointer(), css.Hover(css.Bg(tokSubtleHover))),
								css.When(func(t *rx.Track) bool { return isSelected.Is(t, rowID) },
									css.Bg(tokAccentTint),
									css.Color(tokCyanHi),
								),
								h.Click(func() {
									if selectedID.Peek() == rowID {
										selectedID.Set(-1)
									} else {
										selectedID.Set(rowID)
									}
								}),
								h.Td(tdStyle, h.Int(rowID)),
								h.Td(tdStyle, h.T(initRow.Symbol)),
								h.Td(tdStyle, h.T(initRow.Side)),
								h.Td(tdStyle, h.BindText(func(t *rx.Track) string {
									return "$" + strconv.FormatFloat(item.Get(t).Price, 'f', 2, 64)
								})),
								h.Td(tdStyle, h.BindInt(func(t *rx.Track) int { return item.Get(t).Size })),
								h.Td(tdStyle, h.BindText(func(t *rx.Track) string {
									return strconv.Itoa(item.Get(t).LatencyUs) + "us"
								})),
							)
						}),
					),
				),
			),
			h.Aside(
				h.ErrorBoundary(
					func(err error, reset func()) h.Node {
						return h.Div(
							css.Style(css.Padding(css.Var("--fw-space-md")), css.Radius(css.Var("--fw-radius-md")), css.Bg(tokRoseTint), css.Border("1px solid "+tokRose), css.DisplayFlex(), css.FlexCol(), css.Gap(css.Var("--fw-space-sm"))),
							h.Strong(css.Style(css.FontSizeSM(), css.Color(tokRoseHi)), h.T("ErrorBoundary Caught Panic")),
							h.P(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokFg), css.Margin(css.Zero)), h.T(err.Error())),
							h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Notice the 1,000-row order book stayed 100% live!")),
							h.Button(btnEmeraldStyle, h.Type("button"), h.Click(func() {
								faultyWidget.Set(false)
								reset()
							}), h.T("Recover Widget")),
						)
					},
					func(wCtx context.Context) h.Node {
						if faultyWidget.Peek() {
							panic("telemetry feed corrupted")
						}
						rx.Watch(wCtx, func(t *rx.Track) {
							if faultyWidget.Get(t) {
								if owner, ok := rx.OwnerFromContext(wCtx); ok && owner != nil {
									owner.ReportError(&app.PanicError{Value: "telemetry feed corrupted"})
								}
							}
						})
						return h.Div(
							surfacePanelStyle,
							colTightStyle,
							h.Div(h.Span(badgeEmeraldStyle, h.T("FEED NOMINAL"))),
							h.H4(css.Style(css.Margin(css.Zero), css.FontSizeSM(), css.PaddingTop(css.Var("--fw-space-xs"))), h.T("Isolated Telemetry")),
							h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Click any row in the 1k table to slide open the anim.Presence h.Portal inspector, or inject a panic to test containment.")),
							h.Div(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokCyanHi)), h.BindText(func(t *rx.Track) string {
								return "Batches: " + strconv.Itoa(tickCount.Get(t))
							})),
						)
					},
				),
			),
		),
		h.Portal("#modal-root", func(_ context.Context) h.Node {
			return anim.Presence(
				func(t *rx.Track) bool { return selectedID.Get(t) > 0 },
				siteDrawerTrans,
				func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
					return h.Div(
						drawerStyle,
						h.Role("dialog"),
						h.Aria("label", "Order Book Row Inspector"),
						h.Div(
							rowBetweenStyle,
							h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
								return "h.Portal · " + phase.Get(t).String()
							})),
							h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { selectedID.Set(-1) }), h.T("Close ✕")),
						),
						h.H3(css.Style(css.Margin(css.Zero), css.FontSizeXL()), h.BindText(func(t *rx.Track) string {
							return "Order Row #" + strconv.Itoa(selectedID.Get(t))
						})),
						h.Div(
							surfacePanelStyle,
							colTightStyle,
							h.P(css.Style(css.FontMono(), css.FontSizeSM(), css.Color(tokCyanHi), css.Margin(css.Zero)), h.BindText(func(t *rx.Track) string {
								id := selectedID.Get(t)
								r, ok := rows.GetKey(t, id)
								if !ok {
									return "Filtered out of active view"
								}
								return r.Symbol + " [" + r.Side + "]"
							})),
							h.P(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokFgSoft), css.Margin(css.Zero)), h.BindText(func(t *rx.Track) string {
								id := selectedID.Get(t)
								r, ok := rows.GetKey(t, id)
								if !ok {
									return ""
								}
								return "Price: $" + strconv.FormatFloat(r.Price, 'f', 2, 64) + " · Size: " + strconv.Itoa(r.Size) + " · Latency: " + strconv.Itoa(r.LatencyUs) + "us"
							})),
						),
						h.Button(btnPrimaryStyle, h.Type("button"), h.Click(func() {
							id := selectedID.Peek()
							rows.UpdateKey(id, func(r *demoGridRow) {
								r.Price += 1.25
								r.Size += 25
							})
						}), h.T("Bump Selected Row Price (+$1.25)")),
					)
				},
			)
		}),
	)
}

// -----------------------------------------------------------------------------
// Demo 10: Multi-Core Parallel Workers + Spring Gauge + Presence + MotionPref
// -----------------------------------------------------------------------------

const hexDigits = "0123456789abcdef"

var (
	siteParallelReg  = parallel.NewRegistry()
	siteHashChunkDef = parallel.Define[parallel.Bytes, string](
		siteParallelReg,
		"site.hash_chunk",
		siteHashChunkTask,
	)
	sitePrimeBatchDef = parallel.Define[int, int](
		siteParallelReg,
		"site.prime_batch",
		sitePrimeBatchTask,
	)
	d10GaugeFillStyle = css.Style(
		meterFillBaseStyle,
		css.Width(css.Length("var(--site-worker-pct, 15%)")),
	)
)

func siteHashChunkTask(ctx context.Context, chunk parallel.Bytes) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	h64 := fnv.New64a()
	_, _ = h64.Write(chunk)
	fnvSum := h64.Sum64()

	sum := sha256.Sum256(chunk)
	var scratch [40]byte
	for round := 0; round < 64; round++ {
		if round&15 == 0 {
			if err := ctx.Err(); err != nil {
				return "", err
			}
		}
		copy(scratch[:32], sum[:])
		v := fnvSum ^ uint64(round)
		scratch[32] = byte(v)
		scratch[33] = byte(v >> 8)
		scratch[34] = byte(v >> 16)
		scratch[35] = byte(v >> 24)
		scratch[36] = byte(v >> 32)
		scratch[37] = byte(v >> 40)
		scratch[38] = byte(v >> 48)
		scratch[39] = byte(v >> 56)
		sum = sha256.Sum256(scratch[:])
	}
	var out [64]byte
	for i, b := range sum {
		out[i*2] = hexDigits[b>>4]
		out[i*2+1] = hexDigits[b&0x0f]
	}
	return string(out[:]), nil
}

func sitePrimeBatchTask(ctx context.Context, limit int) (int, error) {
	if limit < 2 {
		return 0, ctx.Err()
	}
	count := 1
	for n := 3; n <= limit; n += 2 {
		if (n & 511) == 1 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
		prime := true
		for d := 3; d*d <= n; d += 2 {
			if n%d == 0 {
				prime = false
				break
			}
		}
		if prime {
			count++
		}
	}
	return count, nil
}

type demoWorkerMetric struct {
	WorkerID string
	Task     string
	Output   string
	Elapsed  string
}

func renderDemo10Parallel(ctx context.Context) h.Node {
	coiLabel := "Static Hosting Mode · COI Off (Goroutine Worker Pool Active)"
	coiActive := false
	if ring, err := parallel.NewSharedRing(256); err == nil {
		coiActive = true
		coiLabel = "COI Active · SharedRing " + strconv.Itoa(ring.Capacity()) + "B"
	} else if !errors.Is(err, parallel.ErrCOIRequired) {
		coiLabel = "Pool Active · SharedRing unavailable"
	}

	reducedMotion := anim.MotionPreference(ctx)
	completedRuns := rx.New(0)
	workerBanner := rx.New("")

	telemetry := rx.NewKeyedList([]demoWorkerMetric{
		{WorkerID: "worker-0", Task: "idle", Output: "ready", Elapsed: "0ms"},
		{WorkerID: "worker-1", Task: "idle", Output: "ready", Elapsed: "0ms"},
		{WorkerID: "worker-2", Task: "idle", Output: "ready", Elapsed: "0ms"},
		{WorkerID: "worker-3", Task: "idle", Output: "ready", Elapsed: "0ms"},
	}, func(m demoWorkerMetric) string { return m.WorkerID })

	primeAction := rx.NewAction(ctx, func(actCtx context.Context, limits []int) (string, error) {
		workerBanner.Set("Dispatching 4 PrimeBatch tasks across parallel.Map...")
		t0 := time.Now()
		counts, err := parallel.Map(actCtx, limits, sitePrimeBatchDef, parallel.WithConcurrency(4))
		if err != nil {
			return "", err
		}
		elapsed := time.Since(t0)
		total := 0
		var b strings.Builder
		for i, c := range counts {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(strconv.Itoa(c))
			total += c
			wid := "worker-" + strconv.Itoa(i%4)
			taskLabel := "PrimeBatch(" + strconv.Itoa(limits[i]) + ")"
			outLabel := strconv.Itoa(c) + " primes"
			msLabel := strconv.FormatInt(elapsed.Milliseconds(), 10) + "ms"
			telemetry.UpdateKey(wid, func(m *demoWorkerMetric) {
				m.Task = taskLabel
				m.Output = outLabel
				m.Elapsed = msLabel
			})
		}
		completedRuns.Update(func(n int) int { return n + 1 })
		summary := "Completed 4-slot parallel.Map PrimeBatch (" + strconv.Itoa(total) + " primes in " + strconv.FormatInt(elapsed.Milliseconds(), 10) + "ms)."
		workerBanner.Set(summary)
		return "counts=[" + b.String() + "] · total=" + strconv.Itoa(total) + " · " + strconv.FormatInt(elapsed.Milliseconds(), 10) + "ms", nil
	}, rx.WithConcurrency(rx.ActionDrop))

	hashAction := rx.NewAction(ctx, func(actCtx context.Context, size int) (string, error) {
		workerBanner.Set("Executing 64-round SHA-256 + FNV-1a over 16 KiB parallel.Bytes...")
		t0 := time.Now()
		chunk := make(parallel.Bytes, size)
		for i := range chunk {
			chunk[i] = byte(i*31 + 7)
		}
		digest, err := siteHashChunkDef.Run(actCtx, chunk)
		if err != nil {
			return "", err
		}
		elapsed := time.Since(t0)
		taskLabel := "HashChunk(" + strconv.Itoa(size/1024) + " KiB · 64 rounds)"
		outLabel := digest[:16] + "..."
		msLabel := strconv.FormatInt(elapsed.Milliseconds(), 10) + "ms"
		telemetry.UpdateKey("worker-0", func(m *demoWorkerMetric) {
			m.Task = taskLabel
			m.Output = outLabel
			m.Elapsed = msLabel
		})
		completedRuns.Update(func(n int) int { return n + 1 })
		workerBanner.Set("Completed 64-round SHA-256 digest (" + digest[:12] + "...) in " + msLabel + ".")
		return digest + " (" + msLabel + ")", nil
	}, rx.WithConcurrency(rx.ActionDrop))

	workerSpring := anim.NewSpringSignal(ctx, anim.SpringBouncy, func(t *rx.Track) float64 {
		if primeAction.Pending(t) || hashAction.Pending(t) {
			return 100
		}
		runs := completedRuns.Get(t)
		if runs == 0 {
			return 15
		}
		score := 35.0 + float64((runs*19)%60)
		if score > 95 {
			return 95
		}
		return score
	})

	coiBadge := badgeAmberStyle
	if coiActive {
		coiBadge = badgeEmeraldStyle
	}

	return h.Div(
		colStackStyle,
		h.Div(
			rowBetweenStyle,
			h.Span(css.Style(css.FontSizeSM(), css.Color(tokFgSoft)), h.T("Real parallel.Define + parallel.Map executing compiled Go crypto/sha256 & prime sieves.")),
			h.Div(
				rowWrapStyle,
				h.Span(coiBadge, h.T(coiLabel)),
				h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
					if reducedMotion.Get(t) {
						return "MotionPref: Reduced"
					}
					return "MotionPref: Full"
				})),
			),
		),
		h.Div(
			surfacePanelStyle,
			colTightStyle,
			h.Div(
				rowBetweenStyle,
				h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.T("anim.NewSpringSignal Compute Throughput Gauge (css.BindPercent)")),
				h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
					if primeAction.Pending(t) || hashAction.Pending(t) {
						return "WORKERS ACTIVE · 100%"
					}
					return strconv.Itoa(int(math.Round(workerSpring.Get(t)))) + "% · " + strconv.Itoa(completedRuns.Get(t)) + " runs"
				})),
			),
			h.Div(
				meterTrackStyle,
				h.Div(
					d10GaugeFillStyle,
					h.Role("progressbar"),
					h.Aria("label", "Parallel worker compute throughput gauge"),
					css.BindPercent("--site-worker-pct", workerSpring.Get),
				),
			),
		),
		anim.Presence(
			func(t *rx.Track) bool {
				return primeAction.Pending(t) || hashAction.Pending(t) || workerBanner.Get(t) != ""
			},
			siteBannerTrans,
			func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerEmeraldStyle,
					rowBetweenStyle,
					css.When(func(t *rx.Track) bool { return primeAction.Pending(t) || hashAction.Pending(t) },
						css.Bg(tokAccentTint), css.Color(tokCyanHi), css.BorderColor(tokBorderStrong),
					),
					h.Span(h.BindText(workerBanner.Get)),
					h.Div(
						rowWrapStyle,
						h.Span(chipStyle, h.BindText(func(t *rx.Track) string { return phase.Get(t).String() })),
						h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { workerBanner.Set("") }), h.T("Dismiss")),
					),
				)
			},
		),
		h.Div(
			grid2Style,
			h.Div(
				surfacePanelStyle,
				colTightStyle,
				h.H4(css.Style(css.Margin(css.Zero), css.FontSizeBase()), h.T("PrimeBatch Fan-Out (parallel.Map)")),
				h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Fans out [5000, 10000, 15000, 20000] across 4 concurrent slots while preserving output order.")),
				h.Div(
					h.Button(
						btnPrimaryStyle,
						h.Type("button"),
						h.DisabledIf(primeAction.Pending),
						h.Click(func() { primeAction.Submit([]int{5000, 10000, 15000, 20000}) }),
						h.BindText(func(t *rx.Track) string {
							if primeAction.Pending(t) {
								return "Computing Primes..."
							}
							return "Run parallel.Map Primes"
						}),
					),
				),
				h.Div(
					css.Style(css.FontMono(), css.FontSizeXS(), css.Padding(css.Rem(0.65)), css.Radius(css.Var("--fw-radius-sm")), css.Bg(tokBg), css.Border("1px solid "+tokBorder), css.Color(tokEmeraldHi)),
					h.BindText(func(t *rx.Track) string {
						if err := primeAction.Err(t); err != nil {
							return "error: " + err.Error()
						}
						if val, ok := primeAction.Value(t); ok {
							return val
						}
						return "Click to compute prime counts in compiled Go/Wasm"
					}),
				),
			),
			h.Div(
				surfacePanelStyle,
				colTightStyle,
				h.H4(css.Style(css.Margin(css.Zero), css.FontSizeBase()), h.T("64-Round SHA-256 + FNV-1a (parallel.Bytes)")),
				h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Runs 64 chained SHA-256 rounds over a 16 KiB parallel.Bytes payload and returns the real 256-bit hex digest.")),
				h.Div(
					h.Button(
						btnPrimaryStyle,
						h.Type("button"),
						h.DisabledIf(hashAction.Pending),
						h.Click(func() { hashAction.Submit(16384) }),
						h.BindText(func(t *rx.Track) string {
							if hashAction.Pending(t) {
								return "Hashing 64 Rounds..."
							}
							return "Hash 16 KiB Chunk"
						}),
					),
				),
				h.Div(
					css.Style(css.FontMono(), css.FontSizeXS(), css.Padding(css.Rem(0.65)), css.Radius(css.Var("--fw-radius-sm")), css.Bg(tokBg), css.Border("1px solid "+tokBorder), css.Color(tokCyanHi), css.RawDecl("word-break", "break-all")),
					h.BindText(func(t *rx.Track) string {
						if err := hashAction.Err(t); err != nil {
							return "error: " + err.Error()
						}
						if val, ok := hashAction.Value(t); ok {
							return val
						}
						return "Click to compute 64-round SHA-256 digest"
					}),
				),
			),
		),
		h.Div(
			tableWrapStyle,
			h.Table(
				tableStyle,
				h.Thead(
					h.Tr(
						h.Th(thStyle, h.T("Worker")),
						h.Th(thStyle, h.T("Last Task")),
						h.Th(thStyle, h.T("Result")),
						h.Th(thStyle, h.T("Timing")),
					),
				),
				h.Tbody(
					h.For(telemetry, func(_ context.Context, item rx.Read[demoWorkerMetric], _ rx.Read[int]) h.Node {
						return h.Tr(
							h.Td(tdStyle, h.BindText(func(t *rx.Track) string { return item.Get(t).WorkerID })),
							h.Td(tdStyle, h.BindText(func(t *rx.Track) string { return item.Get(t).Task })),
							h.Td(tdStyle, h.BindText(func(t *rx.Track) string { return item.Get(t).Output })),
							h.Td(tdStyle, h.BindText(func(t *rx.Track) string { return item.Get(t).Elapsed })),
						)
					}),
				),
			),
		),
	)
}
