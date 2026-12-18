package ui

import (
	"context"
	"runtime"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/bench/e2e/shared"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	baseReset = css.BoxSizing("border-box")
	cardStyle = css.Style(
		css.Padding(css.Px(16)),
		css.DisplayBlock(),
	)
)

// NewApp constructs the full-stack E2E GoWebFrameWerks application shared
// between the native SSR server and the js/wasm client.
func NewApp(opts ...app.Option) *app.App {
	bundle := shared.NewI18nBundle()

	mux := router.New()
	mux.Layout(func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Main(
			cardStyle,
			h.Attr("data-e2e-shell", "1"),
			h.Nav(
				h.A(h.Href("/"), h.T("Home")),
				h.T(" | "),
				h.A(h.Href("/stream"), h.T("Stream")),
				h.T(" | "),
				h.A(h.Href("/parallel"), h.T("Parallel")),
				h.T(" | "),
				h.A(h.Href("/stress"), h.T("Stress")),
				h.T(" | "),
				h.A(h.Href("/coi"), h.T("COI")),
			),
			outlet,
		)
	}, func(r *router.Mux) {
		r.HandleIndex(router.Loaded(loadHomePayload, func(ctx context.Context, rc *router.Context, bootPayload rx.Read[string]) h.Node {
			return homePage(i18n.WithBundle(ctx, bundle), rc, bootPayload)
		}))
		r.Handle("/stream", streamPage)
		r.Handle("/parallel", parallelPage)
		r.Handle("/stress", stressPage)
		r.Handle("/coi", coiPage)
	})

	baseOpts := []app.Option{
		app.WithBuildHash("e2e-v1"),
		app.WithRPC(shared.RPC),
		app.WithGlobalCSS(css.Reset(baseReset)),
		app.WithDocument(app.DefaultDocument),
		app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "ar"},
			Bundle:        bundle,
		}),
	}
	baseOpts = append(baseOpts, opts...)
	return app.New(mux, baseOpts...)
}

func loadHomePayload(_ context.Context, _ *router.Context) (string, error) {
	return shared.XSSPayload, nil
}

func homePage(ctx context.Context, _ *router.Context, bootPayload rx.Read[string]) h.Node {
	count := rx.New(0)
	inputSig := rx.New("initial")

	return h.Section(
		head.Title("GoWebFrameWerks E2E Home"),
		h.ID("home-page"),
		h.H1(h.ID("home-title"), h.T("E2E Integration Suite")),
		h.Div(
			h.ID("counter-section"),
			h.Span(h.ID("count-val"), h.BindText(func(t *rx.Track) string {
				return strconv.Itoa(count.Get(t))
			})),
			h.Button(
				h.ID("inc-btn"),
				h.Type("button"),
				h.T("Increment"),
				h.Click(func() {
					count.Set(count.Peek() + 1)
				}),
			),
		),
		h.Div(
			h.ID("input-section"),
			h.Input(
				h.ID("dirty-input"),
				h.Type("text"),
				h.Attr("aria-label", "Dirty input"),
				h.Attr("value", "initial"),
				h.BindValue(inputSig),
				h.OnInput(func(ev h.Event) {
					inputSig.Set(ev.Value())
				}),
			),
			h.Span(h.ID("input-mirror"), h.BindText(inputSig.Get)),
		),
		h.Div(
			h.ID("security-section"),
			h.A(h.ID("xss-link"), h.Href("javascript:alert(1)"), h.T("Blocked JS Link")),
			h.Span(h.ID("boot-xss-echo"), h.BindText(func(t *rx.Track) string {
				return bootPayload.Get(t)
			})),
		),
		h.Div(
			h.ID("i18n-box"),
			h.BindAttr("dir", i18n.BindDir(ctx)),
			h.H2(h.ID("i18n-greeting"), h.BindText(i18n.BindT(ctx, "greeting", i18n.Str("name", "World")))),
			h.Button(
				h.ID("lang-btn"),
				h.Type("button"),
				h.BindText(i18n.BindT(ctx, "switch_lang")),
				h.Click(func() {
					if i18n.Locale(ctx).Peek() == "en" {
						i18n.SetLocale(ctx, "ar")
					} else {
						i18n.SetLocale(ctx, "en")
					}
				}),
			),
		),
	)
}

func streamPage(ctx context.Context, _ *router.Context) h.Node {
	res := rx.NewResource(ctx, func(ctx context.Context) (string, error) {
		select {
		case <-time.After(150 * time.Millisecond):
			return "Streamed Async Payload", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})

	return h.Section(
		head.Title("GoWebFrameWerks E2E Stream"),
		h.ID("stream-page"),
		h.Suspense(
			h.Div(h.ID("stream-fallback"), h.T("Loading stream...")),
			func(ctx context.Context) h.Node {
				return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Div(h.ID("stream-resolved"), h.BindText(v.Get))
				})
			},
		),
	)
}

func parallelPage(ctx context.Context, _ *router.Context) h.Node {
	status := rx.New("idle")
	result := rx.New("")

	return h.Section(
		head.Title("GoWebFrameWerks E2E Parallel"),
		h.ID("parallel-page"),
		h.Button(
			h.ID("run-worker-btn"),
			h.Type("button"),
			h.T("Run Worker Task"),
			h.Click(func() {
				status.Set("running")
				app.Go(ctx, func(gctx context.Context) {
					payload := make(parallel.Bytes, 4096)
					for i := range payload {
						payload[i] = byte(i * 31)
					}
					res, err := shared.HashBytesTask.Run(gctx, payload)
					if err != nil {
						status.Set("error")
						result.Set(err.Error())
						return
					}
					status.Set("done")
					result.Set(res)
				})
			}),
		),
		h.Span(h.ID("worker-status"), h.BindText(status.Get)),
		h.Span(h.ID("worker-result"), h.BindText(result.Get)),
	)
}

func stressPage(ctx context.Context, _ *router.Context) h.Node {
	show := rx.New(false)
	cycles := rx.New(0)
	mounts := rx.New(0)
	cleanups := rx.New(0)
	status := rx.New("idle")
	mountCount := 0
	cleanupCount := 0

	return h.Section(
		head.Title("GoWebFrameWerks E2E Stress"),
		h.ID("stress-page"),
		h.Button(
			h.ID("run-stress-btn"),
			h.Type("button"),
			h.T("Run 1000x Mount/Unmount"),
			h.Click(func() {
				status.Set("running")
				// Run outside OnClick's implicit rx.Batch so every true->false cycle
				// performs a real DOM mount, OnMount callback, owner disposal, and unmount.
				app.Go(ctx, func(context.Context) {
					for i := 0; i < 1000; i++ {
						show.Set(true)
						show.Set(false)
					}
					runtime.GC()
					time.Sleep(30 * time.Millisecond)
					runtime.GC()
					mounts.Set(mountCount)
					cleanups.Set(cleanupCount)
					cycles.Set(1000)
					status.Set("done")
				})
			}),
		),
		h.Span(h.ID("stress-status"), h.BindText(status.Get)),
		h.Span(h.ID("stress-cycles"), h.BindText(func(t *rx.Track) string {
			return strconv.Itoa(cycles.Get(t))
		})),
		h.Span(h.ID("stress-mounts"), h.BindText(func(t *rx.Track) string {
			return strconv.Itoa(mounts.Get(t))
		})),
		h.Span(h.ID("stress-cleanups"), h.BindText(func(t *rx.Track) string {
			return strconv.Itoa(cleanups.Get(t))
		})),
		h.If(show.Get, func(ifCtx context.Context) h.Node {
			rx.OnCleanup(ifCtx, func() {
				cleanupCount++
			})
			return h.Div(
				h.ID("stress-subtree"),
				h.OnMount(func(_ context.Context, _ *h.ElRef) {
					mountCount++
				}),
				h.Button(h.Type("button"), h.T("Child"), h.Click(func() {})),
			)
		}),
	)
}

func coiPage(ctx context.Context, _ *router.Context) h.Node {
	status := rx.New("untested")

	return h.Section(
		head.Title("GoWebFrameWerks E2E COI"),
		h.ID("coi-page"),
		h.Button(
			h.ID("test-sab-btn"),
			h.Type("button"),
			h.T("Test SharedRing"),
			h.Click(func() {
				ring, err := parallel.NewSharedRing(256)
				if err != nil {
					status.Set("err:" + err.Error())
					return
				}
				n, werr := ring.Write([]byte("coi-ok"))
				if werr != nil || n != 6 {
					status.Set("write-err")
					return
				}
				buf := make([]byte, 6)
				rn, rerr := ring.Read(buf)
				if rerr != nil || rn != 6 {
					status.Set("read-err")
					return
				}
				status.Set("sab:" + string(buf))
			}),
		),
		h.Span(h.ID("coi-status"), h.BindText(status.Get)),
	)
}
