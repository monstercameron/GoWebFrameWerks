package router_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestWithLoadingSlotWrapsInSuspense(t *testing.T) {
	mux := router.New()
	mux.Handle("/slow", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("Loaded Content"))
	}, router.WithLoadingSlot(func(_ context.Context) h.Node {
		return h.Div(h.T("Loading..."))
	}))

	res, err := mux.Resolve(context.Background(), "/slow")
	if err != nil {
		t.Fatalf("Resolve(/slow): %v", err)
	}
	node, err := res.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/slow): %v", err)
	}
	sn, ok := node.(*view.SuspenseNode)
	if !ok {
		t.Fatalf("expected *view.SuspenseNode from WithLoadingSlot, got %T", node)
	}
	if got := textOf(sn.Fallback); !strings.Contains(got, "Loading...") {
		t.Fatalf("expected fallback 'Loading...', got %q", got)
	}
	if got := textOf(sn.Child(context.Background())); !strings.Contains(got, "Loaded Content") {
		t.Fatalf("expected child 'Loaded Content', got %q", got)
	}
}

func TestWithErrorSlotCatchesLoaderErrorAndPanicAndSubtreeErrors(t *testing.T) {
	mux := router.New()
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(h.Header(h.T("AppChrome")), outlet)
	}
	boom := errors.New("db down")

	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/fail-loader", router.Loaded(
			func(_ context.Context, _ *router.Context) (string, error) {
				return "", boom
			},
			func(_ context.Context, _ *router.Context, _ rx.Read[string]) h.Node {
				return h.T("never")
			},
		), router.WithErrorSlot(func(_ context.Context, err error) h.Node {
			return h.Div(h.T("ErrorSlot: " + err.Error()))
		}))

		r.Handle("/fail-panic", func(_ context.Context, _ *router.Context) h.Node {
			panic("render boom")
		}, router.WithErrorSlot(func(_ context.Context, err error) h.Node {
			return h.Div(h.T("PanicSlot: " + err.Error()))
		}))

		r.Handle("/ok", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.T("Healthy"))
		}, router.WithErrorSlot(func(_ context.Context, err error) h.Node {
			return h.Div(h.T("BoundaryFallback: " + err.Error()))
		}))
	})

	// 1. Loader error renders inside enclosing layout chrome.
	res, err := mux.Resolve(context.Background(), "/fail-loader")
	if err != nil {
		t.Fatalf("Resolve(/fail-loader): %v", err)
	}
	node, renderErr := res.Render(context.Background())
	if !errors.Is(renderErr, boom) {
		t.Fatalf("expected boom error, got %v", renderErr)
	}
	if got := textOf(node); !strings.Contains(got, "AppChrome") || !strings.Contains(got, "ErrorSlot: db down") {
		t.Fatalf("expected error slot inside layout chrome, got %q", got)
	}

	// 2. Render panic renders inside enclosing layout chrome.
	resPanic, err := mux.Resolve(context.Background(), "/fail-panic")
	if err != nil {
		t.Fatalf("Resolve(/fail-panic): %v", err)
	}
	nodePanic, panicErr := resPanic.Render(context.Background())
	if panicErr == nil {
		t.Fatalf("expected panic error to be returned")
	}
	if got := textOf(nodePanic); !strings.Contains(got, "AppChrome") || !strings.Contains(got, "render boom") {
		t.Fatalf("expected panic slot inside layout chrome, got %q", got)
	}

	// 3. Normal render wraps child in *view.ErrorBoundaryNode without hand-wiring.
	resOK, err := mux.Resolve(context.Background(), "/ok")
	if err != nil {
		t.Fatalf("Resolve(/ok): %v", err)
	}
	nodeOK, okErr := resOK.Render(context.Background())
	if okErr != nil {
		t.Fatalf("Render(/ok): %v", okErr)
	}
	elem, ok := nodeOK.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected layout *view.ElementNode, got %T", nodeOK)
	}
	var eb *view.ErrorBoundaryNode
	for _, it := range elem.Items {
		if b, isEB := it.(*view.ErrorBoundaryNode); isEB {
			eb = b
		}
	}
	if eb == nil {
		t.Fatalf("expected *view.ErrorBoundaryNode inside layout chrome")
	}
	if got := textOf(eb.Fallback(boom, nil)); !strings.Contains(got, "BoundaryFallback: db down") {
		t.Fatalf("unexpected ErrorBoundary fallback: %q", got)
	}
}

func TestWithNotFoundSlotAndTriggerNotFoundAndFallback(t *testing.T) {
	mux := router.New()
	mux.NotFound(func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("Global 404"))
	})

	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(h.Header(h.T("DocsChrome")), outlet)
	}
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/docs/{slug}", func(ctx context.Context, rc *router.Context) h.Node {
			if rc.PeekPathValue("slug") == "missing" {
				router.TriggerNotFound(ctx)
				return h.T("should not render")
			}
			return h.T("Doc " + rc.PeekPathValue("slug"))
		}, router.WithNotFoundSlot(func(_ context.Context) h.Node {
			return h.Div(h.T("Docs 404 Slot"))
		}))

		r.Handle("/items/{id}", router.Loaded(
			func(_ context.Context, _ *router.Context) (string, error) {
				return "", router.ErrRouteNotFound
			},
			func(_ context.Context, _ *router.Context, _ rx.Read[string]) h.Node {
				return h.T("never")
			},
		), router.WithNotFoundSlot(func(_ context.Context) h.Node {
			return h.Div(h.T("Item 404 Slot"))
		}))
	})

	mux.Handle("/no-slot", func(ctx context.Context, _ *router.Context) h.Node {
		router.TriggerNotFound(ctx)
		return h.T("never")
	})

	// 1. TriggerNotFound renders route's WithNotFoundSlot inside layout chrome.
	res1, err := mux.Resolve(context.Background(), "/docs/missing")
	if err != nil {
		t.Fatalf("Resolve(/docs/missing): %v", err)
	}
	node1, err := res1.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/docs/missing): %v", err)
	}
	if !res1.NotFound || res1.Status != 404 {
		t.Fatalf("expected NotFound=true and Status=404, got NotFound=%v Status=%d", res1.NotFound, res1.Status)
	}
	if got := textOf(node1); !strings.Contains(got, "DocsChrome") || !strings.Contains(got, "Docs 404 Slot") {
		t.Fatalf("expected docs 404 slot inside layout chrome, got %q", got)
	}

	// 2. Loader returning ErrRouteNotFound renders route's WithNotFoundSlot.
	res2, err := mux.Resolve(context.Background(), "/items/999")
	if err != nil {
		t.Fatalf("Resolve(/items/999): %v", err)
	}
	node2, err := res2.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/items/999): %v", err)
	}
	if !res2.NotFound || res2.Status != 404 {
		t.Fatalf("expected NotFound=true and Status=404 for loader ErrRouteNotFound")
	}
	if got := textOf(node2); !strings.Contains(got, "DocsChrome") || !strings.Contains(got, "Item 404 Slot") {
		t.Fatalf("expected item 404 slot inside layout chrome, got %q", got)
	}

	// 3. TriggerNotFound with no slot falls back to Mux.NotFound.
	res3, err := mux.Resolve(context.Background(), "/no-slot")
	if err != nil {
		t.Fatalf("Resolve(/no-slot): %v", err)
	}
	node3, err := res3.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/no-slot): %v", err)
	}
	if !res3.NotFound || res3.Status != 404 {
		t.Fatalf("expected NotFound=true and Status=404 for /no-slot")
	}
	if got := textOf(node3); !strings.Contains(got, "Global 404") {
		t.Fatalf("expected fallback to Global 404, got %q", got)
	}
}
