//go:build !js || !wasm

package testkit_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// logTB records the log lines of a test.
type logTB struct {
	testing.TB
	lines []string
}

func (l *logTB) Logf(format string, args ...any) {
	l.lines = append(l.lines, strings.TrimSpace(format))
	for _, a := range args {
		if s, ok := a.(string); ok {
			l.lines = append(l.lines, s)
		}
	}
}

// Issue #241: a shortcut and a document listener in a fragment work, mounted and
// hydrated, and end with the fragment's owner.
func TestIssue241ListenersInFragment(t *testing.T) {
	for _, hydrate := range []bool{false, true} {
		name := "mount"
		if hydrate {
			name = "hydration"
		}
		t.Run(name, func(t *testing.T) {
			saves, clicks := 0, 0
			show := rx.New(true)
			page := func(context.Context) h.Node {
				return h.Div(h.If(show.Get, func(context.Context) h.Node {
					return h.Fragment(
						h.Shortcut("Ctrl+S", func(h.Event) { saves++ }),
						h.Group(h.OnDocument("click", func(h.Event) { clicks++ })),
						h.P(h.T("text")),
					)
				}))
			}
			var dom *testkit.TestDOM
			if hydrate {
				mux := router.New()
				mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node { return page(ctx) })
				dom = testkit.RoundTripHydrate(t, app.New(mux, app.WithBuildHash("issue241")), "/")
			} else {
				dom = testkit.Mount(t, page)
			}
			press := func() {
				dom.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
				dom.DispatchDocumentEvent("click", view.EventData{})
			}
			press()
			if saves != 1 || clicks != 1 {
				t.Fatalf("got %d saves and %d clicks, want 1 and 1", saves, clicks)
			}
			show.Set(false)
			dom.Flush()
			press()
			if saves != 1 || clicks != 1 {
				t.Fatalf("after the fragment went got %d saves and %d clicks, want 1 and 1", saves, clicks)
			}
		})
	}
}

// Issue #241: an item that needs an element says so instead of vanishing.
func TestIssue241FragmentNamesItemsWithoutEffect(t *testing.T) {
	tb := &logTB{TB: t}
	testkit.Mount(tb, func(context.Context) h.Node {
		return h.Div(h.Fragment(h.Attr("title", "tip"), h.OnClick(func(h.Event) {}), h.OnMount(func(context.Context, *h.ElRef) {}), h.P(h.T("text"))))
	})
	log := strings.Join(tb.lines, "\n")
	for _, want := range []string{"the attribute title", "a listener for click", "an OnMount hook"} {
		if !strings.Contains(log, want) {
			t.Errorf("log does not name %q, got:\n%s", want, log)
		}
	}
}
