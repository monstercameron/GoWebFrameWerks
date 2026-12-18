//go:build !js || !wasm

package testkit

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type soakRow struct {
	ID    int
	Label string
	Score int
}

// soakTB wraps testing.TB with an isolated cleanup list so repeated soak epochs
// do not retain disposed *Env instances inside the parent testing.T cleanup slice.
type soakTB struct {
	testing.TB
	cleanups []func()
}

func (s *soakTB) Cleanup(fn func()) {
	s.cleanups = append(s.cleanups, fn)
}

func (s *soakTB) runCleanups() {
	for i := len(s.cleanups) - 1; i >= 0; i-- {
		s.cleanups[i]()
	}
	s.cleanups = nil
}

func parseSoakIters(t *testing.T) int {
	t.Helper()
	const defaultIters = 500
	raw := strings.TrimSpace(os.Getenv("FW_SOAK_ITERS"))
	if raw == "" {
		return defaultIters
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		t.Fatalf("invalid FW_SOAK_ITERS=%q: must be a positive integer", raw)
	}
	return n
}

func forceGCAndReadMem() (runtime.MemStats, int) {
	runtime.GC()
	runtime.Gosched()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms, runtime.NumGoroutine()
}

func TestSoakRandomizedLifecycle(t *testing.T) {
	totalIters := parseSoakIters(t)
	rng := rand.New(rand.NewPCG(0x47574657, 0x20261218))

	// Warm up runtime and establish baseline goroutine count.
	_, baseGoroutines := forceGCAndReadMem()

	const epochSize = 100
	const maxGoroutineDelta = 4
	const maxHeapGrowthRatio = 2.5

	midPoint := totalIters / 2
	if midPoint < epochSize {
		midPoint = epochSize
	}

	var midHeapBaseline uint64
	var midHeapSet bool
	var maxSeenRatio float64
	var maxGoroutineSeenDelta int

	done := 0
	epochIdx := 0
	for done < totalIters {
		batch := epochSize
		if rem := totalIters - done; rem < batch {
			batch = rem
		}
		epochIdx++

		runSoakEpoch(t, rng, epochIdx, batch)
		done += batch

		ms, curGoroutines := forceGCAndReadMem()
		gDelta := curGoroutines - baseGoroutines
		if gDelta > maxGoroutineSeenDelta {
			maxGoroutineSeenDelta = gDelta
		}
		if gDelta > maxGoroutineDelta {
			t.Fatalf("soak checkpoint iter=%d/%d: goroutine delta=%d exceeds limit %d (base=%d, current=%d)",
				done, totalIters, gDelta, maxGoroutineDelta, baseGoroutines, curGoroutines)
		}

		if !midHeapSet && done >= midPoint {
			midHeapBaseline = ms.HeapAlloc
			if midHeapBaseline < 256*1024 {
				midHeapBaseline = 256 * 1024
			}
			midHeapSet = true
		} else if midHeapSet {
			ratio := float64(ms.HeapAlloc) / float64(midHeapBaseline)
			if ratio > maxSeenRatio {
				maxSeenRatio = ratio
			}
			if ratio > maxHeapGrowthRatio {
				t.Fatalf("soak checkpoint iter=%d/%d: live HeapAlloc=%d grew %.2fx over midpoint baseline=%d (limit %.2fx)",
					done, totalIters, ms.HeapAlloc, ratio, midHeapBaseline, maxHeapGrowthRatio)
			}
		}
	}

	t.Logf("soak complete: iters=%d epochs=%d baseGoroutines=%d maxGoroutineDelta=%d midHeap=%dB maxSecondHalfRatio=%.2fx",
		totalIters, epochIdx, baseGoroutines, maxGoroutineSeenDelta, midHeapBaseline, maxSeenRatio)
}

func runSoakEpoch(t *testing.T, rng *rand.Rand, epochIdx, cycles int) {
	t.Helper()

	stb := &soakTB{TB: t}
	env := New(stb)
	baseCtx := a11y.WithContext(env.Ctx())

	// Counters proving child owners (h.If, h.Switch, h.For rows, route pages) dispose cleanly.
	var branchMounts atomic.Int64
	var branchCleanups atomic.Int64
	var rowMounts atomic.Int64
	var rowCleanups atomic.Int64
	var routeCommits atomic.Int64
	var keepAliveMounts atomic.Int64

	// 1. Parallel pool + typed task for TaskDef.Run and parallel.Map fan-out.
	pReg := parallel.NewRegistry()
	computeTask := parallel.Define(pReg, "soak.compute", func(_ context.Context, in int) (int, error) {
		return in*3 + 7, nil
	})
	pool := parallel.NewPool(pReg, parallel.WithMaxWorkers(2), parallel.WithWarmWorkers(1))
	poolCtx := pool.BindRuntime(baseCtx)

	// 2. Reactive KeyedList + Selector + conditional/switch signals.
	nextRowID := 1
	initialRows := make([]soakRow, 0, 8)
	for i := 0; i < 8; i++ {
		initialRows = append(initialRows, soakRow{
			ID:    nextRowID,
			Label: fmt.Sprintf("row-%d", nextRowID),
			Score: nextRowID * 10,
		})
		nextRowID++
	}
	list := rx.NewKeyedList(initialRows, func(r soakRow) int { return r.ID })
	selectedID := rx.New(1)
	sel := rx.NewSelector(baseCtx, selectedID.Get)
	showPanel := rx.New(true)
	switchMode := rx.New("alpha")
	guardMode := rx.New(0) // 0=allow, 1=redirect, 2=deny

	// 3. Headless a11y widgets (Dialog, Menu, Tabs, Combobox).
	dialog := a11y.NewDialog(baseCtx, a11y.DialogOptions{
		AnnounceTitle: "Soak Dialog",
	})
	menu := a11y.NewMenu(baseCtx, a11y.MenuOptions{
		Items: []a11y.MenuItem{
			{ID: "open", Label: "Open"},
			{ID: "edit", Label: "Edit"},
			{ID: "disabled", Label: "Disabled", Disabled: true},
			{ID: "delete", Label: "Delete"},
		},
	})
	tabs := a11y.NewTabs(baseCtx, a11y.TabsOptions{
		Items: []a11y.TabItem{
			{ID: "t0", Label: "Overview"},
			{ID: "t1", Label: "Metrics"},
			{ID: "t2", Label: "Disabled", Disabled: true},
			{ID: "t3", Label: "Logs"},
		},
	})
	combo := a11y.NewCombobox(baseCtx, a11y.ComboboxOptions{
		Options: []a11y.ComboboxOption{
			{Value: "go", Label: "Go"},
			{Value: "wasm", Label: "WebAssembly"},
			{Value: "simd", Label: "SIMD128"},
			{Value: "rx", Label: "Reactive"},
		},
	})

	// 4. Full router.Mux with layouts, guards, and KeepAlive route.
	errGuardDenied := errors.New("soak guard denied")
	mux := router.New()
	mux.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.Div(h.Attr("data-testid", "route-err"), h.T(err.Error()))
	})
	mux.Layout(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.Attr("data-testid", "shell"),
			h.Nav(h.T("SoakNav")),
			h.Main(outlet),
		)
	}, func(r *router.Mux) {
		r.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
			branchMounts.Add(1)
			rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
			return h.Section(h.H1(h.T("Home")))
		})
		r.Handle("/items/{id}", func(ctx context.Context, rc *router.Context) h.Node {
			keepAliveMounts.Add(1)
			branchMounts.Add(1)
			idSig := rc.PathValueSignal("id")
			qSig := rc.QuerySignal("tab")
			rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
				_ = idSig.Get(tr)
				_ = qSig.Get(tr)
			})
			rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
			return h.Article(
				h.Attr("data-testid", "keepalive-item"),
				h.BindText(func(tr *rx.Track) string {
					return "item:" + idSig.Get(tr) + ":" + qSig.Get(tr)
				}),
			)
		}, router.KeepAlive())
		r.Handle("/protected", func(ctx context.Context, _ *router.Context) h.Node {
			branchMounts.Add(1)
			rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
			return h.Section(h.T("Secret"))
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			switch guardMode.Peek() {
			case 1:
				return router.SafeLocalRedirect("/login", "/", 302)
			case 2:
				return router.Deny(errGuardDenied)
			default:
				return router.Allow()
			}
		}))
		r.Handle("/login", func(ctx context.Context, _ *router.Context) h.Node {
			branchMounts.Add(1)
			rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
			return h.Section(h.T("Login"))
		})
		r.Handle("/settings", func(ctx context.Context, _ *router.Context) h.Node {
			branchMounts.Add(1)
			rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
			return h.Section(h.T("Settings"))
		})
	})

	// Mount reactive UI tree (KeyedList + Selector + h.For + h.If + h.Switch + a11y widgets)
	// plus a route outlet container driven by mux.Bind.
	dom := newTestDOM(stb, env, baseCtx, env.rootOwner)
	env.registerDOM(dom)

	outletNode := &domNode{kind: kindElement, tag: "div", attrs: map[string]string{"data-testid": "route-outlet"}}
	var activeRouteOwner *rx.Owner
	disposeActiveRoute := func() {
		if activeRouteOwner != nil {
			activeRouteOwner.Dispose()
			activeRouteOwner = nil
		}
		dom.clearChildren(outletNode)
	}
	rx.OnCleanup(baseCtx, disposeActiveRoute)

	rxinternal.BeginMount(env.rt)
	rootUI := h.Div(
		h.Attr("data-testid", "soak-root"),
		// Dynamic h.If child owner
		h.If(showPanel.Get, func(ctx context.Context) h.Node {
			branchMounts.Add(1)
			localMemo := rx.NewMemo(ctx, func(tr *rx.Track) int {
				return list.Len(tr)
			})
			rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
				_ = localMemo.Get(tr)
			})
			rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
			return h.Div(h.Attr("data-testid", "if-panel"), h.BindInt(localMemo.Get))
		}),
		// Dynamic h.Switch child owners
		h.Switch(switchMode.Get,
			h.Case("alpha", func(ctx context.Context) h.Node {
				branchMounts.Add(1)
				rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
				return h.Span(h.T("branch-alpha"))
			}),
			h.Case("beta", func(ctx context.Context) h.Node {
				branchMounts.Add(1)
				rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
				return h.Span(h.T("branch-beta"))
			}),
			h.Case("gamma", func(ctx context.Context) h.Node {
				branchMounts.Add(1)
				rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
				return h.Span(h.T("branch-gamma"))
			}),
			h.Default[string](func(ctx context.Context) h.Node {
				branchMounts.Add(1)
				rx.OnCleanup(ctx, func() { branchCleanups.Add(1) })
				return h.Span(h.T("branch-default"))
			}),
		),
		// KeyedList + Selector + h.For reconciliation
		h.Ul(
			h.Attr("data-testid", "soak-list"),
			h.For(list, func(ctx context.Context, row rx.Read[soakRow], idx rx.Read[int]) h.Node {
				rowMounts.Add(1)
				rowID := row.Peek().ID
				rx.OnCleanup(ctx, func() { rowCleanups.Add(1) })
				return h.Li(
					h.Attr("data-row-id", strconv.Itoa(rowID)),
					h.BindAttr("data-selected", func(tr *rx.Track) string {
						if sel.Is(tr, rowID) {
							return "true"
						}
						return "false"
					}),
					h.BindText(func(tr *rx.Track) string {
						r := row.Get(tr)
						return fmt.Sprintf("%d:%s:%d", idx.Get(tr), r.Label, r.Score)
					}),
				)
			}),
		),
		// Mounted a11y widgets
		h.Div(
			h.Button(append([]h.Item{h.T("Open Dialog")}, dialog.TriggerAttrs()...)...),
			h.Div(append([]h.Item{h.H2(append([]h.Item{h.T("Title")}, dialog.TitleAttrs()...)...)}, dialog.DialogAttrs()...)...),
			h.Button(append([]h.Item{h.T("Menu")}, menu.TriggerAttrs()...)...),
			h.Div(append([]h.Item{
				h.Button(append([]h.Item{h.T("Open")}, menu.ItemAttrs(0)...)...),
				h.Button(append([]h.Item{h.T("Edit")}, menu.ItemAttrs(1)...)...),
			}, menu.MenuAttrs()...)...),
			h.Div(append([]h.Item{
				h.Button(append([]h.Item{h.T("Overview")}, tabs.TabAttrs(0)...)...),
				h.Button(append([]h.Item{h.T("Metrics")}, tabs.TabAttrs(1)...)...),
			}, tabs.ListAttrs()...)...),
			h.Div(append([]h.Item{h.T("Panel0")}, tabs.PanelAttrs(0)...)...),
			h.Input(combo.InputAttrs()...),
			h.Div(append([]h.Item{
				h.Div(append([]h.Item{h.T("Go")}, combo.OptionAttrs(0)...)...),
				h.Div(append([]h.Item{h.T("Wasm")}, combo.OptionAttrs(1)...)...),
			}, combo.ListboxAttrs()...)...),
		),
	)
	dom.mountNode(baseCtx, dom.root, rootUI)
	dom.appendChild(dom.root, outletNode)
	rxinternal.EndMount(env.rt)

	rc := mux.Bind(baseCtx, "/", func(_ *router.MatchResult, node h.Node) {
		routeCommits.Add(1)
		disposeActiveRoute()
		activeRouteOwner = rx.NewChildOwner(env.rootOwner)
		routeCtx := rx.WithOwner(baseCtx, activeRouteOwner)
		rxinternal.BeginMount(env.rt)
		dom.mountNode(routeCtx, outletNode, node)
		rxinternal.EndMount(env.rt)
	})
	env.Flush()

	modes := []string{"alpha", "beta", "gamma", "other"}
	menuKeys := []string{"ArrowDown", "ArrowUp", "Home", "End", "Enter", "Escape"}
	tabKeys := []string{"ArrowRight", "ArrowLeft", "Home", "End"}
	comboKeys := []string{"ArrowDown", "ArrowUp", "Enter", "Escape"}
	comboQueries := []string{"", "g", "w", "s", "r", "zz"}

	for i := 0; i < cycles; i++ {
		switch rng.IntN(5) {
		case 0:
			// Router navigation across multiple routes + guards + KeepAlive.
			guardMode.Set(rng.IntN(3))
			switch rng.IntN(8) {
			case 0:
				rc.Navigate("/")
			case 1:
				rc.Navigate(fmt.Sprintf("/items/%d", 1+rng.IntN(4)))
			case 2:
				rc.Navigate(fmt.Sprintf("/items/%d?tab=%s", 1+rng.IntN(4), modes[rng.IntN(len(modes))]))
			case 3:
				rc.Navigate("/protected")
			case 4:
				rc.Navigate("/settings", router.WithReplace())
			case 5:
				rc.SetQuery("tab", modes[rng.IntN(len(modes))], router.WithReplace())
			case 6:
				rc.Back()
			case 7:
				rc.Forward()
			}

		case 1:
			// KeyedList mutations + Selector + h.For DOM reconciliation.
			cur := list.PeekAll()
			op := rng.IntN(6)
			switch op {
			case 0: // Append
				if len(cur) < 24 {
					item := soakRow{
						ID:    nextRowID,
						Label: fmt.Sprintf("row-%d", nextRowID),
						Score: rng.IntN(1000),
					}
					nextRowID++
					list.Append(item)
					selectedID.Set(item.ID)
				}
			case 1: // UpdateKey
				if len(cur) > 0 {
					target := cur[rng.IntN(len(cur))].ID
					list.UpdateKey(target, func(r *soakRow) {
						r.Score++
						r.Label = fmt.Sprintf("upd-%d-%d", r.ID, r.Score)
					})
					selectedID.Set(target)
				}
			case 2: // Swap
				if len(cur) >= 2 {
					a := rng.IntN(len(cur))
					b := rng.IntN(len(cur))
					if a != b {
						list.Swap(a, b)
					}
				}
			case 3: // RemoveKey
				if len(cur) > 0 {
					target := cur[rng.IntN(len(cur))].ID
					list.RemoveKey(target)
				}
			case 4: // SetAll
				n := 2 + rng.IntN(10)
				fresh := make([]soakRow, 0, n)
				// Mix reused keys and brand-new keys to stress keyed reconciliation.
				used := make(map[int]bool, n)
				for j := 0; j < n; j++ {
					var id int
					if len(cur) > 0 && rng.IntN(2) == 0 {
						id = cur[rng.IntN(len(cur))].ID
					} else {
						id = nextRowID
						nextRowID++
					}
					if used[id] {
						id = nextRowID
						nextRowID++
					}
					used[id] = true
					fresh = append(fresh, soakRow{
						ID:    id,
						Label: fmt.Sprintf("set-%d", id),
						Score: rng.IntN(500),
					})
				}
				list.SetAll(fresh)
				selectedID.Set(fresh[0].ID)
			case 5: // Clear
				list.Clear()
				selectedID.Set(-1)
			}

		case 2:
			// a11y Dialog, Menu, Tabs, Combobox open/close/keyboard cycles.
			switch rng.IntN(4) {
			case 0:
				switch rng.IntN(4) {
				case 0:
					dialog.Show()
				case 1:
					dialog.Close()
				case 2:
					dialog.Toggle()
				case 3:
					dialog.HandleKeyDown("Escape")
				}
			case 1:
				switch rng.IntN(4) {
				case 0:
					menu.Show()
				case 1:
					menu.Close()
				case 2:
					menu.HandleTriggerKey("ArrowDown")
				case 3:
					menu.HandleMenuKey(menuKeys[rng.IntN(len(menuKeys))])
				}
			case 2:
				if rng.IntN(2) == 0 {
					tabs.Select(rng.IntN(4))
				} else {
					tabs.HandleKeyDown(tabKeys[rng.IntN(len(tabKeys))])
				}
			case 3:
				switch rng.IntN(3) {
				case 0:
					combo.Query().Set(comboQueries[rng.IntN(len(comboQueries))])
				case 1:
					combo.HandleKeyDown(comboKeys[rng.IntN(len(comboKeys))])
				case 2:
					combo.SelectOption(rng.IntN(4))
				}
			}

		case 3:
			// parallel.Pool single task dispatch + parallel.Map fan-out.
			if rng.IntN(2) == 0 {
				in := rng.IntN(1000)
				out, err := computeTask.Run(poolCtx, in)
				if err != nil {
					t.Fatalf("epoch %d iter %d: computeTask.Run(%d) error: %v", epochIdx, i, in, err)
				}
				if out != in*3+7 {
					t.Fatalf("epoch %d iter %d: computeTask.Run(%d) got %d, want %d", epochIdx, i, in, out, in*3+7)
				}
			} else {
				n := 2 + rng.IntN(5)
				inputs := make([]int, n)
				for j := range inputs {
					inputs[j] = rng.IntN(500)
				}
				outs, err := parallel.Map(poolCtx, inputs, computeTask, parallel.WithConcurrency(2))
				if err != nil {
					t.Fatalf("epoch %d iter %d: parallel.Map error: %v", epochIdx, i, err)
				}
				if len(outs) != len(inputs) {
					t.Fatalf("epoch %d iter %d: parallel.Map len got %d, want %d", epochIdx, i, len(outs), len(inputs))
				}
				for j, v := range inputs {
					if outs[j] != v*3+7 {
						t.Fatalf("epoch %d iter %d: parallel.Map[%d] got %d, want %d", epochIdx, i, j, outs[j], v*3+7)
					}
				}
			}

		case 4:
			// Dynamic mount/unmount child owners via h.If / h.Switch.
			showPanel.Update(func(b bool) bool { return !b })
			switchMode.Set(modes[rng.IntN(len(modes))])
		}

		if i%10 == 0 {
			env.Clock().Advance(16 * time.Millisecond)
		}
		env.Flush()

		// Verify DOM list length always matches KeyedList length after flush.
		wantLen := list.PeekLen()
		ulEl := dom.ByTestID("soak-list")
		if ulEl.Exists() {
			var lis []*domNode
			dom.mu.RLock()
			collectNodesDFS(ulEl.node, func(n *domNode) bool {
				return n.kind == kindElement && n.tag == "li"
			}, &lis)
			dom.mu.RUnlock()
			if len(lis) != wantLen {
				t.Fatalf("epoch %d iter %d: h.For DOM <li> count=%d != KeyedList.PeekLen()=%d", epochIdx, i, len(lis), wantLen)
			}
		}
	}

	// Deterministic epoch teardown: shut down worker pool, dispose Env, assert zero leaks.
	if err := pool.Close(); err != nil {
		t.Fatalf("epoch %d: pool.Close: %v", epochIdx, err)
	}
	env.AssertNoLeaks()
	stb.runCleanups()

	// Every mounted dynamic branch and keyed list row owner must have run its cleanup.
	if bM, bC := branchMounts.Load(), branchCleanups.Load(); bM != bC {
		t.Fatalf("epoch %d: leaked branch child owners: mounts=%d cleanups=%d", epochIdx, bM, bC)
	}
	if rM, rC := rowMounts.Load(), rowCleanups.Load(); rM != rC {
		t.Fatalf("epoch %d: leaked KeyedList row owners: mounts=%d cleanups=%d", epochIdx, rM, rC)
	}
	if routeCommits.Load() == 0 {
		t.Fatalf("epoch %d: expected at least one route commit", epochIdx)
	}
	_ = keepAliveMounts.Load()
}
