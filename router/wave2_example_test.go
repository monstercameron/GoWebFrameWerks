package router_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleFrom() {
	mux := router.New()
	rc := router.NewContext(mux, router.Location{
		Path:    "/docs/intro",
		Pattern: "/docs/{slug}",
		Params:  router.Params{"slug": "intro"},
	})
	ctx := router.WithContext(context.Background(), rc)

	found := router.From(ctx)
	fmt.Println(found != nil, found.Path(rx.Untracked()), found.PeekPathValue("slug"))
	// Output:
	// true /docs/intro intro
}

func ExampleGo() {
	mux := router.New()
	mux.Handle("/home", func(context.Context, *router.Context) h.Node { return h.T("Home") })
	mux.Handle("/about", func(context.Context, *router.Context) h.Node { return h.T("About") })

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	rc := mux.Bind(ctx, "/home", nil)
	rCtx := router.WithContext(ctx, rc)

	router.Go(rCtx, "/about")
	fmt.Println(rc.Path(rx.Untracked()))

	router.Replace(rCtx, "/home")
	fmt.Println(rc.Path(rx.Untracked()))
	// Output:
	// /about
	// /home
}

func ExampleActive() {
	mux := router.New()
	rc := router.NewContext(mux, router.Location{Path: "/docs/api"})
	ctx := router.WithContext(context.Background(), rc)

	exact := router.Active(ctx, "/docs", true)
	prefix := router.Active(ctx, "/docs", false)
	t := rx.Untracked()
	fmt.Println(exact(t), prefix(t))
	// Output:
	// false true
}

func ExampleQueryInt() {
	mux := router.New()
	rc := router.NewContext(mux, router.Location{
		Path:     "/items",
		RawQuery: "page=3&compact=true&sort=asc",
	})
	ctx := router.WithContext(context.Background(), rc)

	t := rx.Untracked()
	fmt.Println(
		router.QueryInt(ctx, "page", 1)(t),
		router.QueryBool(ctx, "compact", false)(t),
		router.QueryEnum(ctx, "sort", "desc", "asc", "desc")(t),
		router.QueryEnum(ctx, "invalid", "desc", "asc", "desc")(t),
	)
	// Output:
	// 3 true asc desc
}

func ExampleNewTypedRoute() {
	type userParams struct{ ID int }

	userRoute := router.NewTypedRoute(
		"/users/{id}",
		func(p userParams) string { return "/users/" + strconv.Itoa(p.ID) },
		func(ps router.Params) (userParams, error) {
			id, err := strconv.Atoi(ps.Get("id"))
			return userParams{ID: id}, err
		},
	)

	mux := router.New()
	userRoute.Handle(mux, func(_ context.Context, p userParams) h.Node {
		return h.T("user:" + strconv.Itoa(p.ID))
	})

	fmt.Println(userRoute.Path(userParams{ID: 42}))
	res, err := mux.Resolve(context.Background(), "/users/42")
	if err != nil {
		panic(err)
	}
	fmt.Println(res.Status, res.Location.Params["id"])
	// Output:
	// /users/42
	// 200 42
}

func ExampleLoaded() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	mux := router.New()
	mux.Handle("/profile/{id}", router.Loaded(
		func(_ context.Context, rc *router.Context) (string, error) {
			return "Ada (#" + rc.PeekPathValue("id") + ")", nil
		},
		func(_ context.Context, _ *router.Context, name rx.Read[string]) h.Node {
			return h.H1(h.Text(name.Get))
		},
	))

	res, err := mux.Resolve(ctx, "/profile/7")
	if err != nil {
		panic(err)
	}
	node, err := res.Render(ctx)
	fmt.Println(res.Status, node != nil, err)
	// Output:
	// 200 true <nil>
}

func ExampleWithGuard() {
	mux := router.New()
	authGuard := func(_ context.Context, rc *router.Context) router.GuardResult {
		if rc.PeekQuery("token") == "" {
			return router.SafeLocalRedirect("/login", "/", 302)
		}
		return router.Allow()
	}

	mux.Handle("/login", func(context.Context, *router.Context) h.Node {
		return h.T("Login")
	})
	mux.Handle("/admin", func(context.Context, *router.Context) h.Node {
		return h.T("Admin")
	}, router.WithGuard(authGuard))

	res1, _ := mux.Resolve(context.Background(), "/admin")
	res2, _ := mux.Resolve(context.Background(), "/admin?token=ok")
	fmt.Println(res1.Status, res1.Redirected, res1.Location.Path)
	fmt.Println(res2.Status, res2.Redirected, res2.Location.Path)
	// Output:
	// 200 true /login
	// 200 false /admin
}

func ExampleDeny() {
	d := router.Deny(errors.New("forbidden"))
	ext := router.ExternalRedirect("https://example.com", 302)
	safe := router.SafeLocalRedirect("//evil.com/phish", "/", 302)

	fmt.Println(d.Err != nil, ext.Status, ext.Target, safe.Target)
	// Output:
	// true 302 https://example.com /
}

func ExampleMux_Prefix() {
	mux := router.New()
	mux.Prefix("/api/v1", func(r *router.Mux) {
		r.Handle("/health", func(context.Context, *router.Context) h.Node {
			return h.T("ok")
		})
	})

	res, err := mux.Resolve(context.Background(), "/api/v1/health")
	if err != nil {
		panic(err)
	}
	fmt.Println(res.Status, res.Location.Pattern)
	// Output:
	// 200 /api/v1/health
}

func ExampleMux_NotFound() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	mux := router.New()
	mux.NotFound(func(context.Context, *router.Context) h.Node {
		return h.H1(h.T("Missing"))
	})

	res, err := mux.Resolve(ctx, "/does-not-exist")
	if err != nil {
		panic(err)
	}
	node, err := res.Render(ctx)
	fmt.Println(res.Status, node != nil, err)
	// Output:
	// 404 true <nil>
}

func ExampleValidateLazyBinaryURL() {
	okURL, err1 := router.ValidateLazyBinaryURL("./scale/scale.wasm")
	_, err2 := router.ValidateLazyBinaryURL("https://evil.example/a.wasm")
	fmt.Println(okURL, err1 == nil, err2 != nil)
	// Output:
	// ./scale/scale.wasm true true
}

func ExampleNewKeepAliveCache() {
	cache := router.NewKeepAliveCache(
		router.KeepAliveMax(3),
		router.KeepAliveInclude("/dashboard", "/settings"),
		router.KeepAliveExclude("/settings/billing"),
	)

	fmt.Println(cache.Max(), cache.Matches("/dashboard"), cache.Matches("/settings/billing"))
	// Output:
	// 3 true false
}

func ExampleReadHandoff() {
	store := router.NewMemoryHandoffStore()
	ctx := router.WithHandoffStore(context.Background(), store)

	_ = router.WriteHandoff(ctx, "fw:handoff:demo", map[string]string{"mode": "preview"})
	first, ok1 := router.ReadHandoff(ctx, "fw:handoff:demo")
	second, ok2 := router.ReadHandoff(ctx, "fw:handoff:demo")
	fmt.Println(ok1, first["mode"], ok2, second["mode"])
	// Output:
	// true preview true preview
}

func ExampleParams() {
	p := router.Params{"id": "99"}
	fmt.Printf("%v %q %v %q\n", p.Has("id"), p.Get("id"), p.Has("missing"), p.Get("missing"))
	// Output:
	// true "99" false ""
}

func ExampleOnBeforeLeave() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	mux := router.New()
	mux.Handle("/edit", func(context.Context, *router.Context) h.Node { return h.T("Edit") })
	mux.Handle("/home", func(context.Context, *router.Context) h.Node { return h.T("Home") })

	rc := mux.Bind(ctx, "/edit", nil)
	rCtx := router.WithContext(ctx, rc)

	dirty := true
	router.OnBeforeLeave(rCtx, func(router.Location) bool {
		return !dirty
	})

	rc.Navigate("/home")
	fmt.Println("while dirty:", rc.Path(rx.Untracked()))

	dirty = false
	rc.Navigate("/home")
	fmt.Println("after save:", rc.Path(rx.Untracked()))
	// Output:
	// while dirty: /edit
	// after save: /home
}
