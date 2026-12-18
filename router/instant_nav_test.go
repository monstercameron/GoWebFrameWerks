package router_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestPrefetchOnViewportTriggersPrefetchOnMount(t *testing.T) {
	mux := router.New()
	var prefetched atomic.Int32
	mux.Handle("/reports", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("Reports"))
	}, router.WithPrefetch(func(_ context.Context, _ *router.Context) error {
		prefetched.Add(1)
		return nil
	}))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	rc := router.NewContext(mux, router.Location{Path: "/"})
	ctx = router.WithContext(ctx, rc)

	link := router.Link("/reports", router.PrefetchOnViewport(ctx, "/reports"), h.T("Reports"))
	cond, ok := link.(*view.CondNode)
	if !ok {
		t.Fatalf("expected *view.CondNode from router.Link, got %T", link)
	}
	el, ok := cond.Then(ctx).(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", cond.Then(ctx))
	}

	var mountHooks []view.MountHook
	var collect func(items []view.Item)
	collect = func(items []view.Item) {
		for _, it := range items {
			switch v := it.(type) {
			case view.ItemGroup:
				collect(v.Items)
			case view.MountHook:
				mountHooks = append(mountHooks, v)
			}
		}
	}
	collect(el.Items)
	if len(mountHooks) == 0 {
		t.Fatalf("expected PrefetchOnViewport to attach a view.MountHook")
	}
	for _, mh := range mountHooks {
		mh.Fn(ctx, nil)
	}
	deadline := time.Now().Add(2 * time.Second)
	for prefetched.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := prefetched.Load(); got != 1 {
		t.Fatalf("expected prefetch hook to run once on mount, got %d", got)
	}

	// Empty and external URLs should be safe no-ops when passed to h.A / router.Link.
	emptyLink := router.Link("/", router.PrefetchOnViewport(ctx, ""), h.T("Empty"))
	if emptyLink == nil {
		t.Fatalf("expected valid node for empty PrefetchOnViewport")
	}
	extLink := router.Link("https://example.com", router.PrefetchOnViewport(ctx, "https://example.com"), h.T("Ext"))
	if extLink == nil {
		t.Fatalf("expected valid node for external PrefetchOnViewport")
	}
}

func TestWithAppShellWrapsRouteAndSlots(t *testing.T) {
	mux := router.New()
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(h.Data("app-shell", "true"), h.Header(h.T("Shell")), outlet)
	}
	mux.Handle("/dash", func(_ context.Context, _ *router.Context) h.Node {
		return h.P(h.T("Dashboard Body"))
	}, router.WithAppShell(shell))

	mux.Handle("/dash-nf", func(ctx context.Context, _ *router.Context) h.Node {
		router.TriggerNotFound(ctx)
		return h.P(h.T("ignored"))
	}, router.WithAppShell(shell), router.WithNotFoundSlot(func(_ context.Context) h.Node {
		return h.P(h.T("Scoped 404"))
	}))

	res, err := mux.Resolve(context.Background(), "/dash")
	if err != nil {
		t.Fatalf("Resolve(/dash): %v", err)
	}
	node, err := res.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/dash): %v", err)
	}
	got := textOf(node)
	if !strings.Contains(got, "Shell") || !strings.Contains(got, "Dashboard Body") {
		t.Fatalf("expected shell wrapping page body, got %q", got)
	}

	resNF, err := mux.Resolve(context.Background(), "/dash-nf")
	if err != nil {
		t.Fatalf("Resolve(/dash-nf): %v", err)
	}
	nodeNF, err := resNF.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/dash-nf): %v", err)
	}
	gotNF := textOf(nodeNF)
	if !strings.Contains(gotNF, "Shell") || !strings.Contains(gotNF, "Scoped 404") {
		t.Fatalf("expected shell wrapping scoped 404, got %q", gotNF)
	}
}

func TestNavTimingHistoryAndReactivity(t *testing.T) {
	mux := router.New()
	rc := router.NewContext(mux, router.Location{Path: "/"})

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var seen []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seen = append(seen, router.LastNavTiming(rc, tr).Path)
	})

	// Record 25 entries; NavHistory must keep only the last 20.
	for i := 0; i < 25; i++ {
		p := "/p"
		if i%3 == 0 {
			router.RecordNavTiming(rc, router.NavTiming{Path: p, TotalMs: 100, DataLoadMs: 70, CodeLoadMs: 10, RenderMs: 20})
		} else if i%3 == 1 {
			router.RecordNavTiming(rc, router.NavTiming{Path: p, TotalMs: 100, DataLoadMs: 10, CodeLoadMs: 80, RenderMs: 10})
		} else {
			router.RecordNavTiming(rc, router.NavTiming{Path: p, TotalMs: 100, DataLoadMs: 10, CodeLoadMs: 10, RenderMs: 80})
		}
	}
	hist := router.NavHistory(rc)
	if len(hist) != 20 {
		t.Fatalf("expected bounded NavHistory of 20, got %d", len(hist))
	}
	// Last recorded index is i=24 (24%3==0 -> "data"), i=23 (23%3==2 -> "render"), i=22 (22%3==1 -> "code").
	if hist[19].Bottleneck != "data" {
		t.Fatalf("expected bottleneck 'data', got %q", hist[19].Bottleneck)
	}
	if hist[18].Bottleneck != "render" {
		t.Fatalf("expected bottleneck 'render', got %q", hist[18].Bottleneck)
	}
	if hist[17].Bottleneck != "code" {
		t.Fatalf("expected bottleneck 'code', got %q", hist[17].Bottleneck)
	}

	// Instant classification on prefetch hit.
	router.RecordNavTiming(rc, router.NavTiming{
		Path:        "/fast",
		TotalMs:     2.0,
		RenderMs:    2.0,
		PrefetchHit: true,
	})
	last := router.LastNavTiming(rc, rx.Untracked())
	if last.Bottleneck != "instant" || !last.PrefetchHit || last.Path != "/fast" {
		t.Fatalf("unexpected instant NavTiming: %+v", last)
	}
	if len(seen) < 2 || seen[len(seen)-1] != "/fast" {
		t.Fatalf("expected reactive LastNavTiming updates ending with '/fast', got %v", seen)
	}

	// Mutating returned slice does not affect internal history.
	histCopy := router.NavHistory(rc)
	histCopy[0].Path = "/mutated"
	if router.NavHistory(rc)[0].Path == "/mutated" {
		t.Fatalf("NavHistory must return a defensive copy")
	}
}

func TestNavTimingWiredIntoNavigateAndPrefetchHit(t *testing.T) {
	mux := router.New()
	loaderCalls := 0
	loader := func(_ context.Context, _ *router.Context) (string, error) {
		loaderCalls++
		time.Sleep(2 * time.Millisecond)
		return "loaded-data", nil
	}
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("Home"))
	})
	mux.Handle("/items", router.Loaded(loader, func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
		return h.Div(h.T(data.Peek()))
	}), router.WithPrefetchLoader(loader))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	rc := mux.Bind(ctx, "/", func(_ *router.MatchResult, _ h.Node) {})
	ctx = router.WithContext(ctx, rc)

	// Warm prefetch cache, then navigate: should record PrefetchHit = true.
	router.Prefetch(ctx, "/items")
	rc.Navigate("/items")

	last := router.LastNavTiming(rc, rx.Untracked())
	if last.Path != "/items" {
		t.Fatalf("expected LastNavTiming path '/items', got %+v", last)
	}
	if !last.PrefetchHit {
		t.Fatalf("expected PrefetchHit=true on prefetched navigation, got %+v", last)
	}
	if loaderCalls != 1 {
		t.Fatalf("expected loader to run once via prefetch, got %d", loaderCalls)
	}
	if len(router.NavHistory(rc)) != 1 {
		t.Fatalf("expected exactly 1 timing entry for Navigate (no double-record from Resolve), got %d", len(router.NavHistory(rc)))
	}

	// Standalone Resolve also records timing.
	res, err := mux.Resolve(context.Background(), "/")
	if err != nil {
		t.Fatalf("Resolve(/): %v", err)
	}
	if len(router.NavHistory(res.Context)) != 1 {
		t.Fatalf("expected standalone Resolve to record 1 timing entry, got %d", len(router.NavHistory(res.Context)))
	}
}
