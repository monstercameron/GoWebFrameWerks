//go:build !js || !wasm

package a11y_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestToolbarMenubarIDSSRAndClient covers #113 in SSR output and the mounted
// DOM: one id per container, equal to the controller's ID, keyboard unchanged.
func TestToolbarMenubarIDSSRAndClient(t *testing.T) {
	build := func(ctx context.Context) (h.Node, *a11y.Toolbar, *a11y.Menubar) {
		tb := a11y.NewToolbar(ctx, a11y.ToolbarOptions{Count: 2, Label: "Editing", ID: "editor-tools"})
		m := a11y.NewMenu(ctx, a11y.MenuOptions{Items: []a11y.MenuItem{{Label: "One"}}})
		mb := a11y.NewMenubar(ctx, a11y.MenubarOptions{Menus: []*a11y.Menu{m}, Label: "Main", ID: "editor-menus"})
		return h.Div(
			h.Div(tb.Toolbar(), h.Button(tb.Item(0), h.TestID("b0"), h.T("A")), h.Button(tb.Item(1), h.TestID("b1"), h.T("B"))),
			h.Div(mb.Bar(), h.Button(m.Trigger(), mb.TriggerWrap(0), h.T("File"))),
		), tb, mb
	}

	ssrCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	node, _, _ := build(ssrCtx)
	html := app.RenderNodeSSR(ssrCtx, node, nil, nil, nil)
	for _, id := range []string{"editor-tools", "editor-menus"} {
		if got := strings.Count(html, `id="`+id+`"`); got != 1 {
			t.Fatalf("SSR has %d id=%q, want 1 in %s", got, id, html)
		}
	}

	var tb *a11y.Toolbar
	var mb *a11y.Menubar
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		var n h.Node
		n, tb, mb = build(ctx)
		return n
	})
	dom.Flush()
	if !dom.ByRole("toolbar", "Editing").Exists() || !dom.ByRole("menubar", "Main").Exists() {
		t.Fatal("toolbar or menubar not found by role")
	}
	if got, _ := dom.ByRole("toolbar", "Editing").Attr("id"); got != tb.ID() || got != "editor-tools" {
		t.Fatalf("toolbar id = %q, want editor-tools", got)
	}
	if got, _ := dom.ByRole("menubar", "Main").Attr("id"); got != mb.ID() || got != "editor-menus" {
		t.Fatalf("menubar id = %q, want editor-menus", got)
	}
	dom.ByTestID("b0").KeyDown("ArrowRight")
	if got := tb.FocusedIndexSignal().Peek(); got != 1 {
		t.Fatalf("toolbar focused = %d, want 1", got)
	}
}

// TestMenubarDisabledDOM covers #114 through the mounted DOM with a reactive
// disabled trigger: ArrowRight skips it and tabindex follows.
func TestMenubarDisabledDOM(t *testing.T) {
	off := rx.New(true)
	var mb *a11y.Menubar
	var menus []*a11y.Menu
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		menus = nil
		for range 3 {
			menus = append(menus, a11y.NewMenu(ctx, a11y.MenuOptions{Items: []a11y.MenuItem{{Label: "x"}}}))
		}
		mb = a11y.NewMenubar(ctx, a11y.MenubarOptions{Menus: menus, Label: "Bar",
			DisabledFn: func(i int, tr *rx.Track) bool { return i == 1 && off.Get(tr) }})
		items := []h.Item{mb.Bar()}
		for i, m := range menus {
			items = append(items, h.Button(m.Trigger(), mb.TriggerWrap(i), h.TestID("t"+string(rune('0'+i))), h.T("m")))
		}
		return h.Div(items...)
	})
	dom.Flush()
	tab := func(id string) string { v, _ := dom.ByTestID(id).Attr("tabindex"); return v }

	dom.ByTestID("t0").KeyDown("ArrowRight")
	if got := dom.FocusedID(); got != menus[2].TriggerID() {
		t.Fatalf("focused = %q, want %q", got, menus[2].TriggerID())
	}
	if tab("t0") != "-1" || tab("t1") != "-1" || tab("t2") != "0" {
		t.Fatalf("tabindex = %s %s %s, want -1 -1 0", tab("t0"), tab("t1"), tab("t2"))
	}
	off.Set(false)
	dom.Flush()
	dom.ByTestID("t2").KeyDown("ArrowLeft")
	if got := dom.FocusedID(); got != menus[1].TriggerID() {
		t.Fatalf("after re-enable focused = %q, want %q", got, menus[1].TriggerID())
	}
}
