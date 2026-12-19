//go:build !js || !wasm

package testkit_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestBugfixHydrationReusesLoaderBootData(t *testing.T) {
	calls := 0
	mux := router.New()
	mux.Handle("/", router.Loaded(
		func(context.Context, *router.Context) (string, error) {
			calls++
			return "boot-value", nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
			return h.Main(h.TestID("val"), h.BindText(data.Get))
		},
	))
	a := app.New(mux, app.WithBuildHash("bugfix-hydration-loader"))
	dom := testkit.RoundTripHydrate(t, a, "/")
	if got := dom.ByTestID("val").Text(); got != "boot-value" {
		t.Errorf("hydrated text got %q, want %q", got, "boot-value")
	}
	if calls != 1 {
		t.Errorf("loader calls across SSR+hydrate got %d, want 1", calls)
	}
}

func TestBugfixHydrationUsesBootLocale(t *testing.T) {
	mux := router.New()
	mux.Handle("/{locale}/p", func(ctx context.Context, _ *router.Context) h.Node {
		return h.Span(h.TestID("loc"), h.BindText(i18n.Locale(ctx).Get))
	})
	a := app.New(mux, app.WithBuildHash("bugfix-hydration-locale"), app.WithI18n(i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "fr", "ar"},
	}))
	tests := []struct {
		name string
		opts []testkit.Option
		want string
	}{
		{name: "default env locale", want: "ar"},
		{name: "conflicting env locale", opts: []testkit.Option{testkit.WithLocale("fr")}, want: "ar"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := testkit.New(t, append([]testkit.Option{testkit.WithApp(a)}, tc.opts...)...)
			dom := env.HydrateSSR("/ar/p")
			if got := dom.ByTestID("loc").Text(); got != tc.want {
				t.Errorf("hydrated locale got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBugfixHydrationRawHTMLFollowedBySibling(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(
			h.RawHTML(sanitize.TrustedHTML("<b>raw</b><i>two</i>")),
			h.Hr(),
			h.P(h.TestID("after"), h.T("tail")),
		)
	})
	a := app.New(mux, app.WithBuildHash("bugfix-hydration-rawhtml"))
	dom := testkit.RoundTripHydrate(t, a, "/")
	if got := dom.ByTestID("after").Text(); got != "tail" {
		t.Errorf("sibling text got %q, want %q", got, "tail")
	}
}

type bugfixHydrationItem struct {
	ID    int
	Label string
}

func TestBugfixHydrationForPreservesUnchangedRows(t *testing.T) {
	list := rx.NewKeyedList([]bugfixHydrationItem{{1, "a"}, {2, "b"}, {3, "c"}},
		func(i bugfixHydrationItem) int { return i.ID })
	var inst, mounts, unmounts int
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Ul(h.For(list, func(_ context.Context, item rx.Read[bugfixHydrationItem], _ rx.Read[int]) h.Node {
			return h.Li(
				h.Data("key", strconv.Itoa(item.Peek().ID)),
				h.OnMount(func(_ context.Context, el *h.ElRef) {
					inst++
					mounts++
					el.SetData("instance", strconv.Itoa(inst))
				}),
				h.OnUnmount(func(*h.ElRef) { unmounts++ }),
				h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
			)
		}))
	})
	a := app.New(mux, app.WithBuildHash("bugfix-hydration-for"))
	dom := testkit.RoundTripHydrate(t, a, "/")

	read := func() map[string]string {
		out := map[string]string{}
		for _, li := range dom.QueryAll("li") {
			k, _ := li.Attr("data-key")
			v, _ := li.Attr("data-instance")
			out[k] = v
		}
		return out
	}
	before := read()
	if len(before) != 3 {
		t.Fatalf("hydrated rows got %d, want 3", len(before))
	}
	baseMounts := mounts

	list.Append(bugfixHydrationItem{4, "d"})
	dom.Flush()
	after := read()
	if len(after) != 4 {
		t.Fatalf("rows after append got %d, want 4", len(after))
	}
	for _, k := range []string{"1", "2", "3"} {
		if after[k] != before[k] {
			t.Errorf("row %s instance got %q, want %q (node replaced)", k, after[k], before[k])
		}
	}
	if unmounts != 0 {
		t.Errorf("unmounts after append got %d, want 0", unmounts)
	}
	if mounts != baseMounts+1 {
		t.Errorf("mounts after append got %d, want %d", mounts, baseMounts+1)
	}
	dom.Env().AssertNoLeaks()
}

func TestBugfixMountForDuplicateAndCollidingKeysDisposeOwners(t *testing.T) {
	type spec struct{ key, label string }
	tests := []struct {
		name    string
		initial []spec
		next    []spec
	}{
		{name: "duplicate keys deduplicated", initial: []spec{{"dup", "1"}, {"dup", "2"}}, next: []spec{{"dup", "only"}}},
		{name: "duplicate keys removed", initial: []spec{{"dup", "1"}, {"dup", "2"}}, next: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sig := rx.NewEqual(tc.initial, func(a, b []spec) bool { return false })
			var rendered, disposed int
			n := &view.ForNode{Rows: func(tok view.TrackToken) []view.ForRow {
				tr, _ := tok.(*rx.Track)
				cur := sig.Get(tr)
				out := make([]view.ForRow, len(cur))
				for i, r := range cur {
					lbl := r.label
					out[i] = view.ForRow{Key: r.key, Render: func(ctx context.Context) h.Node {
						rendered++
						if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
							o.OnCleanup(func() { disposed++ })
						}
						return h.Li(h.T(lbl))
					}}
				}
				return out
			}}
			dom := testkit.Mount(t, func(context.Context) h.Node { return h.Ul(n) })
			if rendered != len(tc.initial) {
				t.Fatalf("initial rendered got %d, want %d", rendered, len(tc.initial))
			}
			sig.Set(tc.next)
			dom.Flush()
			wantLive := len(tc.next)
			if got := rendered - disposed; got != wantLive {
				t.Errorf("live row owners got %d, want %d (rendered=%d disposed=%d)", got, wantLive, rendered, disposed)
			}
			dom.Env().AssertNoLeaks()
		})
	}
}

func TestBugfixParseHTMLFragmentNonASCIIRawText(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		tag  string
		want string
	}{
		{name: "dotted capital I before close", raw: "<script>\u0130\u0130</script><p>x</p>", tag: "script", want: "\u0130\u0130"},
		{name: "invalid utf8 before close", raw: "<style>\x82\xff</style><p>x</p>", tag: "style", want: "\x82\xff"},
		{name: "title mixed case close", raw: "<title>\u0130</TITLE><p>x</p>", tag: "title", want: "\u0130"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.Div(h.TestID("d")) })
			a := app.New(mux, app.WithBuildHash("bugfix-parse"))
			dom, _ := testkit.RoundTripHydrateMismatch(t, a, "/", func(string) string {
				return `<div id="app" data-fw-root="app">` + tc.raw + `</div>`
			})
			if len(dom.QueryAll("p")) == 0 {
				t.Errorf("paragraph after raw-text element missing")
			}
			if els := dom.QueryAll(tc.tag); len(els) == 0 {
				t.Errorf("<%s> missing", tc.tag)
			} else if got := els[0].Text(); got != tc.want {
				t.Errorf("<%s> text got %q, want %q", tc.tag, got, tc.want)
			}
		})
	}
}

// TestBugfixForKeepsRowForChangedItem pins the real client's rule: a row whose
// key is unchanged is reused without re-rendering, so a reactive read follows
// the item signal while a static Peek in the row body keeps its first value.
func TestBugfixForKeepsRowForChangedItem(t *testing.T) {
	tests := []struct {
		name     string
		hydrate  bool
		wantBind string
	}{
		{name: "mounted", wantBind: "new"},
		{name: "hydrated", hydrate: true, wantBind: "new"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			list := rx.NewKeyedList([]bugfixHydrationItem{{1, "old"}},
				func(i bugfixHydrationItem) int { return i.ID })
			render := func(context.Context) h.Node {
				return h.Ul(h.For(list, func(_ context.Context, item rx.Read[bugfixHydrationItem], _ rx.Read[int]) h.Node {
					return h.Li(
						h.Span(h.TestID("static"), h.T(item.Peek().Label)),
						h.Span(h.TestID("bound"), h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label })),
					)
				}))
			}
			var dom *testkit.TestDOM
			if tc.hydrate {
				mux := router.New()
				mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node { return render(ctx) })
				dom = testkit.RoundTripHydrate(t, app.New(mux, app.WithBuildHash("bugfix-for-changed")), "/")
			} else {
				dom = testkit.Mount(t, render)
			}
			list.SetAll([]bugfixHydrationItem{{1, "new"}})
			dom.Flush()
			if got := dom.ByTestID("static").Text(); got != "old" {
				t.Errorf("static row text got %q, want %q (row must not re-render)", got, "old")
			}
			if got := dom.ByTestID("bound").Text(); got != tc.wantBind {
				t.Errorf("bound row text got %q, want %q", got, tc.wantBind)
			}
		})
	}
}
