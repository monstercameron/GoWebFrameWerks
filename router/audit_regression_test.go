package router

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestIsExternalHrefHardening(t *testing.T) {
	external := []string{
		"//evil.com",
		"//evil.com/path",
		`/\evil.com`,
		`\evil.com`,
		" https://evil.com",
		"\t//evil.com",
		"\n\rjavascript:alert(1)",
		"\x00//evil.com",
		"\x1fjavascript:alert(1)",
		" \x01/\\evil.com",
		"\t\\evil.com",
		"mailto:test@example.com",
	}
	for _, href := range external {
		if !isExternalHref(href) {
			t.Errorf("isExternalHref(%q) = false, want true", href)
		}
	}

	local := []string{
		"",
		"   ",
		"\t\n",
		"/",
		"/about",
		" /about",
		"#section",
		"?tab=1",
		"relative/path",
	}
	for _, href := range local {
		if isExternalHref(href) {
			t.Errorf("isExternalHref(%q) = true, want false", href)
		}
	}

	// Verify Link does not attach a click interceptor for backslash/control-prefixed external URLs.
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	m := New()
	rc := m.Bind(ctx, "/", nil)
	rCtx := WithContext(ctx, rc)
	for _, href := range []string{`/\evil.com`, `\evil.com`, " //evil.com", "\tjavascript:alert(1)"} {
		cond := Link(href, h.T("ext")).(*view.CondNode)
		el := cond.Then(rCtx).(*view.ElementNode)
		for _, it := range el.Items {
			if ev, ok := it.(view.EventHandler); ok && ev.Event == "click" {
				t.Fatalf("Link(%q) unexpectedly attached click interceptor", href)
			}
		}
	}
}

func TestNormalizePathCleaningAndGuardParity(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "/"},
		{"/", "/"},
		{"//", "/"},
		{"///", "/"},
		{"//evil.com", "/evil.com"},
		{"///a//b///", "/a/b"},
		{"/a/./b/../c", "/a/c"},
		{"/../../a/b", "/a/b"},
		{"/..", "/"},
		{"/.", "/"},
		{"/sub/foo/../index.html", "/sub"},
		{"//index.html/", "/"},
		{"//admin//index.html", "/admin"},
	}
	for _, tc := range cases {
		if got := normalizePath(tc.in); got != tc.want {
			t.Errorf("normalizePath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Ensure path traversal / double slashes cannot bypass route guards.
	m := New()
	m.Handle("/admin", func(context.Context, *Context) h.Node { return h.T("secret") },
		WithGuard(func(context.Context, *Context) GuardResult {
			return Deny(errors.New("forbidden"))
		}))
	for _, raw := range []string{"//admin", "/foo/../admin", "/./admin/", "/../../admin"} {
		res, err := m.Resolve(context.Background(), raw)
		if err != nil {
			t.Fatalf("Resolve(%q) err: %v", raw, err)
		}
		if !res.Denied || res.Location.Path != "/admin" {
			t.Fatalf("Resolve(%q) = (denied=%v, path=%q), want (true, /admin)", raw, res.Denied, res.Location.Path)
		}
	}
}

func TestParsePatternRejectsEmptySegments(t *testing.T) {
	for _, raw := range []string{"//", "///", "/foo//", "//foo", "/a//b"} {
		t.Run(raw, func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("parsePattern(%q) did not panic", raw)
				}
				err, ok := r.(error)
				if !ok {
					t.Fatalf("parsePattern(%q) non-error panic: %T", raw, r)
				}
				code, ok := errcode.CodeOf(err)
				if !ok || code != errcode.RouterConflict {
					t.Fatalf("parsePattern(%q) got code=%q err=%v, want %q", raw, code, err, errcode.RouterConflict)
				}
				if !strings.Contains(err.Error(), "empty path segment in route pattern: "+raw) {
					t.Fatalf("parsePattern(%q) unexpected message: %v", raw, err)
				}
			}()
			parsePattern(raw)
		})
	}
}

func TestPrevOwnerDisposeDoesNotWipeNewRevalidator(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New()
	var aLoads, bLoads int
	m.Handle("/a", Loaded(
		func(_ context.Context, rc *Context) (string, error) {
			aLoads++
			return "a:" + rc.PeekQuery("q"), nil
		},
		func(_ context.Context, _ *Context, data rx.Read[string]) h.Node {
			return h.Text(data.Get)
		},
	), RevalidateOnQuery("q"))

	m.Handle("/b", Loaded(
		func(_ context.Context, rc *Context) (string, error) {
			bLoads++
			return "b:" + rc.PeekQuery("q"), nil
		},
		func(_ context.Context, _ *Context, data rx.Read[string]) h.Node {
			return h.Text(data.Get)
		},
	), RevalidateOnQuery("q"))

	m.Handle("/c", func(context.Context, *Context) h.Node { return h.T("c") })

	rc := m.Bind(ctx, "/a?q=1", nil)
	rc.Navigate("/a?q=1")
	if aLoads != 1 {
		t.Fatalf("aLoads = %d, want 1", aLoads)
	}

	// Navigating /a -> /b renders /b (registering /b's revalidator) before disposing /a's prevOwner.
	rc.Navigate("/b?q=1")
	if bLoads != 1 {
		t.Fatalf("bLoads = %d, want 1", bLoads)
	}

	// Changing watched query param on /b must invoke /b's revalidator.
	rc.SetQuery("q", "2")
	if bLoads != 2 {
		t.Fatalf("bLoads after SetQuery = %d, want 2 (prevOwner.Dispose wiped new revalidator)", bLoads)
	}

	// Navigating /b -> /c (no loader) should clear /b's revalidator cleanly.
	rc.Navigate("/c")
	rc.mu.Lock()
	reval := rc.revalidator
	rc.mu.Unlock()
	if reval != nil {
		t.Fatal("expected revalidator to be nil after navigating to non-Loaded route /c")
	}
}

func TestKeepAliveRunsGuardsAndRevalidator(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New()
	var commits int
	var guardCalls int
	var loaderCalls int
	var latestData rx.Read[string]
	var errRendered string

	m.ErrorPage(func(_ context.Context, _ *Context, err error) h.Node {
		if err != nil {
			errRendered = err.Error()
		}
		return h.T("err")
	})

	m.Handle("/login", func(context.Context, *Context) h.Node {
		return h.T("login")
	})

	m.Handle("/users/{id}", Loaded(
		func(_ context.Context, rc *Context) (string, error) {
			loaderCalls++
			return "user:" + rc.PeekPathValue("id"), nil
		},
		func(_ context.Context, _ *Context, data rx.Read[string]) h.Node {
			latestData = data
			return h.Text(data.Get)
		},
	), KeepAlive(), WithGuard(func(_ context.Context, rc *Context) GuardResult {
		guardCalls++
		switch rc.PeekPathValue("id") {
		case "banned":
			return Deny(errors.New("banned-user"))
		case "redir":
			return SafeLocalRedirect("/login", "/", 302)
		default:
			return Allow()
		}
	}))

	var lastRes *MatchResult
	rc := m.Bind(ctx, "/start", func(res *MatchResult, _ h.Node) {
		commits++
		lastRes = res
	})

	// Initial mount on /users/1.
	rc.Navigate("/users/1")
	if commits != 1 || loaderCalls != 1 || guardCalls != 1 {
		t.Fatalf("after /users/1: commits=%d loader=%d guards=%d, want 1,1,1", commits, loaderCalls, guardCalls)
	}
	if latestData == nil || latestData.Peek() != "user:1" {
		t.Fatalf("initial data = %v, want user:1", latestData)
	}

	// KeepAlive param change to /users/2: guard allows, no remount, revalidator updates Loaded signal.
	rc.Navigate("/users/2")
	if commits != 1 {
		t.Fatalf("KeepAlive remounted: commits=%d, want 1", commits)
	}
	if guardCalls != 2 {
		t.Fatalf("KeepAlive skipped guard: guardCalls=%d, want 2", guardCalls)
	}
	if loaderCalls != 2 {
		t.Fatalf("KeepAlive skipped revalidator: loaderCalls=%d, want 2", loaderCalls)
	}
	if got := latestData.Peek(); got != "user:2" {
		t.Fatalf("KeepAlive data = %q, want user:2", got)
	}

	// KeepAlive param change to /users/banned: guard denies -> falls through to Resolve & renders ErrorPage.
	rc.Navigate("/users/banned")
	if commits != 2 {
		t.Fatalf("denied KeepAlive did not commit error page: commits=%d, want 2", commits)
	}
	if lastRes == nil || !lastRes.Denied || errRendered != "banned-user" {
		t.Fatalf("expected denied result with banned-user, got res=%+v errRendered=%q", lastRes, errRendered)
	}

	// Re-mount /users/3, then navigate to /users/redir: guard redirects to /login.
	rc.Navigate("/users/3")
	if commits != 3 || rc.Path(rx.Untracked()) != "/users/3" {
		t.Fatalf("after /users/3: commits=%d path=%q", commits, rc.Path(rx.Untracked()))
	}
	rc.Navigate("/users/redir")
	if commits != 4 || rc.Path(rx.Untracked()) != "/login" {
		t.Fatalf("redirected KeepAlive: commits=%d path=%q, want 4, /login", commits, rc.Path(rx.Untracked()))
	}
}

func TestConcurrentLoadErrorIsolation(t *testing.T) {
	m := New()
	m.ErrorPage(func(_ context.Context, _ *Context, err error) h.Node {
		return h.T("err:" + err.Error())
	})
	m.Handle("/ok", Loaded(
		func(_ context.Context, _ *Context) (string, error) {
			return "ok-data", nil
		},
		func(_ context.Context, _ *Context, data rx.Read[string]) h.Node {
			return h.T(data.Peek())
		},
	))
	m.Handle("/fail", Loaded(
		func(_ context.Context, _ *Context) (string, error) {
			return "", errors.New("load-boom")
		},
		func(_ context.Context, _ *Context, data rx.Read[string]) h.Node {
			return h.T(data.Peek())
		},
	))

	liveRC := NewContext(m, Location{Path: "/"})
	baseCtx := WithContext(context.Background(), liveRC)

	const workers = 16
	const iters = 50
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				if (w+i)%2 == 0 {
					res, err := m.Resolve(baseCtx, "/ok")
					if err != nil {
						errCh <- err
						return
					}
					_, rErr := res.Render(context.Background())
					if rErr != nil {
						errCh <- errors.New("/ok leaked load error: " + rErr.Error())
						return
					}
				} else {
					res, err := m.Resolve(baseCtx, "/fail")
					if err != nil {
						errCh <- err
						return
					}
					_, rErr := res.Render(context.Background())
					if rErr == nil || rErr.Error() != "load-boom" {
						errCh <- errors.New("/fail lost load error")
						return
					}
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestQueryOnlyNavigationCancelsInFlightNavigation(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New()
	loaderStarted := make(chan struct{})
	loaderCancelled := make(chan struct{})
	releaseLoader := make(chan struct{})
	var slowCommitted atomic.Bool

	m.Handle("/docs", Loaded(
		func(_ context.Context, rc *Context) (string, error) {
			return "docs:" + rc.PeekQuery("tab"), nil
		},
		func(_ context.Context, _ *Context, data rx.Read[string]) h.Node {
			return h.Text(data.Get)
		},
	), RevalidateOnQuery("tab"))

	m.Handle("/slow", Loaded(
		func(lCtx context.Context, _ *Context) (string, error) {
			close(loaderStarted)
			select {
			case <-lCtx.Done():
				close(loaderCancelled)
				return "", lCtx.Err()
			case <-releaseLoader:
				return "slow", nil
			}
		},
		func(_ context.Context, _ *Context, data rx.Read[string]) h.Node {
			return h.T(data.Peek())
		},
	))

	rc := m.Bind(ctx, "/docs?tab=a", func(res *MatchResult, _ h.Node) {
		if res != nil && res.Location.Path == "/slow" {
			slowCommitted.Store(true)
		}
	})
	rc.Navigate("/docs?tab=a")

	doneSlow := make(chan struct{})
	go func() {
		defer close(doneSlow)
		rc.Navigate("/slow")
	}()

	select {
	case <-loaderStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for /slow loader to start")
	}

	if !rc.IsNavigating(rx.Untracked()) {
		t.Fatal("expected Navigating=true while /slow is in flight")
	}

	// Query-only navigation on /docs must cancel /slow and clear Navigating.
	rc.SetQuery("tab", "b")

	select {
	case <-loaderCancelled:
	case <-time.After(2 * time.Second):
		close(releaseLoader)
		t.Fatal("query-only navigation did not cancel in-flight /slow navigation")
	}

	<-doneSlow

	if rc.IsNavigating(rx.Untracked()) {
		t.Fatal("expected Navigating=false after query-only navigation")
	}
	if slowCommitted.Load() {
		t.Fatal("cancelled /slow navigation committed over query-only update")
	}
	loc := rc.Location(rx.Untracked())
	if loc.Path != "/docs" || loc.RawQuery != "tab=b" {
		t.Fatalf("got location %+v, want /docs?tab=b", loc)
	}
}

func TestHistoryRevertToRestoresPrevIdxWithDuplicateEntries(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New()
	m.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
	m.Handle("/b", func(context.Context, *Context) h.Node { return h.T("b") })
	m.Handle("/c", func(context.Context, *Context) h.Node { return h.T("c") })

	rc := m.Bind(ctx, "/a", nil)
	rc.Navigate("/a", WithReplace())
	rc.Navigate("/b")
	rc.Navigate("/a")
	rc.Navigate("/c")
	// Entries: ["/a", "/b", "/a", "/c"], idx = 3.
	rc.Back()
	// Now at idx = 2 ("/a").
	if rc.Path(rx.Untracked()) != "/a" {
		t.Fatalf("path = %q, want /a", rc.Path(rx.Untracked()))
	}

	// Block leaving "/a" at idx = 2, attempt Back() -> must restore idx = 2 (not 0!).
	blockCtx, blockOwner := rx.NewRootContext(ctx)
	OnBeforeLeave(WithContext(blockCtx, rc), func(Location) bool { return false })

	rc.Back()
	rc.mu.Lock()
	hc := rc.history
	rc.mu.Unlock()
	hc.mu.Lock()
	gotIdx := hc.idx
	hc.mu.Unlock()
	if gotIdx != 2 {
		t.Fatalf("after blocked Back() from duplicate /a: idx=%d, want 2", gotIdx)
	}

	// Also attempt Forward() while blocked -> must restore idx = 2 (not 0!).
	rc.Forward()
	hc.mu.Lock()
	gotIdx = hc.idx
	hc.mu.Unlock()
	if gotIdx != 2 {
		t.Fatalf("after blocked Forward() from duplicate /a: idx=%d, want 2", gotIdx)
	}

	// Unblock and verify both Back() -> /b and Forward() -> /c work from idx = 2.
	blockOwner.Dispose()
	rc.Forward()
	if rc.Path(rx.Untracked()) != "/c" {
		t.Fatalf("after unblocked Forward(): path=%q, want /c", rc.Path(rx.Untracked()))
	}
	rc.Back()
	if rc.Path(rx.Untracked()) != "/a" {
		t.Fatalf("after Back() from /c: path=%q, want /a", rc.Path(rx.Untracked()))
	}
	rc.Back()
	if rc.Path(rx.Untracked()) != "/b" {
		t.Fatalf("after Back() from second /a: path=%q, want /b", rc.Path(rx.Untracked()))
	}
}

func TestBackForwardConcurrentWithDispose(t *testing.T) {
	for i := 0; i < 30; i++ {
		ctx, owner := rx.NewRootContext(context.Background())
		m := New()
		m.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
		m.Handle("/b", func(context.Context, *Context) h.Node { return h.T("b") })
		rc := m.Bind(ctx, "/a", nil)
		rc.Navigate("/b")

		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			rc.Back()
		}()
		go func() {
			defer wg.Done()
			rc.Forward()
		}()
		go func() {
			defer wg.Done()
			owner.Dispose()
		}()
		wg.Wait()
	}
}

func TestLinkFlattensItemGroupForTargetBlankAndDownload(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	m := New()
	rc := m.Bind(ctx, "/", nil)
	rCtx := WithContext(ctx, rc)

	cases := []struct {
		name      string
		items     []h.Item
		wantClick bool
	}{
		{
			name:      "plain_local_link_intercepts_click",
			items:     []h.Item{h.Group(h.ID("l1"), h.T("local"))},
			wantClick: true,
		},
		{
			name:      "grouped_target_blank_skips_interceptor",
			items:     []h.Item{h.Group(h.Target("_blank"), h.Rel("noopener")), h.T("ext")},
			wantClick: false,
		},
		{
			name:      "nested_group_download_skips_interceptor",
			items:     []h.Item{h.Group(h.WhenItem(true, h.Attr("download", "report.csv"), h.ID("dl"))), h.T("dl")},
			wantClick: false,
		},
		{
			name:      "grouped_target_self_still_intercepts_click",
			items:     []h.Item{h.Group(h.Target("_self"), h.ID("self")), h.T("self")},
			wantClick: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cond := Link("/docs", tc.items...).(*view.CondNode)
			el := cond.Then(rCtx).(*view.ElementNode)
			hasClick := false
			for _, it := range el.Items {
				if ev, ok := it.(view.EventHandler); ok && ev.Event == "click" {
					hasClick = true
				}
			}
			if hasClick != tc.wantClick {
				t.Fatalf("hasClick = %v, want %v", hasClick, tc.wantClick)
			}
		})
	}
}
