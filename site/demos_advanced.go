package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

// -----------------------------------------------------------------------------
// Demo 05: Nested Layouts, Route Guards & OnBeforeLeave + anim.Presence Banners
// -----------------------------------------------------------------------------

type demoForbiddenErr struct{ msg string }

func (e demoForbiddenErr) Error() string   { return e.msg }
func (e demoForbiddenErr) HTTPStatus() int { return 403 }

func evalDemoAdminGuard(role string) router.GuardResult {
	switch role {
	case "Admin":
		return router.Allow()
	case "Guest":
		return router.SafeLocalRedirect("/login", "/", 302)
	default:
		return router.Deny(demoForbiddenErr{msg: "this page needs the Admin role and you are signed in as " + role})
	}
}

func renderDemo05Router(_ context.Context) h.Node {
	role := rx.New("User")
	activeRoute := rx.New("/")
	itemSort := rx.New("asc")
	editorDirty := rx.New(false)
	guardVerdict := rx.New("Allowed. The index route has no guard.")
	guardKind := rx.New("allow") // "allow" | "redirect" | "deny" | "blocked"

	navigateSim := func(target string) {
		if activeRoute.Peek() == "/editor" && target != "/editor" && editorDirty.Peek() {
			guardVerdict.Set("Blocked. The editor has unsaved changes, so OnBeforeLeave refused to open " + target + ".")
			guardKind.Set("blocked")
			return
		}
		if strings.HasPrefix(target, "/admin") {
			res := evalDemoAdminGuard(role.Peek())
			switch res.Action {
			case router.GuardAllow:
				activeRoute.Set(target)
				guardVerdict.Set("Allowed. The admin guard passed.")
				guardKind.Set("allow")
			case router.GuardRedirectLocal:
				activeRoute.Set(res.Target)
				guardVerdict.Set("Redirected to " + res.Target + " with status " + strconv.Itoa(res.Status) + ".")
				guardKind.Set("redirect")
			case router.GuardDeny:
				activeRoute.Set("/403")
				guardVerdict.Set("Denied with status " + strconv.Itoa(res.Status) + ": " + res.Err.Error() + ".")
				guardKind.Set("deny")
			}
			return
		}
		activeRoute.Set(target)
		guardVerdict.Set("Allowed. Matched " + target + ".")
		guardKind.Set("allow")
	}

	roles := []string{"Guest", "User", "Admin"}
	roleBtns := make([]h.Item, 0, len(roles))
	for _, r := range roles {
		rv := r
		roleBtns = append(roleBtns, h.Button(
			toggleBtnStyle,
			h.Type("button"),
			pressed(func(t *rx.Track) bool { return role.Get(t) == rv }),
			h.Click(func() { role.Set(rv) }),
			h.T(rv),
		))
	}

	routes := []struct {
		path  string
		label string
	}{
		{"/", "/"},
		{"/items/42", "/items/42"},
		{"/admin/users", "/admin/users"},
		{"/editor", "/editor"},
	}
	routeBtns := make([]h.Item, 0, len(routes))
	for _, rt := range routes {
		p := rt.path
		routeBtns = append(routeBtns, h.Button(
			toggleBtnStyle,
			h.Type("button"),
			pressed(func(t *rx.Track) bool { return activeRoute.Get(t) == p }),
			h.Click(func() { navigateSim(p) }),
			h.T(rt.label),
		))
	}

	rootShellStyle := css.Style(
		css.Bg(tokBg),
		css.Border("1px dashed "+tokBorderStrong),
		css.Radius(css.Var("--fw-radius-md")),
		css.Padding(css.Var("--fw-space-md")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-sm")),
	)
	adminShellStyle := css.Style(
		css.Bg(tokAccentTint),
		css.Border("1px dashed "+tokCobalt),
		css.Radius(css.Var("--fw-radius-md")),
		css.Padding(css.Rem(0.9)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-sm")),
	)

	return h.Div(
		colStackStyle,
		h.Div(
			rowBetweenStyle,
			h.Div(rowWrapStyle, h.Role("group"), h.Aria("label", "Role"), el("span", mutedStyle, "Role"), h.Fragment(roleBtns...)),
			h.Div(rowWrapStyle, h.Role("group"), h.Aria("label", "Open a route"), el("span", mutedStyle, "Open"), h.Fragment(routeBtns...)),
		),
		presence(
			func(t *rx.Track) bool { return guardVerdict.Get(t) != "" },
			siteBannerTrans,
			func(context.Context, rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerEmeraldStyle,
					rowBetweenStyle,
					css.When(func(t *rx.Track) bool { return guardKind.Get(t) == "redirect" || guardKind.Get(t) == "blocked" },
						css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber),
					),
					css.When(func(t *rx.Track) bool { return guardKind.Get(t) == "deny" },
						css.Bg(tokRoseTint), css.Color(tokRoseHi), css.BorderColor(tokRose),
					),
					h.Span(h.BindText(guardVerdict.Get)),
					h.Div(
						rowWrapStyle,
						h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { guardVerdict.Set("") }), h.T("Hide")),
					),
				)
			},
		),
		presence(
			editorDirty.Get,
			siteBannerTrans,
			func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerAmberStyle,
					rowBetweenStyle,
					h.Span(h.T("The editor has unsaved changes and blocks navigation until you discard them.")),
					h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { editorDirty.Set(false) }), h.T("Discard changes")),
				)
			},
		),
		h.Div(
			rootShellStyle,
			h.Div(
				rowBetweenStyle,
				h.Span(chipStyle, h.T("rootLayout")),
				h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.BindText(func(t *rx.Track) string {
					p := activeRoute.Get(t)
					if p == "/items/42" {
						return "/items/42?sort=" + itemSort.Get(t)
					}
					return p
				})),
			),
			h.Switch(
				activeRoute.Get,
				h.Case("/", func(_ context.Context) h.Node {
					return h.Div(
						surfacePanelStyle,
						colTightStyle,
						h.H3(plateTitleStyle, h.T("Index")),
						h.P(mutedStyle, h.T("Pick a role, then open /admin/users. A guest is redirected to /login, a user is denied with 403, and an admin gets the nested admin layout.")),
					)
				}),
				h.Case("/items/42", func(_ context.Context) h.Node {
					return h.Div(
						surfacePanelStyle,
						colTightStyle,
						h.H3(plateTitleStyle, h.BindText(func(t *rx.Track) string {
							return "Item 42, sorted " + itemSort.Get(t)
						})),
						h.P(mutedStyle, h.T("RevalidateOnQuery(\"sort\") reloads the data in place. The component tree stays mounted.")),
						h.Div(
							h.Button(
								btnPrimaryStyle,
								h.Type("button"),
								h.Click(func() {
									if itemSort.Peek() == "asc" {
										itemSort.Set("desc")
									} else {
										itemSort.Set("asc")
									}
								}),
								h.T("Reverse the sort"),
							),
						),
					)
				}),
				h.Case("/admin/users", func(_ context.Context) h.Node {
					return h.Div(
						adminShellStyle,
						h.Div(h.Span(chipStyle, h.T("adminLayout"))),
						h.Div(
							surfacePanelStyle,
							colTightStyle,
							h.H3(plateTitleStyle, h.T("Admin users")),
							h.P(mutedStyle, h.T("The guard let you in. Both layouts stay mounted around this page.")),
						),
					)
				}),
				h.Case("/login", func(_ context.Context) h.Node {
					return h.Div(
						surfacePanelStyle,
						colTightStyle,
						h.H3(plateTitleStyle, h.T("Sign in")),
						h.P(mutedStyle, h.T("SafeLocalRedirect sent you here; it only accepts paths on this site. Sign in as an admin to continue to /admin/users.")),
						h.Div(
							h.Button(btnPrimaryStyle, h.Type("button"), h.Click(func() {
								role.Set("Admin")
								navigateSim("/admin/users")
							}), h.T("Sign in as admin")),
						),
					)
				}),
				h.Case("/403", func(_ context.Context) h.Node {
					return h.Div(
						surfacePanelStyle,
						colTightStyle,
						h.H3(plateTitleStyle, h.T("You can't open this page")),
						h.P(mutedStyle, h.T("It needs the Admin role. router.Deny passed a 403 to mux.ErrorPage, which rendered this.")),
					)
				}),
				h.Case("/editor", func(_ context.Context) h.Node {
					return h.Div(
						surfacePanelStyle,
						colTightStyle,
						h.H3(plateTitleStyle, h.T("Document editor")),
						h.P(mutedStyle, h.BindText(func(t *rx.Track) string {
							if editorDirty.Get(t) {
								return "There are unsaved changes. Try opening another route."
							}
							return "No unsaved changes. Make an edit, then try to leave."
						})),
						h.Div(
							h.Button(
								btnSmallStyle,
								h.Type("button"),
								css.When(editorDirty.Get, css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber)),
								h.Click(func() { editorDirty.Set(!editorDirty.Peek()) }),
								h.BindText(func(t *rx.Track) string {
									if editorDirty.Get(t) {
										return "Discard changes"
									}
									return "Make an edit"
								}),
							),
						),
					)
				}),
				h.Default[string](func(_ context.Context) h.Node {
					return h.Div(surfacePanelStyle, h.T("There is no route at this address."))
				}),
			),
		),
	)
}

// -----------------------------------------------------------------------------
// Demo 06: Full-Stack RPC + SWR + Suspense + anim.Presence + Spring Activity Bar
// -----------------------------------------------------------------------------

type demoFeedReq struct {
	Topic string `json:"topic"`
}

type demoFeedPost struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	Body   string `json:"body"`
	Tag    string `json:"tag"`
}

type demoFeedResp struct {
	Posts     []demoFeedPost `json:"posts"`
	ServedAt  string         `json:"servedAt"`
	ServerHit int            `json:"serverHit"`
}

type demoCreatePostReq struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

type demoCreatePostResp struct {
	Post demoFeedPost `json:"post"`
}

var (
	demoRPCReg    = rpc.NewRegistry()
	demoFeedQuery = rpc.Query[demoFeedReq, demoFeedResp](
		demoRPCReg,
		"site.feed.list",
		rpc.WithSWR(4*time.Second, 30*time.Second),
		rpc.WithRetry(2, 60*time.Millisecond),
	)
	demoCreateAct = rpc.Action[demoCreatePostReq, demoCreatePostResp](
		demoRPCReg,
		"site.feed.create",
	)
)

func renderDemo06RPC(ctx context.Context) h.Node {
	var (
		mu    sync.Mutex
		posts = []demoFeedPost{
			{ID: "p-101", Author: "gopher", Body: "rpc.Query shares Go types between client and server, with no generated code.", Tag: "rpc"},
			{ID: "p-102", Author: "wasm-dev", Body: "h.Suspense and h.Await stream HTML from the server, then hydrate it.", Tag: "ssr"},
			{ID: "p-103", Author: "perf-eng", Body: "The query cache merges identical calls that are already in flight.", Tag: "swr"},
		}
		nextPostID = 104
		netHits    atomic.Int64
	)

	latencyMs := rx.New(80)
	failNext := rx.New(false)
	netHitSig := rx.New(0)
	inFlight := rx.New(false)
	cacheNote := rx.New("Loading the feed.")
	authorSig := rx.New("gopher")
	bodySig := rx.New("")
	topicSig := rx.New("all")

	rpcCtx := rpc.WithQueryCache(ctx)
	rpcCtx = rpc.WithTransport(rpcCtx, func(tCtx context.Context, procName string, _ rpc.ProcedureKind, _ rpc.Codec, in any, outPtr any) error {
		inFlight.Set(true)
		defer inFlight.Set(false)

		delay := time.Duration(latencyMs.Peek()) * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-tCtx.Done():
			timer.Stop()
			return tCtx.Err()
		case <-timer.C:
		}

		if failNext.Peek() {
			failNext.Set(false)
			cacheNote.Set("The server answered 503. rpc.WithRetry is trying again.")
			return errors.New("simulated 503 upstream timeout (retried cleanly)")
		}

		hits := int(netHits.Add(1))
		netHitSig.Set(hits)

		switch procName {
		case "site.feed.list":
			mu.Lock()
			cp := make([]demoFeedPost, len(posts))
			copy(cp, posts)
			mu.Unlock()
			dst := outPtr.(*demoFeedResp)
			*dst = demoFeedResp{
				Posts:     cp,
				ServedAt:  time.Now().Format("15:04:05"),
				ServerHit: hits,
			}
			cacheNote.Set("Request " + strconv.Itoa(hits) + " is cached: fresh for 4 s, then served stale for up to 30 s while it reloads.")
			return nil

		case "site.feed.create":
			req := in.(demoCreatePostReq)
			mu.Lock()
			id := "p-" + strconv.Itoa(nextPostID)
			nextPostID++
			created := demoFeedPost{ID: id, Author: req.Author, Body: req.Body, Tag: "live"}
			posts = append([]demoFeedPost{created}, posts...)
			mu.Unlock()
			dst := outPtr.(*demoCreatePostResp)
			*dst = demoCreatePostResp{Post: created}
			return nil
		default:
			return errors.New("unknown proc")
		}
	})

	feedRes := demoFeedQuery.Resource(rpcCtx, func(t *rx.Track) demoFeedReq {
		return demoFeedReq{Topic: topicSig.Get(t)}
	})
	createAct := demoCreateAct.Bind(rpcCtx)

	rpcSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		if inFlight.Get(t) || createAct.Pending(t) {
			return 100
		}
		return 0
	})

	rx.WatchSync(rpcCtx, func(t *rx.Track) {
		if _, ok := createAct.Value(t); ok {
			demoFeedQuery.Invalidate(rpcCtx)
		}
	})

	return h.Div(
		colStackStyle,
		h.Div(
			rowBetweenStyle,
			h.Div(
				rowWrapStyle,
				h.Button(
					toggleBtnStyle,
					h.Type("button"),
					pressed(func(t *rx.Track) bool { return latencyMs.Get(t) == 80 }),
					h.Click(func() { latencyMs.Set(80) }),
					h.T("80 ms latency"),
				),
				h.Button(
					toggleBtnStyle,
					h.Type("button"),
					pressed(func(t *rx.Track) bool { return latencyMs.Get(t) == 450 }),
					h.Click(func() { latencyMs.Set(450) }),
					h.T("450 ms latency"),
				),
				h.Button(
					btnSmallStyle,
					h.Type("button"),
					css.When(failNext.Get, css.Bg(tokRoseTint), css.Color(tokRoseHi), css.BorderColor(tokRose)),
					h.Click(func() { failNext.Set(!failNext.Peek()) }),
					h.BindText(func(t *rx.Track) string {
						if failNext.Get(t) {
							return "Next request will fail"
						}
						return "Fail the next request"
					}),
				),
				h.Button(
					btnSmallStyle,
					h.Type("button"),
					h.Click(func() {
						cacheNote.Set("Cache invalidated. Reloading the feed.")
						demoFeedQuery.Invalidate(rpcCtx)
					}),
					h.T("Invalidate and reload"),
				),
			),
			h.Span(mutedStyle, h.BindText(func(t *rx.Track) string {
				return "Requests sent: " + strconv.Itoa(netHitSig.Get(t))
			})),
		),
		springMeter("Network activity", func(t *rx.Track) string {
			if inFlight.Get(t) || createAct.Pending(t) {
				return "Request in flight"
			}
			return "Idle"
		}, rpcSpring.Get),
		presence(
			func(t *rx.Track) bool { return cacheNote.Get(t) != "" },
			siteBannerTrans,
			func(context.Context, rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerInfoStyle,
					rowBetweenStyle,
					css.When(failNext.Get, css.Bg(tokRoseTint), css.Color(tokRoseHi), css.BorderColor(tokRose)),
					h.Span(h.BindText(cacheNote.Get)),
					h.Div(
						rowWrapStyle,
						h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { cacheNote.Set("") }), h.T("Hide")),
					),
				)
			},
		),
		h.Form(
			css.Style(css.DisplayGrid(), css.RawDecl("grid-template-columns", "150px minmax(0,1fr) auto"), css.Gap(css.Var("--fw-space-sm")), css.Media("(max-width: 640px)", css.GridCols(1))),
			h.Submit(func() {
				b := strings.TrimSpace(bodySig.Peek())
				if b == "" {
					return
				}
				a := strings.TrimSpace(authorSig.Peek())
				if a == "" {
					a = "gopher"
				}
				createAct.Submit(demoCreatePostReq{Author: a, Body: b})
				bodySig.Set("")
			}),
			h.Input(inputDarkStyle, h.Type("text"), h.Placeholder("Author"), h.Aria("label", "Author"), h.BindValue(authorSig)),
			h.Input(inputDarkStyle, h.Type("text"), h.Placeholder("Write a post"), h.Aria("label", "Post"), h.BindValue(bodySig)),
			h.Button(
				btnPrimaryStyle,
				h.Type("submit"),
				h.DisabledIf(createAct.Pending),
				h.BindText(func(t *rx.Track) string {
					if createAct.Pending(t) {
						return "Publishing"
					}
					return "Publish"
				}),
			),
		),
		h.Div(
			surfacePanelStyle,
			h.Suspense(
				h.Div(mutedStyle, h.T("Loading the feed")),
				func(_ context.Context) h.Node {
					return h.Await(feedRes, func(_ context.Context, v rx.Read[demoFeedResp]) h.Node {
						resp := v.Peek()
						rows := make([]h.Item, 0, len(resp.Posts))
						for _, p := range resp.Posts {
							rows = append(rows, h.Div(
								css.Style(css.Padding(css.Rem(0.7)), css.Radius(css.Var("--fw-radius-sm")), css.Bg(tokBg), css.Border("1px solid "+tokBorder), css.DisplayFlex(), css.JustifyBetween(), css.ItemsCenter(), css.Gap(css.Var("--fw-space-sm"))),
								h.Div(
									h.Span(css.Style(css.FontBold(), css.FontSizeSM(), css.Color(tokFg)), h.T(p.Author+" ")),
									h.Span(css.Style(css.FontSizeSM(), css.Color(tokFgSoft)), h.T(p.Body)),
								),
								h.Span(idCodeStyle, css.Style(css.RawDecl("white-space", "nowrap")), h.T(p.ID)),
							))
						}
						return h.Div(
							colStackStyle,
							h.Div(
								rowBetweenStyle,
								h.Span(mutedStyle, h.T(strconv.Itoa(len(resp.Posts))+" posts")),
								h.Span(mutedStyle, h.T("Served at "+resp.ServedAt)),
							),
							h.Fragment(rows...),
						)
					})
				},
			),
		),
	)
}

// -----------------------------------------------------------------------------
// Demo 07: SpringSignal, Reversible Presence, ForFLIP & 10,000-Row virtual.List
// -----------------------------------------------------------------------------

type demoFlipCard struct {
	ID    int
	Title string
}

type demoVirtRow struct {
	ID     int
	Label  string
	Bucket string
}

var (
	d7SpringStageStyle = css.Style(
		css.Position("relative"),
		css.Height(css.Px(140)),
		css.WidthFull(),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokBg),
		css.Border("1px solid "+tokBorder),
		css.Overflow("hidden"),
	)
	d7PuckStyle = css.Style(
		css.Position("absolute"),
		css.Top(css.Zero),
		css.Left(css.Zero),
		css.Width(css.Px(38)),
		css.Height(css.Px(38)),
		css.RadiusFull(),
		css.Bg(tokRed),
		css.Transform("translate3d(var(--site-spring-x, 24px), var(--site-spring-y, 24px), 0)"),
		css.RawDecl("will-change", "transform"),
	)
	d7FlipGridStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(3),
		css.Gap(css.Var("--fw-space-sm")),
		css.Position("relative"),
		css.Media("(max-width: 640px)", css.GridCols(2)),
	)
	d7FlipCardStyle = css.Style(
		css.Padding(css.Rem(0.8)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Border("1px solid "+tokBorder),
		css.Bg(tokBg),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-xs")),
	)
	d7VirtWrapStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-rows", "minmax(0, 1fr)"),
		css.Height(css.Px(264)),
		css.Border("1px solid "+tokBorder),
		css.Radius(css.Var("--fw-radius-md")),
		css.Overflow("hidden"),
		css.Bg(tokBg),
	)
	d7VirtRowStyle = css.Style(
		css.Height(css.Px(44)),
		css.PaddingX(css.Rem(0.85)),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.RawDecl("border-bottom", "1px solid "+tokBorder),
		css.BoxSizing("border-box"),
		css.FontSizeSM(),
	)
)

func renderDemo07Motion(ctx context.Context) h.Node {
	// 1. Spring physics
	targetX := rx.New(24.0)
	targetY := rx.New(24.0)
	springX := anim.NewSpringSignal(ctx, anim.SpringBouncy, targetX.Get)
	springY := anim.NewSpringSignal(ctx, anim.SpringBouncy, targetY.Get)

	// 2. Reversible Presence panel
	panelOpen := rx.New(true)
	panelTrans := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-8px) scale(0.98)"},
			{"opacity": "1", "transform": "translateY(0px) scale(1)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px) scale(1)"},
			{"opacity": "0", "transform": "translateY(-8px) scale(0.98)"},
		},
		Duration: 220 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	// 3. ForFLIP deck
	cards := rx.NewKeyedList([]demoFlipCard{
		{ID: 1, Title: "SpringSignal"},
		{ID: 2, Title: "Presence"},
		{ID: 3, Title: "ForFLIP"},
		{ID: 4, Title: "virtual.List"},
		{ID: 5, Title: "css.BindPx"},
		{ID: 6, Title: "rx.Signal"},
	}, func(c demoFlipCard) int { return c.ID })
	nextCardID := rx.New(7)

	// 4. 10,000-row virtual.List
	const virtTotal = 10_000
	vData := make([]demoVirtRow, virtTotal)
	for i := range virtTotal {
		vData[i] = demoVirtRow{
			ID:     i + 1,
			Label:  "Row " + strconv.Itoa(i+1),
			Bucket: "Shard " + strconv.Itoa(i%16),
		}
	}
	vList := rx.NewKeyedList(vData, func(r demoVirtRow) int { return r.ID })
	domRowCount := rx.New(18)

	refreshDomCount := func() {
		if n := querySelectorCount(`[data-testid="site-virtual-row"]`); n > 0 {
			domRowCount.Set(n)
		}
	}

	app.Go(ctx, func(bg context.Context) {
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-bg.Done():
				return
			case <-ticker.C:
				refreshDomCount()
			}
		}
	})

	return h.Div(
		colStackStyle,
		// 1. Spring
		h.Div(
			surfacePanelStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.H3(plateTitleStyle, h.T("Spring")),
				h.Span(mutedStyle, tNum, h.BindText(func(t *rx.Track) string {
					return "x " + strconv.Itoa(int(springX.Get(t))) + ", y " + strconv.Itoa(int(springY.Get(t)))
				})),
			),
			h.Div(
				rowWrapStyle,
				h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { targetX.Set(24); targetY.Set(24) }), h.T("Left")),
				h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { targetX.Set(140); targetY.Set(78) }), h.T("Middle")),
				h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { targetX.Set(252); targetY.Set(24) }), h.T("Right")),
				h.Button(btnSmallStyle, h.Type("button"), h.Click(func() {
					springX.SetVelocity(920)
					springY.SetVelocity(-480)
				}), h.T("Kick")),
			),
			h.Div(
				d7SpringStageStyle,
				h.Div(
					d7PuckStyle,
					css.BindPx("--site-spring-x", springX.Get),
					css.BindPx("--site-spring-y", springY.Get),
				),
			),
		),
		// 2. Presence
		h.Div(
			surfacePanelStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.H3(plateTitleStyle, h.T("Presence")),
				h.Button(
					btnSmallStyle,
					h.Type("button"),
					h.Click(func() { panelOpen.Set(!panelOpen.Peek()) }),
					h.BindText(func(t *rx.Track) string {
						if panelOpen.Get(t) {
							return "Close the panel"
						}
						return "Open the panel"
					}),
				),
			),
			presence(panelOpen.Get, panelTrans, func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerInfoStyle,
					rowBetweenStyle,
					h.Span(css.Style(css.FontSans(), css.FontSizeSM(), css.Color(tokFg)), h.T("Close this and reopen it mid-way: the exit reverses instead of starting over.")),
					h.Span(chipStyle, h.BindText(func(t *rx.Track) string { return "Phase: " + phase.Get(t).String() })),
				)
			}),
		),
		// 3. ForFLIP
		h.Div(
			surfacePanelStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.H3(plateTitleStyle, h.T("FLIP reorder")),
				h.Div(
					rowWrapStyle,
					h.Button(btnSmallStyle, h.Type("button"), h.Click(func() {
						cur := cards.PeekAll()
						for i, j := 0, len(cur)-1; i < j; i, j = i+1, j-1 {
							cur[i], cur[j] = cur[j], cur[i]
						}
						cards.SetAll(cur)
					}), h.T("Reverse")),
					h.Button(btnSmallStyle, h.Type("button"), h.Click(func() {
						cur := cards.PeekAll()
						if len(cur) > 1 {
							cards.SetAll(append(cur[1:], cur[0]))
						}
					}), h.T("Rotate")),
					h.Button(btnSmallStyle, h.Type("button"), h.Click(func() {
						id := nextCardID.Peek()
						nextCardID.Set(id + 1)
						cards.Append(demoFlipCard{ID: id, Title: "Card " + strconv.Itoa(id)})
					}), h.T("Add")),
					h.Button(btnDangerStyle, h.Type("button"), h.Click(func() {
						cur := cards.PeekAll()
						if len(cur) > 1 {
							cards.RemoveKey(cur[0].ID)
						}
					}), h.T("Remove first")),
				),
			),
			h.Div(
				d7FlipGridStyle,
				flipList(cards, siteFlipOpts, func(_ context.Context, item rx.Read[demoFlipCard], idx rx.Read[int]) h.Node {
					return h.Div(
						d7FlipCardStyle,
						h.Span(mutedStyle, h.BindText(func(t *rx.Track) string {
							return "Position " + strconv.Itoa(idx.Get(t)+1)
						})),
						h.Strong(css.Style(css.FontSizeSM(), css.Color(tokFg)), h.BindText(func(t *rx.Track) string { return item.Get(t).Title })),
					)
				}),
			),
		),
		// 4. 10k Virtual List
		h.Div(
			surfacePanelStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.H3(plateTitleStyle, h.T("10,000 rows")),
				h.Div(
					rowWrapStyle,
					h.Span(badgeEmeraldStyle, h.BindText(func(t *rx.Track) string {
						return strconv.Itoa(domRowCount.Get(t)) + " rows in the DOM"
					})),
				),
			),
			h.Div(
				d7VirtWrapStyle,
				virtual.List(
					ctx,
					vList,
					virtual.Options{
						ItemHeight:     44,
						Overscan:       5,
						ViewportHeight: 264,
					},
					func(_ context.Context, item rx.Read[demoVirtRow], _ rx.Read[int]) h.Node {
						return h.Div(
							d7VirtRowStyle,
							h.TestID("site-virtual-row"),
							h.Span(css.Style(css.FontMedium(), css.Color(tokFg)), h.BindText(func(t *rx.Track) string { return item.Get(t).Label })),
							h.Span(mutedStyle, h.BindText(func(t *rx.Track) string {
								return item.Get(t).Bucket
							})),
						)
					},
				),
			),
		),
	)
}
