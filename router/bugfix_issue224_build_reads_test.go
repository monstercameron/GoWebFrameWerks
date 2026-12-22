package router

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue224BuildReadsAreTracked reads each location accessor once in
// the page function. The read must see the location the page is built for, run
// again for each later change, and not run a second time when the page commits.
func TestBugfixIssue224BuildReadsAreTracked(t *testing.T) {
	type getter = rx.Getter[string]
	route := NewTypedRoute("/items/{id}",
		func(id string) string { return "/items/" + id },
		func(p Params) (string, error) { return p.Get("id"), nil })
	const (
		first  = "/items/7?tab=a&n=1"
		query  = "/items/7?tab=b&n=2"
		params = "/items/8?tab=b&n=2"
	)
	cases := []struct {
		name string
		read func(ctx context.Context, rc *Context) getter
		want string
	}{
		{"Location", func(_ context.Context, rc *Context) getter {
			return func(tr *rx.Track) string { l := rc.Location(tr); return l.Path + "?" + l.RawQuery }
		}, "/items/7?tab=a&n=1 /items/7?tab=b&n=2 /items/8?tab=b&n=2"},
		{"Path", func(_ context.Context, rc *Context) getter { return rc.Path }, "/items/7 /items/7 /items/8"},
		{"PathValue", func(_ context.Context, rc *Context) getter { return rx.At(rc.PathValue, "id") }, "7 8"},
		{"Query", func(_ context.Context, rc *Context) getter { return rx.At(rc.Query, "tab") }, "a b"},
		{"QueryAll", func(_ context.Context, rc *Context) getter {
			return func(tr *rx.Track) string { return strings.Join(rc.QueryAll(tr, "tab"), ",") }
		}, "a b"},
		{"QueryEnum", func(ctx context.Context, _ *Context) getter {
			return QueryEnum(ctx, "tab", "none", "a", "b", "old")
		}, "a b"},
		{"BindParams", func(ctx context.Context, _ *Context) getter { return route.BindParams(ctx) }, "7 7 8"},
		{"Active", func(ctx context.Context, _ *Context) getter {
			active := Active(ctx, "/items/7", true)
			return func(tr *rx.Track) string {
				if active(tr) {
					return "on"
				}
				return "off"
			}
		}, "on on off"},
		// Two signals of the same scope: still one run for each navigation.
		{"Location and Query", func(_ context.Context, rc *Context) getter {
			return func(tr *rx.Track) string { return rc.Query(tr, "tab") + rc.Location(tr).Path }
		}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			var got []string
			mux := New()
			mux.Handle("/start/{id}", func(context.Context, *Context) h.Node { return h.P(h.T("start")) })
			mux.Handle("/items/{id}", func(ctx context.Context, rc *Context) h.Node {
				read := tc.read(ctx, rc)
				rx.WatchSync(ctx, func(tr *rx.Track) { got = append(got, read(tr)) })
				return h.P(h.T("items"))
			}, KeepAlive())
			rc := mux.Bind(ctx, "/start/1?tab=old", nil)
			rc.Navigate("/start/2?tab=old")
			// Keys that live already tracks must not leak old values into the build.
			_, _, _ = rc.Query(rx.Untracked(), "tab"), rc.QueryAll(rx.Untracked(), "tab"), rc.PathValue(rx.Untracked(), "id")

			rc.Navigate(first)
			if len(got) != 1 {
				t.Fatalf("runs after the page committed: got %q, want exactly 1", got)
			}
			rc.Navigate(query)
			rc.Navigate(params)
			if tc.want == "" {
				if got[0] != "a/items/7" || got[len(got)-1] != "b/items/8" {
					t.Fatalf("values: got %q, want a/items/7 first and b/items/8 last", got)
				}
				return
			}
			if s := strings.Join(got, " "); s != tc.want {
				t.Fatalf("values: got %q, want %q", s, tc.want)
			}
		})
	}
}

// TestBugfixIssue224FirstLoadIsTracked covers the page of the first load, which
// commits through CommitMatch and not through Navigate.
func TestBugfixIssue224FirstLoadIsTracked(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	var got []string
	mux := New()
	mux.Handle("/{$}", func(ctx context.Context, rc *Context) h.Node {
		rx.WatchSync(ctx, func(tr *rx.Track) { got = append(got, rc.Location(tr).RawQuery) })
		return h.P(h.T("page"))
	})
	rc := mux.Bind(ctx, "/?month=1", nil)
	res, err := mux.Resolve(WithContext(ctx, rc), "/?month=1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Render(ctx); err != nil {
		t.Fatal(err)
	}
	rc.CommitMatch(res)
	rc.Navigate("?month=2")
	rc.Navigate("?month=1")
	if s := strings.Join(got, " "); s != "month=1 month=2 month=1" {
		t.Fatalf("values: got %q, want %q", s, "month=1 month=2 month=1")
	}
}

// TestBugfixIssue224LeftPagesAreReleased checks that a page that was left, or
// that never committed, is neither run again nor kept by the live Context.
func TestBugfixIssue224LeftPagesAreReleased(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	runs := map[string]int{}
	watch := func(name string) PageFunc {
		return func(ctx context.Context, rc *Context) h.Node {
			rx.WatchSync(ctx, func(tr *rx.Track) {
				_ = rc.Location(tr)
				runs[name]++
			})
			if name == "gone" {
				// Supersedes this navigation while its page is being built.
				rc.target().Navigate("/b")
			}
			return h.P(h.T(name))
		}
	}
	mux := New()
	mux.Handle("/a", watch("a"))
	mux.Handle("/b", watch("b"))
	mux.Handle("/gone", watch("gone"))
	rc := mux.Bind(ctx, "/", nil)

	rc.Navigate("/a")
	rc.Navigate("/gone")
	if p := rc.Path(rx.Untracked()); p != "/b" {
		t.Fatalf("path: got %q, want /b", p)
	}
	rc.Navigate("/b?x=1")
	if runs["a"] != 1 || runs["gone"] != 1 || runs["b"] != 2 {
		t.Fatalf("runs: got %v, want a:1 gone:1 b:2", runs)
	}
	for range 5 {
		rc.Navigate("/a")
		rc.Navigate("/b")
	}
	if n := len(rc.followers); n != 1 {
		t.Fatalf("followers after 10 navigations: got %d, want 1 (the open page)", n)
	}
	owner.Dispose()
	if n := len(rc.followers); n != 0 {
		t.Fatalf("followers after dispose: got %d, want 0", n)
	}
}

// TestBugfixIssue224OutlivingReaderKeepsTracking covers a computation that is
// started while a page is built but owned by the app, such as an app-level store.
// It must keep following the location after that page was left.
func TestBugfixIssue224OutlivingReaderKeepsTracking(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	var loc, tab string
	mux := New()
	mux.Handle("/a", func(ctx context.Context, rc *Context) h.Node {
		app := rx.WithOwner(ctx, owner)
		rx.WatchSync(app, func(tr *rx.Track) { loc = rc.Location(tr).Path })
		rx.WatchSync(app, func(tr *rx.Track) { tab = rc.Query(tr, "tab") })
		return h.P(h.T("a"))
	})
	mux.Handle("/b", func(context.Context, *Context) h.Node { return h.P(h.T("b")) })
	mux.Handle("/c", func(context.Context, *Context) h.Node { return h.P(h.T("c")) })
	rc := mux.Bind(ctx, "/", nil)
	for _, step := range [][3]string{
		{"/a?tab=1", "/a", "1"}, {"/b?tab=1", "/b", "1"}, {"/c?tab=2", "/c", "2"}, {"/b?tab=3", "/b", "3"},
	} {
		rc.Navigate(step[0])
		if loc != step[1] || tab != step[2] {
			t.Fatalf("after Navigate(%q): got path %q tab %q, want %q %q", step[0], loc, tab, step[1], step[2])
		}
	}
}

// TestBugfixIssue224ModalBuildReadsAreTracked reads the modal state while the
// background page and the modal page are built.
func TestBugfixIssue224ModalBuildReadsAreTracked(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	logs := map[string][]string{}
	page := func(name string) PageFunc {
		return func(ctx context.Context, rc *Context) h.Node {
			rx.WatchSync(ctx, func(tr *rx.Track) {
				v := "page"
				if rc.IsModal(tr) {
					v = "modal"
				}
				logs[name] = append(logs[name], v)
			})
			rx.WatchSync(ctx, func(tr *rx.Track) {
				logs[name+" bg"] = append(logs[name+" bg"], "["+rc.ModalBackgroundPath(tr)+"]")
			})
			return h.P(h.T(name))
		}
	}
	mux := New()
	mux.Handle("/list", page("list"))
	mux.Handle("/task", page("task"), AsModalFrom("/list"))
	rc := mux.Bind(ctx, "/", nil)
	rc.Navigate("/list")
	rc.Navigate("/task")
	rc.DismissModal()
	for name, want := range map[string]string{
		"list": "page modal page", "list bg": "[] [/list] []",
		"task": "modal", "task bg": "[/list]",
	} {
		if got := strings.Join(logs[name], " "); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
