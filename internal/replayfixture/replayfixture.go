// Package replayfixture holds the counter app the replay tests replay. It lives
// under internal so the generated testkit runner of fw_replay_run can import it.
package replayfixture

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Counter returns a counter whose button adds one per click.
func Counter() *app.App {
	return counterApp(1, "replayfixture-good")
}

// BrokenCounter returns the same page with a deliberately broken click handler
// that adds two, so a replay recorded against Counter diverges on the first click.
func BrokenCounter() *app.App {
	return counterApp(2, "replayfixture-broken")
}

func counterApp(step int, build string) *app.App {
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		count := rx.New(0)
		return h.Div(
			h.H1(h.T("Counter")),
			h.P(h.TestID("count"), h.TextInt(count.Get)),
			h.Button(h.TestID("inc"), h.T("Increment"), h.Click(func() {
				count.Update(func(v int) int { return v + step })
			})),
		)
	})
	return app.New(mux, app.WithBuildHash(build+"-"+strconv.Itoa(step)))
}
