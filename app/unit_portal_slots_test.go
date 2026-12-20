//go:build !js || !wasm

package app

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// TestWithPortalSlotsRendersTargetsInDefaultDocument checks that the default
// document declares each portal target after the app root, so an h.Portal can
// mount there without replacing the whole document with WithDocument.
func TestWithPortalSlotsRendersTargetsInDefaultDocument(t *testing.T) {
	cases := []struct {
		name       string
		ids        []string
		want       []string
		wantAbsent []string
	}{
		{
			name: "single target",
			ids:  []string{"modal-root"},
			want: []string{`<div id="modal-root" data-fw-portal-slot="modal-root"></div>`},
		},
		{
			name: "several targets keep declaration order",
			ids:  []string{"modal-root", "toast-root"},
			want: []string{
				`<div id="modal-root" data-fw-portal-slot="modal-root"></div>`,
				`<div id="toast-root" data-fw-portal-slot="toast-root"></div>`,
			},
		},
		{
			name:       "empty id is skipped",
			ids:        []string{""},
			wantAbsent: []string{"data-fw-portal-slot"},
		},
		{
			name:       "no option adds no portal markup",
			ids:        nil,
			wantAbsent: []string{"data-fw-portal-slot"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/", func(context.Context, *router.Context) h.Node {
				return h.Div(h.T("page"))
			})
			a := New(mux, WithPortalSlots(tc.ids...))
			res, err := a.RenderToString(context.Background(), httptest.NewRequest("GET", "/", nil))
			if err != nil {
				t.Fatalf("RenderToString: %v", err)
			}
			for _, w := range tc.want {
				if !strings.Contains(res.HTML, w) {
					t.Errorf("got %q, want it to contain %q", res.HTML, w)
				}
			}
			for _, w := range tc.wantAbsent {
				if strings.Contains(res.HTML, w) {
					t.Errorf("got %q, want it to omit %q", res.HTML, w)
				}
			}
		})
	}
}

// TestWithPortalSlotsSitsAfterAppRoot checks ordering: the portal targets are
// siblings of the app root inside body, so client portals never mount inside
// the SSR shell that hydration owns.
func TestWithPortalSlotsSitsAfterAppRoot(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("page"))
	})
	a := New(mux, WithPortalSlots("modal-root"))
	res, err := a.RenderToString(context.Background(), httptest.NewRequest("GET", "/", nil))
	if err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	root := strings.Index(res.HTML, `data-fw-root=`)
	slot := strings.Index(res.HTML, `data-fw-portal-slot="modal-root"`)
	if root < 0 || slot < 0 || slot < root {
		t.Fatalf("want app root before portal slot, got root=%d slot=%d in %q", root, slot, res.HTML)
	}
}
