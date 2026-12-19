//go:build !js || !wasm

package motion

import (
	"context"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

func TestSpringConvergenceAndReducedMotion(t *testing.T) {
	t.Run("spring converges deterministically to target", func(t *testing.T) {
		env := testkit.New(t)
		target := rx.New(0.0)
		spring := anim.NewSpringSignal(env.Ctx(), anim.SpringDefault, target.Get)

		if got := spring.Peek(); got != 0 {
			t.Fatalf("initial spring pos: got %v, want 0", got)
		}

		target.Set(240.0)
		env.Flush()

		for i := 0; i < 120; i++ {
			spring.Step(16.0)
		}

		if got := spring.Peek(); math.Abs(got-240.0) > 0.05 {
			t.Fatalf("converged spring pos: got %v, want ~240.0", got)
		}
		if !spring.IsSettled(rx.Untracked()) {
			t.Fatalf("spring settled: got false, want true")
		}
		env.AssertNoLeaks()
	})

	t.Run("reduced motion snaps immediately", func(t *testing.T) {
		env := testkit.New(t)
		env.SetReducedMotion(true)

		target := rx.New(10.0)
		spring := anim.NewSpringSignal(env.Ctx(), anim.SpringBouncy, target.Get)

		target.Set(320.0)
		env.Flush()

		if got := spring.Peek(); got != 320.0 {
			t.Fatalf("reduced-motion spring pos: got %v, want 320.0", got)
		}
		if !spring.IsSettled(rx.Untracked()) {
			t.Fatalf("reduced-motion spring settled: got false, want true")
		}
		env.AssertNoLeaks()
	})
}

func TestPresenceEnterExit(t *testing.T) {
	open := rx.New(false)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Div(
			anim.Presence(
				open.Get,
				anim.Transition{
					Enter:    []anim.Keyframe{{"opacity": "0"}, {"opacity": "1"}},
					Exit:     []anim.Keyframe{{"opacity": "1"}, {"opacity": "0"}},
					Duration: 200 * time.Millisecond,
				},
				func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
					return h.Div(
						h.TestID("presence-panel"),
						h.Text(func(tr *rx.Track) string {
							return phase.Get(tr).String()
						}),
					)
				},
			),
		)
	})

	if strings.Contains(dom.HTML(), `data-testid="presence-panel"`) {
		t.Fatalf("initial Presence HTML should not contain panel: %s", dom.HTML())
	}

	open.Set(true)
	dom.Flush()
	if !strings.Contains(dom.HTML(), `data-testid="presence-panel"`) {
		t.Fatalf("open Presence HTML missing panel: %s", dom.HTML())
	}
	if !strings.Contains(dom.HTML(), "entering") && !strings.Contains(dom.HTML(), "entered") {
		t.Fatalf("open Presence phase unexpected: %s", dom.HTML())
	}

	open.Set(false)
	dom.Flush()
	htmlAfterClose := dom.HTML()
	if !strings.Contains(htmlAfterClose, "exiting") {
		t.Fatalf("exiting Presence HTML should show exiting phase: %s", htmlAfterClose)
	}
	if !strings.Contains(htmlAfterClose, `aria-hidden="true"`) || !strings.Contains(htmlAfterClose, "inert") {
		t.Fatalf("exiting Presence HTML should set inert and aria-hidden=true: %s", htmlAfterClose)
	}

	// Mid-exit reversal back to entering without unmounting.
	open.Set(true)
	dom.Flush()
	if !strings.Contains(dom.HTML(), "entering") {
		t.Fatalf("reversed Presence HTML should return to entering: %s", dom.HTML())
	}
}

func TestVirtualComputeRange10k(t *testing.T) {
	tests := []struct {
		name           string
		scrollTop      float64
		viewportHeight float64
		itemHeight     float64
		totalCount     int
		overscan       int
		want           virtual.Range
	}{
		{
			name:           "top of 10k list",
			scrollTop:      0,
			viewportHeight: 352,
			itemHeight:     44,
			totalCount:     10_000,
			overscan:       6,
			want:           virtual.Range{Start: 0, End: 14, OffsetTop: 0, TotalHeight: 440_000},
		},
		{
			name:           "middle of 10k list",
			scrollTop:      220_000,
			viewportHeight: 352,
			itemHeight:     44,
			totalCount:     10_000,
			overscan:       6,
			want:           virtual.Range{Start: 4994, End: 5014, OffsetTop: 219_736, TotalHeight: 440_000},
		},
		{
			name:           "bottom of 10k list clamped",
			scrollTop:      439_648,
			viewportHeight: 352,
			itemHeight:     44,
			totalCount:     10_000,
			overscan:       6,
			want:           virtual.Range{Start: 9986, End: 10_000, OffsetTop: 439_384, TotalHeight: 440_000},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := virtual.ComputeRange(tc.scrollTop, tc.viewportHeight, tc.itemHeight, tc.totalCount, tc.overscan)
			if got != tc.want {
				t.Fatalf("ComputeRange: got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSSRRendering(t *testing.T) {
	a := NewApp()
	res := testkit.RenderSSR(t, a, "/")

	if res.Status != http.StatusOK {
		t.Fatalf("SSR status: got %d, want %d", res.Status, http.StatusOK)
	}
	if !strings.Contains(res.Title, "Stateful GPU Animations") {
		t.Fatalf("SSR title: got %q, want Stateful GPU Animations", res.Title)
	}
	if !strings.Contains(res.HTML, "Stateful GPU Animations, ForFLIP") {
		t.Fatalf("SSR HTML missing showcase heading")
	}
	if !strings.Contains(res.HTML, "--spring-x") {
		t.Fatalf("SSR HTML missing css.BindPx --spring-x variable")
	}
	if !strings.Contains(res.HTML, `data-testid="flip-card"`) {
		t.Fatalf("SSR HTML missing ForFLIP cards")
	}
	if got := strings.Count(res.HTML, `data-testid="virtual-row"`); got == 0 || got > 30 {
		t.Fatalf("SSR virtualized row count: got %d, want windowed (1..30)", got)
	}
}

func BenchmarkVirtual10kScroll(b *testing.B) {
	b.ReportAllocs()
	const maxScroll = 10_000*44.0 - 352.0
	var sink virtual.Range
	for i := 0; b.Loop(); i++ {
		scrollTop := float64((i * 137) % int(maxScroll))
		sink = virtual.ComputeRange(scrollTop, 352.0, 44.0, 10_000, 6)
	}
	_ = sink
}

func BenchmarkSpringStep(b *testing.B) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	target := rx.New(0.0)
	spring := anim.NewSpringSignal(ctx, anim.SpringDefault, target.Get)

	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if i%60 == 0 {
			if target.Peek() == 0 {
				target.Set(240.0)
			} else {
				target.Set(0.0)
			}
		}
		spring.Step(16.0)
	}
}
