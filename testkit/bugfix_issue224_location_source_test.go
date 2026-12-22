//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestBugfixIssue224LocationResourceSource covers a resource whose source reads
// rc.Location(t) in the page function. A navigation on the same route must load
// again, and each location must be loaded once.
func TestBugfixIssue224LocationResourceSource(t *testing.T) {
	loads := make(chan string, 16)
	shown := make(chan string, 16)
	hydrated := make(chan struct{})
	var sources []string
	mux := router.New()
	mux.Handle("/{$}", func(ctx context.Context, rc *router.Context) h.Node {
		data := rx.NewResourceSource(ctx,
			func(t *rx.Track) string {
				q := rc.Location(t).RawQuery
				sources = append(sources, q)
				return q
			},
			func(ctx context.Context, q string) (string, error) {
				select { // Data that came earlier would be a hydration mismatch.
				case <-hydrated:
				case <-ctx.Done():
					return "", ctx.Err()
				}
				loads <- q
				return "data for " + q, nil
			})
		rx.WatchSync(ctx, func(t *rx.Track) {
			if v, ok := data.Data(t); ok {
				shown <- v
			}
		})
		return h.Main(
			h.P(h.TestID("data"), h.Text(func(t *rx.Track) string { return data.Get(t) })),
			h.Button(h.T("next"), h.Click(func() { rc.Navigate("?month=2026-11") })),
		)
	})
	env := testkit.New(t, testkit.WithApp(app.New(mux)))
	dom := env.HydrateSSR("/?month=2026-10")
	close(hydrated)
	const oct, nov = "month=2026-10", "month=2026-11"
	if got := <-shown; got != "data for "+oct {
		t.Fatalf("first data: got %q, want the data of %s", got, oct)
	}
	sources = nil

	dom.ByRole("button", "next").Click()
	if len(sources) != 1 || sources[0] != nov {
		t.Fatalf("source runs after the navigation: got %q, want [%q]", sources, nov)
	}
	// The server render loads the first address too, so skip what is left of it.
	for got := range loads {
		if got == nov {
			break
		}
	}
	for got := range shown {
		if got == "data for "+nov {
			break
		}
	}
	env.Flush()
	if got := dom.ByTestID("data").Text(); got != "data for "+nov {
		t.Fatalf("text: got %q, want the data of %s", got, nov)
	}
}
