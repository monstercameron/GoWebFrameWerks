//go:build !js || !wasm

package jswidgetwrappers

import (
	"context"
	"math"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

type mockBridgeRecorder struct {
	mountCount   int
	destroyCount int
	updates      []map[string]any
}

func (r *mockBridgeRecorder) register(globalName string) func() {
	inst := map[string]func(args ...any) any{
		"update": func(args ...any) any {
			if len(args) > 0 {
				if m, ok := args[0].(map[string]any); ok {
					r.updates = append(r.updates, m)
				}
			}
			return nil
		},
		"destroy": func(_ ...any) any {
			r.destroyCount++
			return nil
		},
	}
	bridge := map[string]func(args ...any) any{
		"mount": func(_ ...any) any {
			r.mountCount++
			return inst
		},
	}
	return interop.SetMockGlobal(globalName, bridge)
}

func buildShowcaseApp(
	chartSig *rx.Signal[ChartProps],
	editorSig *rx.Signal[EditorProps],
	mapSig *rx.Signal[MapProps],
	gridSig *rx.Signal[GridProps],
	onEditorChange func(string),
) *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		return h.Main(
			ChartWidget(ctx, ChartConfig{
				Props: chartSig.Get,
				Attrs: []h.Item{h.TestID("chart-host")},
			}),
			CodeEditorWidget(ctx, EditorConfig{
				Props:    editorSig.Get,
				OnChange: onEditorChange,
				Attrs:    []h.Item{h.TestID("editor-host")},
			}),
			MapWidget(ctx, MapConfig{
				Props: mapSig.Get,
				Attrs: []h.Item{h.TestID("map-host")},
			}),
			DataGridWidget(ctx, GridConfig{
				Props: gridSig.Get,
				Attrs: []h.Item{h.TestID("grid-host")},
			}),
		)
	})
	return app.New(mux)
}

func TestSSRFallbackMarkupAndStrictCSP(t *testing.T) {
	chartSig := rx.NewEqual(ChartProps{
		Title:  "Quarterly Revenue",
		Labels: []string{"Q1", "Q2"},
		Values: []float64{120.5, 185},
		Kind:   "line",
	}, chartPropsEqual)
	editorSig := rx.New(EditorProps{
		Language: "go",
		Value:    "package main\nfunc main() {}",
		ReadOnly: false,
		Theme:    "dark",
	})
	mapSig := rx.New(MapProps{
		Lat:         37.7749,
		Lng:         -122.4194,
		Zoom:        12,
		MarkerLabel: "San Francisco",
	})
	gridSig := rx.NewEqual(GridProps{
		Columns:  []string{"Name", "Role", "Status"},
		RowCount: 42,
		Filter:   "active",
	}, gridPropsEqual)

	a := buildShowcaseApp(chartSig, editorSig, mapSig, gridSig, nil)
	env := testkit.New(t, testkit.WithApp(a))

	ssr := env.RenderSSR("/")
	if ssr.Status != http.StatusOK {
		t.Fatalf("SSR status = %d, want %d", ssr.Status, http.StatusOK)
	}

	// Render the widget subtree directly to verify zero inline style= or <script> tags.
	subtreeHTML := app.RenderNodeSSR(env.Ctx(), h.Main(
		ChartWidget(env.Ctx(), ChartConfig{Props: chartSig.Get, Attrs: []h.Item{h.TestID("chart-host")}}),
		CodeEditorWidget(env.Ctx(), EditorConfig{Props: editorSig.Get, Attrs: []h.Item{h.TestID("editor-host")}}),
		MapWidget(env.Ctx(), MapConfig{Props: mapSig.Get, Attrs: []h.Item{h.TestID("map-host")}}),
		DataGridWidget(env.Ctx(), GridConfig{Props: gridSig.Get, Attrs: []h.Item{h.TestID("grid-host")}}),
	), nil, nil, nil)

	lowerSubtree := strings.ToLower(subtreeHTML)
	if strings.Contains(lowerSubtree, "style=") {
		t.Fatalf("SSR widget markup must contain zero inline style= attributes, got: %s", subtreeHTML)
	}
	if strings.Contains(lowerSubtree, "<script") {
		t.Fatalf("SSR widget markup must contain zero <script> tags, got: %s", subtreeHTML)
	}

	wantSubstrings := []string{
		`data-fw-widget="chart-widget"`,
		`<figure data-fw-ssr-fallback="chart"`,
		`<figcaption>`,
		`Quarterly Revenue (line)`,
		`Q1: 120.5, Q2: 185`,
		`data-fw-widget="code-editor"`,
		`<pre data-fw-ssr-fallback="code-editor"`,
		`<code class="language-go"`,
		`package main`,
		`data-fw-widget="map-widget"`,
		`data-fw-ssr-fallback="map"`,
		`San Francisco - 37.7749, -122.4194 (zoom 12)`,
		`data-fw-widget="data-grid"`,
		`data-fw-ssr-fallback="data-grid"`,
		`Columns: Name, Role, Status | Rows: 42 | Filter: active`,
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(ssr.HTML, want) {
			t.Errorf("SSR HTML missing %q", want)
		}
	}

	// HydrateSSR verifies SSR-to-client parity and zero hydration mismatches.
	dom := env.HydrateSSR("/")
	for _, id := range []string{"chart-host", "editor-host", "map-host", "grid-host"} {
		if !dom.ByTestID(id).Exists() {
			t.Fatalf("hydrated DOM missing host %q", id)
		}
	}

	env.AssertNoLeaks()
}

func TestScriptPolicyAndSRIValidation(t *testing.T) {
	defaults := []struct {
		name   string
		policy interop.ScriptPolicy
	}{
		{name: "chart", policy: DefaultChartScriptPolicy()},
		{name: "editor", policy: DefaultEditorScriptPolicy()},
		{name: "map", policy: DefaultMapScriptPolicy()},
		{name: "grid", policy: DefaultGridScriptPolicy()},
	}

	for _, d := range defaults {
		t.Run("default_"+d.name, func(t *testing.T) {
			if err := ValidateStrictScriptPolicy(d.policy); err != nil {
				t.Fatalf("ValidateStrictScriptPolicy(%s) failed: %v", d.name, err)
			}
			if !strings.HasPrefix(d.policy.Integrity, "sha384-") {
				t.Fatalf("%s default policy missing sha384 Integrity: %q", d.name, d.policy.Integrity)
			}
			if strings.HasPrefix(strings.ToLower(d.policy.Src), "https://") && len(d.policy.AllowedOrigins) == 0 {
				t.Fatalf("%s external https policy must declare AllowedOrigins", d.name)
			}
		})
	}

	badPolicies := []struct {
		name   string
		policy interop.ScriptPolicy
	}{
		{
			name:   "missing_integrity_same_origin",
			policy: interop.ScriptPolicy{Src: "/static/widgets/chart.js"},
		},
		{
			name: "missing_integrity_https",
			policy: interop.ScriptPolicy{
				Src:            "https://cdn.jsdelivr.net/npm/chart.js",
				AllowedOrigins: []string{"https://cdn.jsdelivr.net"},
			},
		},
		{
			name:   "invalid_sri_algorithm",
			policy: interop.ScriptPolicy{Src: "/static/widgets/chart.js", Integrity: "md5-abc123"},
		},
		{
			name:   "invalid_sri_chars",
			policy: interop.ScriptPolicy{Src: "/static/widgets/chart.js", Integrity: "sha384-not valid!"},
		},
		{
			name:   "javascript_scheme",
			policy: interop.ScriptPolicy{Src: "javascript:alert(1)", Integrity: "sha384-AAAA"},
		},
		{
			name:   "unlisted_https_origin",
			policy: interop.ScriptPolicy{Src: "https://evil.example/x.js", Integrity: "sha384-AAAA"},
		},
		{
			name:   "http_scheme",
			policy: interop.ScriptPolicy{Src: "http://cdn.jsdelivr.net/x.js", Integrity: "sha384-AAAA", AllowedOrigins: []string{"http://cdn.jsdelivr.net"}},
		},
	}

	for _, tc := range badPolicies {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if err := ValidateStrictScriptPolicy(tc.policy); err == nil {
				t.Fatalf("ValidateStrictScriptPolicy(%+v) = nil, want error", tc.policy)
			}

			env := testkit.New(t)
			var gotErr error
			node := ChartWidget(env.Ctx(), ChartConfig{
				Props: func(_ *rx.Track) ChartProps {
					return ChartProps{Title: "Blocked"}
				},
				Script: &tc.policy,
				OnError: func(err error) {
					gotErr = err
				},
			})
			if gotErr == nil {
				t.Fatalf("expected OnError for rejected policy %q", tc.name)
			}
			if node == nil {
				t.Fatal("expected h.None() node, got nil")
			}
			env.AssertNoLeaks()
		})
	}
}

func TestPropsEqualityComparators(t *testing.T) {
	c1 := ChartProps{Title: "CPU", Labels: []string{"a", "b"}, Values: []float64{1.5, math.NaN()}, Kind: "line"}
	c2 := ChartProps{Title: "CPU", Labels: []string{"a", "b"}, Values: []float64{1.5, math.NaN()}, Kind: "line"}
	c3 := ChartProps{Title: "CPU", Labels: []string{"a", "b"}, Values: []float64{1.5, 2.0}, Kind: "line"}
	if !chartPropsEqual(c1, c2) {
		t.Fatal("chartPropsEqual should treat equal slices and NaN values as equal")
	}
	if chartPropsEqual(c1, c3) {
		t.Fatal("chartPropsEqual should detect value changes")
	}

	if !coordsEqual(37.7749, -122.4194, 37.7749, -122.4194) {
		t.Fatal("coordsEqual should match identical coordinates")
	}
	if !coordsEqual(math.NaN(), 10, math.NaN(), 10) {
		t.Fatal("coordsEqual should treat NaN==NaN safely")
	}
	if coordsEqual(37.7749, -122.4194, 37.7750, -122.4194) {
		t.Fatal("coordsEqual should detect latitude change")
	}
}

func TestReactiveUpdatesOnChangeAndLeakFreeDisposal(t *testing.T) {
	chartRec := &mockBridgeRecorder{}
	editorRec := &mockBridgeRecorder{}
	mapRec := &mockBridgeRecorder{}
	gridRec := &mockBridgeRecorder{}

	defer chartRec.register(ChartGlobal)()
	defer editorRec.register(EditorGlobal)()
	defer mapRec.register(MapGlobal)()
	defer gridRec.register(GridGlobal)()

	// Use always-false signal equality to prove widget Equal comparators suppress redundant updates.
	chartSig := rx.NewEqual(ChartProps{
		Title:  "Throughput",
		Labels: []string{"t0", "t1"},
		Values: []float64{10, 20},
		Kind:   "bar",
	}, func(_, _ ChartProps) bool { return false })

	editorSig := rx.NewEqual(EditorProps{
		Language: "go",
		Value:    "const x = 1",
		ReadOnly: false,
		Theme:    "dark",
	}, func(_, _ EditorProps) bool { return false })

	mapSig := rx.NewEqual(MapProps{
		Lat:         40.7128,
		Lng:         -74.0060,
		Zoom:        10,
		MarkerLabel: "NYC",
	}, func(_, _ MapProps) bool { return false })

	gridSig := rx.NewEqual(GridProps{
		Columns:  []string{"ID", "Host"},
		RowCount: 100,
		Filter:   "",
	}, func(_, _ GridProps) bool { return false })

	var editorChanges []string
	a := buildShowcaseApp(chartSig, editorSig, mapSig, gridSig, func(val string) {
		editorChanges = append(editorChanges, val)
	})

	env := testkit.New(t, testkit.WithApp(a))
	dom := env.HydrateSSR("/")

	// Verify initial mounts and initial updates.
	for name, rec := range map[string]*mockBridgeRecorder{
		"chart":  chartRec,
		"editor": editorRec,
		"map":    mapRec,
		"grid":   gridRec,
	} {
		if rec.mountCount != 1 {
			t.Fatalf("%s mountCount = %d, want 1", name, rec.mountCount)
		}
		if len(rec.updates) != 1 {
			t.Fatalf("%s initial updates = %d, want 1", name, len(rec.updates))
		}
	}

	// Setting identical props must be cut off by each widget's Equal comparator.
	chartSig.Set(ChartProps{Title: "Throughput", Labels: []string{"t0", "t1"}, Values: []float64{10, 20}, Kind: "bar"})
	editorSig.Set(EditorProps{Language: "go", Value: "const x = 1", ReadOnly: false, Theme: "dark"})
	mapSig.Set(MapProps{Lat: 40.7128, Lng: -74.0060, Zoom: 10, MarkerLabel: "NYC"})
	gridSig.Set(GridProps{Columns: []string{"ID", "Host"}, RowCount: 100, Filter: ""})
	env.Flush()

	if len(chartRec.updates) != 1 || len(editorRec.updates) != 1 || len(mapRec.updates) != 1 || len(gridRec.updates) != 1 {
		t.Fatalf("expected Equal comparators to suppress no-op updates: chart=%d editor=%d map=%d grid=%d",
			len(chartRec.updates), len(editorRec.updates), len(mapRec.updates), len(gridRec.updates))
	}

	// Setting distinct props must push updates into each mounted JS widget.
	chartSig.Set(ChartProps{Title: "Throughput", Labels: []string{"t0", "t1"}, Values: []float64{10, 42}, Kind: "line"})
	editorSig.Set(EditorProps{Language: "go", Value: "const x = 2", ReadOnly: false, Theme: "light"})
	mapSig.Set(MapProps{Lat: 47.6062, Lng: -122.3321, Zoom: 11, MarkerLabel: "Seattle"})
	gridSig.Set(GridProps{Columns: []string{"ID", "Host", "Region"}, RowCount: 250, Filter: "us-west"})
	env.Flush()

	if len(chartRec.updates) != 2 || chartRec.updates[1]["kind"] != "line" {
		t.Fatalf("chart update mismatch: %+v", chartRec.updates)
	}
	if len(editorRec.updates) != 2 || editorRec.updates[1]["theme"] != "light" {
		t.Fatalf("editor update mismatch: %+v", editorRec.updates)
	}
	if len(mapRec.updates) != 2 || mapRec.updates[1]["markerLabel"] != "Seattle" {
		t.Fatalf("map update mismatch: %+v", mapRec.updates)
	}
	if len(gridRec.updates) != 2 || gridRec.updates[1]["filter"] != "us-west" {
		t.Fatalf("grid update mismatch: %+v", gridRec.updates)
	}

	// CodeEditorWidget OnChange callback fires when editable and suppresses when ReadOnly.
	dom.ByTestID("editor-host").Change("package main\n// edited")
	if len(editorChanges) != 1 || editorChanges[0] != "package main\n// edited" {
		t.Fatalf("editorChanges = %v, want edited value", editorChanges)
	}

	editorSig.Set(EditorProps{Language: "go", Value: "package main\n// edited", ReadOnly: true, Theme: "light"})
	env.Flush()
	dom.ByTestID("editor-host").Change("should-ignore")
	if len(editorChanges) != 1 {
		t.Fatalf("expected ReadOnly editor to ignore Change, got %v", editorChanges)
	}

	// AssertNoLeaks disposes the reactive root and verifies zero leaks + single destroy() per widget.
	env.AssertNoLeaks()

	for name, rec := range map[string]*mockBridgeRecorder{
		"chart":  chartRec,
		"editor": editorRec,
		"map":    mapRec,
		"grid":   gridRec,
	} {
		if rec.destroyCount != 1 {
			t.Fatalf("%s destroyCount = %d, want 1", name, rec.destroyCount)
		}
	}
}

func TestScriptLoaderAndConditionalSubtreeUnmount(t *testing.T) {
	chartRec := &mockBridgeRecorder{}
	defer chartRec.register(ChartGlobal)()

	var loaded []interop.ScriptPolicy
	showChart := rx.New(true)
	chartSig := rx.NewEqual(ChartProps{
		Title:  "Latency",
		Labels: []string{"p50", "p99"},
		Values: []float64{12, 48},
		Kind:   "bar",
	}, chartPropsEqual)

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.If(showChart.Get, func(subCtx context.Context) h.Node {
			subCtx = interop.WithScriptLoader(subCtx, func(_ context.Context, p interop.ScriptPolicy) error {
				loaded = append(loaded, p)
				return nil
			})
			return ChartWidget(subCtx, ChartConfig{
				Props: chartSig.Get,
				Attrs: []h.Item{h.TestID("conditional-chart")},
			})
		})
	})

	if !dom.ByTestID("conditional-chart").Exists() {
		t.Fatal("expected conditional chart to mount")
	}
	if len(loaded) != 1 || loaded[0].Integrity == "" {
		t.Fatalf("expected ScriptLoader to receive SRI policy once, got %+v", loaded)
	}
	if chartRec.mountCount != 1 || chartRec.destroyCount != 0 {
		t.Fatalf("unexpected counts before unmount: mount=%d destroy=%d", chartRec.mountCount, chartRec.destroyCount)
	}

	// Unmounting the h.If branch must dispose the widget and invoke destroy() once.
	showChart.Set(false)
	dom.Flush()
	if dom.ByTestID("conditional-chart").Exists() {
		t.Fatal("expected conditional chart to unmount")
	}
	if chartRec.destroyCount != 1 {
		t.Fatalf("destroyCount after h.If unmount = %d, want 1", chartRec.destroyCount)
	}
}

func TestWasmDepsNoBannedImports(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", ".")
	cmd.Env = append(os.Environ(),
		"GOOS=js",
		"GOARCH=wasm",
		"GOEXPERIMENT=nojsonv2",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps failed: %v\n%s", err, out)
	}

	banned := []string{
		"reflect",
		"net/http",
		"encoding/json",
		"encoding/json/v2",
		"fmt",
		"regexp",
		"github.com/monstercameron/GoWebFrameWerks/rpc",
		"github.com/monstercameron/GoWebFrameWerks/parallel",
	}
	deps := make(map[string]struct{})
	for line := range strings.SplitSeq(string(out), "\n") {
		pkg := strings.TrimSpace(line)
		if pkg != "" {
			deps[pkg] = struct{}{}
		}
	}
	for _, pkg := range banned {
		if _, found := deps[pkg]; found {
			t.Errorf("js/wasm build unexpectedly depends on banned package %q", pkg)
		}
	}
}
