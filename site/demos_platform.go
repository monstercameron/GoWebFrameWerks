package main

import (
	"context"
	"errors"
	"math"
	"math/bits"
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
	rx.WatchSync(ctx, func(t *rx.Track) {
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
			h.Submit(func() {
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
						rx.WatchSync(wCtx, func(t *rx.Track) {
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

var sha256K = [64]uint32{
	0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
	0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
	0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
	0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
	0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
	0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
	0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
	0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
}

// pureSHA256 computes a standard FIPS 180-4 SHA-256 digest in pure Go without
// importing crypto/sha256 (avoiding crypto/internal/fips140 in Wasm bundles).
func pureSHA256(data []byte) [32]byte {
	h0 := uint32(0x6a09e667)
	h1 := uint32(0xbb67ae85)
	h2 := uint32(0x3c6ef372)
	h3 := uint32(0xa54ff53a)
	h4 := uint32(0x510e527f)
	h5 := uint32(0x9b05688c)
	h6 := uint32(0x1f83d9ab)
	h7 := uint32(0x5be0cd19)

	compress := func(blk []byte) {
		var w [64]uint32
		for i := 0; i < 16; i++ {
			j := i * 4
			w[i] = uint32(blk[j])<<24 | uint32(blk[j+1])<<16 | uint32(blk[j+2])<<8 | uint32(blk[j+3])
		}
		for i := 16; i < 64; i++ {
			s0 := bits.RotateLeft32(w[i-15], -7) ^ bits.RotateLeft32(w[i-15], -18) ^ (w[i-15] >> 3)
			s1 := bits.RotateLeft32(w[i-2], -17) ^ bits.RotateLeft32(w[i-2], -19) ^ (w[i-2] >> 10)
			w[i] = w[i-16] + s0 + w[i-7] + s1
		}
		a, b, c, d, e, f, g, hh := h0, h1, h2, h3, h4, h5, h6, h7
		for i := 0; i < 64; i++ {
			s1 := bits.RotateLeft32(e, -6) ^ bits.RotateLeft32(e, -11) ^ bits.RotateLeft32(e, -25)
			ch := (e & f) ^ (^e & g)
			t1 := hh + s1 + ch + sha256K[i] + w[i]
			s0 := bits.RotateLeft32(a, -2) ^ bits.RotateLeft32(a, -13) ^ bits.RotateLeft32(a, -22)
			maj := (a & b) ^ (a & c) ^ (b & c)
			t2 := s0 + maj
			hh, g, f, e, d, c, b, a = g, f, e, d+t1, c, b, a, t1+t2
		}
		h0 += a
		h1 += b
		h2 += c
		h3 += d
		h4 += e
		h5 += f
		h6 += g
		h7 += hh
	}

	off := 0
	for len(data)-off >= 64 {
		compress(data[off : off+64])
		off += 64
	}
	var tail [128]byte
	rem := copy(tail[:], data[off:])
	tail[rem] = 0x80
	padLen := 64
	if rem >= 56 {
		padLen = 128
	}
	bitLen := uint64(len(data)) * 8
	for i := 0; i < 8; i++ {
		tail[padLen-1-i] = byte(bitLen >> (uint(i) * 8))
	}
	compress(tail[:64])
	if padLen == 128 {
		compress(tail[64:128])
	}

	var out [32]byte
	words := [8]uint32{h0, h1, h2, h3, h4, h5, h6, h7}
	for i, v := range words {
		out[i*4] = byte(v >> 24)
		out[i*4+1] = byte(v >> 16)
		out[i*4+2] = byte(v >> 8)
		out[i*4+3] = byte(v)
	}
	return out
}

func pureFNV1a64(data []byte) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	hv := uint64(offset64)
	for _, b := range data {
		hv ^= uint64(b)
		hv *= prime64
	}
	return hv
}

func siteHashChunkTask(ctx context.Context, chunk parallel.Bytes) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	fnvSum := pureFNV1a64(chunk)

	sum := pureSHA256(chunk)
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
		sum = pureSHA256(scratch[:])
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

type demoSpeedupResult struct {
	HasResult  bool
	UsingWW    bool
	Workers    int
	Chunks     int
	SingleMs   float64
	MultiMs    float64
	Speedup    float64
	TotalPrime int
	Checksum   string
	Verified   bool
}

func formatSpeedupChecksum(counts []int) string {
	var buf [8]byte
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	hv := uint64(offset64)
	for _, c := range counts {
		v := uint64(c)
		for i := 0; i < 8; i++ {
			buf[i] = byte(v >> (uint(i) * 8))
			hv ^= uint64(buf[i])
			hv *= prime64
		}
	}
	s := strconv.FormatUint(hv, 16)
	for len(s) < 16 {
		s = "0" + s
	}
	return "0x" + s
}

func renderDemo10Parallel(ctx context.Context) h.Node {
	pool, _ := rx.Use(ctx, sitePoolKey)

	usingWebWorkers := pool != nil && pool.UsingWebWorkers()
	workerCount := 0
	fallbackReason := "no_pool"
	if pool != nil {
		workerCount = pool.Size()
		fallbackReason = pool.FallbackReason()
	}

	var fallbackSig rx.Getter[bool]
	if pool != nil {
		fallbackSig = pool.FallbackSignal()
	} else {
		fallbackSig = func(_ *rx.Track) bool { return true }
	}

	formatWorkerStatus := func(t *rx.Track) string {
		if pool != nil && !fallbackSig(t) && pool.UsingWebWorkers() {
			n := pool.Size()
			if n == 1 {
				return "Real Web Workers Active (1 worker)"
			}
			return "Real Web Workers Active (" + strconv.Itoa(n) + " workers)"
		}
		reason := fallbackReason
		if pool != nil {
			if r := pool.FallbackReason(); r != "" {
				reason = r
			}
		}
		if reason == "" {
			reason = "unavailable"
		}
		return "Main-Thread Fallback (" + reason + ")"
	}

	workerStatusBadge := badgeAmberStyle
	if usingWebWorkers {
		workerStatusBadge = badgeEmeraldStyle
	}

	coiActive := false
	coiLabel := "COI Off (Transferable ArrayBuffer Active; SharedRing requires COOP/COEP)"
	if ring, err := parallel.NewSharedRing(256); err == nil {
		coiActive = true
		coiLabel = "COI Active (SharedRing Enabled · " + strconv.Itoa(ring.Capacity()) + "B)"
	} else if !errors.Is(err, parallel.ErrCOIRequired) {
		coiLabel = "COI Off (Transferable ArrayBuffer Active; SharedRing unavailable)"
	}

	slotCount := workerCount
	if slotCount < 1 {
		slotCount = 1
	}
	benchWorkers := slotCount

	workerLabel := func(n int) string {
		if n == 1 {
			return "1-Worker"
		}
		return strconv.Itoa(n) + "-Workers"
	}

	reducedMotion := anim.MotionPreference(ctx)
	completedRuns := rx.New(0)
	workerBanner := rx.New("")
	speedupState := rx.New(demoSpeedupResult{})

	buildSlots := func(n int) []demoWorkerMetric {
		if n < 1 {
			n = 1
		}
		rows := make([]demoWorkerMetric, n)
		for i := range rows {
			rows[i] = demoWorkerMetric{
				WorkerID: "worker-" + strconv.Itoa(i),
				Task:     "idle",
				Output:   "ready",
				Elapsed:  "0ms",
			}
		}
		return rows
	}

	telemetry := rx.NewKeyedList(buildSlots(slotCount), func(m demoWorkerMetric) string { return m.WorkerID })

	syncWorkerSlots := func() int {
		n := slotCount
		if pool != nil {
			if live := pool.Size(); live > 0 {
				n = live
			} else if pool.FallbackActive() {
				n = 1
			}
		}
		if n < 1 {
			n = 1
		}
		if telemetry.Len(rx.Untracked()) != n {
			telemetry.SetAll(buildSlots(n))
		}
		return n
	}

	speedupBenchAction := rx.NewAction(ctx, func(actCtx context.Context, _ struct{}) (demoSpeedupResult, error) {
		chunks := []int{220000, 230000, 240000, 250000, 260000, 270000, 280000, 290000}
		nConc := syncWorkerSlots()
		workerBanner.Set("Running 8-chunk PrimeCount benchmark: Phase 1/2 (1 worker sequential)...")

		t1 := time.Now()
		res1, err := parallel.Map(actCtx, chunks, sitePrimeBatchDef, parallel.WithConcurrency(1))
		if err != nil {
			return demoSpeedupResult{}, err
		}
		d1 := time.Since(t1)

		workerBanner.Set("Running 8-chunk PrimeCount benchmark: Phase 2/2 (" + strconv.Itoa(nConc) + " worker(s) parallel.Map)...")
		tN := time.Now()
		resN, err := parallel.Map(actCtx, chunks, sitePrimeBatchDef, parallel.WithConcurrency(nConc))
		if err != nil {
			return demoSpeedupResult{}, err
		}
		dN := time.Since(tN)

		verified := len(res1) == len(resN)
		totalPrimes := 0
		for i := range resN {
			totalPrimes += resN[i]
			if verified && res1[i] != resN[i] {
				verified = false
			}
		}
		cs1 := formatSpeedupChecksum(res1)
		csN := formatSpeedupChecksum(resN)
		if cs1 != csN {
			verified = false
		}

		singleMs := float64(d1.Microseconds()) / 1000.0
		multiMs := float64(dN.Microseconds()) / 1000.0
		denom := multiMs
		if denom < 0.01 {
			denom = 0.01
		}
		speedup := singleMs / denom

		activeSlots := syncWorkerSlots()
		for i, c := range resN {
			wid := "worker-" + strconv.Itoa(i%activeSlots)
			taskLabel := "BenchPrime(" + strconv.Itoa(chunks[i]) + ")"
			outLabel := strconv.Itoa(c) + " primes"
			msLabel := strconv.FormatFloat(multiMs, 'f', 1, 64) + "ms (" + strconv.Itoa(nConc) + "w)"
			telemetry.UpdateKey(wid, func(m *demoWorkerMetric) {
				m.Task = taskLabel
				m.Output = outLabel
				m.Elapsed = msLabel
			})
		}

		res := demoSpeedupResult{
			HasResult:  true,
			UsingWW:    pool != nil && pool.UsingWebWorkers(),
			Workers:    nConc,
			Chunks:     len(chunks),
			SingleMs:   singleMs,
			MultiMs:    multiMs,
			Speedup:    speedup,
			TotalPrime: totalPrimes,
			Checksum:   csN,
			Verified:   verified,
		}
		speedupState.Set(res)
		completedRuns.Update(func(n int) int { return n + 1 })
		parityTxt := "PASS"
		if !verified {
			parityTxt = "MISMATCH"
		}
		workerBanner.Set(
			"Speedup Benchmark complete: 1-worker=" + strconv.FormatFloat(singleMs, 'f', 1, 64) +
				"ms vs " + strconv.Itoa(nConc) + "-worker=" + strconv.FormatFloat(multiMs, 'f', 1, 64) +
				"ms (" + strconv.FormatFloat(speedup, 'f', 2, 64) + "×) · Checksum " + parityTxt + " (" + csN + ")",
		)
		return res, nil
	}, rx.WithConcurrency(rx.ActionDrop))

	primeAction := rx.NewAction(ctx, func(actCtx context.Context, limits []int) (string, error) {
		nConc := syncWorkerSlots()
		workerBanner.Set("Dispatching 4 PrimeBatch tasks across parallel.Map (" + strconv.Itoa(nConc) + " worker(s))...")
		t0 := time.Now()
		counts, err := parallel.Map(actCtx, limits, sitePrimeBatchDef, parallel.WithConcurrency(nConc))
		if err != nil {
			return "", err
		}
		elapsed := time.Since(t0)
		total := 0
		var b strings.Builder
		activeSlots := syncWorkerSlots()
		for i, c := range counts {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(strconv.Itoa(c))
			total += c
			wid := "worker-" + strconv.Itoa(i%activeSlots)
			taskLabel := "PrimeBatch(" + strconv.Itoa(limits[i]) + ")"
			outLabel := strconv.Itoa(c) + " primes"
			msLabel := strconv.FormatFloat(float64(elapsed.Microseconds())/1000.0, 'f', 1, 64) + "ms"
			telemetry.UpdateKey(wid, func(m *demoWorkerMetric) {
				m.Task = taskLabel
				m.Output = outLabel
				m.Elapsed = msLabel
			})
		}
		completedRuns.Update(func(n int) int { return n + 1 })
		summary := "Completed " + strconv.Itoa(len(limits)) + "-chunk parallel.Map PrimeBatch across " + strconv.Itoa(nConc) + " worker(s) (" + strconv.Itoa(total) + " primes in " + strconv.FormatFloat(float64(elapsed.Microseconds())/1000.0, 'f', 1, 64) + "ms)."
		workerBanner.Set(summary)
		return "counts=[" + b.String() + "] · total=" + strconv.Itoa(total) + " · " + strconv.FormatFloat(float64(elapsed.Microseconds())/1000.0, 'f', 1, 64) + "ms", nil
	}, rx.WithConcurrency(rx.ActionDrop))

	hashAction := rx.NewAction(ctx, func(actCtx context.Context, size int) (string, error) {
		workerBanner.Set("Executing 64-round pure-Go SHA-256 + FNV-1a over 16 KiB Transferable parallel.Bytes...")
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
		msLabel := strconv.FormatFloat(float64(elapsed.Microseconds())/1000.0, 'f', 1, 64) + "ms"
		telemetry.UpdateKey("worker-0", func(m *demoWorkerMetric) {
			m.Task = taskLabel
			m.Output = outLabel
			m.Elapsed = msLabel
		})
		completedRuns.Update(func(n int) int { return n + 1 })
		workerBanner.Set("Completed 64-round pure-Go SHA-256 digest (" + digest[:12] + "...) in " + msLabel + ".")
		return digest + " (" + msLabel + ")", nil
	}, rx.WithConcurrency(rx.ActionDrop))

	anyPending := func(t *rx.Track) bool {
		return speedupBenchAction.Pending(t) || primeAction.Pending(t) || hashAction.Pending(t)
	}

	workerSpring := anim.NewSpringSignal(ctx, anim.SpringBouncy, func(t *rx.Track) float64 {
		if anyPending(t) {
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

	coiBadge := chipStyle
	if coiActive {
		coiBadge = badgeEmeraldStyle
	}

	metricBoxStyle := css.Style(
		css.Bg(tokBg),
		css.Border("1px solid "+tokBorder),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Padding(css.Rem(0.7)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(0.2)),
	)

	return h.Div(
		colStackStyle,
		// Standalone Scaling Workbench Callout
		h.Div(
			bannerInfoStyle,
			rowBetweenStyle,
			h.Div(
				colTightStyle,
				h.Strong(css.Style(css.FontSans(), css.FontSizeSM(), css.Color(tokFg)), h.T("Looking for the full-scale 100k-row + GC HUD + Canvas Workbench?")),
				h.Span(css.Style(css.FontSans(), css.FontSizeXS(), css.Color(tokFgSoft)), h.T("./scale/ runs as a separate Wasm binary demonstrating multi-binary area splitting, 100k off-thread rows, live GC/Memory HUD, and Strict-CSP JS Canvas widget interop.")),
			),
			h.A(
				btnPrimaryStyle,
				h.Href("./scale/"),
				h.T("Scaling Workbench ↗"),
			),
		),
		// Accurate Worker Pool + COI Status Strip
		h.Div(
			rowBetweenStyle,
			h.Span(css.Style(css.FontSizeSM(), css.Color(tokFgSoft)), h.T("Real parallel.Define + parallel.Map executing zero-dep pure-Go SHA-256 & prime sieves via shared WebAssembly.Module.")),
			h.Div(
				rowWrapStyle,
				h.Span(workerStatusBadge, h.TestID("demo10-worker-status"), h.BindText(formatWorkerStatus)),
				h.Span(coiBadge, h.TestID("demo10-coi-status"), h.T(coiLabel)),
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
					if anyPending(t) {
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
				return anyPending(t) || workerBanner.Get(t) != ""
			},
			siteBannerTrans,
			func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerEmeraldStyle,
					rowBetweenStyle,
					css.When(anyPending,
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
		// Heavy 1-Worker vs N-Workers Speedup Benchmark Panel
		h.Div(
			surfacePanelStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.Div(
					colTightStyle,
					h.H4(css.Style(css.Margin(css.Zero), css.FontSizeBase()), h.T("1-Worker vs N-Workers Multi-Core Speedup Benchmark")),
					h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Runs 8 heavy PrimeCount chunks [220k..290k] sequentially via parallel.WithConcurrency(1) and then in parallel via parallel.WithConcurrency("+strconv.Itoa(benchWorkers)+"), verifying identical output checksums.")),
				),
				h.Button(
					btnPrimaryStyle,
					h.Type("button"),
					h.TestID("demo10-run-speedup"),
					h.DisabledIf(speedupBenchAction.Pending),
					h.Click(func() { speedupBenchAction.Submit(struct{}{}) }),
					h.BindText(func(t *rx.Track) string {
						if speedupBenchAction.Pending(t) {
							return "Benchmarking Workers..."
						}
						return "Run 1-Worker vs " + workerLabel(benchWorkers) + " Speedup Benchmark"
					}),
				),
			),
			h.Div(
				css.Style(css.DisplayGrid(), css.GridCols(4), css.Gap(css.Var("--fw-space-sm")), css.Media("(max-width: 760px)", css.GridCols(2))),
				h.Div(
					metricBoxStyle,
					h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T("1-Worker Sequential")),
					h.Span(css.Style(css.FontMono(), css.FontSizeLG(), css.FontBold(), css.Color(tokAmberHi)), h.TestID("demo10-single-ms"), h.BindText(func(t *rx.Track) string {
						r := speedupState.Get(t)
						if !r.HasResult {
							return "— ms"
						}
						return strconv.FormatFloat(r.SingleMs, 'f', 1, 64) + " ms"
					})),
				),
				h.Div(
					metricBoxStyle,
					h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.BindText(func(t *rx.Track) string {
						r := speedupState.Get(t)
						w := benchWorkers
						if r.HasResult && r.Workers > 0 {
							w = r.Workers
						}
						return workerLabel(w) + " Parallel"
					})),
					h.Span(css.Style(css.FontMono(), css.FontSizeLG(), css.FontBold(), css.Color(tokCyanHi)), h.TestID("demo10-multi-ms"), h.BindText(func(t *rx.Track) string {
						r := speedupState.Get(t)
						if !r.HasResult {
							return "— ms"
						}
						return strconv.FormatFloat(r.MultiMs, 'f', 1, 64) + " ms"
					})),
				),
				h.Div(
					metricBoxStyle,
					h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T("Measured Speedup")),
					h.Span(css.Style(css.FontMono(), css.FontSizeLG(), css.FontBold(), css.Color(tokEmeraldHi)), h.TestID("demo10-speedup"), h.BindText(func(t *rx.Track) string {
						r := speedupState.Get(t)
						if !r.HasResult {
							return "— ×"
						}
						return strconv.FormatFloat(r.Speedup, 'f', 2, 64) + "×"
					})),
				),
				h.Div(
					metricBoxStyle,
					h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T("Checksum Parity")),
					h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.FontBold(), css.Color(tokFg)), h.TestID("demo10-checksum"), h.BindText(func(t *rx.Track) string {
						if err := speedupBenchAction.Err(t); err != nil {
							return "ERR: " + err.Error()
						}
						r := speedupState.Get(t)
						if !r.HasResult {
							return "Ready (8 chunks)"
						}
						tag := "PASS"
						if !r.Verified {
							tag = "FAIL"
						}
						return tag + " · " + r.Checksum + " (" + strconv.Itoa(r.TotalPrime) + " primes)"
					})),
				),
			),
		),
		h.Div(
			grid2Style,
			h.Div(
				surfacePanelStyle,
				colTightStyle,
				h.H4(css.Style(css.Margin(css.Zero), css.FontSizeBase()), h.T("PrimeBatch Fan-Out (parallel.Map)")),
				h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Fans out [50000, 100000, 150000, 200000] across concurrent workers while preserving deterministic output order.")),
				h.Div(
					h.Button(
						btnPrimaryStyle,
						h.Type("button"),
						h.DisabledIf(primeAction.Pending),
						h.Click(func() { primeAction.Submit([]int{50000, 100000, 150000, 200000}) }),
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
						return "Click to compute prime counts in off-thread Go/Wasm workers"
					}),
				),
			),
			h.Div(
				surfacePanelStyle,
				colTightStyle,
				h.H4(css.Style(css.Margin(css.Zero), css.FontSizeBase()), h.T("64-Round Pure-Go SHA-256 + FNV-1a (parallel.Bytes)")),
				h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Transfers a 16 KiB parallel.Bytes ArrayBuffer off-thread and runs 64 chained pure-Go SHA-256 rounds (zero crypto/fips140).")),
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
						return "Click to compute 64-round pure-Go SHA-256 digest"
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
