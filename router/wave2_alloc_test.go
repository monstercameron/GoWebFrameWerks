package router

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

func wave2NoopPage(context.Context, *Context) h.Node { return h.None() }

// buildWave2Mux creates a Mux populated with n routes consisting of static routes,
// parameterized routes, and a wildcard subtree route. It returns the mux and
// representative target paths (static first/last, param last, wildcard, miss).
func buildWave2Mux(n int) (m *Mux, staticFirst, staticLast, paramLast, wildPath, missPath string) {
	m = New()
	m.Handle("/{$}", wave2NoopPage)
	m.Handle("/files/{path...}", wave2NoopPage)
	wildPath = "/files/assets/css/app.css"
	missPath = "/does/not/exist/here"

	remaining := n - 2
	if remaining < 2 {
		remaining = 2
	}
	numParam := remaining / 4
	if numParam < 1 {
		numParam = 1
	}
	numStatic := remaining - numParam

	for i := range numStatic {
		idx := strconv.Itoa(i)
		p := "/section/static/page-" + idx
		m.Handle(p, wave2NoopPage)
		if i == 0 {
			staticFirst = p
		}
		staticLast = p
	}
	for i := range numParam {
		idx := strconv.Itoa(i)
		m.Handle("/resources/item-"+idx+"/{id}", wave2NoopPage)
		paramLast = "/resources/item-" + idx + "/42"
	}
	return m, staticFirst, staticLast, paramLast, wildPath, missPath
}

func TestWave2AllocRouterHelpers(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	cases := []struct {
		name      string
		fn        func()
		maxAllocs float64
	}{
		{
			name: "normalizePath/clean",
			fn: func() {
				if got := normalizePath("/dashboard/settings"); got != "/dashboard/settings" {
					t.Fatalf("got %q, want /dashboard/settings", got)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "normalizePath/trailing_slash",
			fn: func() {
				if got := normalizePath("/dashboard/"); got != "/dashboard" {
					t.Fatalf("got %q, want /dashboard", got)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "parseRawURL/with_query_and_hash",
			fn: func() {
				p, q, hash := parseRawURL("/users/42?tab=profile#top")
				if p != "/users/42" || q != "tab=profile" || hash != "top" {
					t.Fatalf("got (%q,%q,%q)", p, q, hash)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "splitPathSegments/root",
			fn: func() {
				if segs := splitPathSegments("/"); segs != nil {
					t.Fatalf("got %v, want nil", segs)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "splitPathSegments/3_segs",
			fn: func() {
				if segs := splitPathSegments("/users/42/profile"); len(segs) != 3 {
					t.Fatalf("got len %d, want 3", len(segs))
				}
			},
			maxAllocs: 1,
		},
		{
			name: "parseQuery/3_params",
			fn: func() {
				q := parseQuery("a=1&b=2&c=3")
				if len(q) != 3 {
					t.Fatalf("got %d params, want 3", len(q))
				}
			},
			maxAllocs: 5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allocs := testing.AllocsPerRun(100, tc.fn)
			t.Logf("%s: %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("%s allocs = %.2f, want <= %.2f", tc.name, allocs, tc.maxAllocs)
			}
		})
	}
}

func TestWave2AllocMatchScaling(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	sizes := []int{10, 100, 1000}

	for _, n := range sizes {
		m, staticFirst, staticLast, paramLast, wildPath, missPath := buildWave2Mux(n)
		cases := []struct {
			kind      string
			path      string
			wantHit   bool
			wantParam string
			maxAllocs float64
		}{
			{kind: "static_first", path: staticFirst, wantHit: true, maxAllocs: 1},
			{kind: "static_last", path: staticLast, wantHit: true, maxAllocs: 1},
			{kind: "param_last", path: paramLast, wantHit: true, wantParam: "42", maxAllocs: 3},
			{kind: "wildcard", path: wildPath, wantHit: true, wantParam: "assets/css/app.css", maxAllocs: 4},
			{kind: "miss", path: missPath, wantHit: false, maxAllocs: 1},
		}

		for _, tc := range cases {
			name := "n=" + strconv.Itoa(n) + "/" + tc.kind
			t.Run(name, func(t *testing.T) {
				var route *compiledRoute
				var params map[string]string
				allocs := testing.AllocsPerRun(50, func() {
					route, params = m.root.match(tc.path)
				})
				if (route != nil) != tc.wantHit {
					t.Fatalf("match(%q) hit = %v, want %v", tc.path, route != nil, tc.wantHit)
				}
				if tc.wantParam != "" {
					found := false
					for _, v := range params {
						if v == tc.wantParam {
							found = true
							break
						}
					}
					if !found {
						t.Fatalf("match(%q) params = %v, want value %q", tc.path, params, tc.wantParam)
					}
				}
				t.Logf("match %s: %.2f allocs/op (ceiling %.2f)", name, allocs, tc.maxAllocs)
				if allocs > tc.maxAllocs {
					t.Errorf("match %s allocs = %.2f, want <= %.2f", name, allocs, tc.maxAllocs)
				}
			})
		}
	}
}

func TestWave2AllocOverlappingCatchAll(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	// Verify whether a catch-all /{rest...} registered first causes extra
	// discarded param allocations when a more-specific static route matches.
	m := New()
	m.Handle("/{rest...}", wave2NoopPage)
	for i := range 100 {
		m.Handle("/static/page-"+strconv.Itoa(i), wave2NoopPage)
	}
	var route *compiledRoute
	var params map[string]string
	allocs := testing.AllocsPerRun(50, func() {
		route, params = m.root.match("/static/page-99")
	})
	if route == nil || route.pattern.raw != "/static/page-99" {
		t.Fatalf("got route %v, want /static/page-99", route)
	}
	if len(params) != 0 {
		t.Fatalf("got params %v, want empty", params)
	}
	t.Logf("overlapping catch-all -> static hit: %.2f allocs/op (catch-all allocates discarded params before static wins)", allocs)
	if allocs > 5 {
		t.Errorf("overlapping catch-all allocs = %.2f, want <= 5", allocs)
	}
}

func measureMedianNsPerOp(fn func()) float64 {
	// Warm up once before timing.
	for range 256 {
		fn()
	}
	const (
		samples = 3
		chunk   = 256
		minDur  = 10 * time.Millisecond
	)
	runs := make([]float64, samples)
	for s := range samples {
		start := time.Now()
		totalIters := 0
		var elapsed time.Duration
		for elapsed < minDur {
			for range chunk {
				fn()
			}
			totalIters += chunk
			elapsed = time.Since(start)
		}
		runs[s] = float64(elapsed.Nanoseconds()) / float64(totalIters)
	}
	slices.Sort(runs)
	return runs[samples/2]
}

func TestWave2RouterMatchScalingRatios(t *testing.T) {
	sizes := []int{10, 100, 1000}
	kinds := []string{"static_last", "param_last", "wildcard", "miss"}
	nsPerOp := make(map[string]map[int]float64, len(kinds))
	for _, k := range kinds {
		nsPerOp[k] = make(map[int]float64, len(sizes))
	}

	for _, n := range sizes {
		m, _, staticLast, paramLast, wildPath, missPath := buildWave2Mux(n)
		targets := map[string]string{
			"static_last": staticLast,
			"param_last":  paramLast,
			"wildcard":    wildPath,
			"miss":        missPath,
		}
		for _, k := range kinds {
			p := targets[k]
			ns := measureMedianNsPerOp(func() {
				_, _ = m.root.match(p)
			})
			nsPerOp[k][n] = ns
			t.Logf("match scaling %-12s n=%4d: %8.1f ns/op", k, n, ns)
		}
	}

	// Note: router/matcher.go uses a linear scan over r.routes (spec.md §7 does
	// not claim O(1)/O(log N) matching). Assert cost does not explode superlinearly
	// (generous ceiling of 400x for a 100x route-count increase from 10 -> 1000)
	// and report exact measured ratios.
	for _, k := range kinds {
		base := nsPerOp[k][10]
		if base <= 0 {
			t.Fatalf("match scaling %s n=10 measured non-positive ns/op: %v", k, base)
		}
		r100 := nsPerOp[k][100] / base
		r1000 := nsPerOp[k][1000] / base
		t.Logf("ratio %-12s: 100/10=%.2fx  1000/10=%.2fx", k, r100, r1000)
		if r1000 > 400 {
			t.Errorf("match scaling %s 1000/10 ratio = %.2fx, want <= 400x", k, r1000)
		}
	}
}

func TestWave2AllocResolve(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	m, _, staticLast, paramLast, wildPath, missPath := buildWave2Mux(100)
	ctx := context.Background()
	cases := []struct {
		name      string
		rawURL    string
		wantStat  int
		maxAllocs float64
	}{
		{name: "static_hit", rawURL: staticLast, wantStat: 200, maxAllocs: 12},
		{name: "param_hit", rawURL: paramLast, wantStat: 200, maxAllocs: 14},
		{name: "wildcard_hit", rawURL: wildPath, wantStat: 200, maxAllocs: 16},
		{name: "miss_404", rawURL: missPath, wantStat: 404, maxAllocs: 12},
	}

	// A fwdev build also names each signal Resolve creates from its source line,
	// 12 allocations for the two signals here. No shipped build does that.
	var devAllocs float64
	if devhook.Enabled {
		devAllocs = 12
	}
	for _, tc := range cases {
		tc.maxAllocs += devAllocs
		t.Run(tc.name, func(t *testing.T) {
			var res *MatchResult
			var err error
			allocs := testing.AllocsPerRun(50, func() {
				res, err = m.Resolve(ctx, tc.rawURL)
			})
			if err != nil {
				t.Fatalf("Resolve(%q) unexpected error: %v", tc.rawURL, err)
			}
			if res.Status != tc.wantStat {
				t.Fatalf("Resolve(%q) status = %d, want %d", tc.rawURL, res.Status, tc.wantStat)
			}
			t.Logf("Resolve(%s): %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("Resolve(%s) allocs = %.2f, want <= %.2f", tc.name, allocs, tc.maxAllocs)
			}
		})
	}
}

func BenchmarkWave2RouterMatchScaling(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		m, staticFirst, staticLast, paramLast, wildPath, missPath := buildWave2Mux(n)
		suffix := "_" + strconv.Itoa(n)

		b.Run("static_first"+suffix, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = m.root.match(staticFirst)
			}
		})
		b.Run("static_last"+suffix, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = m.root.match(staticLast)
			}
		})
		b.Run("param_last"+suffix, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = m.root.match(paramLast)
			}
		})
		b.Run("wildcard"+suffix, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = m.root.match(wildPath)
			}
		})
		b.Run("miss"+suffix, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = m.root.match(missPath)
			}
		})
	}
}

func BenchmarkWave2RouterHelpers(b *testing.B) {
	b.Run("normalizePath/clean", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = normalizePath("/dashboard/settings")
		}
	})
	b.Run("parseRawURL", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _, _ = parseRawURL("/users/42?tab=profile#top")
		}
	})
	b.Run("parsePattern/param", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = parsePattern("/users/{id}/posts/{postID}")
		}
	})
	b.Run("parseQuery", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = parseQuery("a=1&b=2&c=3")
		}
	})
}
