package anim

import (
	"context"
	"math"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

type mockElHandle struct {
	mu        sync.Mutex
	rect      view.Rect
	connected bool
	popped    bool
	popRect   view.Rect
	rectReads int
	attrs     map[string]string
}

func newMockElHandle(rect view.Rect) *mockElHandle {
	return &mockElHandle{
		rect:      rect,
		connected: true,
	}
}

func (m *mockElHandle) Focus()                         {}
func (m *mockElHandle) Blur()                          {}
func (m *mockElHandle) ScrollIntoView(view.ScrollOpts) {}
func (m *mockElHandle) ShowModal()                     {}
func (m *mockElHandle) Close()                         {}
func (m *mockElHandle) Select()                        {}
func (m *mockElHandle) RawJS() (any, bool)             { return nil, false }

func (m *mockElHandle) BoundingRect() view.Rect {
	m.mu.Lock()
	m.rectReads++
	r := m.rect
	m.mu.Unlock()
	return r
}

func (m *mockElHandle) IsConnected() bool {
	m.mu.Lock()
	c := m.connected
	m.mu.Unlock()
	return c
}

func (m *mockElHandle) SetRect(r view.Rect) {
	m.mu.Lock()
	m.rect = r
	m.mu.Unlock()
}

func (m *mockElHandle) SetAttr(name, value string) {
	m.mu.Lock()
	if m.attrs == nil {
		m.attrs = make(map[string]string)
	}
	m.attrs[name] = value
	m.mu.Unlock()
}

func (m *mockElHandle) attr(name string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.attrs[name]
	return v, ok
}

func (m *mockElHandle) SetPopLayout(r view.Rect) {
	m.mu.Lock()
	m.popped = true
	m.popRect = r
	m.mu.Unlock()
}

func TestMotionPreference(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// Default on native is false.
	pref := MotionPreference(ctx)
	if got := pref(rx.Untracked()); got != false {
		t.Fatalf("MotionPreference default: got %v, want false", got)
	}

	// Nil override is a no-op.
	ctxNil := WithReducedMotion(ctx, nil)
	if got := MotionPreference(ctxNil)(rx.Untracked()); got != false {
		t.Fatalf("MotionPreference nil override: got %v, want false", got)
	}

	// Reactive override via WithReducedMotion.
	reducedSig := rx.New(true)
	ctxReduced := WithReducedMotion(ctx, reducedSig)
	prefReduced := MotionPreference(ctxReduced)

	var observed bool
	rx.WatchSync(ctxReduced, func(tr *rx.Track) {
		observed = prefReduced(tr)
	})
	if !observed {
		t.Fatalf("MotionPreference override initial: got %v, want true", observed)
	}

	reducedSig.Set(false)
	if observed {
		t.Fatalf("MotionPreference override after Set(false): got %v, want false", observed)
	}
}

func TestSpringSignalConvergenceAndStep(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// WithFrameScheduler(ctx, nil) is a safe no-op.
	ctx = WithFrameScheduler(ctx, nil)

	// Negative/zero config fields normalize to defaults.
	norm := normalizeSpringConfig(SpringConfig{Stiffness: -1, Damping: -1, Mass: 0, Precision: 0})
	if norm != SpringDefault {
		t.Fatalf("normalizeSpringConfig: got %+v, want %+v", norm, SpringDefault)
	}

	target := rx.New(0.0)
	spring := NewSpringSignal(ctx, SpringDefault, target.Get)

	var trackedVal float64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		trackedVal = spring.Get(tr)
	})
	if trackedVal != 0 {
		t.Fatalf("initial Get: got %v, want 0", trackedVal)
	}
	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("initial Settled: got false, want true")
	}

	// Move target to 100 and step deterministically via SpringSignal.Step.
	target.Set(100.0)
	if spring.IsSettled(rx.Untracked()) {
		t.Fatalf("after target change Settled: got true, want false")
	}

	for i := 0; i < 300 && !spring.IsSettled(rx.Untracked()); i++ {
		spring.Step(16.67)
	}

	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("spring did not settle within 300 frames (pos=%v)", spring.Peek())
	}
	if trackedVal != 100.0 {
		t.Fatalf("settled Get: got %v, want 100.0", trackedVal)
	}

	// Small target change within precision settles immediately.
	target.Set(100.001)
	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("tiny target change within precision should stay settled")
	}
}

func TestSpringSignalDeltaClamping(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	t1 := rx.New(0.0)
	s1 := NewSpringSignal(ctx, SpringConfig{}, t1.Get)
	t2 := rx.New(0.0)
	s2 := NewSpringSignal(ctx, SpringSnappy, t2.Get)

	t1.Set(100.0)
	t2.Set(100.0)

	// dt > 50ms must clamp to 50ms and never explode.
	s1.Step(5000.0)
	s1Again := NewSpringSignal(ctx, SpringDefault, rx.New(0.0).Get)
	s1Again.onTargetChange(100.0, false)
	s1Again.Step(50.0)

	if math.Abs(s1.Peek()-s1Again.Peek()) > 1e-9 {
		t.Fatalf("Step(5000) did not clamp to 50ms: got %v, want %v", s1.Peek(), s1Again.Peek())
	}
	if s1.Peek() <= 0 || s1.Peek() > 200 {
		t.Fatalf("clamped step exploded: got %v", s1.Peek())
	}

	// Non-positive dt is a no-op.
	before := s2.Peek()
	s2.Step(0)
	s2.Step(-10)
	if s2.Peek() != before {
		t.Fatalf("Step(<=0) changed position: got %v, want %v", s2.Peek(), before)
	}
}

func TestSpringSignalSetVelocitySnapAndDispose(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	sched := graphics.NewFrameScheduler()
	ctx = WithFrameScheduler(ctx, sched)

	target := rx.New(50.0)
	spring := NewSpringSignal(ctx, SpringBouncy, target.Get)

	// Inject velocity.
	spring.SetVelocity(200.0)
	if spring.IsSettled(rx.Untracked()) {
		t.Fatalf("after SetVelocity Settled: got true, want false")
	}
	if got := sched.ActiveCount(); got != 1 {
		t.Fatalf("after SetVelocity ActiveCount: got %d, want 1", got)
	}
	spring.Step(16.67)
	if spring.Peek() <= 50.0 {
		t.Fatalf("after positive SetVelocity + Step, pos should be > 50, got %v", spring.Peek())
	}

	// Snap immediately settles and unsubscribes.
	spring.Snap(75.0)
	if got := spring.Peek(); got != 75.0 {
		t.Fatalf("after Snap(75) Peek: got %v, want 75", got)
	}
	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("after Snap Settled: got false, want true")
	}
	if got := sched.ActiveCount(); got != 0 {
		t.Fatalf("after Snap ActiveCount: got %d, want 0", got)
	}

	// Dispose mid-flight unsubscribes synchronously.
	spring.SetVelocity(100.0)
	if got := sched.ActiveCount(); got != 1 {
		t.Fatalf("before Dispose ActiveCount: got %d, want 1", got)
	}
	owner.Dispose()
	if got := sched.ActiveCount(); got != 0 {
		t.Fatalf("after Dispose ActiveCount: got %d, want 0", got)
	}
}

func TestSpringSignalReducedMotion(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sched := graphics.NewFrameScheduler()
	ctx = WithFrameScheduler(ctx, sched)

	reduced := rx.New(false)
	ctx = WithReducedMotion(ctx, reduced)

	target := rx.New(0.0)
	spring := NewSpringSignal(ctx, SpringGentle, target.Get)

	// Start moving, then enable reduced motion mid-flight.
	target.Set(100.0)
	spring.Step(16.67)
	if spring.IsSettled(rx.Untracked()) {
		t.Fatalf("expected unsettled mid-flight")
	}

	reduced.Set(true)
	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("expected immediate settle when reduced motion enabled")
	}
	if got := spring.Peek(); got != 100.0 {
		t.Fatalf("expected immediate snap to 100, got %v", got)
	}
	if got := sched.ActiveCount(); got != 0 {
		t.Fatalf("expected 0 active subscribers under reduced motion, got %d", got)
	}

	// Subsequent target changes snap immediately.
	target.Set(250.0)
	if got := spring.Peek(); got != 250.0 {
		t.Fatalf("expected instant snap to 250, got %v", got)
	}
	spring.SetVelocity(500.0)
	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("SetVelocity under reduced motion should remain settled")
	}
}

func TestPresenceLifecycleAndMidExitReversal(t *testing.T) {
	if got := PhaseEntering.String(); got != "entering" {
		t.Fatalf("PhaseEntering.String(): got %q, want %q", got, "entering")
	}
	if got := PhaseEntered.String(); got != "entered" {
		t.Fatalf("PhaseEntered.String(): got %q, want %q", got, "entered")
	}
	if got := PhaseExiting.String(); got != "exiting" {
		t.Fatalf("PhaseExiting.String(): got %q, want %q", got, "exiting")
	}
	if got := PhaseExited.String(); got != "exited" {
		t.Fatalf("PhaseExited.String(): got %q, want %q", got, "exited")
	}
	if got := Phase(99).String(); got != "unknown" {
		t.Fatalf("Phase(99).String(): got %q, want %q", got, "unknown")
	}

	if got := Presence(nil, Transition{}, nil); got != h.None() {
		t.Fatalf("Presence(nil) should return h.None()")
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	show := rx.New(false)
	tr := Transition{
		Enter:    []Keyframe{{"opacity": "0"}, {"opacity": "1"}},
		Exit:     []Keyframe{{"opacity": "1"}, {"opacity": "0"}},
		Duration: 200 * time.Millisecond,
		Easing:   "ease-out",
	}

	var (
		capturedPhase rx.Read[Phase]
		mountCount    int
	)
	node := Presence(show.Get, tr, func(_ context.Context, phase rx.Read[Phase]) h.Node {
		mountCount++
		capturedPhase = phase
		return h.Div(h.T("modal"))
	})

	cond, ok := node.(*view.CondNode)
	if !ok {
		t.Fatalf("Presence returned %T, want *view.CondNode", node)
	}

	// Initially hidden.
	if cond.When(rx.Untracked()) {
		t.Fatalf("initial When: got true, want false")
	}

	// Show -> Entering.
	show.Set(true)
	if !cond.When(rx.Untracked()) {
		t.Fatalf("after show=true When: got false, want true")
	}

	branchCtx, branchOwner := rx.NewRootContext(ctx)
	defer branchOwner.Dispose()
	rendered := cond.Then(branchCtx)
	if mountCount != 1 {
		t.Fatalf("mountCount: got %d, want 1", mountCount)
	}
	if got := capturedPhase.Peek(); got != PhaseEntering {
		t.Fatalf("phase after mount: got %v, want entering", got)
	}

	elNode := rendered.(*view.ElementNode)
	var (
		inertAttr  view.DynamicBoolAttr
		ariaAttr   view.DynamicAttr
		mountHook  view.MountHook
		foundHooks int
	)
	for _, it := range elNode.Items {
		switch v := it.(type) {
		case view.DynamicBoolAttr:
			if v.Name == "inert" {
				inertAttr = v
				foundHooks++
			}
		case view.DynamicAttr:
			if v.Name == "aria-hidden" {
				ariaAttr = v
				foundHooks++
			}
		case view.MountHook:
			mountHook = v
			foundHooks++
		}
	}
	if foundHooks != 3 {
		t.Fatalf("expected inert, aria-hidden, and MountHook on ElementNode, found %d", foundHooks)
	}

	mockEl := newMockElHandle(view.Rect{Width: 100, Height: 40})
	mountHook.Fn(branchCtx, mockEl)
	if inertAttr.Eval(rx.Untracked()) {
		t.Fatalf("inert during entering: got true, want false")
	}
	if got := ariaAttr.Eval(rx.Untracked()); got != "" {
		t.Fatalf("aria-hidden during entering: got %q, want empty", got)
	}

	// Finish enter animation -> Entered.
	st := capturedPhase.(*rx.Signal[Phase])
	_ = st
	// Trigger exit -> Exiting (remains mounted, inert + aria-hidden="true").
	show.Set(false)
	if !cond.When(rx.Untracked()) {
		t.Fatalf("during exit When: got false, want true (must stay mounted)")
	}
	if got := capturedPhase.Peek(); got != PhaseExiting {
		t.Fatalf("phase during exit: got %v, want exiting", got)
	}
	if !inertAttr.Eval(rx.Untracked()) {
		t.Fatalf("inert during exiting: got false, want true")
	}
	if got := ariaAttr.Eval(rx.Untracked()); got != "true" {
		t.Fatalf("aria-hidden during exiting: got %q, want %q", got, "true")
	}

	// Mid-exit reversal: show=true while exiting -> PhaseEntering without unmounting!
	show.Set(true)
	if !cond.When(rx.Untracked()) {
		t.Fatalf("mid-exit reversal When: got false, want true")
	}
	if mountCount != 1 {
		t.Fatalf("mid-exit reversal should not remount: mountCount=%d, want 1", mountCount)
	}
	if got := capturedPhase.Peek(); got != PhaseEntering {
		t.Fatalf("phase after mid-exit reversal: got %v, want entering", got)
	}
	if inertAttr.Eval(rx.Untracked()) {
		t.Fatalf("inert after mid-exit reversal: got true, want false")
	}
	if got := ariaAttr.Eval(rx.Untracked()); got != "" {
		t.Fatalf("aria-hidden after mid-exit reversal: got %q, want empty", got)
	}

	// Complete exit cleanly via AnimationHandle.Finish.
	show.Set(false)
	if !cond.When(rx.Untracked()) {
		t.Fatalf("second exit When: got false, want true")
	}
	// Find the active animation handle via the Presence state and finish it.
	// Since Presence stores st in closure, we can verify Owner cleanup cancels it cleanly.
	branchOwner.Dispose()
}

func TestPresenceReducedMotionAndNonElementWrap(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	reduced := rx.New(true)
	ctx = WithReducedMotion(ctx, reduced)

	show := rx.New(true)
	tr := Transition{
		Enter:    []Keyframe{{"opacity": "0"}, {"opacity": "1"}},
		Exit:     []Keyframe{{"opacity": "1"}, {"opacity": "0"}},
		Duration: 200 * time.Millisecond,
	}

	var phaseRead rx.Read[Phase]
	node := Presence(show.Get, tr, func(_ context.Context, phase rx.Read[Phase]) h.Node {
		phaseRead = phase
		return h.T("plain-text")
	})

	cond := node.(*view.CondNode)
	if !cond.When(rx.Untracked()) {
		t.Fatalf("When(true): got false, want true")
	}
	wrapped := cond.Then(ctx).(*view.ElementNode)
	if wrapped.Tag != "div" {
		t.Fatalf("non-element wrapper tag: got %q, want %q", wrapped.Tag, "div")
	}
	for _, it := range wrapped.Items {
		if mh, ok := it.(view.MountHook); ok {
			mh.Fn(ctx, newMockElHandle(view.Rect{}))
		}
	}
	if got := phaseRead.Peek(); got != PhaseEntered {
		t.Fatalf("under reduced motion, enter should snap to PhaseEntered, got %v", got)
	}

	show.Set(false)
	if cond.When(rx.Untracked()) {
		t.Fatalf("under reduced motion, exit should immediately unmount (When=false)")
	}
	if got := phaseRead.Peek(); got != PhaseExited {
		t.Fatalf("under reduced motion, exit phase should be PhaseExited, got %v", got)
	}
}

func TestForFLIP4PhaseAndPopLayoutReadoption(t *testing.T) {
	if got := ForFLIP[string, string](nil, FLIPOpts{}, nil); got != h.None() {
		t.Fatalf("ForFLIP(nil) should return h.None()")
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	list := rx.NewKeyedList([]string{"a", "b"}, func(s string) string { return s })
	opts := FLIPOpts{
		Duration:  200 * time.Millisecond,
		Easing:    "ease",
		PopLayout: true,
		Enter:     &Transition{Enter: []Keyframe{{"opacity": "0"}, {"opacity": "1"}}, Duration: 100 * time.Millisecond},
		Exit:      &Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}, Duration: 100 * time.Millisecond},
	}

	node := ForFLIP(list, opts, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
		return h.Div(h.Text(item.Get))
	})

	fn, ok := node.(*view.ForNode)
	if !ok {
		t.Fatalf("ForFLIP returned %T, want *view.ForNode", node)
	}

	rows := fn.Rows(rx.Untracked())
	if len(rows) != 2 || rows[0].Key != "a" || rows[1].Key != "b" {
		t.Fatalf("unexpected rows: %+v", rows)
	}

	// Render row contexts so Cleanup & MotionPreference hooks are exercised.
	rCtxA, rOwnA := rx.NewRootContext(ctx)
	defer rOwnA.Dispose()
	rCtxB, rOwnB := rx.NewRootContext(ctx)
	defer rOwnB.Dispose()
	_ = rows[0].Render(rCtxA)
	_ = rows[1].Render(rCtxB)

	elA := newMockElHandle(view.Rect{Top: 0, Left: 0, Width: 100, Height: 40})
	elB := newMockElHandle(view.Rect{Top: 50, Left: 0, Width: 100, Height: 40})

	fn.OnRowMount("a", elA)
	fn.OnRowMount("b", elB)

	// Phase 1: BeforeReorder batch-reads BoundingRect.
	fn.BeforeReorder()
	if elA.rectReads != 1 || elB.rectReads != 1 {
		t.Fatalf("Phase 1 rectReads: got a=%d b=%d, want 1,1", elA.rectReads, elB.rectReads)
	}

	// Phase 2: Simulated DOM reorder swaps positions.
	elA.SetRect(view.Rect{Top: 50, Left: 0, Width: 100, Height: 40})
	elB.SetRect(view.Rect{Top: 0, Left: 0, Width: 100, Height: 40})

	// Phase 3 + 4: AfterReorder batch-reads new rects and computes deltas.
	fn.AfterReorder()
	if elA.rectReads != 2 || elB.rectReads != 2 {
		t.Fatalf("Phase 3 rectReads: got a=%d b=%d, want 2,2", elA.rectReads, elB.rectReads)
	}

	// Verify delta calculation & formatting.
	dx, dy := computeFLIPDelta(view.Rect{Left: 10, Top: 50}, view.Rect{Left: 30, Top: 10})
	if dx != -20 || dy != 40 {
		t.Fatalf("computeFLIPDelta: got (%v, %v), want (-20, 40)", dx, dy)
	}
	if got := formatTranslate(dx, dy); got != "-20.00px 40.00px" {
		t.Fatalf("formatTranslate: got %q, want %q", got, "-20.00px 40.00px")
	}

	// PopLayout exit + mid-exit key re-adoption for "a".
	exitDoneCalled := false
	asyncExit := fn.OnRowExit("a", elA, func() {
		exitDoneCalled = true
	})
	if !asyncExit {
		t.Fatalf("OnRowExit with Exit transition should return true")
	}
	if runtime.GOOS != "js" && !elA.popped {
		t.Fatalf("PopLayout should invoke SetPopLayout on exiting row")
	}
	if exitDoneCalled {
		t.Fatalf("exit done should not be called before animation finishes or re-adoption")
	}

	// Re-mount "a" mid-exit -> cancels exit animation and calls done().
	elA2 := newMockElHandle(view.Rect{Top: 100, Left: 0, Width: 100, Height: 40})
	fn.OnRowMount("a", elA2)
	if !exitDoneCalled {
		t.Fatalf("mid-exit re-adoption should invoke previous exit done()")
	}
}

func TestForFLIPReducedMotionSkipsAnimations(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	reduced := rx.New(true)
	ctx = WithReducedMotion(ctx, reduced)

	list := rx.NewKeyedList([]string{"x"}, func(s string) string { return s })
	node := ForFLIP(list, FLIPOpts{
		Exit: &Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}, Duration: 100 * time.Millisecond},
	}, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
		return h.Div(h.Text(item.Get))
	})

	fn := node.(*view.ForNode)
	rows := fn.Rows(rx.Untracked())
	_ = rows[0].Render(ctx)

	elX := newMockElHandle(view.Rect{Top: 0, Left: 0, Width: 50, Height: 20})
	fn.OnRowMount("x", elX)
	fn.BeforeReorder()
	if elX.rectReads != 0 {
		t.Fatalf("reduced motion BeforeReorder should skip BoundingRect reads, got %d", elX.rectReads)
	}
	if fn.OnRowExit("x", elX, func() {}) {
		t.Fatalf("reduced motion OnRowExit should return false for immediate removal")
	}
}

func TestPresenceAndFLIPFinishCallbacks(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("WAAPI mock Finish callback requires DOM or native mock")
	}
	// Exercise presenceState Finish callbacks for Enter, Exit, and Reverse.
	st := &presenceState{
		tr: Transition{
			Enter:    []Keyframe{{"opacity": "0"}, {"opacity": "1"}},
			Exit:     []Keyframe{{"opacity": "1"}, {"opacity": "0"}},
			Duration: 150 * time.Millisecond,
			Easing:   "ease-in-out",
		},
		phaseSig:   rx.New(PhaseEntering),
		mountedSig: rx.New(true),
	}
	el := newMockElHandle(view.Rect{Width: 10, Height: 10})
	st.onMount(el)
	if st.anim == nil {
		t.Fatalf("expected enter AnimationHandle")
	}
	st.anim.Finish()
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Fatalf("after enter Finish: got %v, want entered", got)
	}

	// Start exit, then reverse mid-exit and finish.
	if !st.startExit() {
		t.Fatalf("startExit: got false, want true")
	}
	st.reverseToEnter()
	if got := st.phaseSig.Peek(); got != PhaseEntering {
		t.Fatalf("after reverseToEnter: got %v, want entering", got)
	}
	st.anim.Finish()
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Fatalf("after reversed enter Finish: got %v, want entered", got)
	}

	// Start exit and finish -> PhaseExited + unmounted.
	if !st.startExit() {
		t.Fatalf("second startExit: got false, want true")
	}
	st.anim.Finish()
	if got := st.phaseSig.Peek(); got != PhaseExited {
		t.Fatalf("after exit Finish: got %v, want exited", got)
	}
	if st.mountedSig.Peek() {
		t.Fatalf("after exit Finish mountedSig: got true, want false")
	}

	// Exercise flipState Finish callbacks for active and exiting rows.
	fst := newFLIPState(FLIPOpts{
		Exit:      &Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}},
		PopLayout: true,
	})
	rowEl := newMockElHandle(view.Rect{Top: 10, Left: 20, Width: 80, Height: 30})
	fst.onRowMount("r1", rowEl)
	fst.beforeReorder()
	rowEl.SetRect(view.Rect{Top: 40, Left: 20, Width: 80, Height: 30})
	fst.afterReorder()

	fst.mu.Lock()
	activeAnim := fst.activeAnims["r1"]
	fst.mu.Unlock()
	if activeAnim == nil {
		t.Fatalf("expected active FLIP AnimationHandle")
	}
	activeAnim.Finish()
	fst.mu.Lock()
	_, stillActive := fst.activeAnims["r1"]
	fst.mu.Unlock()
	if stillActive {
		t.Fatalf("expected activeAnims to clear on Finish")
	}

	doneCalled := false
	if !fst.onRowExit("r1", rowEl, func() { doneCalled = true }) {
		t.Fatalf("onRowExit: got false, want true")
	}
	fst.mu.Lock()
	ex := fst.exiting["r1"]
	fst.mu.Unlock()
	if ex == nil || ex.anim == nil {
		t.Fatalf("expected exitingRow with AnimationHandle")
	}
	ex.anim.Finish()
	if !doneCalled {
		t.Fatalf("expected done() to be called when exit animation finished")
	}
}

func TestForFLIPMidExitReadoptionPreservesNewRow(t *testing.T) {
	ctx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	reduced := rx.New(false)
	ctx = WithReducedMotion(ctx, reduced)

	list := rx.NewKeyedList([]string{"k"}, func(s string) string { return s })
	node := ForFLIP(list, FLIPOpts{
		Duration: 100 * time.Millisecond,
		Enter:    &Transition{Enter: []Keyframe{{"opacity": "0"}, {"opacity": "1"}}, Duration: 100 * time.Millisecond},
		Exit:     &Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}, Duration: 100 * time.Millisecond},
	}, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
		return h.Div(h.Text(item.Get))
	})

	fn := node.(*view.ForNode)
	var rows1 []view.ForRow
	rx.WatchSync(ctx, func(t *rx.Track) {
		rows1 = fn.Rows(t)
	})
	child1 := rootOwner.NewChild()
	ctx1 := rx.WithOwner(ctx, child1)
	_ = rows1[0].Render(ctx1)

	el1 := newMockElHandle(view.Rect{Top: 0, Left: 0, Width: 100, Height: 40})
	fn.OnRowMount("k", el1)

	// Start exiting row 1; done1 disposes child1 (simulating DOM removal cleanup).
	disposed1 := false
	child1.OnCleanup(func() { disposed1 = true })
	if !fn.OnRowExit("k", el1, func() { child1.Dispose() }) {
		t.Fatal("OnRowExit should return true for async exit")
	}

	// Mid-exit re-adoption of key "k" creates row 2 with a new owner.
	rows2 := fn.Rows(rx.Untracked())
	child2 := rootOwner.NewChild()
	defer child2.Dispose()
	ctx2 := rx.WithOwner(ctx, child2)
	_ = rows2[0].Render(ctx2)

	el2 := newMockElHandle(view.Rect{Top: 80, Left: 0, Width: 100, Height: 40})
	fn.OnRowMount("k", el2)

	if !disposed1 {
		t.Fatal("mid-exit re-adoption should dispose exiting row 1 via done()")
	}

	// Verify row 2 remains mounted and active for subsequent FLIP phases.
	fn.BeforeReorder()
	if el2.rectReads == 0 {
		t.Fatal("re-adopted row 2 was wiped from st.mounted by exiting row 1 cleanup")
	}

	// Also verify single MotionPreference subscription on rootOwner survives child1 disposal.
	reduced.Set(true)
	prevReads := el2.rectReads
	fn.BeforeReorder()
	if el2.rectReads != prevReads {
		t.Fatal("expected single MotionPreference watcher to disable FLIP reads when reduced=true")
	}
}

func TestSpringSignalNonFiniteGuards(t *testing.T) {
	// normalizeSpringConfig rejects NaN and +/-Inf across all fields.
	nonFinite := []float64{math.NaN(), math.Inf(1), math.Inf(-1)}
	for _, nf := range nonFinite {
		got := normalizeSpringConfig(SpringConfig{
			Stiffness: nf,
			Damping:   nf,
			Mass:      nf,
			Precision: nf,
		})
		if got != SpringDefault {
			t.Fatalf("normalizeSpringConfig(%v) = %+v, want %+v", nf, got, SpringDefault)
		}
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sched := graphics.NewFrameScheduler()
	ctx = WithFrameScheduler(ctx, sched)

	// NewSpringSignal defaults non-finite initial target to 0.
	for _, nf := range nonFinite {
		tSig := rx.New(nf)
		s := NewSpringSignal(ctx, SpringDefault, tSig.Get)
		if got := s.Peek(); got != 0 || math.IsNaN(got) || math.IsInf(got, 0) {
			t.Fatalf("NewSpringSignal(%v) initial = %v, want 0", nf, got)
		}
		if !s.IsSettled(rx.Untracked()) {
			t.Fatalf("NewSpringSignal(%v) should start settled", nf)
		}
	}

	// onTargetChange, SetVelocity, Snap, and Step ignore non-finite inputs.
	target := rx.New(10.0)
	spring := NewSpringSignal(ctx, SpringDefault, target.Get)

	for _, nf := range nonFinite {
		target.Set(nf)
		if got := spring.Peek(); got != 10.0 {
			t.Fatalf("target.Set(%v) corrupted pos to %v", nf, got)
		}
		if !spring.IsSettled(rx.Untracked()) {
			t.Fatalf("target.Set(%v) unsettled spring", nf)
		}

		spring.SetVelocity(nf)
		if !spring.IsSettled(rx.Untracked()) || sched.ActiveCount() != 0 {
			t.Fatalf("SetVelocity(%v) unsettled spring or subscribed", nf)
		}

		spring.Snap(nf)
		if got := spring.Peek(); got != 10.0 {
			t.Fatalf("Snap(%v) corrupted pos to %v", nf, got)
		}

		spring.Step(nf)
		if got := spring.Peek(); got != 10.0 {
			t.Fatalf("Step(%v) corrupted pos to %v", nf, got)
		}
	}

	// Also guard Step(NaN/Inf) while unsettled mid-flight.
	target.Set(100.0)
	spring.Step(16.0)
	midPos := spring.Peek()
	for _, nf := range nonFinite {
		spring.Step(nf)
		if got := spring.Peek(); got != midPos || math.IsNaN(got) || math.IsInf(got, 0) {
			t.Fatalf("mid-flight Step(%v) corrupted pos: got %v, want %v", nf, got, midPos)
		}
	}

	// Reduced-motion path also ignores non-finite targets.
	reduced := rx.New(true)
	rCtx := WithReducedMotion(ctx, reduced)
	rTarget := rx.New(25.0)
	rSpring := NewSpringSignal(rCtx, SpringDefault, rTarget.Get)
	for _, nf := range nonFinite {
		rTarget.Set(nf)
		if got := rSpring.Peek(); got != 25.0 {
			t.Fatalf("reduced-motion target.Set(%v) corrupted pos to %v", nf, got)
		}
	}

	// Concurrent non-finite and finite operations stay race-free and finite.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			spring.SetVelocity(math.NaN())
			spring.SetVelocity(50)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			spring.Step(math.NaN())
			spring.Step(16)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			spring.Snap(math.Inf(1))
			spring.Snap(float64(i))
		}
	}()
	wg.Wait()
	if got := spring.Peek(); math.IsNaN(got) || math.IsInf(got, 0) {
		t.Fatalf("spring position became non-finite: %v", got)
	}
}
