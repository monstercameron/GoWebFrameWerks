//go:build !js || !wasm

package a11y

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func dispatchItemKey(t *testing.T, node h.Node, key string) bool {
	t.Helper()
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", node)
	}
	var prevented bool
	var walk func(items []h.Item)
	walk = func(items []h.Item) {
		for _, item := range items {
			switch it := item.(type) {
			case view.EventHandler:
				if it.Event == "keydown" && it.Fn != nil {
					data := view.EventData{
						Type: "keydown",
						Key:  key,
						PreventFn: func() {
							prevented = true
						},
						StopFn: func() {},
					}
					it.Fn(data)
				}
			case view.ItemGroup:
				walk(it.Items)
			}
		}
	}
	walk(el.Items)
	return prevented
}

func TestSliderWidget(t *testing.T) {
	t.Run("defaults, clamping, percent, and keyboard", func(t *testing.T) {
		var s *Slider
		var changes []float64
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			s = NewSlider(ctx, SliderOptions{
				Min:         0,
				Max:         100,
				Step:        2,
				Value:       120,
				Orientation: OrientationVertical,
				Label:       "Volume",
				OnChange: func(v float64) {
					changes = append(changes, v)
				},
			})
			return h.Div(s.Thumb(), h.TestID("thumb"))
		})

		if s.Value().Peek() != 100 {
			t.Fatalf("initial clamped Value = %v, want 100", s.Value().Peek())
		}
		if got := s.Percent(rx.Untracked()); got != 100 {
			t.Fatalf("Percent = %v, want 100", got)
		}

		thumb := dom.ByTestID("thumb")
		if v, _ := thumb.Attr("role"); v != "slider" {
			t.Errorf("role = %q, want slider", v)
		}
		if v, _ := thumb.Attr("aria-valuemin"); v != "0" {
			t.Errorf("aria-valuemin = %q, want 0", v)
		}
		if v, _ := thumb.Attr("aria-valuemax"); v != "100" {
			t.Errorf("aria-valuemax = %q, want 100", v)
		}
		if v, _ := thumb.Attr("aria-valuenow"); v != "100" {
			t.Errorf("aria-valuenow = %q, want 100", v)
		}
		if v, _ := thumb.Attr("aria-orientation"); v != "vertical" {
			t.Errorf("aria-orientation = %q, want vertical", v)
		}
		if v, _ := thumb.Attr("aria-label"); v != "Volume" {
			t.Errorf("aria-label = %q, want Volume", v)
		}

		cases := []struct {
			key  string
			want float64
		}{
			{"Home", 0},
			{"ArrowRight", 2},
			{"ArrowUp", 4},
			{"PageUp", 24},
			{"ArrowLeft", 22},
			{"ArrowDown", 20},
			{"PageDown", 0},
			{"End", 100},
		}
		for _, tc := range cases {
			if !s.HandleKeyDown(tc.key) {
				t.Errorf("HandleKeyDown(%q) = false, want true", tc.key)
			}
			if got := s.Value().Peek(); got != tc.want {
				t.Errorf("after %s: Value = %v, want %v", tc.key, got, tc.want)
			}
		}

		if s.HandleKeyDown("a") {
			t.Error("HandleKeyDown(a) = true, want false")
		}
		if v, _ := dom.ByTestID("thumb").Attr("aria-valuenow"); v != "100" {
			t.Errorf("aria-valuenow = %q, want 100", v)
		}
		if len(changes) != 8 {
			t.Errorf("got %d OnChange calls, want 8 (%v)", len(changes), changes)
		}
	})

	t.Run("zero bounds default to 0..100 and step 1", func(t *testing.T) {
		ctx := WithContext(context.Background())
		s := NewSlider(ctx, SliderOptions{Value: 25})
		if s.Percent(rx.Untracked()) != 25 {
			t.Errorf("Percent = %v, want 25", s.Percent(rx.Untracked()))
		}
		s.HandleKeyDown("ArrowRight")
		if s.Value().Peek() != 26 {
			t.Errorf("Value = %v, want 26", s.Value().Peek())
		}
	})
}

func TestProgressBarWidget(t *testing.T) {
	var pb *ProgressBar
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		pb = NewProgressBar(ctx, ProgressOptions{
			Min:   0,
			Max:   200,
			Value: 50,
			Label: "Upload",
		})
		return h.Div(pb.Bar(), h.TestID("bar"))
	})

	bar := dom.ByTestID("bar")
	if v, _ := bar.Attr("role"); v != "progressbar" {
		t.Errorf("role = %q, want progressbar", v)
	}
	if v, _ := bar.Attr("aria-valuemin"); v != "0" {
		t.Errorf("aria-valuemin = %q, want 0", v)
	}
	if v, _ := bar.Attr("aria-valuemax"); v != "200" {
		t.Errorf("aria-valuemax = %q, want 200", v)
	}
	if v, _ := bar.Attr("aria-valuenow"); v != "50" {
		t.Errorf("aria-valuenow = %q, want 50", v)
	}
	if v, _ := bar.Attr("aria-label"); v != "Upload" {
		t.Errorf("aria-label = %q, want Upload", v)
	}
	if got := pb.Percent(rx.Untracked()); got != 25 {
		t.Errorf("Percent = %v, want 25", got)
	}

	// Indeterminate mode omits aria-valuenow and reports 0%.
	pb.Indeterminate().Set(true)
	if v, ok := dom.ByTestID("bar").Attr("aria-valuenow"); ok || v != "" {
		t.Errorf("indeterminate aria-valuenow = (%q, %v), want omitted", v, ok)
	}
	if got := pb.Percent(rx.Untracked()); got != 0 {
		t.Errorf("indeterminate Percent = %v, want 0", got)
	}

	// Switching back restores aria-valuenow.
	pb.Value().Set(150)
	pb.Indeterminate().Set(false)
	if v, _ := dom.ByTestID("bar").Attr("aria-valuenow"); v != "150" {
		t.Errorf("restored aria-valuenow = %q, want 150", v)
	}
	if got := pb.Percent(rx.Untracked()); got != 75 {
		t.Errorf("restored Percent = %v, want 75", got)
	}
}

func TestDrawerWidget(t *testing.T) {
	sides := []struct {
		side DrawerSide
		want string
	}{
		{DrawerLeft, "left"},
		{DrawerRight, "right"},
		{DrawerBottom, "bottom"},
	}
	for _, tc := range sides {
		t.Run(tc.want, func(t *testing.T) {
			var dr *Drawer
			dom := testkit.Mount(t, func(ctx context.Context) h.Node {
				dr = NewDrawer(ctx, DrawerOptions{
					Side:            tc.side,
					CloseOnBackdrop: true,
					Title:           "Navigation",
					PanelAttrs:      []h.Item{h.TestID("drawer-panel")},
				})
				return h.Div(
					h.Button(dr.Trigger(), h.TestID("drawer-trigger"), h.T("Open")),
					dr.Panel("", func(_ context.Context) h.Node {
						return h.P(h.TestID("drawer-body"), h.T("Links"))
					}),
				)
			})

			if dr.Side() != tc.side {
				t.Errorf("Side = %v, want %v", dr.Side(), tc.side)
			}
			if dom.ByTestID("drawer-panel").Exists() {
				t.Fatal("expected drawer panel unmounted while closed")
			}

			dom.ByTestID("drawer-trigger").Click()
			panel := dom.ByTestID("drawer-panel")
			if !panel.Exists() {
				t.Fatal("expected drawer panel mounted when open")
			}
			if v, _ := panel.Attr("role"); v != "dialog" {
				t.Errorf("role = %q, want dialog", v)
			}
			if v, _ := panel.Attr("data-fw-drawer-side"); v != tc.want {
				t.Errorf("data-fw-drawer-side = %q, want %q", v, tc.want)
			}
			if title := queryByID(dom, dr.TitleID()); title == nil || title.Text() != "Navigation" {
				t.Errorf("expected default title Navigation, got %v", title)
			}

			// Escape closes drawer via underlying Dialog.
			if !dr.HandleKeyDown("Escape") {
				t.Error("HandleKeyDown(Escape) = false, want true")
			}
			if dr.Open().Peek() || dom.ByTestID("drawer-panel").Exists() {
				t.Fatal("expected drawer closed after Escape")
			}
		})
	}
}

func TestStepperWidget(t *testing.T) {
	t.Run("linear enforcement, optional step, complete, and aria-current", func(t *testing.T) {
		var st *Stepper
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			st = NewStepper(ctx, StepperOptions{
				Linear: true,
				Steps: []StepDef{
					{ID: "s1", Label: "Account"},
					{ID: "s2", Label: "Notes", Optional: true},
					{ID: "s3", Label: "Review"},
				},
			})
			return h.Div(
				h.Button(st.StepItem(0), h.TestID("step-0"), h.T("Account")),
				h.Button(st.StepItem(1), h.TestID("step-1"), h.T("Notes")),
				h.Button(st.StepItem(2), h.TestID("step-2"), h.T("Review")),
				st.Panel(0, h.Div(h.TestID("panel-0"), h.T("Step 1"))),
				st.Panel(1, h.Div(h.TestID("panel-1"), h.T("Step 2"))),
				st.Panel(2, h.Div(h.TestID("panel-2"), h.T("Step 3"))),
			)
		})

		if v, _ := dom.ByTestID("step-0").Attr("aria-current"); v != "step" {
			t.Errorf("step-0 aria-current = %q, want step", v)
		}
		if !dom.ByTestID("panel-0").Exists() || dom.ByTestID("panel-1").Exists() {
			t.Fatal("expected only panel-0 mounted initially")
		}

		// Linear blocks advancing before step 0 is completed.
		if st.Next() {
			t.Fatal("Next() should be blocked before step 0 is completed")
		}
		if st.GoTo(2) {
			t.Fatal("GoTo(2) should be blocked before step 0 is completed")
		}

		st.CompleteCurrent()
		if !st.Completed(0, rx.Untracked()) {
			t.Fatal("expected step 0 completed")
		}
		// Step 1 is optional, so GoTo(2) succeeds immediately once step 0 is complete.
		if !st.GoTo(2) {
			t.Fatal("expected GoTo(2) allowed with optional step 1")
		}
		if v, _ := dom.ByTestID("step-2").Attr("aria-current"); v != "step" {
			t.Errorf("step-2 aria-current = %q, want step", v)
		}
		if !dom.ByTestID("panel-2").Exists() || dom.ByTestID("panel-0").Exists() {
			t.Fatal("expected only panel-2 mounted")
		}
		if !st.Prev() || st.Active().Peek() != 1 {
			t.Fatalf("Prev() failed: active=%d", st.Active().Peek())
		}
	})

	t.Run("non-linear allows free jumping", func(t *testing.T) {
		ctx := WithContext(context.Background())
		st := NewStepper(ctx, StepperOptions{
			Linear: false,
			Steps:  []StepDef{{Label: "A"}, {Label: "B"}, {Label: "C"}},
		})
		if !st.GoTo(2) || st.Active().Peek() != 2 {
			t.Fatalf("expected free jump to 2, got %d", st.Active().Peek())
		}
	})
}

func TestChipListWidget(t *testing.T) {
	ctx := WithContext(context.Background())
	var observed [][]string
	cl := NewChipList(ctx, ChipListOptions{
		Initial:         []string{"go", "wasm", "go", " "},
		Max:             4,
		AllowDuplicates: false,
		OnChange: func(chips []string) {
			observed = append(observed, chips)
		},
	})

	if got := cl.Chips().Peek(); !slices.Equal(got, []string{"go", "wasm"}) {
		t.Fatalf("initial chips = %v, want [go wasm]", got)
	}
	if cl.Add("go") {
		t.Error("duplicate Add(go) = true, want false")
	}
	if !cl.Add("  a11y ") {
		t.Error("Add(a11y) = false, want true")
	}
	if !cl.Add("csp") {
		t.Error("Add(csp) = false, want true")
	}
	if cl.Add("overflow") {
		t.Error("Add beyond Max = true, want false")
	}

	// Keyboard entry via InputAttrs: Enter, Comma, and Backspace on empty draft.
	draft := rx.New("")
	inputNode := h.Input(cl.InputAttrs(draft))
	// Remove one to stay below Max, then test Enter & Comma.
	if !cl.RemoveValue("wasm") {
		t.Fatal("RemoveValue(wasm) = false, want true")
	}
	draft.Set("rx")
	if !dispatchItemKey(t, inputNode, "Enter") {
		t.Error("expected Enter to preventDefault")
	}
	if draft.Peek() != "" {
		t.Errorf("expected draft cleared after Enter, got %q", draft.Peek())
	}
	if !cl.Remove(0) {
		t.Fatal("Remove(0) = false, want true")
	}
	draft.Set("css")
	if !dispatchItemKey(t, inputNode, ",") {
		t.Error("expected Comma to preventDefault")
	}
	if got := cl.Chips().Peek(); !slices.Equal(got, []string{"a11y", "csp", "rx", "css"}) {
		t.Fatalf("chips after Enter/Comma = %v, want [a11y csp rx css]", got)
	}

	// Backspace on empty draft removes last chip.
	if !dispatchItemKey(t, inputNode, "Backspace") {
		t.Error("expected Backspace on empty draft to preventDefault")
	}
	if got := cl.Chips().Peek(); !slices.Equal(got, []string{"a11y", "csp", "rx"}) {
		t.Fatalf("chips after Backspace = %v, want [a11y csp rx]", got)
	}

	// RemoveBtnAttrs renders aria-label and removes on click.
	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Button(cl.RemoveBtnAttrs(1), h.TestID("rm-1"))
	})
	if v, _ := dom.ByTestID("rm-1").Attr("aria-label"); v != "Remove csp" {
		t.Errorf("remove aria-label = %q, want Remove csp", v)
	}
	dom.ByTestID("rm-1").Click()
	if got := cl.Chips().Peek(); !slices.Equal(got, []string{"a11y", "rx"}) {
		t.Fatalf("chips after RemoveBtn click = %v, want [a11y rx]", got)
	}
	if len(observed) == 0 {
		t.Error("expected OnChange callbacks to fire")
	}
}

func TestTreeViewWidget(t *testing.T) {
	nodes := []TreeNode{
		{
			ID:    "src",
			Label: "src",
			Children: []TreeNode{
				{ID: "main", Label: "main.go"},
				{ID: "app", Label: "app.go"},
			},
		},
		{ID: "readme", Label: "README.md"},
	}

	t.Run("keyboard navigation, expand/collapse, and single select", func(t *testing.T) {
		var tv *TreeView
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			tv = NewTreeView(ctx, TreeOptions{Nodes: nodes, Label: "Files"})
			return h.Div(
				tv.Tree(),
				h.TestID("tree"),
				h.Div(tv.Item("src"), h.TestID("item-src")),
				h.Div(tv.Item("main"), h.TestID("item-main")),
				h.Div(tv.Item("readme"), h.TestID("item-readme")),
			)
		})

		treeEl := dom.ByTestID("tree")
		if v, _ := treeEl.Attr("role"); v != "tree" {
			t.Errorf("tree role = %q, want tree", v)
		}
		srcEl := dom.ByTestID("item-src")
		if v, _ := srcEl.Attr("role"); v != "treeitem" {
			t.Errorf("src role = %q, want treeitem", v)
		}
		if v, _ := srcEl.Attr("aria-level"); v != "1" {
			t.Errorf("src aria-level = %q, want 1", v)
		}
		if v, _ := srcEl.Attr("aria-expanded"); v != "false" {
			t.Errorf("src aria-expanded = %q, want false", v)
		}
		if v, _ := dom.ByTestID("item-main").Attr("aria-level"); v != "2" {
			t.Errorf("main aria-level = %q, want 2", v)
		}

		// ArrowRight expands src; second ArrowRight moves to first child (main).
		tv.HandleKeyDown("ArrowRight")
		if !tv.Expanded("src", rx.Untracked()) {
			t.Fatal("expected src expanded after ArrowRight")
		}
		if v, _ := dom.ByTestID("item-src").Attr("aria-expanded"); v != "true" {
			t.Errorf("src aria-expanded = %q, want true", v)
		}
		tv.HandleKeyDown("ArrowRight")
		if tv.Focused().Peek() != "main" {
			t.Fatalf("focused = %q, want main", tv.Focused().Peek())
		}

		// Enter selects focused node.
		tv.HandleKeyDown("Enter")
		if !tv.Selected("main", rx.Untracked()) {
			t.Fatal("expected main selected after Enter")
		}

		// ArrowDown moves to sibling app; End moves to readme.
		tv.HandleKeyDown("ArrowDown")
		if tv.Focused().Peek() != "app" {
			t.Fatalf("focused = %q, want app", tv.Focused().Peek())
		}
		tv.HandleKeyDown("End")
		if tv.Focused().Peek() != "readme" {
			t.Fatalf("focused = %q, want readme", tv.Focused().Peek())
		}
		// Space selects readme and clears main in single-select mode.
		tv.HandleKeyDown(" ")
		if !tv.Selected("readme", rx.Untracked()) || tv.Selected("main", rx.Untracked()) {
			t.Fatal("expected only readme selected in single-select mode")
		}

		// Home moves to src; ArrowLeft collapses src.
		tv.HandleKeyDown("Home")
		if tv.Focused().Peek() != "src" {
			t.Fatalf("focused = %q, want src", tv.Focused().Peek())
		}
		tv.HandleKeyDown("ArrowLeft")
		if tv.Expanded("src", rx.Untracked()) {
			t.Fatal("expected src collapsed after ArrowLeft")
		}

		// Re-expand, focus child, ArrowLeft jumps to parent.
		tv.Toggle("src")
		tv.Focused().Set("app")
		tv.HandleKeyDown("ArrowLeft")
		if tv.Focused().Peek() != "src" {
			t.Fatalf("focused = %q, want src (parent)", tv.Focused().Peek())
		}
	})

	t.Run("multi-select toggles independently", func(t *testing.T) {
		ctx := WithContext(context.Background())
		tv := NewTreeView(ctx, TreeOptions{Nodes: nodes, MultiSelect: true})
		tv.Select("src")
		tv.Select("readme")
		if !tv.Selected("src", rx.Untracked()) || !tv.Selected("readme", rx.Untracked()) {
			t.Fatal("expected both src and readme selected in multi-select mode")
		}
		tv.Select("src")
		if tv.Selected("src", rx.Untracked()) || !tv.Selected("readme", rx.Untracked()) {
			t.Fatal("expected src deselected while readme stays selected")
		}
	})
}
