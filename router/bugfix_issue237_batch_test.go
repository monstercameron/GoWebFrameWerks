package router

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// issue237State reads everything that one navigation changes into one line.
func issue237State(rc *Context, t *rx.Track) string {
	loc := rc.Location(t)
	modal := "page"
	if rc.IsModal(t) {
		modal = "modal over " + rc.ModalBackgroundPath(t)
	}
	return strings.Join([]string{
		rc.Path(t), "id=" + rc.PathValue(t, "id"), "from=" + rc.Query(t, "from"), "to=" + rc.Query(t, "to"),
		"tag=" + strings.Join(rc.QueryAll(t, "tag"), "+"), loc.Path + "?" + loc.RawQuery, modal,
	}, " ")
}

// issue237App binds a mux whose pages record issue237State into logs, under
// their own name. The entry "app" is a computation that outlives the pages.
func issue237App(t *testing.T, opts ...RouteOption) (ctx context.Context, rc *Context, logs map[string][]string) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	logs = map[string][]string{}
	page := func(name string) PageFunc {
		return func(ctx context.Context, rc *Context) h.Node {
			rx.WatchSync(ctx, func(tr *rx.Track) { logs[name] = append(logs[name], issue237State(rc, tr)) })
			return h.P(h.T(name))
		}
	}
	mux := New()
	mux.Handle("/start", page("start"))
	mux.Handle("/list/{id}", page("list"), opts...)
	mux.Handle("/task", page("task"), AsModalFrom("/list/{id}"))
	rc = mux.Bind(ctx, "/start", nil)
	rx.WatchSync(ctx, func(tr *rx.Track) { logs["app"] = append(logs["app"], issue237State(rc, tr)) })
	return ctx, rc, logs
}

// TestBugfixIssue237OneNavigationIsOneChange covers #237: a computation that
// follows several parts of the address runs once for a navigation, for the page
// (whose request scope follows the live Context) and for the app.
func TestBugfixIssue237OneNavigationIsOneChange(t *testing.T) {
	const (
		start   = "/start id= from= to= tag= /start? page"
		listA   = "/list/1 id=1 from=a to=b tag=x+y /list/1?from=a&to=b&tag=x&tag=y page"
		listB   = "/list/1 id=1 from=c to=d tag=z /list/1?from=c&to=d&tag=z page"
		list2   = "/list/2 id=2 from=e to=f tag= /list/2?from=e&to=f page"
		task    = "/task id= from=g to=h tag= /task?from=g&to=h modal over /list/2"
		urlA    = "/list/1?from=a&to=b&tag=x&tag=y"
		urlB    = "/list/1?from=c&to=d&tag=z"
		url2    = "/list/2?from=e&to=f"
		urlTask = "/task?from=g&to=h"
	)
	for _, tc := range []struct {
		name string
		opts []RouteOption
		nav  func(rc *Context)
		want map[string][]string
	}{
		{"query of the same page", nil, func(rc *Context) { rc.Navigate(urlA); rc.Navigate(urlB) },
			map[string][]string{"app": {start, listA, listB}, "list": {listA, listB}}},
		{"kept page with another parameter", []RouteOption{KeepAlive()}, func(rc *Context) { rc.Navigate(urlB); rc.Navigate(url2) },
			map[string][]string{"app": {start, listB, list2}, "list": {listB, list2}}},
		{"modal opens and closes", nil, func(rc *Context) { rc.Navigate(url2); rc.Navigate(urlTask); rc.DismissModal() },
			map[string][]string{"app": {start, list2, task, list2}, "list": {list2, task, list2}, "task": {task}}},
		{"modal is left for another page", nil, func(rc *Context) { rc.Navigate(url2); rc.Navigate(urlTask); rc.Navigate("/start") },
			map[string][]string{"app": {start, list2, task, start}, "list": {list2, task}, "task": {task}, "start": {start}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, rc, logs := issue237App(t, tc.opts...)
			tc.nav(rc)
			for name, want := range tc.want {
				if !slices.Equal(logs[name], want) {
					t.Errorf("%s:\ngot  %s\nwant %s", name, strings.Join(logs[name], "\n     "), strings.Join(want, "\n     "))
				}
			}
		})
	}
}

// TestBugfixIssue237CommitMatchIsOneChange covers the page that CommitMatch puts in
// place of another one, as a mount does.
func TestBugfixIssue237CommitMatchIsOneChange(t *testing.T) {
	ctx, rc, logs := issue237App(t)
	for _, url := range []string{"/list/1?from=a&to=b", "/list/2?from=c&to=d"} {
		res, err := rc.mux.Resolve(WithContext(ctx, rc), url)
		if err != nil {
			t.Fatal(err)
		}
		page := rx.NewChildOwner(mustTestOwner(t, ctx))
		res.SetPageOwner(page)
		if _, err := res.Render(rx.WithOwner(ctx, page)); err != nil {
			t.Fatal(err)
		}
		rc.CommitMatch(res)
	}
	const (
		one = "/list/1 id=1 from=a to=b tag= /list/1?from=a&to=b page"
		two = "/list/2 id=2 from=c to=d tag= /list/2?from=c&to=d page"
	)
	if want := []string{"/start id= from= to= tag= /start? page", one, two}; !slices.Equal(logs["app"], want) {
		t.Errorf("app: got %q, want %q", logs["app"], want)
	}
	if want := []string{one, two}; !slices.Equal(logs["list"], want) {
		t.Errorf("pages: got %q, want %q", logs["list"], want)
	}
}

func mustTestOwner(t *testing.T, ctx context.Context) *rx.Owner {
	t.Helper()
	owner, ok := rx.OwnerFromContext(ctx)
	if !ok {
		t.Fatal("no owner in ctx")
	}
	return owner
}

// TestBugfixIssue237LeavingPageWakesNewPage covers a cleanup of the old page that
// writes what the new page reads. The new page must not see the old address then.
func TestBugfixIssue237LeavingPageWakesNewPage(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	left := rx.New(0)
	var paths []string
	mux := New()
	mux.Handle("/a", func(ctx context.Context, _ *Context) h.Node {
		rx.OnCleanup(ctx, func() { left.Set(1) })
		return h.P(h.T("a"))
	})
	mux.Handle("/b", func(ctx context.Context, rc *Context) h.Node {
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = left.Get(tr)
			paths = append(paths, rc.Path(tr))
		})
		return h.P(h.T("b"))
	})
	rc := mux.Bind(ctx, "/", nil)
	rc.Navigate("/a")
	rc.Navigate("/b")
	if want := []string{"/b", "/b"}; !slices.Equal(paths, want) {
		t.Fatalf("paths seen by /b: got %q, want %q", paths, want)
	}
}

// TestBugfixIssue237NoMixedAddressBeforeBatchEnds runs readers while the signals
// are still being set. The batch of the app does not hold back a computation of
// another runtime, and a Flush from elsewhere, as in testkit, runs what is queued.
func TestBugfixIssue237NoMixedAddressBeforeBatchEnds(t *testing.T) {
	ctx, rc, logs := issue237App(t)
	rc.Navigate("/list/1?from=a&to=b&tag=1")
	logs["app"], logs["list"] = nil, nil

	otherCtx, other := rx.NewRootContext(context.Background())
	t.Cleanup(other.Dispose)
	address := func(tr *rx.Track) string {
		return rc.PathValue(tr, "id") + rc.Query(tr, "from") + rc.Query(tr, "to") + strings.Join(rc.QueryAll(tr, "tag"), "")
	}
	seen := map[string]bool{}
	rx.WatchSync(otherCtx, func(tr *rx.Track) {
		seen[address(tr)] = true
		rx.Flush(ctx)
	})
	rc.Navigate("/list/1?from=c&to=d&tag=2")
	if len(seen) != 2 || !seen["1ab1"] || !seen["1cd2"] {
		t.Errorf("addresses seen by another runtime: got %v, want 1ab1 and 1cd2", seen)
	}
	const want = "/list/1 id=1 from=c to=d tag=2 /list/1?from=c&to=d&tag=2 page"
	for _, name := range []string{"app", "list"} {
		if len(logs[name]) == 0 {
			t.Errorf("%s did not run", name)
		}
		for _, got := range logs[name] {
			if got != want {
				t.Errorf("%s: got %q, want %q", name, got, want)
			}
		}
	}
}

// TestBugfixIssue237DismissInModalCleanup closes the modal from a cleanup of the
// modal itself, which runs while it is being closed already.
func TestBugfixIssue237DismissInModalCleanup(t *testing.T) {
	for _, to := range []string{"/list", "/other"} {
		t.Run(to, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			plain := func(context.Context, *Context) h.Node { return h.None() }
			mux := New()
			mux.Handle("/list", plain)
			mux.Handle("/other", plain)
			mux.Handle("/task", func(ctx context.Context, rc *Context) h.Node {
				rx.OnCleanup(ctx, rc.DismissModal)
				return h.None()
			}, AsModalFrom("/list"))
			rc := mux.Bind(ctx, "/other", nil)
			var paths []string
			rx.WatchSync(ctx, func(tr *rx.Track) { paths = append(paths, rc.Path(tr)) })
			rc.Navigate("/list")
			rc.Navigate("/task")
			rc.Navigate(to)
			if want := []string{"/other", "/list", "/task", to}; !slices.Equal(paths, want) {
				t.Errorf("paths: got %q, want %q", paths, want)
			}
			if got := rc.Path(rx.Untracked()); got != to || rc.IsModal(rx.Untracked()) {
				t.Fatalf("got path %q, modal %v, want %q without a modal", got, rc.IsModal(rx.Untracked()), to)
			}
		})
	}
}
