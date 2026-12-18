package anim

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestPresetsKeyframesAndOptions(t *testing.T) {
	fade := Fade()
	if fade.Duration != defaultPresetDuration || fade.Easing != defaultPresetEasing {
		t.Fatalf("Fade defaults mismatch: %+v", fade)
	}
	if len(fade.Enter) != 2 || fade.Enter[0]["opacity"] != "0" || fade.Enter[1]["opacity"] != "1" {
		t.Fatalf("Fade.Enter mismatch: %+v", fade.Enter)
	}
	if len(fade.Exit) != 2 || fade.Exit[0]["opacity"] != "1" || fade.Exit[1]["opacity"] != "0" {
		t.Fatalf("Fade.Exit mismatch: %+v", fade.Exit)
	}

	custom := Fade(WithDuration(350*time.Millisecond), WithEasing("ease-in"), WithDistance(-5))
	if custom.Duration != 350*time.Millisecond || custom.Easing != "ease-in" {
		t.Fatalf("Fade custom options mismatch: %+v", custom)
	}
	// Non-positive duration / empty easing are ignored.
	ignored := Fade(WithDuration(0), WithEasing(""))
	if ignored.Duration != defaultPresetDuration || ignored.Easing != defaultPresetEasing {
		t.Fatalf("invalid preset options should be ignored: %+v", ignored)
	}

	cases := []struct {
		dir      SlideDirection
		wantFrom string
		wantTo   string
	}{
		{SlideUp, "translateY(24px)", "translateY(0px)"},
		{SlideDown, "translateY(-24px)", "translateY(0px)"},
		{SlideLeft, "translateX(24px)", "translateX(0px)"},
		{SlideRight, "translateX(-24px)", "translateX(0px)"},
	}
	for _, tc := range cases {
		tr := Slide(tc.dir, WithDistance(24))
		if tr.Enter[0]["transform"] != tc.wantFrom || tr.Enter[1]["transform"] != tc.wantTo {
			t.Fatalf("Slide(%d) enter=%+v, want %q -> %q", tc.dir, tr.Enter, tc.wantFrom, tc.wantTo)
		}
		if tr.Exit[0]["transform"] != tc.wantTo || tr.Exit[1]["transform"] != tc.wantFrom {
			t.Fatalf("Slide(%d) exit=%+v, want %q -> %q", tc.dir, tr.Exit, tc.wantTo, tc.wantFrom)
		}
	}

	sc := Scale(WithDuration(120 * time.Millisecond))
	if sc.Duration != 120*time.Millisecond {
		t.Fatalf("Scale duration=%v, want 120ms", sc.Duration)
	}
	if sc.Enter[0]["transform"] != "scale(0.95)" || sc.Enter[1]["transform"] != "scale(1)" {
		t.Fatalf("Scale.Enter mismatch: %+v", sc.Enter)
	}

	colDefault := Collapse()
	if colDefault.Enter[0]["maxHeight"] != "0px" || colDefault.Enter[1]["maxHeight"] != defaultCollapseHeight {
		t.Fatalf("Collapse default Enter mismatch: %+v", colDefault.Enter)
	}
	colCustom := Collapse(WithDistance(320))
	if colCustom.Enter[1]["maxHeight"] != "320px" || colCustom.Exit[0]["maxHeight"] != "320px" {
		t.Fatalf("Collapse custom maxHeight mismatch: enter=%+v exit=%+v", colCustom.Enter, colCustom.Exit)
	}
}

func TestIfAndIfInOut(t *testing.T) {
	if If(nil, Fade(), func(context.Context) h.Node { return h.T("x") }) != h.None() {
		t.Fatal("If(nil, ...) must return h.None()")
	}
	if If(rx.New(true).Get, Fade(), nil) != h.None() {
		t.Fatal("If(..., nil) must return h.None()")
	}
	if IfInOut(nil, Fade(), Scale(), func(context.Context) h.Node { return h.T("x") }) != h.None() {
		t.Fatal("IfInOut(nil, ...) must return h.None()")
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	show := rx.New(false)
	node := If(show.Get, Fade(), func(context.Context) h.Node {
		return h.Div(h.T("toast"))
	})
	cond, ok := node.(*view.CondNode)
	if !ok {
		t.Fatalf("If returned %T, want *view.CondNode", node)
	}
	if cond.When(rx.Untracked()) {
		t.Fatal("initial When should be false")
	}

	show.Set(true)
	if !cond.When(rx.Untracked()) {
		t.Fatal("after show=true When should be true")
	}
	rendered := cond.Then(ctx).(*view.ElementNode)
	for _, it := range rendered.Items {
		if mh, ok := it.(view.MountHook); ok {
			mh.Fn(ctx, newMockElHandle(view.Rect{Width: 100, Height: 40}))
		}
	}

	// IfInOut falls back to exit Duration/Easing when enter omits them and respects ReducedMotion.
	reduced := rx.New(true)
	rmCtx := WithReducedMotion(ctx, reduced)
	show2 := rx.New(true)
	enterTr := Transition{Enter: []Keyframe{{"opacity": "0"}, {"opacity": "1"}}}
	exitTr := Scale(WithDuration(180*time.Millisecond), WithEasing("linear"))
	ioCond := IfInOut(show2.Get, enterTr, exitTr, func(context.Context) h.Node {
		return h.Div(h.T("panel"))
	}).(*view.CondNode)

	if !ioCond.When(rx.Untracked()) {
		t.Fatal("IfInOut initial When should be true")
	}
	ioEl := ioCond.Then(rmCtx).(*view.ElementNode)
	for _, it := range ioEl.Items {
		if mh, ok := it.(view.MountHook); ok {
			mh.Fn(rmCtx, newMockElHandle(view.Rect{Width: 50, Height: 50}))
		}
	}

	// Under reduced motion, exit unmounts immediately.
	show2.Set(false)
	if ioCond.When(rx.Untracked()) {
		t.Fatal("IfInOut under reduced motion should unmount immediately on exit")
	}
}
