//go:build js && wasm

package app

import (
	"context"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue224LocationResourceSource mounts an app whose page loads data
// from rc.Location(t). It navigates on the first page, then to another route and
// again on that route. Each address must be loaded once, in order.
func TestBugfixIssue224LocationResourceSource(t *testing.T) {
	env := installFakeBrowserDOM(t)
	env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app"))

	loc := js.Global().Get("window").Get("location")
	loc.Set("pathname", "/one")
	loc.Set("search", "?m=1")

	loads := make(chan string, 16)
	page := func(ctx context.Context, rc *router.Context) h.Node {
		data := rx.NewResourceSource(ctx,
			func(t *rx.Track) string {
				l := rc.Location(t)
				return l.Path + "?" + l.RawQuery
			},
			func(_ context.Context, addr string) (string, error) {
				loads <- addr
				return addr, nil
			})
		return h.P(h.Text(data.Get))
	}
	mux := router.New()
	mux.Handle("/one", page)
	mux.Handle("/two", page)

	mounted := make(chan *router.Context, 1)
	a := New(mux, WithOnMount(func(ctx context.Context) { mounted <- router.From(ctx) }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.MountContext(ctx, "#app") }()

	deadline := time.After(30 * time.Second)
	var rc *router.Context
	select {
	case rc = <-mounted:
	case <-deadline:
		t.Fatal("app did not mount")
	}
	if got := <-loads; got != "/one?m=1" {
		t.Fatalf("first load: got %q, want /one?m=1", got)
	}
	for _, addr := range []string{"/one?m=2", "/two?m=3", "/two?m=4", "/one?m=5", "/one?m=6"} {
		rc.Navigate(addr)
		select {
		case got := <-loads:
			if got != addr {
				t.Fatalf("load after Navigate(%q): got %q", addr, got)
			}
		case <-deadline:
			t.Fatalf("Navigate(%q) loaded nothing", addr)
		}
	}
	if n := len(loads); n != 0 {
		t.Fatalf("extra loads: got %d, want 0", n)
	}
}
