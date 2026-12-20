//go:build !js || !wasm

package router_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestNavigationSlowLoaderCancelledByNewerNav(t *testing.T) {
	env := newTestEnv(t)

	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	var aCanceled atomic.Bool
	var aDone sync.WaitGroup
	aDone.Add(1)

	mux := router.New()
	mux.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("home"))
	})
	mux.Handle("/slow-a", router.Loaded(
		func(ctx context.Context, _ *router.Context) (string, error) {
			close(enteredA)
			select {
			case <-ctx.Done():
				aCanceled.Store(true)
				return "", ctx.Err()
			case <-releaseA:
				return "stale-a", nil
			}
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
			return h.Div(h.Data("testid", "page-a"), h.Text(data.Get))
		},
	))
	mux.Handle("/fast-b", router.Loaded(
		func(_ context.Context, _ *router.Context) (string, error) {
			return "fresh-b", nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
			return h.Div(h.Data("testid", "page-b"), h.Text(data.Get))
		},
	))

	var mu sync.Mutex
	var commits []string
	rc := mux.Bind(bindScope(t, env.Ctx()), "/", func(res *router.MatchResult, _ h.Node) {
		mu.Lock()
		commits = append(commits, res.Location.Path)
		mu.Unlock()
	})

	go func() {
		defer aDone.Done()
		rc.Navigate("/slow-a")
	}()

	<-enteredA
	if !rc.IsNavigating(rx.Untracked()) {
		t.Fatalf("Navigating during slow loader: got false, want true")
	}

	rc.Navigate("/fast-b")
	aDone.Wait()
	close(releaseA)

	if !aCanceled.Load() {
		t.Fatalf("slow loader A context cancellation: got false, want true")
	}
	if got := rc.Path(rx.Untracked()); got != "/fast-b" {
		t.Fatalf("active path after superseding nav: got %q, want %q", got, "/fast-b")
	}
	if rc.IsNavigating(rx.Untracked()) {
		t.Fatalf("Navigating after fast-b commit: got true, want false")
	}

	mu.Lock()
	gotCommits := append([]string(nil), commits...)
	mu.Unlock()
	if len(gotCommits) != 1 || gotCommits[0] != "/fast-b" {
		t.Fatalf("committed paths: got %v, want [/fast-b]", gotCommits)
	}
}

func TestNavigationTypedParamsAndQueryRevalidation(t *testing.T) {
	env := newTestEnv(t)

	var mounts atomic.Int32
	var loads atomic.Int32
	var lastFilter atomic.Value
	lastFilter.Store("")

	mux := router.New()
	itemTypedRoute.Handle(mux, func(ctx context.Context, p itemParams) h.Node {
		mounts.Add(1)
		filterSig := router.QueryEnum(ctx, "filter", "all", "all", "open", "closed")
		pageSig := router.QueryInt(ctx, "page", 1)
		resSig := itemTypedRoute.BindParamsResult(ctx)
		return h.Div(
			h.Data("testid", "item-view"),
			h.Span(h.Data("testid", "id-val"), h.Text(func(t *rx.Track) string {
				r := resSig(t)
				if r.Err != nil {
					return "err"
				}
				return strconv.Itoa(r.Value.ID)
			})),
			h.Span(h.Data("testid", "filter-val"), h.Text(filterSig)),
			h.Span(h.Data("testid", "page-val"), h.TextInt(pageSig)),
			h.Span(h.Data("testid", "param-static"), h.T(strconv.Itoa(p.ID))),
		)
	})
	mux.Handle("/list", router.Loaded(
		func(_ context.Context, rc *router.Context) (string, error) {
			loads.Add(1)
			q := ""
			if rc != nil {
				q = rc.PeekQuery("filter")
			}
			lastFilter.Store(q)
			return "filter=" + q, nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
			return h.Div(h.Data("testid", "list-val"), h.Text(data.Get))
		},
	), router.RevalidateOnQuery("filter"))

	var committed int
	rc := mux.Bind(bindScope(t, env.Ctx()), "/items/10", func(_ *router.MatchResult, _ h.Node) {
		committed++
	})

	// Initial route resolve + render.
	res, err := mux.Resolve(router.WithContext(env.Ctx(), rc), "/items/10")
	if err != nil {
		t.Fatalf("Resolve(/items/10): %v", err)
	}
	_, _ = res.Render(router.WithContext(env.Ctx(), rc))
	rc.CommitMatch(res)

	if got := itemTypedRoute.Path(itemParams{ID: 25}); got != "/items/25" {
		t.Fatalf("TypedRoute.Path: got %q, want %q", got, "/items/25")
	}

	// Same-path query update updates reactive query signals without remounting.
	commitsBefore := committed
	rc.SetQuery("filter", "open")
	rc.SetQuery("page", "3")
	if committed != commitsBefore {
		t.Fatalf("query-only change triggered full commit: got %d, want %d", committed, commitsBefore)
	}
	if got := rc.PeekQuery("filter"); got != "open" {
		t.Fatalf("Query(filter): got %q, want %q", got, "open")
	}
	if got := rc.PeekQuery("page"); got != "3" {
		t.Fatalf("Query(page): got %q, want %q", got, "3")
	}

	// Navigate via typed helper to /items/25, then back to /items/10.
	router.Go(router.WithContext(env.Ctx(), rc), itemTypedRoute.Path(itemParams{ID: 25}))
	if got := rc.PeekPathValue("id"); got != "25" {
		t.Fatalf("PathValue(id): got %q, want %q", got, "25")
	}
	rc.Back()
	if got := rc.Location(rx.Untracked()).RawQuery; got != "filter=open&page=3" {
		t.Fatalf("Back query: got %q, want %q", got, "filter=open&page=3")
	}

	// RevalidateOnQuery refreshes /list only when watched key ("filter") changes.
	rc.Navigate("/list?filter=a")
	if got := loads.Load(); got != 1 {
		t.Fatalf("initial /list loads: got %d, want 1", got)
	}
	rc.SetQuery("unrelated", "1")
	if got := loads.Load(); got != 1 {
		t.Fatalf("unwatched query change revalidated: got %d, want 1", got)
	}
	rc.SetQuery("filter", "b")
	if got := loads.Load(); got != 2 {
		t.Fatalf("watched query change loads: got %d, want 2", got)
	}
	if got := lastFilter.Load().(string); got != "b" {
		t.Fatalf("revalidated filter: got %q, want %q", got, "b")
	}
}

func TestNavigationLoaderErrorRecoversOnNextRoute(t *testing.T) {
	env := newTestEnv(t)
	fail := true

	mux := router.New()
	mux.LayoutWithError(
		newShellLayout("div", "err-layout"),
		func(_ context.Context, err error) h.Node {
			return h.Div(h.Data("testid", "slot-err"), h.T(err.Error()))
		},
		func(r *router.Mux) {
			r.Handle("/flaky", router.Loaded(
				func(_ context.Context, _ *router.Context) (string, error) {
					if fail {
						return "", errors.New("temporary failure")
					}
					return "recovered-ok", nil
				},
				func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
					return h.Div(h.Data("testid", "flaky-ok"), h.Text(data.Get))
				},
			))
			r.Handle("/home", func(_ context.Context, _ *router.Context) h.Node {
				return h.Div(h.T("home"))
			})
		},
	)

	var lastNode h.Node
	rc := mux.Bind(bindScope(t, env.Ctx()), "/home", func(_ *router.MatchResult, node h.Node) {
		lastNode = node
	})

	rc.Navigate("/flaky")
	if rc.IsNavigating(rx.Untracked()) {
		t.Fatalf("Navigating after loader error: got true, want false")
	}
	if lastNode == nil {
		t.Fatalf("expected error fallback node to be committed")
	}

	fail = false
	rc.Navigate("/home")
	rc.Navigate("/flaky")
	if got := rc.Path(rx.Untracked()); got != "/flaky" {
		t.Fatalf("path after recovery: got %q, want %q", got, "/flaky")
	}
}

func TestNavigationLeaveGuardsBlockAndRevertHistory(t *testing.T) {
	env := newTestEnv(t)
	dirty := rx.New(true)
	confirmAllow := false

	mux := router.New()
	mux.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("home"))
	})
	mux.Handle("/editor", func(ctx context.Context, _ *router.Context) h.Node {
		router.GuardDirty(ctx, dirty.Get, router.DirtyLeaveOptions{
			Message: "discard?",
			Confirm: func(msg string) bool {
				if msg != "discard?" {
					t.Errorf("confirm message: got %q, want %q", msg, "discard?")
				}
				return confirmAllow
			},
			IncludeBeforeUnload: false,
		})
		return h.Div(h.T("editor"))
	})
	mux.Handle("/other", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("other"))
	})

	rc := mux.Bind(bindScope(t, env.Ctx()), "/", nil)
	rc.Navigate("/editor")
	if got := rc.Path(rx.Untracked()); got != "/editor" {
		t.Fatalf("initial path: got %q, want %q", got, "/editor")
	}

	// Blocked forward Navigate.
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/editor" {
		t.Fatalf("blocked Navigate changed path: got %q, want %q", got, "/editor")
	}

	// Blocked Back() must stay on /editor and revert history index.
	rc.Back()
	if got := rc.Path(rx.Untracked()); got != "/editor" {
		t.Fatalf("blocked Back changed path: got %q, want %q", got, "/editor")
	}

	// Allowing confirmation unblocks Back() to /.
	confirmAllow = true
	rc.Back()
	if got := rc.Path(rx.Untracked()); got != "/" {
		t.Fatalf("allowed Back path: got %q, want %q", got, "/")
	}

	// Timing history should record navigations.
	hist := router.NavHistory(rc)
	if len(hist) == 0 {
		t.Fatalf("NavHistory: got empty, want >= 1 entry")
	}
	if last := rc.NavTiming(rx.Untracked()); last.Path != "/" {
		t.Fatalf("LastNavTiming.Path: got %q, want %q", last.Path, "/")
	}
}

func TestLinkInterceptionAndModifiers(t *testing.T) {
	linkMux := router.New()
	var liveRC *router.Context
	linkMux.HandleIndex(func(_ context.Context, rc *router.Context) h.Node {
		liveRC = rc
		return h.Div(
			router.Link("/next", h.Data("testid", "go-next"), h.T("Next")),
			router.Link("/next", h.Target("_blank"), h.Data("testid", "go-blank"), h.T("Blank")),
			router.Link("/next", h.Download("file.txt"), h.Data("testid", "go-dl"), h.T("DL")),
			router.Link("https://example.org", h.Data("testid", "go-ext"), h.T("Ext")),
		)
	})
	linkMux.Handle("/next", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("arrived"))
	})

	a := app.New(linkMux)
	linkDOM := testkit.RoundTripHydrate(t, a, "/")
	if liveRC == nil {
		t.Fatalf("expected router.Context captured during hydration")
	}

	// External, target="_blank", and download clicks must NOT navigate.
	linkDOM.ByTestID("go-ext").Click()
	linkDOM.ByTestID("go-blank").Click()
	linkDOM.ByTestID("go-dl").Click()
	if got := liveRC.Path(rx.Untracked()); got != "/" {
		t.Fatalf("path after ext/blank/download clicks: got %q, want %q", got, "/")
	}

	// Modifier clicks must NOT intercept local navigation.
	for _, tc := range []struct {
		name string
		data view.EventData
	}{
		{name: "ctrl", data: view.EventData{Type: "click", Button: h.MouseButtonPrimary, CtrlKey: true}},
		{name: "meta", data: view.EventData{Type: "click", Button: h.MouseButtonPrimary, MetaKey: true}},
		{name: "shift", data: view.EventData{Type: "click", Button: h.MouseButtonPrimary, ShiftKey: true}},
		{name: "alt", data: view.EventData{Type: "click", Button: h.MouseButtonPrimary, AltKey: true}},
		{name: "middle", data: view.EventData{Type: "click", Button: h.MouseButtonAuxiliary}},
	} {
		t.Run("modifier_"+tc.name, func(t *testing.T) {
			prevented := linkDOM.ByTestID("go-next").DispatchEvent("click", tc.data)
			if prevented {
				t.Fatalf("%s click should not be default-prevented", tc.name)
			}
			if got := liveRC.Path(rx.Untracked()); got != "/" {
				t.Fatalf("path after %s click: got %q, want %q", tc.name, got, "/")
			}
		})
	}

	// Plain primary click intercepts and navigates to /next.
	linkDOM.ByTestID("go-next").Click()
	if got := liveRC.Path(rx.Untracked()); got != "/next" {
		t.Fatalf("path after Link click: got %q, want %q", got, "/next")
	}
	if got, _ := linkDOM.ByTestID("go-next").Attr("aria-current"); !strings.EqualFold(got, "page") {
		t.Fatalf("aria-current after nav to /next: got %q, want %q", got, "page")
	}
}
