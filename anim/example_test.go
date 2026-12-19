package anim_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleNewSpringSignal() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	target := rx.New(0.0)
	spring := anim.NewSpringSignal(ctx, anim.SpringSnappy, target.Get)

	target.Set(100.0)
	for i := 0; i < 120; i++ {
		spring.Step(16)
	}

	fmt.Printf("value=%.0f settled=%v\n", spring.Peek(), spring.IsSettled(rx.Untracked()))
	// Output:
	// value=100 settled=true
}

func ExampleSpringConfig() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// When prefers-reduced-motion is active, SpringSignal snaps immediately.
	reduced := rx.New(true)
	ctx = anim.WithReducedMotion(ctx, reduced)

	target := rx.New(0.0)
	cfg := anim.SpringConfig{Stiffness: 200, Damping: 24, Mass: 1, Precision: 0.01}
	spring := anim.NewSpringSignal(ctx, cfg, target.Get)

	target.Set(50.0)
	fmt.Printf("value=%.0f settled=%v\n", spring.Peek(), spring.IsSettled(rx.Untracked()))
	// Output:
	// value=50 settled=true
}
