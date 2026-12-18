package router_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestKeepAliveActivateDeactivateAndStatePreservation(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())

	m := router.New()
	var (
		dashRenders     int
		dashEvents      []string
		dashLocalState  *rx.Signal[int]
		settingsEvents  []string
		settingsCleaned bool
		commits         int
		lastNode        h.Node
		dashInitialNode h.Node
	)

	m.Handle("/dashboard", func(pageCtx context.Context, _ *router.Context) h.Node {
		dashRenders++
		dashLocalState = rx.New(0)
		router.OnActivate(pageCtx, func() {
			dashEvents = append(dashEvents, "activate")
		})
		router.OnDeactivate(pageCtx, func() {
			dashEvents = append(dashEvents, "deactivate")
		})
		rx.OnCleanup(pageCtx, func() {
			dashEvents = append(dashEvents, "cleanup")
		})
		n := h.Div(h.ID("dashboard"), h.BindInt(dashLocalState.Get))
		dashInitialNode = n
		return n
	}, router.KeepAlive())

	m.Handle("/settings", func(pageCtx context.Context, _ *router.Context) h.Node {
		router.OnActivate(pageCtx, func() {
			settingsEvents = append(settingsEvents, "activate")
		})
		router.OnDeactivate(pageCtx, func() {
			settingsEvents = append(settingsEvents, "deactivate")
		})
		rx.OnCleanup(pageCtx, func() {
			settingsCleaned = true
			settingsEvents = append(settingsEvents, "cleanup")
		})
		return h.Div(h.ID("settings"))
	})

	rc := m.Bind(ctx, "/start", func(_ *router.MatchResult, node h.Node) {
		commits++
		lastNode = node
	})

	// 1. Initial mount of KeepAlive route fires OnActivate once.
	rc.Navigate("/dashboard")
	if dashRenders != 1 || commits != 1 {
		t.Fatalf("after /dashboard: renders=%d commits=%d, want 1,1", dashRenders, commits)
	}
	assertSliceEqual(t, "dashEvents after mount", dashEvents, []string{"activate"})

	// Mutate local state while active.
	dashLocalState.Set(99)

	// 2. Navigate away to /settings:
	//    - /dashboard fires OnDeactivate (owner NOT disposed, cleanup NOT fired, local state preserved!)
	//    - /settings fires OnActivate
	rc.Navigate("/settings")
	assertSliceEqual(t, "dashEvents after leave", dashEvents, []string{"activate", "deactivate"})
	assertSliceEqual(t, "settingsEvents after mount", settingsEvents, []string{"activate"})
	if dashLocalState.Peek() != 99 {
		t.Fatalf("dashLocalState = %d, want 99", dashLocalState.Peek())
	}

	// 3. Navigate back to cached /dashboard:
	//    - /settings fires OnDeactivate BEFORE OnCleanup and is disposed
	//    - /dashboard is NOT re-rendered (cached node re-shown!), fires OnActivate, local state intact!
	rc.Navigate("/dashboard")
	if dashRenders != 1 {
		t.Fatalf("KeepAlive route re-rendered on return: dashRenders=%d, want 1", dashRenders)
	}
	if lastNode != dashInitialNode {
		t.Fatal("expected cached KeepAlive node to be re-committed on return")
	}
	if !settingsCleaned {
		t.Fatal("expected non-KeepAlive /settings owner to be disposed on leave")
	}
	assertSliceEqual(t, "settingsEvents after leave", settingsEvents, []string{"activate", "deactivate", "cleanup"})
	assertSliceEqual(t, "dashEvents after return", dashEvents, []string{"activate", "deactivate", "activate"})
	if dashLocalState.Peek() != 99 {
		t.Fatalf("dashLocalState after return = %d, want 99", dashLocalState.Peek())
	}

	// 4. Final router disposal deactivates /dashboard once and runs its OnCleanup (no leak!).
	owner.Dispose()
	assertSliceEqual(t, "dashEvents after dispose", dashEvents, []string{"activate", "deactivate", "activate", "deactivate", "cleanup"})
}

func TestKeepAliveChildScopeCleanupAndGuardEviction(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := router.New()
	allowAdmin := true
	var (
		childActivates   int
		childDeactivates int
		adminEvents      []string
		childOwner       *rx.Owner
	)

	m.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.T("err:" + err.Error())
	})

	m.Handle("/admin", func(pageCtx context.Context, _ *router.Context) h.Node {
		router.OnActivate(pageCtx, func() { adminEvents = append(adminEvents, "activate") })
		router.OnDeactivate(pageCtx, func() { adminEvents = append(adminEvents, "deactivate") })
		rx.OnCleanup(pageCtx, func() { adminEvents = append(adminEvents, "cleanup") })

		parentOwner, _ := rx.OwnerFromContext(pageCtx)
		childOwner = parentOwner.NewChild()
		childCtx := rx.WithOwner(pageCtx, childOwner)
		router.OnActivate(childCtx, func() { childActivates++ })
		router.OnDeactivate(childCtx, func() { childDeactivates++ })
		return h.T("admin")
	}, router.KeepAlive(), router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
		if !allowAdmin {
			return router.Deny(errors.New("revoked"))
		}
		return router.Allow()
	}))

	m.Handle("/home", func(context.Context, *router.Context) h.Node {
		return h.T("home")
	})

	rc := m.Bind(ctx, "/home", func(*router.MatchResult, h.Node) {})

	rc.Navigate("/admin")
	assertSliceEqual(t, "adminEvents mount", adminEvents, []string{"activate"})
	if childActivates != 1 || childDeactivates != 0 {
		t.Fatalf("child hooks after mount = (%d, %d), want (1, 0)", childActivates, childDeactivates)
	}

	// Dispose the child scope while /admin stays alive: child hooks must be removed.
	childOwner.Dispose()

	// Leave /admin and return: child hooks must NOT fire again.
	rc.Navigate("/home")
	rc.Navigate("/admin")
	if childActivates != 1 || childDeactivates != 0 {
		t.Fatalf("disposed child hooks leaked: activates=%d deactivates=%d", childActivates, childDeactivates)
	}
	assertSliceEqual(t, "adminEvents cycle", adminEvents, []string{"activate", "deactivate", "activate"})

	// Leave /admin, revoke access, navigate back: cached entry must be evicted and cleaned up.
	rc.Navigate("/home")
	allowAdmin = false
	rc.Navigate("/admin")
	assertSliceEqual(t, "adminEvents evicted", adminEvents, []string{"activate", "deactivate", "activate", "deactivate", "cleanup"})
}

func TestKeepAliveTwoRoutesDisposeNoDoubleDeactivate(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())

	m := router.New()
	var aEvents, bEvents []string

	m.Handle("/a", func(pageCtx context.Context, _ *router.Context) h.Node {
		router.OnActivate(pageCtx, func() { aEvents = append(aEvents, "activate") })
		router.OnDeactivate(pageCtx, func() { aEvents = append(aEvents, "deactivate") })
		rx.OnCleanup(pageCtx, func() { aEvents = append(aEvents, "cleanup") })
		return h.T("a")
	}, router.KeepAlive())

	m.Handle("/b", func(pageCtx context.Context, _ *router.Context) h.Node {
		router.OnActivate(pageCtx, func() { bEvents = append(bEvents, "activate") })
		router.OnDeactivate(pageCtx, func() { bEvents = append(bEvents, "deactivate") })
		rx.OnCleanup(pageCtx, func() { bEvents = append(bEvents, "cleanup") })
		return h.T("b")
	}, router.KeepAlive())

	rc := m.Bind(ctx, "/start", func(*router.MatchResult, h.Node) {})
	rc.Navigate("/a")
	rc.Navigate("/b")
	owner.Dispose()

	assertSliceEqual(t, "aEvents", aEvents, []string{"activate", "deactivate", "cleanup"})
	assertSliceEqual(t, "bEvents", bEvents, []string{"activate", "deactivate", "cleanup"})
}

func TestOnActivateLateRegistrationAndDirectRender(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := router.New()
	var lateActivated bool
	var directEvents []string

	m.Handle("/page", func(pageCtx context.Context, _ *router.Context) h.Node {
		return h.Div(h.OnMount(func(mCtx context.Context, _ *h.ElRef) {
			router.OnActivate(mCtx, func() {
				lateActivated = true
			})
		}))
	})

	rc := m.Bind(ctx, "/start", func(_ *router.MatchResult, node h.Node) {
		_ = node
	})
	rc.Navigate("/page")

	// Registering OnActivate on the already-active context fires immediately.
	router.OnActivate(router.WithContext(ctx, rc), func() {
		lateActivated = true
	})
	if !lateActivated {
		t.Fatal("expected late OnActivate registration on active route to fire immediately")
	}

	// Non-KeepAlive direct Resolve + Render + CommitMatch fires activate and deactivate before cleanup.
	m2 := router.New()
	m2.Handle("/direct", func(pageCtx context.Context, _ *router.Context) h.Node {
		router.OnActivate(pageCtx, func() { directEvents = append(directEvents, "activate") })
		router.OnDeactivate(pageCtx, func() { directEvents = append(directEvents, "deactivate") })
		rx.OnCleanup(pageCtx, func() { directEvents = append(directEvents, "cleanup") })
		return h.T("direct")
	})
	dCtx, dOwner := rx.NewRootContext(context.Background())
	res, err := m2.Resolve(dCtx, "/direct")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	pageOwner := dOwner.NewChild()
	res.SetPageOwner(pageOwner)
	if _, err := res.Render(rx.WithOwner(dCtx, pageOwner)); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	dRC := router.NewContext(m2, router.Location{Path: "/"})
	dRC.CommitMatch(res)
	assertSliceEqual(t, "directEvents after commit", directEvents, []string{"activate"})

	// Committing another route deactivates before cleanup.
	m2.Handle("/other", func(context.Context, *router.Context) h.Node { return h.T("other") })
	res2, err := m2.Resolve(dCtx, "/other")
	if err != nil {
		t.Fatalf("Resolve /other error: %v", err)
	}
	pageOwner2 := dOwner.NewChild()
	res2.SetPageOwner(pageOwner2)
	if _, err := res2.Render(rx.WithOwner(dCtx, pageOwner2)); err != nil {
		t.Fatalf("Render /other error: %v", err)
	}
	dRC.CommitMatch(res2)
	assertSliceEqual(t, "directEvents after replace", directEvents, []string{"activate", "deactivate", "cleanup"})
}

func assertSliceEqual(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
}
