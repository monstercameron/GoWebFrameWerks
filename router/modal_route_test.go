package router_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestModalRouteOpensOverBackgroundAndDismissesCleanly(t *testing.T) {
	mux := router.New()

	homeMounts := 0
	homeDisposed := 0
	taskDisposed := 0
	var modalSeenInPage bool
	var bgSeenInPage string

	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		homeMounts++
		rx.OnCleanup(ctx, func() {
			homeDisposed++
		})
		return h.Div(h.Data("page", "home"), h.T("Home List State"))
	})
	mux.Handle("/settings", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("Settings Page"))
	})
	mux.Handle("/tasks/{id}", func(ctx context.Context, rc *router.Context) h.Node {
		modalSeenInPage = rc.IsModal(rx.Untracked())
		bgSeenInPage = rc.ModalBackgroundPath(rx.Untracked())
		rx.OnCleanup(ctx, func() {
			taskDisposed++
		})
		return h.Div(h.T("Task " + rc.PeekPathValue("id")))
	}, router.AsModalFrom("/", "/tasks"))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var commits []struct {
		res  *router.MatchResult
		node h.Node
	}
	rc := mux.Bind(ctx, "/", func(res *router.MatchResult, node h.Node) {
		commits = append(commits, struct {
			res  *router.MatchResult
			node h.Node
		}{res: res, node: node})
	})

	// Track IsModal reactively.
	var modalHistory []bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		modalHistory = append(modalHistory, rc.IsModal(tr))
	})

	// Initial navigation to "/" mounts home.
	rc.Navigate("/")
	if homeMounts != 1 || homeDisposed != 0 {
		t.Fatalf("after /, homeMounts=%d homeDisposed=%d", homeMounts, homeDisposed)
	}
	if rc.IsModal(rx.Untracked()) {
		t.Fatalf("expected IsModal=false on /")
	}

	// In-app navigation "/" -> "/tasks/812" opens as modal overlay over "/".
	rc.Navigate("/tasks/812")
	if !rc.IsModal(rx.Untracked()) {
		t.Fatalf("expected IsModal=true on /tasks/812 from /")
	}
	if rc.ModalBackgroundPath(rx.Untracked()) != "/" {
		t.Fatalf("expected ModalBackgroundPath='/', got %q", rc.ModalBackgroundPath(rx.Untracked()))
	}
	if !modalSeenInPage || bgSeenInPage != "/" {
		t.Fatalf("expected modal flags visible inside page render: isModal=%v bg=%q", modalSeenInPage, bgSeenInPage)
	}
	if homeDisposed != 0 {
		t.Fatalf("background route / MUST NOT be disposed when modal opens, got homeDisposed=%d", homeDisposed)
	}
	lastCommit := commits[len(commits)-1]
	if !lastCommit.res.IsModal {
		t.Fatalf("expected committed MatchResult.IsModal=true")
	}
	rendered := textOf(lastCommit.node)
	if !strings.Contains(rendered, "Home List State") || !strings.Contains(rendered, "Task 812") {
		t.Fatalf("expected both background and modal content in rendered tree, got %q", rendered)
	}

	// DismissModal returns cleanly to "/" without disposing or re-mounting "/".
	rc.DismissModal()
	if rc.IsModal(rx.Untracked()) {
		t.Fatalf("expected IsModal=false after DismissModal")
	}
	if rc.ModalBackgroundPath(rx.Untracked()) != "" {
		t.Fatalf("expected empty ModalBackgroundPath after DismissModal, got %q", rc.ModalBackgroundPath(rx.Untracked()))
	}
	if rc.Path(rx.Untracked()) != "/" {
		t.Fatalf("expected path '/' after DismissModal, got %q", rc.Path(rx.Untracked()))
	}
	if homeMounts != 1 || homeDisposed != 0 {
		t.Fatalf("expected background / preserved without remount/dispose: mounts=%d disposed=%d", homeMounts, homeDisposed)
	}
	if taskDisposed != 1 {
		t.Fatalf("expected modal route owner disposed on dismiss, got %d", taskDisposed)
	}
	if len(modalHistory) < 3 || modalHistory[0] || !modalHistory[1] || modalHistory[2] {
		t.Fatalf("unexpected reactive IsModal history: %v", modalHistory)
	}
}

func TestModalRouteDirectVisitAndNonMatchingOriginRenderFullPage(t *testing.T) {
	mux := router.New()
	settingsDisposed := 0

	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("Home"))
	})
	mux.Handle("/settings", func(ctx context.Context, _ *router.Context) h.Node {
		rx.OnCleanup(ctx, func() { settingsDisposed++ })
		return h.Div(h.T("Settings"))
	})
	mux.Handle("/tasks/{id}", func(_ context.Context, rc *router.Context) h.Node {
		return h.Div(h.T("Task " + rc.PeekPathValue("id")))
	}, router.AsModalFrom("/", "/tasks"))

	// 1. Direct initial load via Resolve renders as normal full page.
	res, err := mux.Resolve(context.Background(), "/tasks/812")
	if err != nil {
		t.Fatalf("Resolve(/tasks/812): %v", err)
	}
	if res.IsModal || res.Context.IsModal(rx.Untracked()) {
		t.Fatalf("expected direct visit to /tasks/812 to render full page (IsModal=false)")
	}
	node, err := res.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/tasks/812): %v", err)
	}
	if got := textOf(node); !strings.Contains(got, "Task 812") {
		t.Fatalf("expected Task 812 content, got %q", got)
	}

	// 2. Navigation from non-matching route "/settings" -> "/tasks/812" renders full page.
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	var lastRes *router.MatchResult
	rc := mux.Bind(ctx, "/settings", func(r *router.MatchResult, _ h.Node) {
		lastRes = r
	})
	rc.Navigate("/settings")
	rc.Navigate("/tasks/812")

	if lastRes == nil || lastRes.IsModal || rc.IsModal(rx.Untracked()) {
		t.Fatalf("expected navigation from /settings -> /tasks/812 to be full page (IsModal=false)")
	}
	if settingsDisposed != 1 {
		t.Fatalf("expected non-matching origin /settings to be disposed, got %d", settingsDisposed)
	}
}

func TestModalRouteReplaceAndExitToFullPage(t *testing.T) {
	mux := router.New()
	homeDisposed := 0
	task1Disposed := 0
	task2Disposed := 0

	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		rx.OnCleanup(ctx, func() { homeDisposed++ })
		return h.Div(h.T("Home"))
	})
	mux.Handle("/settings", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("Settings"))
	})
	mux.Handle("/tasks/{id}", func(ctx context.Context, rc *router.Context) h.Node {
		id := rc.PeekPathValue("id")
		rx.OnCleanup(ctx, func() {
			if id == "1" {
				task1Disposed++
			} else if id == "2" {
				task2Disposed++
			}
		})
		return h.Div(h.T("Task " + id))
	}, router.AsModalFrom("/"))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	rc := mux.Bind(ctx, "/", func(_ *router.MatchResult, _ h.Node) {})

	rc.Navigate("/")
	rc.Navigate("/tasks/1")
	rc.Navigate("/tasks/2")

	if !rc.IsModal(rx.Untracked()) || rc.ModalBackgroundPath(rx.Untracked()) != "/" {
		t.Fatalf("expected second modal to stay over '/', got modal=%v bg=%q", rc.IsModal(rx.Untracked()), rc.ModalBackgroundPath(rx.Untracked()))
	}
	if task1Disposed != 1 {
		t.Fatalf("expected first modal disposed when replaced, got %d", task1Disposed)
	}
	if homeDisposed != 0 {
		t.Fatalf("expected background / still alive, got homeDisposed=%d", homeDisposed)
	}

	// Navigating to non-modal full page disposes both modal and background.
	rc.Navigate("/settings")
	if rc.IsModal(rx.Untracked()) {
		t.Fatalf("expected IsModal=false after navigating to /settings")
	}
	if task2Disposed != 1 || homeDisposed != 1 {
		t.Fatalf("expected both modal and background disposed on full-page nav: task2=%d home=%d", task2Disposed, homeDisposed)
	}
}
