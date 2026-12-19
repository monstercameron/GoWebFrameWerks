//go:build !js || !wasm

package testkit

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type leakStoreState struct {
	Count int
	Label string
}

type scaleRow struct {
	ID     int
	Group  int
	Score  int
	Active bool
}

var (
	leakStoreCountLens = rx.NewLens(
		func(s leakStoreState) int { return s.Count },
		func(s *leakStoreState, v int) { s.Count = v },
	)
	leakStoreLabelLens = rx.NewLens(
		func(s leakStoreState) string { return s.Label },
		func(s *leakStoreState, v string) { s.Label = v },
	)
)

func parseEnvPositiveInt(t *testing.T, name string, defaultVal int) int {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defaultVal
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		t.Fatalf("invalid %s=%q: must be a positive integer", name, raw)
	}
	return n
}

// TestLongCycleLeakCheck validates zero leaked owners, effects, focus traps,
// subscribers, and goroutines plus bounded heap growth and bounded router
// history (<= 256 entries) across thousands of dialog, navigation, and reactive
// store/list mutation cycles.
//
// Defaults to 2,000 cycles in normal `go test` and scales to 10,000+ when
// FW_SOAK_CYCLES=10000 is set (used by nightly-soak.yml).
func TestLongCycleLeakCheck(t *testing.T) {
	cycles := parseEnvPositiveInt(t, "FW_SOAK_CYCLES", 2000)

	_, baseGoroutines := forceGCAndReadMem()

	stb := &soakTB{TB: t}
	env := New(stb)
	baseCtx := a11y.WithContext(env.Ctx())

	var (
		dialogOwnerMounts   atomic.Int64
		dialogOwnerCleanups atomic.Int64
		dialogEffectRuns    atomic.Int64
		dialogEffectClean   atomic.Int64
		trapReleaseCount    atomic.Int64

		routeBranchMounts   atomic.Int64
		routeBranchCleanups atomic.Int64

		subOwnerMounts   atomic.Int64
		subOwnerCleanups atomic.Int64
		subEffectClean   atomic.Int64
	)

	// (a) Long-lived Dialog plus per-cycle child owner/effect/focus trap.
	dialog := a11y.NewDialog(baseCtx, a11y.DialogOptions{AnnounceTitle: "Leak Check"})
	dialogRef := &h.ElRef{}

	// (b) Router with dynamic paths for history bounding check.
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		routeBranchMounts.Add(1)
		rx.OnCleanup(ctx, func() { routeBranchCleanups.Add(1) })
		return h.Div(h.T("home"))
	})
	mux.Handle("/items/{id}", func(ctx context.Context, rc *router.Context) h.Node {
		routeBranchMounts.Add(1)
		rx.OnCleanup(ctx, func() { routeBranchCleanups.Add(1) })
		idSig := rx.At(rc.PathValue, "id")
		rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
			_ = idSig(tr)
		})
		return h.Div(h.Text(idSig))
	})
	mux.Handle("/settings", func(ctx context.Context, _ *router.Context) h.Node {
		routeBranchMounts.Add(1)
		rx.OnCleanup(ctx, func() { routeBranchCleanups.Add(1) })
		return h.Div(h.T("settings"))
	})

	dom := newTestDOM(stb, env, baseCtx, env.rootOwner)
	env.registerDOM(dom)
	outlet := &domNode{kind: kindElement, tag: "div", attrs: map[string]string{"data-testid": "leak-outlet"}}
	dom.appendChild(dom.root, outlet)

	var activeRouteOwner *rx.Owner
	disposeActiveRoute := func() {
		if activeRouteOwner != nil {
			activeRouteOwner.Dispose()
			activeRouteOwner = nil
		}
		dom.clearChildren(outlet)
	}
	rx.OnCleanup(baseCtx, disposeActiveRoute)

	rc := mux.Bind(baseCtx, "/", func(_ *router.MatchResult, node h.Node) {
		disposeActiveRoute()
		activeRouteOwner = rx.NewChildOwner(env.rootOwner)
		routeCtx := rx.WithOwner(baseCtx, activeRouteOwner)
		rxinternal.BeginMount(env.rt)
		dom.mountNode(routeCtx, outlet, node)
		rxinternal.EndMount(env.rt)
	})

	// (c) KeyedList + DerivedList + Store.
	seed := make([]scaleRow, 0, 32)
	for i := 1; i <= 32; i++ {
		seed = append(seed, scaleRow{
			ID:     i,
			Group:  i % 4,
			Score:  i * 10,
			Active: i%2 == 0,
		})
	}
	list := rx.NewKeyedList(seed, func(r scaleRow) int { return r.ID })
	onlyActive := rx.New(false)
	derived := rx.NewDerivedList(baseCtx, list, rx.DerivedListOptions[scaleRow]{
		Filter: func(r scaleRow) bool {
			return !onlyActive.Peek() || r.Active
		},
		Deps: func(tr *rx.Track) {
			_ = onlyActive.Get(tr)
		},
	})
	store := rx.NewStore(leakStoreState{Count: 0, Label: "init"})
	nextID := len(seed) + 1

	const (
		maxHistoryEntriesLimit = 256
		maxGoroutineDelta      = 4
		maxHeapGrowthRatio     = 3.0
		minHeapFloorBytes      = uint64(512 * 1024)
	)

	midPoint := cycles / 2
	if midPoint < 100 {
		midPoint = 100
	}
	var (
		midHeapBaseline uint64
		midHeapSet      bool
		maxRatio        float64
	)

	for i := 0; i < cycles; i++ {
		// (a) Open & close a11y.Dialog with scoped child owner, effect, and FocusTrap.
		childOwner := rx.NewChildOwner(env.rootOwner)
		childCtx := rx.WithOwner(baseCtx, childOwner)
		dialogOwnerMounts.Add(1)
		rx.OnCleanup(childCtx, func() { dialogOwnerCleanups.Add(1) })
		rx.Effect(childCtx, func(effCtx context.Context, tr *rx.Track) {
			_ = dialog.IsOpen(tr)
			dialogEffectRuns.Add(1)
			rx.OnCleanup(effCtx, func() { dialogEffectClean.Add(1) })
		})
		releaseTrap := a11y.FocusTrap(childCtx, dialogRef, a11y.FocusTrapOpts{RestoreFocus: true})
		dialog.Show()
		env.Flush()
		dialog.Close()
		env.Flush()
		releaseTrap()
		trapReleaseCount.Add(1)
		childOwner.Dispose()

		// (b) Router navigation cycling across distinct paths.
		if i%17 == 0 {
			rc.Navigate("/settings", router.WithReplace())
		} else {
			rc.Navigate(fmt.Sprintf("/items/%d", i+1))
		}

		// (c) Mutate KeyedList + DerivedList + Store, attaching & disposing transient subscribers.
		if i%10 == 0 {
			subOwner := rx.NewChildOwner(env.rootOwner)
			subCtx := rx.WithOwner(baseCtx, subOwner)
			subOwnerMounts.Add(1)
			rx.OnCleanup(subCtx, func() { subOwnerCleanups.Add(1) })
			countField := rx.FieldScoped(subCtx, store, leakStoreCountLens)
			labelField := rx.FieldScoped(subCtx, store, leakStoreLabelLens)
			rx.Effect(subCtx, func(effCtx context.Context, tr *rx.Track) {
				_ = countField.Get(tr)
				_ = labelField.Get(tr)
				_ = derived.ContentVersion(tr)
				rx.OnCleanup(effCtx, func() { subEffectClean.Add(1) })
			})
			env.Flush()
			subOwner.Dispose()
		}

		switch i % 4 {
		case 0:
			list.UpdateKey((i%32)+1, func(r *scaleRow) {
				r.Score++
				r.Active = !r.Active
			})
		case 1:
			onlyActive.Update(func(b bool) bool { return !b })
		case 2:
			list.Append(scaleRow{ID: nextID, Group: nextID % 4, Score: i, Active: true})
			list.RemoveKey(nextID)
			nextID++
		case 3:
			store.Update(func(s *leakStoreState) {
				s.Count = i
				s.Label = fmt.Sprintf("v-%d", i)
			})
		}

		if i%250 == 0 {
			env.Flush()
			ms, curG := forceGCAndReadMem()
			if delta := curG - baseGoroutines; delta > maxGoroutineDelta {
				t.Fatalf("cycle %d/%d: goroutine delta=%d exceeds %d (base=%d cur=%d)",
					i, cycles, delta, maxGoroutineDelta, baseGoroutines, curG)
			}
			if !midHeapSet && i >= midPoint {
				midHeapBaseline = ms.HeapAlloc
				if midHeapBaseline < minHeapFloorBytes {
					midHeapBaseline = minHeapFloorBytes
				}
				midHeapSet = true
			} else if midHeapSet {
				ratio := float64(ms.HeapAlloc) / float64(midHeapBaseline)
				if ratio > maxRatio {
					maxRatio = ratio
				}
				if ratio > maxHeapGrowthRatio {
					t.Fatalf("cycle %d/%d: HeapAlloc=%d grew %.2fx over midpoint baseline=%d (limit %.2fx)",
						i, cycles, ms.HeapAlloc, ratio, midHeapBaseline, maxHeapGrowthRatio)
				}
			}
		}
	}

	// Verify router history is bounded <= 256 entries via public Back() traversal.
	for i := 0; i < 300; i++ {
		rc.Navigate(fmt.Sprintf("/items/cap-%d", i+1))
	}
	env.Flush()
	backSteps := 0
	prevPath := rc.Location(rx.Untracked()).Path
	for i := 0; i < 400; i++ {
		rc.Back()
		curPath := rc.Location(rx.Untracked()).Path
		if curPath == prevPath {
			break
		}
		prevPath = curPath
		backSteps++
	}
	if backSteps >= maxHistoryEntriesLimit {
		t.Fatalf("router history exceeded cap: stepped back %d times (want < %d)", backSteps, maxHistoryEntriesLimit)
	}
	if prevPath == "/items/cap-1" {
		t.Fatalf("router history retained oldest entry /items/cap-1 after 300 pushes; cap <= %d did not evict", maxHistoryEntriesLimit)
	}

	env.Flush()
	env.AssertNoLeaks()
	stb.runCleanups()

	if m, c := dialogOwnerMounts.Load(), dialogOwnerCleanups.Load(); m != c || m != int64(cycles) {
		t.Fatalf("dialog owner leak: mounts=%d cleanups=%d want=%d", m, c, cycles)
	}
	if trapReleaseCount.Load() != int64(cycles) {
		t.Fatalf("focus trap release mismatch: got=%d want=%d", trapReleaseCount.Load(), cycles)
	}
	if m, c := routeBranchMounts.Load(), routeBranchCleanups.Load(); m != c {
		t.Fatalf("route owner leak: mounts=%d cleanups=%d", m, c)
	}
	if m, c := subOwnerMounts.Load(), subOwnerCleanups.Load(); m != c {
		t.Fatalf("subscriber owner leak: mounts=%d cleanups=%d", m, c)
	}
	if r, c := dialogEffectRuns.Load(), dialogEffectClean.Load(); r != c {
		t.Fatalf("dialog effect cleanup mismatch: runs=%d cleanups=%d", r, c)
	}
	if subEffectClean.Load() < subOwnerMounts.Load() {
		t.Fatalf("subscriber effect cleanup leak: cleanups=%d < mounts=%d", subEffectClean.Load(), subOwnerMounts.Load())
	}

	ms, finalG := forceGCAndReadMem()
	if delta := finalG - baseGoroutines; delta > maxGoroutineDelta {
		t.Fatalf("final goroutine delta=%d exceeds %d (base=%d final=%d)",
			delta, maxGoroutineDelta, baseGoroutines, finalG)
	}
	t.Logf("long-cycle leak check PASS: cycles=%d backSteps=%d(oldest=%s) dialogEffects=%d routeMounts=%d midHeap=%dB finalHeap=%dB maxRatio=%.2fx goroutines=%d->%d",
		cycles, backSteps, prevPath, dialogEffectRuns.Load(), routeBranchMounts.Load(), midHeapBaseline, ms.HeapAlloc, maxRatio, baseGoroutines, finalG)
}

// TestLargeListScaleSoak builds a 25,000-row (or 100,000-row when
// FW_SOAK_ROWS=100000) KeyedList + DerivedList + Selector, runs 500 mixed
// updates/selections/filters, verifies all invariants hold with zero panics and
// zero goroutine leaks, and enforces median single-row selection/update < 5ms.
func TestLargeListScaleSoak(t *testing.T) {
	numRows := parseEnvPositiveInt(t, "FW_SOAK_ROWS", 25000)
	const ops = 500

	_, baseGoroutines := forceGCAndReadMem()

	stb := &soakTB{TB: t}
	env := New(stb)
	ctx := env.Ctx()

	rows := make([]scaleRow, numRows)
	expectedActive := 0
	for i := 0; i < numRows; i++ {
		active := i%2 == 0
		if active {
			expectedActive++
		}
		rows[i] = scaleRow{
			ID:     i + 1,
			Group:  i % 10,
			Score:  i,
			Active: active,
		}
	}

	source := rx.NewKeyedList(rows, func(r scaleRow) int { return r.ID })
	onlyActive := rx.New(false)
	derived := rx.NewDerivedList(ctx, source, rx.DerivedListOptions[scaleRow]{
		Filter: func(r scaleRow) bool {
			return !onlyActive.Peek() || r.Active
		},
		Deps: func(tr *rx.Track) {
			_ = onlyActive.Get(tr)
		},
		// Coalesce high-frequency row mutations so single-row updates stay O(1)
		// while Deps (filter toggles) rebuild immediately.
		Throttle: 250 * time.Millisecond,
	})
	selectedID := rx.New(1)
	sel := rx.NewSelector(ctx, selectedID.Get)

	if got := source.PeekLen(); got != numRows {
		t.Fatalf("initial source len=%d, want %d", got, numRows)
	}
	if got := derived.PeekLen(); got != numRows {
		t.Fatalf("initial derived len=%d, want %d", got, numRows)
	}

	singleRowDurations := make([]time.Duration, 0, ops)
	lastSelected := 1
	filterOn := false

	for i := 0; i < ops; i++ {
		switch i % 10 {
		case 9:
			// Filter toggle: bypasses throttle and immediately rebuilds derived view.
			filterOn = !filterOn
			onlyActive.Set(filterOn)
			env.Flush()
			want := numRows
			if filterOn {
				want = expectedActive
			}
			if got := derived.PeekLen(); got != want {
				t.Fatalf("op %d (filter=%v): derived len=%d, want %d", i, filterOn, got, want)
			}
		case 0, 2, 4, 6, 8:
			// Single-row update.
			targetID := ((i * 7919) % numRows) + 1
			start := time.Now()
			ok := source.UpdateKey(targetID, func(r *scaleRow) {
				r.Score++
				if r.Active {
					expectedActive--
				} else {
					expectedActive++
				}
				r.Active = !r.Active
			})
			env.Flush()
			singleRowDurations = append(singleRowDurations, time.Since(start))
			if !ok {
				t.Fatalf("op %d: UpdateKey(%d) returned false", i, targetID)
			}
		default:
			// Single-row selection via O(1) Selector.
			targetID := ((i * 6271) % numRows) + 1
			start := time.Now()
			selectedID.Set(targetID)
			isSel := sel.IsSelected(rx.Untracked(), targetID)
			env.Flush()
			singleRowDurations = append(singleRowDurations, time.Since(start))
			if !isSel {
				t.Fatalf("op %d: sel.Is(%d) = false after selection", i, targetID)
			}
			lastSelected = targetID
		}
	}

	// Verify final invariants.
	if got := source.PeekLen(); got != numRows {
		t.Fatalf("final source len=%d, want %d", got, numRows)
	}
	if !sel.PeekSelected(lastSelected) {
		t.Fatalf("final sel.Peek(%d) = false, want true", lastSelected)
	}
	otherID := (lastSelected % numRows) + 1
	if sel.PeekSelected(otherID) {
		t.Fatalf("final sel.Peek(%d) = true, want false", otherID)
	}

	slices.Sort(singleRowDurations)
	medianDur := singleRowDurations[len(singleRowDurations)/2]
	p95Dur := singleRowDurations[(len(singleRowDurations)*95)/100]

	const maxMedianSingleRow = 5 * time.Millisecond
	if medianDur >= maxMedianSingleRow {
		t.Fatalf("median single-row update/selection latency %v >= limit %v (rows=%d)", medianDur, maxMedianSingleRow, numRows)
	}

	env.AssertNoLeaks()
	stb.runCleanups()

	_, finalGoroutines := forceGCAndReadMem()
	if delta := finalGoroutines - baseGoroutines; delta > 4 {
		t.Fatalf("scale soak goroutine delta=%d exceeds 4 (base=%d final=%d)", delta, baseGoroutines, finalGoroutines)
	}

	t.Logf("scale soak PASS: rows=%d ops=%d singleRowSamples=%d median=%v p95=%v expectedActive=%d goroutines=%d->%d",
		numRows, ops, len(singleRowDurations), medianDur, p95Dur, expectedActive, baseGoroutines, finalGoroutines)
}
