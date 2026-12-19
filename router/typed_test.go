package router_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type userParams struct {
	ID int
}

func makeUserRoute() router.TypedRoute[userParams] {
	return router.NewTypedRoute(
		"/users/{id}",
		func(p userParams) string {
			return "/users/" + strconv.Itoa(p.ID)
		},
		func(params router.Params) (userParams, error) {
			raw := params.Get("id")
			if !params.Has("id") || raw == "" {
				return userParams{}, errors.New("missing id")
			}
			id, err := strconv.Atoi(raw)
			if err != nil {
				return userParams{}, errors.New("invalid id: " + raw)
			}
			return userParams{ID: id}, nil
		},
	)
}

func findAttr(el *view.ElementNode, name string) (string, bool) {
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == name && a.Set {
			return a.Value, true
		}
	}
	return "", false
}

func collectEventHandlers(item h.Item, out map[string]func(view.EventData)) {
	switch v := item.(type) {
	case view.ItemGroup:
		for _, sub := range v.Items {
			collectEventHandlers(sub, out)
		}
	case view.EventHandler:
		out[v.Event] = v.Fn
	case *view.ElementNode:
		for _, sub := range v.Items {
			collectEventHandlers(sub, out)
		}
	}
}

func TestTypedRouteLifecycleAndNavigation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		userRoute := makeUserRoute()
		if got := userRoute.Path(userParams{ID: 42}); got != "/users/42" {
			t.Fatalf("Path = %q, want /users/42", got)
		}

		m := router.New()
		m.Handle("/home", func(context.Context, *router.Context) h.Node { return h.T("home") })
		m.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
			return h.T("err:" + err.Error())
		})
		userRoute.Handle(m, func(_ context.Context, p userParams) h.Node {
			return h.Div(h.T("user#" + strconv.Itoa(p.ID)))
		}, router.KeepAlive())

		// Render via Resolve with valid typed param.
		res, err := m.Resolve(context.Background(), "/users/7")
		if err != nil {
			t.Fatalf("Resolve error: %v", err)
		}
		node, err := res.Render(context.Background())
		if err != nil {
			t.Fatalf("Render error: %v", err)
		}
		if got := textOf(node); got != "<div>user#7</div>" {
			t.Fatalf("got %q, want <div>user#7</div>", got)
		}

		// Render via Resolve with invalid typed param triggers ErrorPage and returns error.
		badRes, err := m.Resolve(context.Background(), "/users/abc")
		if err != nil {
			t.Fatalf("Resolve bad error: %v", err)
		}
		badNode, badErr := badRes.Render(context.Background())
		if badErr == nil || !strings.Contains(badErr.Error(), "invalid id: abc") {
			t.Fatalf("expected invalid id error, got %v", badErr)
		}
		if got := textOf(badNode); got != "err:invalid id: abc" {
			t.Fatalf("got %q, want err:invalid id: abc", got)
		}

		// Bind live router and exercise Go, Replace, Link, ParseParams, BindParams, BindParamsResult.
		rc := m.Bind(ctx, "/home", nil)
		rCtx := router.WithContext(ctx, rc)
		rc.Navigate("/home", router.WithReplace())

		paramsSig := userRoute.BindParams(rCtx)
		resSig := userRoute.BindParamsResult(rCtx)

		var observedIDs []int
		rx.WatchSync(ctx, func(tr *rx.Track) {
			observedIDs = append(observedIDs, paramsSig(tr).ID)
		})
		if len(observedIDs) != 1 || observedIDs[0] != 0 {
			t.Fatalf("initial observedIDs=%v, want [0]", observedIDs)
		}
		if r := resSig(rx.Untracked()); r.Err == nil {
			t.Fatalf("expected error on /home params, got %+v", r)
		}

		// Go navigates to /users/10.
		userRoute.Go(rCtx, userParams{ID: 10})
		if rc.Path(rx.Untracked()) != "/users/10" {
			t.Fatalf("after Go: path=%q, want /users/10", rc.Path(rx.Untracked()))
		}
		parsed, err := userRoute.ParseParams(rCtx)
		if err != nil || parsed.ID != 10 {
			t.Fatalf("ParseParams = (%+v, %v), want (10, nil)", parsed, err)
		}
		if got := observedIDs[len(observedIDs)-1]; got != 10 {
			t.Fatalf("BindParams did not update on Go: observedIDs=%v", observedIDs)
		}

		// Replace replaces /users/10 with /users/20 so Back returns to /home.
		userRoute.Replace(rCtx, userParams{ID: 20})
		if rc.Path(rx.Untracked()) != "/users/20" {
			t.Fatalf("after Replace: path=%q, want /users/20", rc.Path(rx.Untracked()))
		}
		if got := paramsSig(rx.Untracked()).ID; got != 20 {
			t.Fatalf("BindParams after Replace = %d, want 20", got)
		}
		rc.Back()
		if rc.Path(rx.Untracked()) != "/home" {
			t.Fatalf("Back after Replace went to %q, want /home", rc.Path(rx.Untracked()))
		}

		// Link renders <a> with formatted href and navigates on click.
		linkNode := userRoute.Link(userParams{ID: 99}, h.T("User 99"))
		cond, ok := linkNode.(*view.CondNode)
		if !ok {
			t.Fatalf("expected *view.CondNode, got %T", linkNode)
		}
		el := cond.Then(rCtx).(*view.ElementNode)
		if href, ok := findAttr(el, "href"); !ok || href != "/users/99" {
			t.Fatalf("Link href = (%q, %v), want (/users/99, true)", href, ok)
		}
		handlers := make(map[string]func(view.EventData))
		collectEventHandlers(el, handlers)
		handlers["click"](view.EventData{Button: 0, PreventFn: func() {}})
		synctest.Wait()
		if rc.Path(rx.Untracked()) != "/users/99" {
			t.Fatalf("after TypedRoute.Link click: path=%q, want /users/99", rc.Path(rx.Untracked()))
		}

		// Nil context and nil codec safety.
		if _, err := userRoute.ParseParams(context.Background()); err == nil {
			t.Fatal("expected ParseParams error without router context")
		}
		if got := userRoute.BindParams(context.Background())(rx.Untracked()); got.ID != 0 {
			t.Fatalf("expected zero value without context, got %+v", got)
		}
		bare := router.NewTypedRoute[struct{}]("/static", nil, nil)
		if bare.Path(struct{}{}) != "/static" {
			t.Fatalf("nil Format Path = %q, want /static", bare.Path(struct{}{}))
		}
	})
}

func TestTypedQueryDecoders(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := router.New()
	m.Handle("/items", func(pCtx context.Context, _ *router.Context) h.Node {
		page := router.QueryInt(pCtx, "page", 1)(rx.Untracked())
		return h.T("page=" + strconv.Itoa(page))
	})

	rc := m.Bind(ctx, "/items?page=3&ratio=2.5&active=yes&sort=desc", nil)
	rCtx := router.WithContext(ctx, rc)
	rc.Navigate("/items?page=3&ratio=2.5&active=yes&sort=desc", router.WithReplace())

	pageSig := router.QueryInt(rCtx, "page", 1)
	ratioSig := router.QueryFloat(rCtx, "ratio", 0.5)
	activeSig := router.QueryBool(rCtx, "active", false)
	sortSig := router.QueryEnum(rCtx, "sort", "asc", "asc", "desc", "popular")

	if got := pageSig(rx.Untracked()); got != 3 {
		t.Fatalf("QueryInt = %d, want 3", got)
	}
	if got := ratioSig(rx.Untracked()); got != 2.5 {
		t.Fatalf("QueryFloat = %v, want 2.5", got)
	}
	if got := activeSig(rx.Untracked()); !got {
		t.Fatalf("QueryBool = %v, want true", got)
	}
	if got := sortSig(rx.Untracked()); got != "desc" {
		t.Fatalf("QueryEnum = %q, want desc", got)
	}

	// Reactive tracking: changing unrelated query must NOT re-trigger page watcher.
	var pageRuns int
	var lastPage int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		pageRuns++
		lastPage = pageSig(tr)
	})
	if pageRuns != 1 || lastPage != 3 {
		t.Fatalf("initial watch: runs=%d lastPage=%d, want 1,3", pageRuns, lastPage)
	}

	rc.SetQuery("other", "ignored")
	if pageRuns != 1 {
		t.Fatalf("unrelated query triggered QueryInt watcher: pageRuns=%d", pageRuns)
	}

	rc.SetQuery("page", "12")
	if pageRuns != 2 || lastPage != 12 {
		t.Fatalf("watched query update: runs=%d lastPage=%d, want 2,12", pageRuns, lastPage)
	}

	// Invalid / empty values fall back to defaults.
	rc.SetQuery("page", "not-an-int")
	if got := pageSig(rx.Untracked()); got != 1 {
		t.Fatalf("invalid QueryInt = %d, want default 1", got)
	}
	rc.SetQuery("page", "")
	if got := pageSig(rx.Untracked()); got != 1 {
		t.Fatalf("empty QueryInt = %d, want default 1", got)
	}

	for _, bad := range []string{"abc", "NaN", "Inf", "-Inf", ""} {
		rc.SetQuery("ratio", bad)
		if got := ratioSig(rx.Untracked()); got != 0.5 {
			t.Fatalf("QueryFloat(%q) = %v, want default 0.5", bad, got)
		}
	}
	rc.SetQuery("ratio", "-3.25")
	if got := ratioSig(rx.Untracked()); got != -3.25 {
		t.Fatalf("QueryFloat(-3.25) = %v, want -3.25", got)
	}

	// QueryBool truthy / falsy / fallback matrix.
	for _, truthy := range []string{"1", "true", "TRUE", "yes", "Yes", "on", "ON"} {
		rc.SetQuery("active", truthy)
		if !activeSig(rx.Untracked()) {
			t.Fatalf("QueryBool(%q) = false, want true", truthy)
		}
	}
	for _, falsy := range []string{"0", "false", "FALSE", "no", "No", "off", "OFF"} {
		rc.SetQuery("active", falsy)
		if activeSig(rx.Untracked()) {
			t.Fatalf("QueryBool(%q) = true, want false", falsy)
		}
	}
	activeDefaultTrue := router.QueryBool(rCtx, "active", true)
	for _, unknown := range []string{"", "maybe", "2"} {
		rc.SetQuery("active", unknown)
		if activeSig(rx.Untracked()) != false {
			t.Fatalf("QueryBool(%q, default=false) = true, want false", unknown)
		}
		if activeDefaultTrue(rx.Untracked()) != true {
			t.Fatalf("QueryBool(%q, default=true) = false, want true", unknown)
		}
	}

	// QueryEnum allowed vs disallowed.
	rc.SetQuery("sort", "popular")
	if got := sortSig(rx.Untracked()); got != "popular" {
		t.Fatalf("QueryEnum(popular) = %q, want popular", got)
	}
	rc.SetQuery("sort", "invalid")
	if got := sortSig(rx.Untracked()); got != "asc" {
		t.Fatalf("QueryEnum(invalid) = %q, want default asc", got)
	}
	rc.SetQuery("sort", "")
	if got := sortSig(rx.Untracked()); got != "asc" {
		t.Fatalf("QueryEnum('') = %q, want default asc", got)
	}

	// Uncommitted request scope reads the incoming query params, not live's old query.
	res, err := m.Resolve(rCtx, "/items?page=77")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	node, err := res.Render(context.Background())
	if err != nil {
		t.Fatalf("Render error: %v", err)
	}
	if got := textOf(node); got != "page=77" {
		t.Fatalf("uncommitted Resolve QueryInt rendered %q, want page=77", got)
	}

	// Nil context / empty key / empty allowed defaults.
	if router.QueryInt(context.Background(), "page", 9)(rx.Untracked()) != 9 {
		t.Fatal("QueryInt without context should return default")
	}
	if router.QueryFloat(context.Background(), "r", 1.5)(rx.Untracked()) != 1.5 {
		t.Fatal("QueryFloat without context should return default")
	}
	if !router.QueryBool(context.Background(), "b", true)(rx.Untracked()) {
		t.Fatal("QueryBool without context should return default")
	}
	if router.QueryEnum(rCtx, "sort", "fallback")(rx.Untracked()) != "fallback" {
		t.Fatal("QueryEnum with empty allowed should return default")
	}
}

func TestPrefetchDeduplicationCacheAndIntent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		m := router.New()
		var loaderCalls atomic.Int32
		var hookCalls atomic.Int32
		var deniedCalls atomic.Int32
		loaderEntered := make(chan struct{}, 2)
		releaseLoader := make(chan struct{})

		postLoader := func(_ context.Context, rc *router.Context) (string, error) {
			n := loaderCalls.Add(1)
			if rc.PeekPathValue("id") == "slow" && n == 1 {
				loaderEntered <- struct{}{}
				<-releaseLoader
			}
			return "post-" + rc.PeekPathValue("id") + ":" + rc.PeekQuery("v"), nil
		}

		m.Handle("/home", func(context.Context, *router.Context) h.Node { return h.T("home") })
		m.Handle("/posts/{id}",
			router.Loaded(postLoader, func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
				return h.T(data.Peek())
			}),
			router.WithPrefetchLoader(postLoader),
			router.WithPrefetchBinary("/assets/posts.wasm"),
			router.WithPrefetch(func(_ context.Context, _ *router.Context) error {
				hookCalls.Add(1)
				return nil
			}),
		)
		m.Handle("/secret",
			func(context.Context, *router.Context) h.Node { return h.T("secret") },
			router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
				return router.Deny(errors.New("forbidden"))
			}),
			router.WithPrefetch(func(_ context.Context, _ *router.Context) error {
				deniedCalls.Add(1)
				return nil
			}),
		)

		var lastNode h.Node
		rc := m.Bind(ctx, "/home", func(_ *router.MatchResult, node h.Node) {
			lastNode = node
		})
		rCtx := router.WithContext(ctx, rc)
		rc.Navigate("/home", router.WithReplace())

		// Concurrent Prefetch for the same path deduplicates in-flight!
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			router.Prefetch(rCtx, "/posts/slow?v=1")
		}()

		select {
		case <-loaderEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for prefetch loader to start")
		}

		// Second concurrent call for the exact same normalized path+query must deduplicate.
		router.Prefetch(rCtx, "/posts/slow?v=1")
		close(releaseLoader)
		wg.Wait()

		if got := loaderCalls.Load(); got != 1 {
			t.Fatalf("in-flight deduplication failed: loaderCalls=%d, want 1", got)
		}
		if got := hookCalls.Load(); got != 1 {
			t.Fatalf("hookCalls=%d, want 1", got)
		}

		// Subsequent Navigate consumes prefetched data with 0 duplicate loader calls!
		rc.Navigate("/posts/slow?v=1")
		if got := loaderCalls.Load(); got != 1 {
			t.Fatalf("Navigate refetched prefetched data: loaderCalls=%d, want 1", got)
		}
		if got := textOf(lastNode); got != "post-slow:1" {
			t.Fatalf("rendered %q, want post-slow:1", got)
		}

		// Query-string cache isolation: prefetch ?v=2 does not collide with ?v=3.
		router.Prefetch(rCtx, "/posts/42?v=2")
		if got := loaderCalls.Load(); got != 2 {
			t.Fatalf("after prefetch /posts/42?v=2: loaderCalls=%d, want 2", got)
		}
		// Repeating prefetch while cached should not re-run loader.
		router.Prefetch(rCtx, "/posts/42?v=2")
		if got := loaderCalls.Load(); got != 2 {
			t.Fatalf("cached prefetch re-ran loader: loaderCalls=%d, want 2", got)
		}
		// Navigating to different query ?v=3 misses cache and runs loader.
		rc.Navigate("/posts/42?v=3")
		if got := loaderCalls.Load(); got != 3 {
			t.Fatalf("different query should miss cache: loaderCalls=%d, want 3", got)
		}
		if got := textOf(lastNode); got != "post-42:3" {
			t.Fatalf("rendered %q, want post-42:3", got)
		}

		// Guarded route is skipped on Prefetch.
		router.Prefetch(rCtx, "/secret")
		if deniedCalls.Load() != 0 {
			t.Fatalf("denied route prefetch hook ran %d times, want 0", deniedCalls.Load())
		}

		// External URLs, unmatched paths, and nil context are safe no-ops.
		router.Prefetch(rCtx, "https://example.com/posts/1")
		router.Prefetch(rCtx, "/unmatched")
		router.Prefetch(context.Background(), "/posts/1")

		// PrefetchOnIntent attaches mouseenter and focus handlers that trigger Prefetch.
		intentItem := router.PrefetchOnIntent(rCtx, "/posts/77?v=intent")
		handlers := make(map[string]func(view.EventData))
		collectEventHandlers(intentItem, handlers)
		if handlers["mouseenter"] == nil || handlers["focus"] == nil {
			t.Fatalf("PrefetchOnIntent missing handlers: mouseenter=%v focus=%v", handlers["mouseenter"] != nil, handlers["focus"] != nil)
		}

		prevCalls := loaderCalls.Load()
		handlers["mouseenter"](view.EventData{Type: "mouseenter"})
		synctest.Wait()
		if loaderCalls.Load() != prevCalls+1 {
			t.Fatalf("mouseenter did not trigger Prefetch: calls=%d, want %d", loaderCalls.Load(), prevCalls+1)
		}
		// Focus on same cached route should not duplicate loader execution.
		handlers["focus"](view.EventData{Type: "focus"})
		if loaderCalls.Load() != prevCalls+1 {
			t.Fatalf("focus re-ran cached loader: calls=%d, want %d", loaderCalls.Load(), prevCalls+1)
		}
		rc.Navigate("/posts/77?v=intent")
		if loaderCalls.Load() != prevCalls+1 {
			t.Fatalf("Navigate after PrefetchOnIntent refetched: calls=%d, want %d", loaderCalls.Load(), prevCalls+1)
		}
		if got := textOf(lastNode); got != "post-77:intent" {
			t.Fatalf("rendered %q, want post-77:intent", got)
		}
	})
}

func TestDefault404AndDevWarning(t *testing.T) {
	t.Cleanup(func() {
		devhook.ResetPerfTrace()
		devhook.ResetCausal()
	})
	devhook.ResetPerfTrace()
	devhook.ResetCausal()

	m := router.New()
	m.Handle("/exists", func(context.Context, *router.Context) h.Node { return h.T("ok") })

	res, err := m.Resolve(context.Background(), "/missing/page")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	if !res.NotFound || res.Status != 404 {
		t.Fatalf("got NotFound=%v Status=%d, want true, 404", res.NotFound, res.Status)
	}
	node, err := res.Render(context.Background())
	if err != nil {
		t.Fatalf("Render error: %v", err)
	}

	el, ok := node.(*view.ElementNode)
	if !ok || el.Tag != "main" {
		t.Fatalf("expected <main> default 404 node, got %#v", node)
	}
	if attr, ok := findAttr(el, "data-fw-default-404"); !ok || attr != "true" {
		t.Fatalf("expected data-fw-default-404='true', got (%q, %v)", attr, ok)
	}
	gotText := textOf(node)
	wantText := "<main><h1>404 Not Found</h1><p>No route matched /missing/page</p></main>"
	if gotText != wantText {
		t.Fatalf("default 404 markup = %q, want %q", gotText, wantText)
	}

	if devhook.Enabled {
		foundMarker := false
		for _, sp := range devhook.PerfTraceSnapshot() {
			if sp.Track == "Router" && sp.Label == "FW-ROUTER-NOT-FOUND" && strings.Contains(sp.Detail, "/missing/page") {
				foundMarker = true
				break
			}
		}
		if !foundMarker {
			t.Fatalf("expected FW-ROUTER-NOT-FOUND devhook trace marker, got %+v", devhook.PerfTraceSnapshot())
		}
		foundCausal := false
		for _, ev := range devhook.CausalSnapshot() {
			if ev.Kind == "warning" && ev.Target == "FW-ROUTER-NOT-FOUND" && strings.Contains(ev.Detail, "/missing/page") {
				foundCausal = true
				break
			}
		}
		if !foundCausal {
			t.Fatalf("expected FW-ROUTER-NOT-FOUND devhook causal warning, got %+v", devhook.CausalSnapshot())
		}
	}

	// Custom NotFound overrides default 404 and does not emit default warning.
	devhook.ResetPerfTrace()
	devhook.ResetCausal()
	m.NotFound(func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("custom-404"))
	})
	resCustom, _ := m.Resolve(context.Background(), "/still-missing")
	customNode, err := resCustom.Render(context.Background())
	if err != nil || textOf(customNode) != "<div>custom-404</div>" {
		t.Fatalf("custom NotFound = (%q, %v), want (<div>custom-404</div>, nil)", textOf(customNode), err)
	}
	if devhook.Enabled && len(devhook.PerfTraceSnapshot()) != 0 {
		t.Fatalf("custom NotFound unexpectedly emitted dev warning: %+v", devhook.PerfTraceSnapshot())
	}
}

func TestPerLayoutErrorBoundary(t *testing.T) {
	m := router.New()
	m.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.Div(h.T("global-err:" + err.Error()))
	})

	rootLayout := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Main(outlet)
	}
	dashLayout := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Section(outlet)
	}
	settingsLayout := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Article(outlet)
	}

	// Route outside any layout error boundary falls back to global ErrorPage.
	m.Layout(rootLayout, func(r *router.Mux) {
		r.Handle("/global-fail", router.Loaded(
			func(context.Context, *router.Context) (string, error) {
				return "", errors.New("global-boom")
			},
			func(_ context.Context, _ *router.Context, d rx.Read[string]) h.Node { return h.T(d.Peek()) },
		))

		// Layout with WithLayoutError catches child loader failure, panic, typed parse failure, and child guard deny.
		r.LayoutWithError(dashLayout, func(ctx context.Context, err error) h.Node {
			path := ""
			if rc := router.From(ctx); rc != nil {
				path = rc.Path(rx.Untracked())
			}
			return h.P(h.T("dash-err:" + err.Error() + "@" + path))
		}, func(r *router.Mux) {
			r.Prefix("/dash", func(r *router.Mux) {
				// Nested layout WITHOUT its own error boundary bubbles up to dashLayout!
				r.Layout(settingsLayout, func(r *router.Mux) {
					r.Handle("/loader-fail", router.Loaded(
						func(context.Context, *router.Context) (string, error) {
							return "", errors.New("loader-boom")
						},
						func(_ context.Context, _ *router.Context, d rx.Read[string]) h.Node { return h.T(d.Peek()) },
					))
					r.Handle("/panic-fail", func(context.Context, *router.Context) h.Node {
						panic("render-boom")
					})
					r.Handle("/guard-fail", func(context.Context, *router.Context) h.Node {
						return h.T("secret")
					}, router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
						return router.Deny(errors.New("child-denied"))
					}))
				})

				// Inner nested layout WITH its own error boundary wins over dashLayout!
				r.Layout(settingsLayout, func(r *router.Mux) {
					r.Handle("/inner-fail", router.Loaded(
						func(context.Context, *router.Context) (string, error) {
							return "", errors.New("inner-boom")
						},
						func(_ context.Context, _ *router.Context, d rx.Read[string]) h.Node { return h.T(d.Peek()) },
					))
				}, router.WithLayoutError(func(_ context.Context, err error) h.Node {
					return h.Span(h.T("inner-err:" + err.Error()))
				}))
			})
		})

		// Guard attached to layout itself must NOT render that layout's chrome when denied.
		r.LayoutWithError(dashLayout, func(_ context.Context, err error) h.Node {
			return h.P(h.T("should-not-render:" + err.Error()))
		}, func(r *router.Mux) {
			r.Handle("/locked/page", func(context.Context, *router.Context) h.Node { return h.T("locked") })
		}, router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
			return router.Deny(errors.New("layout-denied"))
		}))
	})

	cases := []struct {
		name    string
		url     string
		want    string
		wantErr string
	}{
		{
			name:    "fallback-to-global-error-page",
			url:     "/global-fail",
			want:    "<div>global-err:global-boom</div>",
			wantErr: "global-boom",
		},
		{
			name:    "loader-error-caught-by-nearest-layout-chrome",
			url:     "/dash/loader-fail",
			want:    "<main><section><p>dash-err:loader-boom@/dash/loader-fail</p></section></main>",
			wantErr: "loader-boom",
		},
		{
			name:    "render-panic-caught-by-nearest-layout-chrome",
			url:     "/dash/panic-fail",
			want:    "<main><section><p>dash-err:[FW-CONC-PANIC] render-boom@/dash/panic-fail</p></section></main>",
			wantErr: "render-boom",
		},
		{
			name:    "child-guard-deny-caught-by-enclosing-layout",
			url:     "/dash/guard-fail",
			want:    "<main><section><p>dash-err:child-denied@/dash/guard-fail</p></section></main>",
			wantErr: "child-denied",
		},
		{
			name:    "innermost-layout-error-boundary-wins",
			url:     "/dash/inner-fail",
			want:    "<main><section><article><span>inner-err:inner-boom</span></article></section></main>",
			wantErr: "inner-boom",
		},
		{
			name:    "layout-own-guard-deny-does-not-render-denied-layout-chrome",
			url:     "/locked/page",
			want:    "<div>global-err:layout-denied</div>",
			wantErr: "layout-denied",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := m.Resolve(context.Background(), tc.url)
			if err != nil {
				t.Fatalf("Resolve(%q) err: %v", tc.url, err)
			}
			node, rErr := res.Render(context.Background())
			if rErr == nil || !strings.Contains(rErr.Error(), tc.wantErr) {
				t.Fatalf("Render(%q) err=%v, want substring %q", tc.url, rErr, tc.wantErr)
			}
			if got := textOf(node); got != tc.want {
				t.Fatalf("Render(%q) = %q, want %q", tc.url, got, tc.want)
			}
		})
	}
}
