//go:build !js || !wasm

package router_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// httpStatusError carries a custom HTTP status code recognized by router.Deny
// and app SSR/stream error mapping.
type httpStatusError struct {
	status int
	msg    string
}

func (e httpStatusError) Error() string   { return e.msg }
func (e httpStatusError) HTTPStatus() int { return e.status }

// itemRoute is a strongly typed route used across SSR, hydration, and client navigation tests.
type itemParams struct {
	ID int
}

var itemTypedRoute = router.NewTypedRoute(
	"/items/{id}",
	func(p itemParams) string {
		return "/items/" + strconv.Itoa(p.ID)
	},
	func(p router.Params) (itemParams, error) {
		raw := p.Get("id")
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return itemParams{}, httpStatusError{status: http.StatusBadRequest, msg: "invalid item id: " + raw}
		}
		return itemParams{ID: n}, nil
	},
)

// sectionPostParams exercises multi-parameter typed routes.
type sectionPostParams struct {
	Section string
	Slug    string
}

var sectionPostRoute = router.NewTypedRoute(
	"/docs/{section}/{slug}",
	func(p sectionPostParams) string {
		return "/docs/" + p.Section + "/" + p.Slug
	},
	func(p router.Params) (sectionPostParams, error) {
		sec := p.Get("section")
		slug := p.Get("slug")
		if sec == "" || slug == "" {
			return sectionPostParams{}, httpStatusError{status: http.StatusBadRequest, msg: "missing section or slug"}
		}
		return sectionPostParams{Section: sec, Slug: slug}, nil
	},
)

type bootJSON struct {
	V      int    `json:"v"`
	Build  string `json:"build"`
	Locale string `json:"locale"`
	Route  struct {
		Pattern string                     `json:"pattern"`
		Path    string                     `json:"path"`
		Status  int                        `json:"status"`
		Params  map[string]string          `json:"params"`
		Loaders map[string]json.RawMessage `json:"loaders"`
	} `json:"route"`
}

func decodeBootJSON(t *testing.T, raw []byte) bootJSON {
	t.Helper()
	var bp bootJSON
	if err := json.Unmarshal(raw, &bp); err != nil {
		t.Fatalf("json.Unmarshal(bootJSON): %v (raw=%q)", err, string(raw))
	}
	return bp
}

func extractBootJSONFromHTML(t *testing.T, htmlStr string) string {
	t.Helper()
	const marker = `id="__fw_boot"`
	idx := strings.Index(htmlStr, marker)
	if idx < 0 {
		t.Fatalf("missing __fw_boot script in HTML: %.240s", htmlStr)
	}
	gt := strings.IndexByte(htmlStr[idx:], '>')
	if gt < 0 {
		t.Fatalf("malformed __fw_boot opening tag")
	}
	start := idx + gt + 1
	end := strings.Index(htmlStr[start:], "</script>")
	if end < 0 {
		t.Fatalf("missing closing </script> for __fw_boot")
	}
	return htmlStr[start : start+end]
}

type httpResult struct {
	status  int
	headers http.Header
	body    string
}

func doHandlerGet(t *testing.T, handler http.Handler, target string) httpResult {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	resp := rec.Result()
	defer resp.Body.Close()
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("io.ReadAll(%q): %v", target, err)
	}
	return httpResult{
		status:  resp.StatusCode,
		headers: resp.Header.Clone(),
		body:    string(bodyBytes),
	}
}

func newShellLayout(tag, testID string) router.LayoutFunc {
	return func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Elem(tag, h.Data("testid", testID), outlet)
	}
}

type fixtureOptions struct {
	allowAdmin   bool
	loaderCalls  *int
	loaderData   string
	loaderErr    error
	keepAliveMax int
}

// buildFixtureApp wires a full multi-feature router + app fixture exercising
// nested layouts, prefix orthogonality, guards (allow/deny/local/external/loop),
// typed params and queries, loaders (ok/error), scoped/global not-found slots,
// layout/route error slots, app shell, keep-alive, and modal routes.
func buildFixtureApp(opts fixtureOptions) *app.App {
	muxOpts := []router.MuxOption{router.WithA11yFocus()}
	if opts.keepAliveMax > 0 {
		muxOpts = append(muxOpts, router.WithKeepAliveCache(
			router.KeepAliveInclude("/cached/*"),
			router.KeepAliveExclude("/cached/excluded"),
			router.KeepAliveMax(opts.keepAliveMax),
		))
	}
	mux := router.New(muxOpts...)

	mux.NotFound(func(_ context.Context, rc *router.Context) h.Node {
		p := "/"
		if rc != nil {
			p = rc.Path(rx.Untracked())
		}
		return h.Main(
			h.Data("testid", "global-404"),
			h.H1(h.T("Global Not Found")),
			h.P(h.T("missing:"+p)),
		)
	})

	mux.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		msg := "unknown"
		if err != nil {
			msg = err.Error()
		}
		return h.Main(
			h.Data("testid", "global-err"),
			h.H1(h.T("Global Error")),
			h.P(h.T(msg)),
		)
	})

	mux.Layout(newShellLayout("div", "outer-layout"), func(outer *router.Mux) {
		outer.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
			return h.Fragment(
				head.Title("Home"),
				h.Main(h.Data("testid", "home-page"), h.H1(h.T("Home Page"))),
			)
		})

		// Nested layout + orthogonal Prefix.
		outer.Prefix("/app", func(pref *router.Mux) {
			pref.LayoutWithError(
				newShellLayout("section", "mid-layout"),
				func(_ context.Context, err error) h.Node {
					msg := "layout-error"
					if err != nil {
						msg = err.Error()
					}
					return h.Div(h.Data("testid", "mid-err"), h.T("caught:"+msg))
				},
				func(mid *router.Mux) {
					mid.Layout(newShellLayout("article", "inner-layout"), func(inner *router.Mux) {
						inner.Handle("/dashboard", func(_ context.Context, _ *router.Context) h.Node {
							return h.Fragment(
								head.Title("Dashboard"),
								h.Main(h.Data("testid", "dashboard-page"), h.H1(h.T("Dashboard"))),
							)
						})
						inner.Handle("/fail-loader", router.Loaded(
							func(_ context.Context, _ *router.Context) (string, error) {
								return "", httpStatusError{status: http.StatusServiceUnavailable, msg: "upstream down"}
							},
							func(_ context.Context, _ *router.Context, _ rx.Read[string]) h.Node {
								return h.Div(h.T("unreachable"))
							},
						))
						inner.Handle("/panic", func(_ context.Context, _ *router.Context) h.Node {
							panic(errors.New("boom-in-render"))
						})
					})

					// Guard inside mid-layout: outer + mid chrome stay, inner route denied.
					mid.Handle("/secret", func(_ context.Context, _ *router.Context) h.Node {
						return h.Div(h.Data("testid", "secret-page"), h.T("Top Secret"))
					}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
						if opts.allowAdmin {
							return router.Allow()
						}
						return router.Deny(httpStatusError{status: http.StatusUnauthorized, msg: "auth required"})
					}))
				},
			)
		})

		// Outer guard slices out denied inner layout so only outer-layout wraps the error.
		outer.Layout(
			newShellLayout("aside", "admin-layout"),
			func(admin *router.Mux) {
				admin.Handle("/admin/panel", func(_ context.Context, _ *router.Context) h.Node {
					return h.Div(h.Data("testid", "admin-panel"), h.T("Admin Panel"))
				})
			},
			router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
				if opts.allowAdmin {
					return router.Allow()
				}
				return router.Deny(nil)
			}),
		)

		// Typed params + query route.
		itemTypedRoute.Handle(outer, func(ctx context.Context, p itemParams) h.Node {
			tab := router.QueryEnum(ctx, "tab", "overview", "overview", "specs", "reviews")(rx.Untracked())
			page := router.QueryInt(ctx, "page", 1)(rx.Untracked())
			return h.Fragment(
				head.Title("Item "+strconv.Itoa(p.ID)),
				h.Main(
					h.Data("testid", "item-page"),
					h.H1(h.T("Item "+strconv.Itoa(p.ID))),
					h.Span(h.Data("testid", "item-tab"), h.T(tab)),
					h.Span(h.Data("testid", "item-page-num"), h.T(strconv.Itoa(page))),
				),
			)
		}, router.WithErrorSlot(func(_ context.Context, err error) h.Node {
			return h.Div(h.Data("testid", "item-err"), h.T("bad-param:"+err.Error()))
		}))

		// Multi-param typed route.
		sectionPostRoute.Handle(outer, func(_ context.Context, p sectionPostParams) h.Node {
			return h.Main(
				h.Data("testid", "doc-page"),
				h.H1(h.T(p.Section+"/"+p.Slug)),
			)
		})

		// Query-typed search route.
		outer.Handle("/search", func(ctx context.Context, _ *router.Context) h.Node {
			page := router.QueryInt(ctx, "page", 1)(rx.Untracked())
			price := router.QueryFloat(ctx, "max", 99.5)(rx.Untracked())
			inStock := router.QueryBool(ctx, "stock", false)(rx.Untracked())
			sort := router.QueryEnum(ctx, "sort", "relevance", "relevance", "price", "newest")(rx.Untracked())
			return h.Main(
				h.Data("testid", "search-page"),
				h.P(h.Data("testid", "search-summary"), h.T(
					"page="+strconv.Itoa(page)+
						" max="+strconv.FormatFloat(price, 'f', 1, 64)+
						" stock="+strconv.FormatBool(inStock)+
						" sort="+sort,
				)),
			)
		})

		// Loaded route backed by SSR boot data.
		outer.Handle("/feed", router.Loaded(
			func(_ context.Context, _ *router.Context) (string, error) {
				if opts.loaderCalls != nil {
					*opts.loaderCalls++
				}
				if opts.loaderErr != nil {
					return "", opts.loaderErr
				}
				if opts.loaderData != "" {
					return opts.loaderData, nil
				}
				return "loaded-feed-payload", nil
			},
			func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
				return h.Main(
					h.Data("testid", "feed-page"),
					h.P(h.Data("testid", "feed-val"), h.Text(data.Get)),
				)
			},
		))

		// Scoped not-found slots (via ErrRouteNotFound and TriggerNotFound).
		outer.Layout(
			newShellLayout("div", "catalog-layout"),
			func(cat *router.Mux) {
				cat.Handle("/catalog/missing-err", router.Loaded(
					func(_ context.Context, _ *router.Context) (string, error) {
						return "", router.ErrRouteNotFound
					},
					func(_ context.Context, _ *router.Context, _ rx.Read[string]) h.Node {
						return h.Div(h.T("never"))
					},
				))
				cat.Handle("/catalog/missing-trigger", func(ctx context.Context, _ *router.Context) h.Node {
					router.TriggerNotFound(ctx)
					return h.Div(h.T("triggered"))
				})
				cat.Handle("/catalog/ok", func(_ context.Context, _ *router.Context) h.Node {
					return h.Main(h.Data("testid", "catalog-ok"), h.T("Catalog OK"))
				})
			},
			router.WithNotFoundSlot(func(_ context.Context) h.Node {
				return h.Div(h.Data("testid", "catalog-404"), h.T("Catalog Missing"))
			}),
			router.WithAppShell(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
				return h.Div(h.Data("testid", "app-shell"), outlet)
			}),
		)

		// Redirects: local chain, external, unsafe external, loop.
		outer.Handle("/old-home", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.T("never"))
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.SafeLocalRedirect("/redirect-step-2", "/", http.StatusFound)
		}))
		outer.Handle("/redirect-step-2", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.T("never"))
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.SafeLocalRedirect("/app/dashboard", "/", http.StatusMovedPermanently)
		}))
		outer.Handle("/open-redirect", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.T("never"))
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.SafeLocalRedirect("//evil.example/phish", "/app/dashboard", http.StatusFound)
		}))
		outer.Handle("/external-go", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.T("never"))
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.ExternalRedirect("https://example.org/docs", http.StatusTemporaryRedirect)
		}))
		outer.Handle("/external-js", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.T("never"))
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.ExternalRedirect("javascript:alert(1)", http.StatusFound)
		}))
		outer.Handle("/loop-a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.T("never"))
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.SafeLocalRedirect("/loop-b", "/", http.StatusFound)
		}))
		outer.Handle("/loop-b", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.T("never"))
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.SafeLocalRedirect("/loop-a", "/", http.StatusFound)
		}))

		// Dynamic control-flow route for SSR/hydration parity (If + For).
		outer.Handle("/board", func(_ context.Context, _ *router.Context) h.Node {
			showBanner := rx.New(true)
			items := rx.NewKeyedList([]string{"alpha", "beta", "gamma"}, func(s string) string { return s })
			return h.Main(
				h.Data("testid", "board-page"),
				h.If(showBanner.Get, func(_ context.Context) h.Node {
					return h.P(h.Data("testid", "board-banner"), h.T("Active"))
				}),
				h.Ul(h.For(items, func(_ context.Context, s rx.Read[string], _ rx.Read[int]) h.Node {
					return h.Li(h.Text(s.Get))
				})),
			)
		})

		// Modal route (direct visit renders full page, in-app from /gallery renders overlay).
		outer.Handle("/gallery", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.Data("testid", "gallery-page"), h.H1(h.T("Gallery")))
		})
		outer.Handle("/photo/{id}", func(_ context.Context, rc *router.Context) h.Node {
			id := ""
			if rc != nil {
				id = rc.PeekPathValue("id")
			}
			return h.Main(
				h.Data("testid", "photo-page"),
				h.H1(h.T("Photo "+id)),
			)
		}, router.AsModalFrom("/gallery"))

		// KeepAlive routes.
		outer.Handle("/cached/one", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.Data("testid", "cached-one"), h.T("Cached One"))
		}, router.KeepAlive())
		outer.Handle("/cached/excluded", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.Data("testid", "cached-excluded"), h.T("Excluded"))
		}, router.KeepAlive())
	})

	return app.New(mux, app.WithBuildHash("test-build-1"))
}

// newTestEnv creates an isolated testkit.Env and registers leak checking cleanup.
func newTestEnv(t *testing.T, opts ...testkit.Option) *testkit.Env {
	t.Helper()
	env := testkit.New(t, opts...)
	t.Cleanup(func() {
		env.AssertNoLeaks()
	})
	return env
}

// bindScope returns a context whose rx.Owner stands in for the mount owner of an
// application: router state bound to it (page owners, the keep-alive cache, modal
// state) lives exactly as long as the scope, as it does under app.Mount. The scope
// is disposed when the test ends, before newTestEnv's leak check, so that check
// stays strict: anything still attached to the Env's root owner after that point
// was created outside the scope and never disposed.
func bindScope(t *testing.T, parent context.Context) context.Context {
	t.Helper()
	ctx, owner := rx.NewRootContext(parent)
	t.Cleanup(owner.Dispose)
	return ctx
}
