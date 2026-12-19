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

func TestAutoHandoffHydrationBoundaries(t *testing.T) {
	t.Parallel()

	type boundaryCase struct {
		name              string
		build             func(skippedSig *rx.Signal[string], liveSig *rx.Signal[string], skippedClicks *int, liveClicks *int, skippedMounts *int, renderCalls *int) h.Node
		skippedBtnTestID  string
		skippedTextTestID string
		wantSkippedClick  int
		wantSkippedText   string
		wantSkippedMount  int
		wantRenderCalls   int
	}

	cases := []boundaryCase{
		{
			name: "static_skips_events_bindings_and_hooks",
			build: func(skippedSig, liveSig *rx.Signal[string], skippedClicks, liveClicks, skippedMounts, _ *int) h.Node {
				return h.Main(
					h.Static(
						h.Div(
							h.Span(h.TestID("skipped-text"), h.BindText(skippedSig.Get)),
							h.Button(
								h.TestID("skipped-btn"),
								h.Click(func() { *skippedClicks++ }),
								h.OnMount(func(context.Context, *h.ElRef) { *skippedMounts++ }),
								h.T("Static"),
							),
						),
					),
					h.Div(
						h.Span(h.TestID("live-text"), h.BindText(liveSig.Get)),
						h.Button(h.TestID("live-btn"), h.Click(func() { *liveClicks++ }), h.T("Live")),
					),
				)
			},
			skippedBtnTestID:  "skipped-btn",
			skippedTextTestID: "skipped-text",
			wantSkippedClick:  0,
			wantSkippedText:   "ssr-initial",
			wantSkippedMount:  0,
		},
		{
			name: "render_mode_static_server_skips_body_and_keeps_siblings_aligned",
			build: func(skippedSig, liveSig *rx.Signal[string], skippedClicks, liveClicks, skippedMounts, renderCalls *int) h.Node {
				return h.Main(
					app.Render(app.ModeStaticServer, "hero", func(_ context.Context) h.Node {
						*renderCalls++
						return h.Div(
							h.Span(h.TestID("skipped-text"), h.BindText(skippedSig.Get)),
							h.Button(
								h.TestID("skipped-btn"),
								h.Click(func() { *skippedClicks++ }),
								h.OnMount(func(context.Context, *h.ElRef) { *skippedMounts++ }),
								h.T("StaticMode"),
							),
						)
					}),
					h.Div(
						h.Span(h.TestID("live-text"), h.BindText(liveSig.Get)),
						h.Button(h.TestID("live-btn"), h.Click(func() { *liveClicks++ }), h.T("Live")),
					),
				)
			},
			skippedBtnTestID:  "skipped-btn",
			skippedTextTestID: "skipped-text",
			wantSkippedClick:  0,
			wantSkippedText:   "ssr-initial",
			wantSkippedMount:  0,
			wantRenderCalls:   1, // SSR only, never re-invoked during client hydration.
		},
		{
			name: "island_skips_subtree_and_keeps_siblings_aligned",
			build: func(skippedSig, liveSig *rx.Signal[string], skippedClicks, liveClicks, skippedMounts, _ *int) h.Node {
				return h.Main(
					app.Island("counter", app.IslandLoad, "start=0",
						h.Div(
							h.Span(h.TestID("skipped-text"), h.BindText(skippedSig.Get)),
							h.Button(
								h.TestID("skipped-btn"),
								h.Click(func() { *skippedClicks++ }),
								h.OnMount(func(context.Context, *h.ElRef) { *skippedMounts++ }),
								h.T("IslandBtn"),
							),
						),
					),
					h.Div(
						h.Span(h.TestID("live-text"), h.BindText(liveSig.Get)),
						h.Button(h.TestID("live-btn"), h.Click(func() { *liveClicks++ }), h.T("Live")),
					),
				)
			},
			skippedBtnTestID:  "skipped-btn",
			skippedTextTestID: "skipped-text",
			wantSkippedClick:  0,
			wantSkippedText:   "ssr-initial",
			wantSkippedMount:  0,
		},
		{
			name: "nested_static_inside_island",
			build: func(skippedSig, liveSig *rx.Signal[string], skippedClicks, liveClicks, skippedMounts, _ *int) h.Node {
				return h.Main(
					app.Island("card", app.IslandVisible, "id=1",
						h.Div(
							h.Static(
								h.Div(
									h.Span(h.TestID("skipped-text"), h.BindText(skippedSig.Get)),
									h.Button(
										h.TestID("skipped-btn"),
										h.Click(func() { *skippedClicks++ }),
										h.OnMount(func(context.Context, *h.ElRef) { *skippedMounts++ }),
										h.T("StaticInIsland"),
									),
								),
							),
							h.Button(h.TestID("island-extra-btn"), h.Click(func() { *skippedClicks++ }), h.T("IslandExtra")),
						),
					),
					h.Div(
						h.Span(h.TestID("live-text"), h.BindText(liveSig.Get)),
						h.Button(h.TestID("live-btn"), h.Click(func() { *liveClicks++ }), h.T("Live")),
					),
				)
			},
			skippedBtnTestID:  "skipped-btn",
			skippedTextTestID: "skipped-text",
			wantSkippedClick:  0,
			wantSkippedText:   "ssr-initial",
			wantSkippedMount:  0,
		},
		{
			name: "nested_island_inside_static",
			build: func(skippedSig, liveSig *rx.Signal[string], skippedClicks, liveClicks, skippedMounts, _ *int) h.Node {
				return h.Main(
					h.Static(
						h.Section(
							h.P(h.T("Static container")),
							app.Island("widget", app.IslandInteraction, "mode=fast",
								h.Div(
									h.Span(h.TestID("skipped-text"), h.BindText(skippedSig.Get)),
									h.Button(
										h.TestID("skipped-btn"),
										h.Click(func() { *skippedClicks++ }),
										h.OnMount(func(context.Context, *h.ElRef) { *skippedMounts++ }),
										h.T("IslandInStatic"),
									),
								),
							),
						),
					),
					h.Div(
						h.Span(h.TestID("live-text"), h.BindText(liveSig.Get)),
						h.Button(h.TestID("live-btn"), h.Click(func() { *liveClicks++ }), h.T("Live")),
					),
				)
			},
			skippedBtnTestID:  "skipped-btn",
			skippedTextTestID: "skipped-text",
			wantSkippedClick:  0,
			wantSkippedText:   "ssr-initial",
			wantSkippedMount:  0,
		},
		{
			name: "island_as_sole_child_of_wrapper_before_live_sibling",
			build: func(skippedSig, liveSig *rx.Signal[string], skippedClicks, liveClicks, skippedMounts, _ *int) h.Node {
				return h.Main(
					h.Section(
						app.Island("wrapped", app.IslandIdle, "",
							h.Div(
								h.Span(h.TestID("skipped-text"), h.BindText(skippedSig.Get)),
								h.Button(
									h.TestID("skipped-btn"),
									h.Click(func() { *skippedClicks++ }),
									h.OnMount(func(context.Context, *h.ElRef) { *skippedMounts++ }),
									h.T("WrappedIsland"),
								),
							),
						),
					),
					h.Div(
						h.Span(h.TestID("live-text"), h.BindText(liveSig.Get)),
						h.Button(h.TestID("live-btn"), h.Click(func() { *liveClicks++ }), h.T("Live")),
					),
				)
			},
			skippedBtnTestID:  "skipped-btn",
			skippedTextTestID: "skipped-text",
			wantSkippedClick:  0,
			wantSkippedText:   "ssr-initial",
			wantSkippedMount:  0,
		},
		{
			name: "render_mode_auto_hydrates_normally",
			build: func(skippedSig, liveSig *rx.Signal[string], skippedClicks, liveClicks, skippedMounts, renderCalls *int) h.Node {
				return h.Main(
					app.Render(app.ModeAuto, "auto-counter", func(_ context.Context) h.Node {
						*renderCalls++
						return h.Div(
							h.Span(h.TestID("skipped-text"), h.BindText(skippedSig.Get)),
							h.Button(
								h.TestID("skipped-btn"),
								h.Click(func() { *skippedClicks++ }),
								h.OnMount(func(context.Context, *h.ElRef) { *skippedMounts++ }),
								h.T("AutoBtn"),
							),
						)
					}),
					h.Div(
						h.Span(h.TestID("live-text"), h.BindText(liveSig.Get)),
						h.Button(h.TestID("live-btn"), h.Click(func() { *liveClicks++ }), h.T("Live")),
					),
				)
			},
			skippedBtnTestID:  "skipped-btn",
			skippedTextTestID: "skipped-text",
			wantSkippedClick:  1,
			wantSkippedText:   "updated",
			wantSkippedMount:  1,
			wantRenderCalls:   2, // Once during SSR, once during client hydration.
		},
		{
			name: "non_boundary_attrs_hydrate_normally",
			build: func(skippedSig, liveSig *rx.Signal[string], skippedClicks, liveClicks, skippedMounts, _ *int) h.Node {
				return h.Main(
					h.Div(
						h.Attr("data-fw-static", "0"),
						h.Attr("data-fw-island", ""),
						h.Span(h.TestID("skipped-text"), h.BindText(skippedSig.Get)),
						h.Button(
							h.TestID("skipped-btn"),
							h.Click(func() { *skippedClicks++ }),
							h.OnMount(func(context.Context, *h.ElRef) { *skippedMounts++ }),
							h.T("NonBoundary"),
						),
					),
					h.Div(
						h.Span(h.TestID("live-text"), h.BindText(liveSig.Get)),
						h.Button(h.TestID("live-btn"), h.Click(func() { *liveClicks++ }), h.T("Live")),
					),
				)
			},
			skippedBtnTestID:  "skipped-btn",
			skippedTextTestID: "skipped-text",
			wantSkippedClick:  1,
			wantSkippedText:   "updated",
			wantSkippedMount:  1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			skippedSig := rx.New("ssr-initial")
			liveSig := rx.New("live-initial")
			var skippedClicks, liveClicks, skippedMounts, renderCalls int

			mux := router.New()
			mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
				return tc.build(skippedSig, liveSig, &skippedClicks, &liveClicks, &skippedMounts, &renderCalls)
			})
			a := app.New(mux)

			env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/"))
			dom := env.HydrateSSR("/")

			if skippedMounts != tc.wantSkippedMount {
				t.Errorf("skippedMounts = %d, want %d", skippedMounts, tc.wantSkippedMount)
			}
			if tc.wantRenderCalls > 0 && renderCalls != tc.wantRenderCalls {
				t.Errorf("renderCalls = %d, want %d", renderCalls, tc.wantRenderCalls)
			}

			// Mutate both signals after hydration and flush.
			skippedSig.Set("updated")
			liveSig.Set("live-updated")
			env.Flush()

			if got := dom.ByTestID(tc.skippedTextTestID).Text(); got != tc.wantSkippedText {
				t.Errorf("skipped text = %q, want %q", got, tc.wantSkippedText)
			}
			if got := dom.ByTestID("live-text").Text(); got != "live-updated" {
				t.Errorf("live text = %q, want %q", got, "live-updated")
			}

			// Click both skipped/boundary button and live sibling button.
			dom.ByTestID(tc.skippedBtnTestID).Click()
			dom.ByTestID("live-btn").Click()

			if skippedClicks != tc.wantSkippedClick {
				t.Errorf("skippedClicks = %d, want %d", skippedClicks, tc.wantSkippedClick)
			}
			if liveClicks != 1 {
				t.Errorf("liveClicks = %d, want 1", liveClicks)
			}
		})
	}
}
