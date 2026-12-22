//go:build !js || !wasm

package router

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestArrival(t *testing.T) {
	var built []string // name and Arrival of each page as it was built
	page := func(name string) PageFunc {
		return func(_ context.Context, rc *Context) h.Node {
			built = append(built, name+" "+rc.Arrival().String())
			return h.T(name)
		}
	}
	var guarded Arrival
	mux := New()
	mux.Handle("/", page("home"))
	mux.Handle("/a", page("a"))
	mux.Handle("/kept", page("kept"), KeepAlive())
	mux.Handle("/old", page("old"), WithGuard(func(_ context.Context, rc *Context) GuardResult {
		guarded = rc.Arrival()
		return SafeLocalRedirect("/a", "/", 302)
	}))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	rc := mux.Bind(ctx, "/", nil)
	res, err := mux.Resolve(WithContext(ctx, rc), "/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Render(ctx); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		name string
		do   func()
		want Arrival
	}{
		{"first load", func() {}, ArrivedFirst},
		{"navigate", func() { rc.Navigate("/a") }, ArrivedByLink},
		{"back", rc.Back, ArrivedByHistory},
		{"query only keeps it", func() { rc.Navigate("/?q=1") }, ArrivedByHistory},
		{"replace", func() { rc.Navigate("/kept", WithReplace()) }, ArrivedByLink},
		{"navigate on", func() { rc.Navigate("/a") }, ArrivedByLink},
		{"back to a kept page", rc.Back, ArrivedByHistory},
		{"forward", rc.Forward, ArrivedByHistory},
		{"link to a kept page", func() { rc.Navigate("/kept") }, ArrivedByLink},
		{"redirect", func() { rc.Navigate("/old") }, ArrivedByLink},
	}
	for _, s := range steps {
		s.do()
		if got := rc.Arrival(); got != s.want {
			t.Errorf("%s: Arrival = %v, want %v (at %s)", s.name, got, s.want, rc.Path(rx.Untracked()))
		}
	}
	if guarded != ArrivedByLink {
		t.Errorf("guard saw %v, want link", guarded)
	}
	if want := []string{"home first", "a link", "home history", "kept link", "a link", "a history", "a link"}; !slices.Equal(built, want) {
		t.Errorf("pages were built as %q, want %q", built, want)
	}
	if got := (*Context)(nil).Arrival(); got != ArrivedFirst {
		t.Errorf("nil Context: %v", got)
	}
	if got := ArrivedByReload.String(); got != "reload" {
		t.Errorf("ArrivedByReload = %q", got)
	}
}
