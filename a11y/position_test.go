//go:build !js || !wasm

package a11y

import (
	"context"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestPlacementString(t *testing.T) {
	cases := []struct {
		p    Placement
		want string
	}{
		{BottomStart, "bottom-start"},
		{Bottom, "bottom"},
		{BottomEnd, "bottom-end"},
		{TopStart, "top-start"},
		{Top, "top"},
		{TopEnd, "top-end"},
		{RightStart, "right-start"},
		{Right, "right"},
		{RightEnd, "right-end"},
		{LeftStart, "left-start"},
		{Left, "left"},
		{LeftEnd, "left-end"},
		{Placement(99), "bottom-start"},
	}
	for _, tc := range cases {
		if got := tc.p.String(); got != tc.want {
			t.Errorf("Placement(%d).String() = %q, want %q", tc.p, got, tc.want)
		}
	}
}

func TestDefaultPositionOptions(t *testing.T) {
	opts := DefaultPositionOptions()
	if opts.Placement != BottomStart {
		t.Errorf("Placement = %v, want BottomStart", opts.Placement)
	}
	if opts.Offset != 6 {
		t.Errorf("Offset = %v, want 6", opts.Offset)
	}
	if opts.Padding != 8 {
		t.Errorf("Padding = %v, want 8", opts.Padding)
	}
	if !opts.Flip {
		t.Errorf("Flip = false, want true")
	}
}

func TestComputeOverlayPositionAllPlacements(t *testing.T) {
	anchor := Rect{X: 300, Y: 300, Width: 100, Height: 40}
	popup := Rect{Width: 160, Height: 80}
	viewport := Rect{X: 0, Y: 0, Width: 1000, Height: 800}

	cases := []struct {
		name  string
		p     Placement
		wantX float64
		wantY float64
	}{
		{"bottom-start", BottomStart, 300, 346},
		{"bottom", Bottom, 270, 346},
		{"bottom-end", BottomEnd, 240, 346},
		{"top-start", TopStart, 300, 214},
		{"top", Top, 270, 214},
		{"top-end", TopEnd, 240, 214},
		{"right-start", RightStart, 406, 300},
		{"right", Right, 406, 280},
		{"right-end", RightEnd, 406, 260},
		{"left-start", LeftStart, 134, 300},
		{"left", Left, 134, 280},
		{"left-end", LeftEnd, 134, 260},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := PositionOptions{Placement: tc.p, Offset: 6, Padding: 8, Flip: true, Shift: true}
			got := ComputeOverlayPosition(anchor, popup, viewport, opts)
			if got.X != tc.wantX || got.Y != tc.wantY {
				t.Errorf("got (%v, %v), want (%v, %v)", got.X, got.Y, tc.wantX, tc.wantY)
			}
			if got.Placement != tc.p {
				t.Errorf("Placement = %v, want %v", got.Placement, tc.p)
			}
			if got.Flipped || got.Shifted {
				t.Errorf("Flipped=%v Shifted=%v, want false/false", got.Flipped, got.Shifted)
			}
		})
	}
}

func TestComputeOverlayPositionFlips(t *testing.T) {
	popup := Rect{Width: 120, Height: 100}
	viewport := Rect{X: 0, Y: 0, Width: 800, Height: 600}

	t.Run("bottom to top near viewport bottom", func(t *testing.T) {
		anchor := Rect{X: 200, Y: 520, Width: 80, Height: 30}
		opts := DefaultPositionOptions()
		got := ComputeOverlayPosition(anchor, popup, viewport, opts)
		if !got.Flipped {
			t.Fatal("expected Flipped = true")
		}
		if got.Placement != TopStart {
			t.Errorf("Placement = %v, want TopStart", got.Placement)
		}
		if got.X != 200 || got.Y != 414 {
			t.Errorf("got (%v, %v), want (200, 414)", got.X, got.Y)
		}
	})

	t.Run("top to bottom near viewport top", func(t *testing.T) {
		anchor := Rect{X: 200, Y: 40, Width: 80, Height: 30}
		opts := PositionOptions{Placement: TopStart, Offset: 6, Padding: 8, Flip: true}
		got := ComputeOverlayPosition(anchor, popup, viewport, opts)
		if !got.Flipped {
			t.Fatal("expected Flipped = true")
		}
		if got.Placement != BottomStart {
			t.Errorf("Placement = %v, want BottomStart", got.Placement)
		}
		if got.X != 200 || got.Y != 76 {
			t.Errorf("got (%v, %v), want (200, 76)", got.X, got.Y)
		}
	})

	t.Run("right to left near viewport right", func(t *testing.T) {
		anchor := Rect{X: 700, Y: 200, Width: 60, Height: 40}
		opts := PositionOptions{Placement: Right, Offset: 6, Padding: 8, Flip: true}
		got := ComputeOverlayPosition(anchor, popup, viewport, opts)
		if !got.Flipped {
			t.Fatal("expected Flipped = true")
		}
		if got.Placement != Left {
			t.Errorf("Placement = %v, want Left", got.Placement)
		}
		if got.X != 574 || got.Y != 170 {
			t.Errorf("got (%v, %v), want (574, 170)", got.X, got.Y)
		}
	})

	t.Run("does not flip when disabled", func(t *testing.T) {
		anchor := Rect{X: 200, Y: 520, Width: 80, Height: 30}
		opts := PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Flip: false}
		got := ComputeOverlayPosition(anchor, popup, viewport, opts)
		if got.Flipped {
			t.Fatal("expected Flipped = false when Flip disabled")
		}
		if got.Placement != BottomStart {
			t.Errorf("Placement = %v, want BottomStart", got.Placement)
		}
	})

	t.Run("does not flip when opposite overflows more", func(t *testing.T) {
		anchor := Rect{X: 200, Y: 20, Width: 80, Height: 30}
		tinyVP := Rect{X: 0, Y: 0, Width: 400, Height: 120}
		opts := PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Flip: true}
		got := ComputeOverlayPosition(anchor, popup, tinyVP, opts)
		// Bottom overflow = (56+100)-112 = 44; Top overflow = 8-(20-106) = 94.
		if got.Flipped {
			t.Fatalf("expected Flipped = false when opposite overflows worse, got %+v", got)
		}
	})
}

func TestComputeOverlayPositionShiftClamping(t *testing.T) {
	viewport := Rect{X: 0, Y: 0, Width: 400, Height: 300}
	popup := Rect{Width: 150, Height: 100}

	t.Run("clamp right edge on vertical placement", func(t *testing.T) {
		anchor := Rect{X: 350, Y: 40, Width: 30, Height: 20}
		opts := PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Shift: true}
		got := ComputeOverlayPosition(anchor, popup, viewport, opts)
		if !got.Shifted {
			t.Fatal("expected Shifted = true")
		}
		if got.X != 242 {
			t.Errorf("X = %v, want 242", got.X)
		}
	})

	t.Run("clamp left edge on vertical placement", func(t *testing.T) {
		anchor := Rect{X: -20, Y: 40, Width: 30, Height: 20}
		opts := PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Shift: true}
		got := ComputeOverlayPosition(anchor, popup, viewport, opts)
		if !got.Shifted {
			t.Fatal("expected Shifted = true")
		}
		if got.X != 8 {
			t.Errorf("X = %v, want 8", got.X)
		}
	})

	t.Run("clamp bottom edge on horizontal placement", func(t *testing.T) {
		anchor := Rect{X: 40, Y: 250, Width: 30, Height: 20}
		opts := PositionOptions{Placement: RightStart, Offset: 6, Padding: 8, Shift: true}
		got := ComputeOverlayPosition(anchor, popup, viewport, opts)
		if !got.Shifted {
			t.Fatal("expected Shifted = true")
		}
		if got.Y != 192 {
			t.Errorf("Y = %v, want 192", got.Y)
		}
	})

	t.Run("clamp top edge on horizontal placement", func(t *testing.T) {
		anchor := Rect{X: 40, Y: -10, Width: 30, Height: 20}
		opts := PositionOptions{Placement: RightStart, Offset: 6, Padding: 8, Shift: true}
		got := ComputeOverlayPosition(anchor, popup, viewport, opts)
		if !got.Shifted {
			t.Fatal("expected Shifted = true")
		}
		if got.Y != 8 {
			t.Errorf("Y = %v, want 8", got.Y)
		}
	})
}

func TestPositionOverlayNativeAndStrictCSPStyle(t *testing.T) {
	ctx := WithContext(context.Background())
	anchor := &h.ElRef{}
	popup := &h.ElRef{}
	ov := PositionOverlay(ctx, anchor, popup, DefaultPositionOptions())

	if ov.X(rx.Untracked()) != 0 || ov.Y(rx.Untracked()) != 6 {
		t.Errorf("initial pos = (%v, %v), want (0, 6)", ov.X(rx.Untracked()), ov.Y(rx.Untracked()))
	}
	if ov.Placement(rx.Untracked()) != BottomStart {
		t.Errorf("initial placement = %v, want BottomStart", ov.Placement(rx.Untracked()))
	}
	ov.Update() // safe no-op on native

	styleItem := ov.Style()
	if styleItem == nil {
		t.Fatal("expected non-nil Style() item")
	}

	el := h.Div(styleItem).(*view.ElementNode)
	var (
		hasStaticStyle bool
		hasVarX        bool
		hasVarY        bool
		foundTransform bool
	)
	var walk func(items []h.Item)
	walk = func(items []h.Item) {
		for _, item := range items {
			switch it := item.(type) {
			case view.Attr:
				if strings.EqualFold(it.Name, "style") {
					t.Fatalf("Strict CSP violation: emitted raw inline style attr %q=%q", it.Name, it.Value)
				}
			case view.DynamicAttr:
				if strings.EqualFold(it.Name, "style") {
					t.Fatalf("Strict CSP violation: emitted dynamic inline style attr %q", it.Name)
				}
			case view.DynamicStyleItem:
				t.Fatalf("Strict CSP violation: emitted DynamicStyleItem")
			case view.StyleItem:
				hasStaticStyle = true
				for _, entry := range it.StyleEntries() {
					if strings.Contains(entry.CSS, "left:var(--fw-ov-x)") && strings.Contains(entry.CSS, "top:var(--fw-ov-y)") && !strings.Contains(entry.CSS, "transform") {
						foundTransform = true
					}
				}
			case view.DynamicCSSVarItem:
				gotVal := it.Eval(rx.Untracked())
				if it.VarName == "--fw-ov-x" && gotVal == "0px" {
					hasVarX = true
				}
				if it.VarName == "--fw-ov-y" && gotVal == "6px" {
					hasVarY = true
				}
			case view.ItemGroup:
				walk(it.Items)
			}
		}
	}
	walk(el.Items)

	if !hasStaticStyle {
		t.Error("expected compiled static CSS style item")
	}
	if !foundTransform {
		t.Error("expected a compiled rule placing the popup with left and top from --fw-ov-x/--fw-ov-y and no transform, which would be scaled by an anim.Scale entrance")
	}
	if !hasVarX || !hasVarY {
		t.Errorf("expected reactive CSS vars --fw-ov-x=0px and --fw-ov-y=6px (got x=%v y=%v)", hasVarX, hasVarY)
	}
}

func TestComboboxPanelPortalUsesExternalTarget(t *testing.T) {
	ctx := WithContext(context.Background())
	c := NewCombobox(ctx, ComboboxOptions{Options: []ComboboxOption{{Label: "alpha"}}})
	node := c.PanelPortal("#overlay-root", nil)
	portal, ok := node.(*view.PortalNode)
	if !ok {
		t.Fatalf("got %T, want *view.PortalNode", node)
	}
	if portal.TargetSelector != "#overlay-root" {
		t.Errorf("target = %q, want %q", portal.TargetSelector, "#overlay-root")
	}
}

func TestContainingBlockToLocal(t *testing.T) {
	tests := []struct {
		name  string
		cb    containingBlock
		pos   OverlayPosition
		wantX float64
		wantY float64
	}{
		{
			name:  "zero value keeps viewport coords",
			pos:   OverlayPosition{X: 200, Y: 150},
			wantX: 200,
			wantY: 150,
		},
		{
			name:  "translated ancestor offsets the fixed origin",
			cb:    containingBlock{X: 100, Y: 50, Scale: 1},
			pos:   OverlayPosition{X: 300, Y: 200},
			wantX: 200,
			wantY: 150,
		},
		{
			name:  "scaled ancestor divides viewport distances by its scale",
			cb:    containingBlock{X: 100, Y: 50, Scale: 0.5},
			pos:   OverlayPosition{X: 300, Y: 150},
			wantX: 400,
			wantY: 200,
		},
		{
			name:  "popup margins are taken off",
			cb:    containingBlock{X: 100, Y: 50, Scale: 0.5, MarginLeft: 4, MarginTop: 16},
			pos:   OverlayPosition{X: 300, Y: 150},
			wantX: 396,
			wantY: 184,
		},
		{
			name:  "negative scale is treated as no scale",
			cb:    containingBlock{X: 10, Y: 10, Scale: -1},
			pos:   OverlayPosition{X: 30, Y: 40},
			wantX: 20,
			wantY: 30,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.cb.toLocal(tc.pos)
			if got.X != tc.wantX || got.Y != tc.wantY {
				t.Errorf("got (%v, %v), want (%v, %v)", got.X, got.Y, tc.wantX, tc.wantY)
			}
		})
	}
}

func TestMirrorPlacement(t *testing.T) {
	cases := []struct {
		p, want Placement
	}{
		{BottomStart, BottomEnd}, {BottomEnd, BottomStart}, {Bottom, Bottom},
		{TopStart, TopEnd}, {TopEnd, TopStart}, {Top, Top},
		{RightStart, LeftStart}, {Right, Left}, {RightEnd, LeftEnd},
		{LeftStart, RightStart}, {Left, Right}, {LeftEnd, RightEnd},
	}
	for _, tc := range cases {
		t.Run(tc.p.String(), func(t *testing.T) {
			if got := MirrorPlacement(tc.p); got != tc.want {
				t.Errorf("MirrorPlacement(%v) = %v, want %v", tc.p, got, tc.want)
			}
			if got := MirrorPlacement(MirrorPlacement(tc.p)); got != tc.p {
				t.Errorf("MirrorPlacement twice = %v, want %v", got, tc.p)
			}
		})
	}
}

func TestResolvePlacementAndRTLCoordinates(t *testing.T) {
	anchor := Rect{X: 300, Y: 100, Width: 100, Height: 40}
	popup := Rect{Width: 160, Height: 80}
	viewport := Rect{Width: 1000, Height: 800}
	cases := []struct {
		name  string
		opts  PositionOptions
		rtl   bool
		wantX float64
	}{
		{"physical left-to-right", PositionOptions{Placement: BottomStart, Offset: 8}, false, 300},
		{"physical ignores right-to-left", PositionOptions{Placement: BottomStart, Offset: 8}, true, 300},
		{"logical left-to-right", PositionOptions{Placement: BottomStart, Offset: 8, Logical: true}, false, 300},
		{"logical right-to-left aligns popup's right edge to the anchor's", PositionOptions{Placement: BottomStart, Offset: 8, Logical: true}, true, 240},
		{"logical right-to-left end placement", PositionOptions{Placement: BottomEnd, Offset: 8, Logical: true}, true, 300},
		{"logical right-to-left side placement swaps sides", PositionOptions{Placement: RightStart, Offset: 8, Logical: true}, true, 300 - 160 - 8},
		{"logical invalid placement stays valid", PositionOptions{Placement: Placement(99), Offset: 8, Logical: true}, true, 240},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pos := ComputeOverlayPosition(anchor, popup, viewport, resolvePlacement(tc.opts, tc.rtl))
			if pos.X != tc.wantX {
				t.Errorf("X = %v, want %v", pos.X, tc.wantX)
			}
		})
	}
}

func TestPositionOverlayStyleZIndex(t *testing.T) {
	cases := []struct {
		name   string
		zIndex int
		want   bool
	}{
		{"unset leaves stacking to the page", 0, false},
		{"negative is ignored", -3, false},
		{"positive raises the popup", 40, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithContext(context.Background())
			ov := PositionOverlay(ctx, &h.ElRef{}, &h.ElRef{}, PositionOptions{Offset: 4, ZIndex: tc.zIndex})
			el := h.Div(ov.Style()).(*view.ElementNode)
			var got bool
			var walk func(items []h.Item)
			walk = func(items []h.Item) {
				for _, item := range items {
					switch it := item.(type) {
					case view.StyleItem:
						for _, entry := range it.StyleEntries() {
							if strings.Contains(entry.CSS, "z-index:"+strconv.Itoa(tc.zIndex)) {
								got = true
							}
						}
					case view.ItemGroup:
						walk(it.Items)
					}
				}
			}
			walk(el.Items)
			if got != tc.want {
				t.Errorf("z-index %d emitted = %v, want %v", tc.zIndex, got, tc.want)
			}
		})
	}
}

func TestComputeOverlayPositionInset(t *testing.T) {
	viewport := Rect{X: 0, Y: 0, Width: 800, Height: 600}
	popup := Rect{Width: 140, Height: 100}

	cases := []struct {
		name        string
		anchor      Rect
		opts        PositionOptions
		wantX       float64
		wantY       float64
		wantPlace   Placement
		wantFlipped bool
		wantShifted bool
	}{
		{
			name:        "zero inset matches padding only",
			anchor:      Rect{X: 200, Y: 480, Width: 80, Height: 30},
			opts:        PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Flip: true, Shift: true},
			wantX:       200,
			wantY:       374,
			wantPlace:   TopStart,
			wantFlipped: true,
		},
		{
			name:        "bottom inset flips popup upward above fixed bottom bar",
			anchor:      Rect{X: 200, Y: 430, Width: 80, Height: 30},
			opts:        PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Inset: EdgeInset{Bottom: 64}, Flip: true, Shift: true},
			wantX:       200,
			wantY:       324,
			wantPlace:   TopStart,
			wantFlipped: true,
		},
		{
			name:        "without bottom inset popup fits below anchor",
			anchor:      Rect{X: 200, Y: 430, Width: 80, Height: 30},
			opts:        PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Flip: true, Shift: true},
			wantX:       200,
			wantY:       466,
			wantPlace:   BottomStart,
			wantFlipped: false,
		},
		{
			name:        "top inset flips top popup downward",
			anchor:      Rect{X: 200, Y: 150, Width: 80, Height: 30},
			opts:        PositionOptions{Placement: TopStart, Offset: 6, Padding: 8, Inset: EdgeInset{Top: 60}, Flip: true, Shift: true},
			wantX:       200,
			wantY:       186,
			wantPlace:   BottomStart,
			wantFlipped: true,
		},
		{
			name:        "left inset clamps vertical popup shift",
			anchor:      Rect{X: 10, Y: 100, Width: 40, Height: 30},
			opts:        PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Inset: EdgeInset{Left: 40}, Shift: true},
			wantX:       48,
			wantY:       136,
			wantPlace:   BottomStart,
			wantShifted: true,
		},
		{
			name:        "right inset clamps vertical popup shift",
			anchor:      Rect{X: 660, Y: 100, Width: 40, Height: 30},
			opts:        PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Inset: EdgeInset{Right: 50}, Shift: true},
			wantX:       602,
			wantY:       136,
			wantPlace:   BottomStart,
			wantShifted: true,
		},
		{
			name:        "top inset clamps horizontal popup shift",
			anchor:      Rect{X: 100, Y: 20, Width: 40, Height: 30},
			opts:        PositionOptions{Placement: RightStart, Offset: 6, Padding: 8, Inset: EdgeInset{Top: 50}, Shift: true},
			wantX:       146,
			wantY:       58,
			wantPlace:   RightStart,
			wantShifted: true,
		},
		{
			name:        "bottom inset clamps horizontal popup shift",
			anchor:      Rect{X: 100, Y: 460, Width: 40, Height: 30},
			opts:        PositionOptions{Placement: RightStart, Offset: 6, Padding: 8, Inset: EdgeInset{Bottom: 60}, Shift: true},
			wantX:       146,
			wantY:       432,
			wantPlace:   RightStart,
			wantShifted: true,
		},
		{
			name:        "negative inset treated as zero",
			anchor:      Rect{X: 660, Y: 100, Width: 40, Height: 30},
			opts:        PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Inset: EdgeInset{Right: -20, Bottom: -50}, Shift: true, Flip: true},
			wantX:       652,
			wantY:       136,
			wantPlace:   BottomStart,
			wantShifted: true,
		},
		{
			name:        "NaN inset treated as zero",
			anchor:      Rect{X: 660, Y: 100, Width: 40, Height: 30},
			opts:        PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Inset: EdgeInset{Top: math.NaN(), Right: math.NaN(), Bottom: math.NaN(), Left: math.NaN()}, Shift: true, Flip: true},
			wantX:       652,
			wantY:       136,
			wantPlace:   BottomStart,
			wantShifted: true,
		},
		{
			name:        "positive and negative Inf inset treated as zero",
			anchor:      Rect{X: 660, Y: 100, Width: 40, Height: 30},
			opts:        PositionOptions{Placement: BottomStart, Offset: 6, Padding: 8, Inset: EdgeInset{Top: math.Inf(1), Right: math.Inf(-1), Bottom: math.Inf(1), Left: math.Inf(-1)}, Shift: true, Flip: true},
			wantX:       652,
			wantY:       136,
			wantPlace:   BottomStart,
			wantShifted: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeOverlayPosition(tc.anchor, popup, viewport, tc.opts)
			if got.X != tc.wantX || got.Y != tc.wantY {
				t.Errorf("pos = (%v, %v), want (%v, %v)", got.X, got.Y, tc.wantX, tc.wantY)
			}
			if got.Placement != tc.wantPlace {
				t.Errorf("Placement = %v, want %v", got.Placement, tc.wantPlace)
			}
			if got.Flipped != tc.wantFlipped {
				t.Errorf("Flipped = %v, want %v", got.Flipped, tc.wantFlipped)
			}
			if got.Shifted != tc.wantShifted {
				t.Errorf("Shifted = %v, want %v", got.Shifted, tc.wantShifted)
			}
		})
	}
}
