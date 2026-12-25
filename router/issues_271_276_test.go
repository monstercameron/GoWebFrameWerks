package router_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestIssue271FragmentLinksNotMarkedCurrent(t *testing.T) {
	rootCtx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	m := router.New()
	m.Handle("/{$}", func(context.Context, *router.Context) h.Node { return h.T("home") })
	m.Handle("/services", func(context.Context, *router.Context) h.Node { return h.T("services") })
	m.Handle("/encores", func(context.Context, *router.Context) h.Node { return h.T("encores") })

	rc := m.Bind(rootCtx, "/services", nil)
	ctx := router.WithContext(rootCtx, rc)

	cases := []struct {
		href  string
		exact bool
		want  bool
	}{
		{"/services", true, true},
		{"/services", false, true},
		{"/services#brief", true, false},
		{"/services#brief", false, false},
		{"/services?tab=a#brief", false, false},
		{"/services?tab=a", true, true},
		{"/#repertoire", false, false},
		{"/encores#AnimeFluxStudio", false, false},
	}
	for _, tc := range cases {
		if got := router.Active(ctx, tc.href, tc.exact)(rx.Untracked()); got != tc.want {
			t.Errorf("Active(%q, exact=%v) on /services = %v, want %v", tc.href, tc.exact, got, tc.want)
		}
		node := router.Link(tc.href, h.T("go"))
		cond, ok := node.(*view.CondNode)
		if !ok {
			t.Fatalf("Link(%q): expected CondNode, got %T", tc.href, node)
		}
		el, ok := cond.Then(ctx).(*view.ElementNode)
		if !ok {
			t.Fatalf("Link(%q): expected ElementNode, got %T", tc.href, node)
		}
		var current string
		for _, it := range el.Items {
			if da, ok := it.(view.DynamicAttr); ok && da.Name == "aria-current" {
				current = da.Eval(rx.Untracked())
			}
		}
		wantAttr := ""
		if tc.want && tc.exact {
			wantAttr = "page"
		}
		if tc.exact && current != wantAttr {
			t.Errorf("Link(%q) aria-current on /services = %q, want %q", tc.href, current, wantAttr)
		}
	}
}

func TestIssue273NavigateAndPrefetchStripDispatchScope(t *testing.T) {
	base := jsutil.WithDispatchScope(context.Background())
	rootCtx, rootOwner := rx.NewRootContext(base)
	defer rootOwner.Dispose()

	leave := jsutil.EnterEventDispatch(rootCtx)
	defer leave()

	if !jsutil.InEventDispatch(rootCtx) {
		t.Fatal("precondition: rootCtx should report InEventDispatch=true")
	}

	var navLoaderInDispatch bool
	var revalLoaderInDispatch bool
	var prefetchInDispatch bool
	navCalls := 0
	prefetchCalls := 0

	m := router.New()
	m.Handle("/items", router.Loaded(
		func(ctx context.Context, _ *router.Context) (string, error) {
			navCalls++
			if navCalls == 1 {
				navLoaderInDispatch = jsutil.InEventDispatch(ctx)
			} else {
				revalLoaderInDispatch = jsutil.InEventDispatch(ctx)
			}
			return "ok", nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
			return h.T(data.Peek())
		},
	), router.RevalidateOnQuery("q"), router.WithPrefetch(func(ctx context.Context, _ *router.Context) error {
		prefetchCalls++
		prefetchInDispatch = jsutil.InEventDispatch(ctx)
		return nil
	}))
	m.Handle("/start", func(context.Context, *router.Context) h.Node { return h.T("start") })

	rc := m.Bind(rootCtx, "/start", nil)
	router.Prefetch(router.WithContext(rootCtx, rc), "/items")
	if prefetchCalls != 1 || prefetchInDispatch {
		t.Fatalf("Prefetch: calls=%d inDispatch=%v, want 1, false", prefetchCalls, prefetchInDispatch)
	}

	rc.Navigate("/items")
	if navCalls != 1 || navLoaderInDispatch {
		t.Fatalf("Navigate loader: calls=%d inDispatch=%v, want 1, false", navCalls, navLoaderInDispatch)
	}

	rc.Navigate("/items?q=2")
	if navCalls != 2 || revalLoaderInDispatch {
		t.Fatalf("Revalidate loader: calls=%d inDispatch=%v, want 2, false", navCalls, revalLoaderInDispatch)
	}
}

func TestIssue274DefaultErrorFallback(t *testing.T) {
	devhook.ResetPerfTrace()
	devhook.ResetCausal()

	m := router.New()
	m.Handle("/boom", router.Loaded(
		func(context.Context, *router.Context) (string, error) {
			return "", errors.New("secret database password")
		},
		func(_ context.Context, _ *router.Context, _ rx.Read[string]) h.Node {
			return h.T("never")
		},
	))

	res, err := m.Resolve(context.Background(), "/boom")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	node, renderErr := res.Render(context.Background())
	if renderErr == nil {
		t.Fatal("expected loader error")
	}
	el, ok := node.(*view.ElementNode)
	if !ok || el.Tag != "main" {
		t.Fatalf("expected <main> default error node, got %#v", node)
	}
	if attr, ok := findAttr(el, "data-fw-default-error"); !ok || attr != "true" {
		t.Fatalf("expected data-fw-default-error='true', got (%q, %v)", attr, ok)
	}
	gotText := textOf(node)
	wantText := "<main><h1>Something went wrong</h1><p>Unable to load /boom.</p></main>"
	if gotText != wantText {
		t.Fatalf("default error markup = %q, want %q", gotText, wantText)
	}
	if strings.Contains(gotText, "secret database password") {
		t.Fatalf("default error leaked internal error text: %q", gotText)
	}
	if devhook.Enabled {
		foundMarker := false
		for _, sp := range devhook.PerfTraceSnapshot() {
			if sp.Track == "Router" && sp.Label == "router.ErrorPage" && strings.Contains(sp.Detail, "/boom") {
				foundMarker = true
				break
			}
		}
		if !foundMarker {
			t.Fatalf("expected router.ErrorPage devhook marker, got %+v", devhook.PerfTraceSnapshot())
		}
	}
}

func TestIssue276SupersededNavigationCancelsPageCtx(t *testing.T) {
	rootCtx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	firstDone := make(chan struct{})

	m := router.New()
	m.Handle("/slow", router.Loaded(
		func(ctx context.Context, _ *router.Context) (string, error) {
			entered <- ctx
			<-release
			return "slow", nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
			return h.T(data.Peek())
		},
	))
	m.Handle("/fast", func(context.Context, *router.Context) h.Node {
		return h.T("fast")
	})

	rc := m.Bind(rootCtx, "/start", nil)
	go func() {
		defer close(firstDone)
		rc.Navigate("/slow")
	}()

	slowCtx := <-entered
	if slowCtx.Err() != nil {
		t.Fatalf("slowCtx cancelled before supersede: %v", slowCtx.Err())
	}

	// Supersede the in-flight navigation.
	rc.Navigate("/fast")
	if slowCtx.Err() == nil {
		t.Fatal("expected slowCtx.Err() to be non-nil immediately after superseding navigation")
	}
	select {
	case <-slowCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("expected slowCtx.Done() to be closed after superseding navigation")
	}

	close(release)
	<-firstDone
}
