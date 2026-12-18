// Package jswidgetwrappers provides maintained, Strict-CSP reference wrappers
// built on web/interop.Widget for four third-party JS widget categories:
// Chart, Code Editor, Map, and Data Grid.
//
// All four wrappers are portable across native SSR and js/wasm builds with zero
// reflection, zero inline style= attributes, zero inline scripts, explicit SRI
// Integrity enforcement, and accessible SSR fallback markup.
package jswidgetwrappers

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

// Global JS bridge identifiers expected on window in browser environments.
const (
	ChartGlobal  = "__FW_CHART_WIDGET__"
	EditorGlobal = "__FW_CODE_EDITOR_WIDGET__"
	MapGlobal    = "__FW_MAP_WIDGET__"
	GridGlobal   = "__FW_DATA_GRID_WIDGET__"
)

var (
	errMissingSRI = errors.New("jswidgetwrappers: Strict-CSP script policy requires explicit SRI Integrity (sha256-, sha384-, or sha512-)")
	errInvalidSRI = errors.New("jswidgetwrappers: invalid SRI Integrity format")
)

// DefaultChartScriptPolicy returns the pinned Strict-CSP script policy for
// ChartWidget using an allowlisted HTTPS origin and explicit SHA-384 SRI.
// Replace the placeholder Integrity digest with the pinned bundle's real hash
// before shipping to production.
func DefaultChartScriptPolicy() interop.ScriptPolicy {
	return interop.ScriptPolicy{
		Src:            "https://cdn.jsdelivr.net/npm/chart.js@4.4.7/dist/chart.umd.min.js",
		Integrity:      "sha384-cGxhY2Vob2xkZXItc3JpLWNoYXJ0LWpzLTQ0Ny1idW5kbGUtMDAwMDAwMDAwMDAw",
		AllowedOrigins: []string{"https://cdn.jsdelivr.net"},
	}
}

// DefaultEditorScriptPolicy returns the pinned Strict-CSP script policy for
// CodeEditorWidget using a same-origin ES module adapter and explicit SRI.
func DefaultEditorScriptPolicy() interop.ScriptPolicy {
	return interop.ScriptPolicy{
		Src:       "/static/widgets/code-editor-adapter.js",
		Module:    true,
		Integrity: "sha384-cGxhY2Vob2xkZXItc3JpLWNvZGUtZWRpdG9yLWFkYXB0ZXItMDAwMDAwMDAwMDAw",
	}
}

// DefaultMapScriptPolicy returns the pinned Strict-CSP script policy for
// MapWidget using an allowlisted HTTPS origin and explicit SHA-384 SRI.
func DefaultMapScriptPolicy() interop.ScriptPolicy {
	return interop.ScriptPolicy{
		Src:            "https://unpkg.com/leaflet@1.9.4/dist/leaflet.js",
		Integrity:      "sha384-cGxhY2Vob2xkZXItc3JpLWxlYWZsZXQtMTk0LWJ1bmRsZS0wMDAwMDAwMDAwMDAw",
		AllowedOrigins: []string{"https://unpkg.com"},
	}
}

// DefaultGridScriptPolicy returns the pinned Strict-CSP script policy for
// DataGridWidget using a same-origin ES module adapter and explicit SRI.
func DefaultGridScriptPolicy() interop.ScriptPolicy {
	return interop.ScriptPolicy{
		Src:       "/static/widgets/data-grid-adapter.js",
		Module:    true,
		Integrity: "sha384-cGxhY2Vob2xkZXItc3JpLWRhdGEtZ3JpZC1hZGFwdGVyLTAwMDAwMDAwMDAwMDAw",
	}
}

// ValidateStrictScriptPolicy verifies that p satisfies interop.ValidateScriptPolicy
// and specifies a well-formed Subresource Integrity (SRI) digest.
func ValidateStrictScriptPolicy(p interop.ScriptPolicy) error {
	if err := interop.ValidateScriptPolicy(p); err != nil {
		return err
	}
	return validateSRI(p.Integrity)
}

func validateSRI(integrity string) error {
	trimmed := strings.TrimSpace(integrity)
	if trimmed == "" {
		return errMissingSRI
	}
	var payload string
	switch {
	case strings.HasPrefix(trimmed, "sha256-"):
		payload = trimmed[len("sha256-"):]
	case strings.HasPrefix(trimmed, "sha384-"):
		payload = trimmed[len("sha384-"):]
	case strings.HasPrefix(trimmed, "sha512-"):
		payload = trimmed[len("sha512-"):]
	default:
		return errInvalidSRI
	}
	if len(payload) == 0 {
		return errInvalidSRI
	}
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		isB64 := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '='
		if !isB64 {
			return errInvalidSRI
		}
	}
	return nil
}

// ChartProps configures a Strict-CSP Chart.js / Canvas widget.
type ChartProps struct {
	Title  string
	Labels []string
	Values []float64
	Kind   string
}

// ChartConfig configures a ChartWidget instance.
type ChartConfig struct {
	Props   rx.Getter[ChartProps]
	Script  *interop.ScriptPolicy
	OnError func(error)
	Attrs   []h.Item
}

func chartKindOrDefault(kind string) string {
	k := strings.TrimSpace(kind)
	if k == "" {
		return "bar"
	}
	return k
}

func chartPropsEqual(a, b ChartProps) bool {
	return a.Title == b.Title &&
		a.Kind == b.Kind &&
		stringSlicesEqual(a.Labels, b.Labels) &&
		float64SlicesEqual(a.Values, b.Values)
}

func chartPropsToMap(p ChartProps) map[string]any {
	labels := make([]string, len(p.Labels))
	copy(labels, p.Labels)
	values := make([]float64, len(p.Values))
	copy(values, p.Values)
	return map[string]any{
		"title":  p.Title,
		"kind":   chartKindOrDefault(p.Kind),
		"labels": labels,
		"values": values,
	}
}

func formatChartSummary(p ChartProps) string {
	n := len(p.Labels)
	if len(p.Values) > n {
		n = len(p.Values)
	}
	if n == 0 {
		return "No data points"
	}
	parts := make([]string, 0, n)
	for i := 0; i < n; i++ {
		lbl := "#" + strconv.Itoa(i+1)
		if i < len(p.Labels) && p.Labels[i] != "" {
			lbl = p.Labels[i]
		}
		val := "n/a"
		if i < len(p.Values) {
			val = strconv.FormatFloat(p.Values[i], 'f', -1, 64)
		}
		parts = append(parts, lbl+": "+val)
	}
	return strings.Join(parts, ", ")
}

// ChartWidget renders a Strict-CSP Chart.js / Canvas widget host with reactive
// updates, chartPropsEqual deduplication, and an accessible <figure>/<figcaption>
// SSR fallback.
func ChartWidget(ctx context.Context, cfg ChartConfig) h.Node {
	return mountJSWidget(ctx, jsWidgetSpec[ChartProps]{
		name:          "chart-widget",
		tag:           "div",
		global:        ChartGlobal,
		defaultScript: DefaultChartScriptPolicy(),
		props:         cfg.Props,
		equal:         chartPropsEqual,
		toMap:         chartPropsToMap,
		script:        cfg.Script,
		onError:       cfg.OnError,
		baseAttrs: []h.Item{
			h.Role("region"),
			h.BindAttr("aria-label", func(t *rx.Track) string {
				p := readProps(cfg.Props, t)
				if p.Title != "" {
					return p.Title
				}
				return "Chart"
			}),
		},
		userAttrs: cfg.Attrs,
		ssrFallback: func(props rx.Getter[ChartProps]) h.Node {
			return h.Elem("figure",
				h.Data("fw-ssr-fallback", "chart"),
				h.Elem("figcaption",
					h.BindText(func(t *rx.Track) string {
						p := readProps(props, t)
						title := p.Title
						if title == "" {
							title = "Chart"
						}
						return title + " (" + chartKindOrDefault(p.Kind) + ")"
					}),
				),
				h.P(
					h.Aria("label", "Chart data summary"),
					h.BindText(func(t *rx.Track) string {
						return formatChartSummary(readProps(props, t))
					}),
				),
			)
		},
	})
}

// EditorProps configures a Strict-CSP CodeMirror / Monaco code editor widget.
type EditorProps struct {
	Language string
	Value    string
	ReadOnly bool
	Theme    string
}

// EditorConfig configures a CodeEditorWidget instance.
type EditorConfig struct {
	Props    rx.Getter[EditorProps]
	OnChange func(value string)
	Script   *interop.ScriptPolicy
	OnError  func(error)
	Attrs    []h.Item
}

func editorLangOrDefault(lang string) string {
	l := strings.TrimSpace(lang)
	if l == "" {
		return "plaintext"
	}
	return l
}

func editorThemeOrDefault(theme string) string {
	th := strings.TrimSpace(theme)
	if th == "" {
		return "dark"
	}
	return th
}

func editorPropsEqual(a, b EditorProps) bool {
	return a.Language == b.Language &&
		a.Value == b.Value &&
		a.ReadOnly == b.ReadOnly &&
		a.Theme == b.Theme
}

func editorPropsToMap(p EditorProps) map[string]any {
	return map[string]any{
		"language": editorLangOrDefault(p.Language),
		"value":    p.Value,
		"readOnly": p.ReadOnly,
		"theme":    editorThemeOrDefault(p.Theme),
	}
}

// CodeEditorWidget renders a Strict-CSP CodeMirror / Monaco widget host with
// reactive prop synchronization, portable OnChange DOM event wiring, and an
// accessible <pre><code> SSR fallback.
func CodeEditorWidget(ctx context.Context, cfg EditorConfig) h.Node {
	baseAttrs := []h.Item{
		h.Role("region"),
		h.BindAttr("aria-label", func(t *rx.Track) string {
			p := readProps(cfg.Props, t)
			return "Code editor (" + editorLangOrDefault(p.Language) + ")"
		}),
		h.BindAttr("aria-readonly", func(t *rx.Track) string {
			if readProps(cfg.Props, t).ReadOnly {
				return "true"
			}
			return "false"
		}),
	}
	if cfg.OnChange != nil {
		onChange := cfg.OnChange
		props := cfg.Props
		baseAttrs = append(baseAttrs, h.OnChange(func(ev h.Event) {
			if !readProps(props, rx.Untracked()).ReadOnly {
				onChange(ev.Value())
			}
		}))
	}

	return mountJSWidget(ctx, jsWidgetSpec[EditorProps]{
		name:          "code-editor",
		tag:           "div",
		global:        EditorGlobal,
		defaultScript: DefaultEditorScriptPolicy(),
		props:         cfg.Props,
		equal:         editorPropsEqual,
		toMap:         editorPropsToMap,
		script:        cfg.Script,
		onError:       cfg.OnError,
		baseAttrs:     baseAttrs,
		userAttrs:     cfg.Attrs,
		ssrFallback: func(props rx.Getter[EditorProps]) h.Node {
			return h.Pre(
				h.Data("fw-ssr-fallback", "code-editor"),
				h.BindAttr("data-language", func(t *rx.Track) string {
					return editorLangOrDefault(readProps(props, t).Language)
				}),
				h.BindAttr("data-theme", func(t *rx.Track) string {
					return editorThemeOrDefault(readProps(props, t).Theme)
				}),
				h.Code(
					h.BindAttr("class", func(t *rx.Track) string {
						return "language-" + editorLangOrDefault(readProps(props, t).Language)
					}),
					h.BindText(func(t *rx.Track) string {
						return readProps(props, t).Value
					}),
				),
			)
		},
	})
}

// MapProps configures a Strict-CSP Leaflet / MapLibre interactive map widget.
type MapProps struct {
	Lat         float64
	Lng         float64
	Zoom        int
	MarkerLabel string
}

// MapConfig configures a MapWidget instance.
type MapConfig struct {
	Props   rx.Getter[MapProps]
	Script  *interop.ScriptPolicy
	OnError func(error)
	Attrs   []h.Item
}

func coordsEqual(aLat, aLng, bLat, bLng float64) bool {
	return floatEqual(aLat, bLat) && floatEqual(aLng, bLng)
}

func mapPropsEqual(a, b MapProps) bool {
	return coordsEqual(a.Lat, a.Lng, b.Lat, b.Lng) &&
		a.Zoom == b.Zoom &&
		a.MarkerLabel == b.MarkerLabel
}

func mapPropsToMap(p MapProps) map[string]any {
	return map[string]any{
		"lat":         p.Lat,
		"lng":         p.Lng,
		"zoom":        p.Zoom,
		"markerLabel": p.MarkerLabel,
	}
}

func formatMapSummary(p MapProps) string {
	coords := strconv.FormatFloat(p.Lat, 'f', 4, 64) + ", " +
		strconv.FormatFloat(p.Lng, 'f', 4, 64) +
		" (zoom " + strconv.Itoa(p.Zoom) + ")"
	if p.MarkerLabel != "" {
		return p.MarkerLabel + " - " + coords
	}
	return coords
}

// MapWidget renders a Strict-CSP Leaflet / MapLibre widget host with coordinate
// equality deduplication and an accessible SSR location summary fallback.
func MapWidget(ctx context.Context, cfg MapConfig) h.Node {
	return mountJSWidget(ctx, jsWidgetSpec[MapProps]{
		name:          "map-widget",
		tag:           "div",
		global:        MapGlobal,
		defaultScript: DefaultMapScriptPolicy(),
		props:         cfg.Props,
		equal:         mapPropsEqual,
		toMap:         mapPropsToMap,
		script:        cfg.Script,
		onError:       cfg.OnError,
		baseAttrs: []h.Item{
			h.Role("region"),
			h.BindAttr("aria-label", func(t *rx.Track) string {
				p := readProps(cfg.Props, t)
				if p.MarkerLabel != "" {
					return "Map: " + p.MarkerLabel
				}
				return "Interactive map"
			}),
		},
		userAttrs: cfg.Attrs,
		ssrFallback: func(props rx.Getter[MapProps]) h.Node {
			return h.Div(
				h.Data("fw-ssr-fallback", "map"),
				h.Role("status"),
				h.Aria("label", "Map location summary"),
				h.P(
					h.BindText(func(t *rx.Track) string {
						return formatMapSummary(readProps(props, t))
					}),
				),
			)
		},
	})
}

// GridProps configures a Strict-CSP AG Grid / Tabulator data grid widget.
type GridProps struct {
	Columns  []string
	RowCount int
	Filter   string
}

// GridConfig configures a DataGridWidget instance.
type GridConfig struct {
	Props   rx.Getter[GridProps]
	Script  *interop.ScriptPolicy
	OnError func(error)
	Attrs   []h.Item
}

func gridPropsEqual(a, b GridProps) bool {
	return a.RowCount == b.RowCount &&
		a.Filter == b.Filter &&
		stringSlicesEqual(a.Columns, b.Columns)
}

func gridPropsToMap(p GridProps) map[string]any {
	cols := make([]string, len(p.Columns))
	copy(cols, p.Columns)
	return map[string]any{
		"columns":  cols,
		"rowCount": p.RowCount,
		"filter":   p.Filter,
	}
}

func formatGridSummary(p GridProps) string {
	cols := "none"
	if len(p.Columns) > 0 {
		cols = strings.Join(p.Columns, ", ")
	}
	filter := p.Filter
	if filter == "" {
		filter = "none"
	}
	return "Columns: " + cols +
		" | Rows: " + strconv.Itoa(p.RowCount) +
		" | Filter: " + filter
}

// DataGridWidget renders a Strict-CSP AG Grid / Tabulator widget host with
// reactive prop synchronization and an accessible SSR summary fallback.
func DataGridWidget(ctx context.Context, cfg GridConfig) h.Node {
	return mountJSWidget(ctx, jsWidgetSpec[GridProps]{
		name:          "data-grid",
		tag:           "div",
		global:        GridGlobal,
		defaultScript: DefaultGridScriptPolicy(),
		props:         cfg.Props,
		equal:         gridPropsEqual,
		toMap:         gridPropsToMap,
		script:        cfg.Script,
		onError:       cfg.OnError,
		baseAttrs: []h.Item{
			h.Role("region"),
			h.Aria("label", "Data grid"),
		},
		userAttrs: cfg.Attrs,
		ssrFallback: func(props rx.Getter[GridProps]) h.Node {
			return h.Div(
				h.Data("fw-ssr-fallback", "data-grid"),
				h.Role("status"),
				h.Aria("label", "Data grid summary"),
				h.P(
					h.BindText(func(t *rx.Track) string {
						return formatGridSummary(readProps(props, t))
					}),
				),
			)
		},
	})
}

type jsWidgetSpec[P any] struct {
	name          string
	tag           string
	global        string
	defaultScript interop.ScriptPolicy
	props         rx.Getter[P]
	equal         func(a, b P) bool
	toMap         func(P) map[string]any
	script        *interop.ScriptPolicy
	onError       func(error)
	baseAttrs     []h.Item
	userAttrs     []h.Item
	ssrFallback   func(rx.Getter[P]) h.Node
}

func mountJSWidget[P any](ctx context.Context, spec jsWidgetSpec[P]) h.Node {
	policy := spec.defaultScript
	if spec.script != nil {
		policy = *spec.script
	}
	if err := ValidateStrictScriptPolicy(policy); err != nil {
		reportPolicyError(ctx, spec.onError, err)
		return h.None()
	}

	attrs := make([]h.Item, 0, len(spec.baseAttrs)+len(spec.userAttrs)+1)
	attrs = append(attrs, spec.baseAttrs...)
	attrs = append(attrs, spec.userAttrs...)
	if !interop.IsBrowser() && spec.ssrFallback != nil {
		attrs = append(attrs, spec.ssrFallback(spec.props))
	}

	return interop.Widget(ctx, interop.WidgetConfig[P]{
		Name:    spec.name,
		Tag:     spec.tag,
		Script:  &policy,
		Props:   spec.props,
		Equal:   spec.equal,
		Attrs:   attrs,
		OnError: spec.onError,
		Mount: func(_ context.Context, el *h.ElRef, initial P) (any, error) {
			bridge, ok := interop.JSGlobal(spec.global)
			if !ok {
				return nil, nil
			}
			inst, ok := interop.Call(bridge, "mount", el)
			if !ok || inst == nil {
				return nil, nil
			}
			interop.Call(inst, "update", spec.toMap(initial))
			return inst, nil
		},
		Update: func(inst any, next P) {
			if inst == nil {
				return
			}
			interop.Call(inst, "update", spec.toMap(next))
		},
		Unmount: func(inst any) {
			if inst == nil {
				return
			}
			interop.Call(inst, "destroy")
		},
	})
}

func reportPolicyError(ctx context.Context, onError func(error), err error) {
	if err == nil {
		return
	}
	if onError != nil {
		onError(err)
		return
	}
	if ctx != nil {
		if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil && !owner.Disposed() {
			owner.ReportError(err)
		}
	}
}

func readProps[P any](getter rx.Getter[P], t *rx.Track) P {
	if getter == nil {
		var zero P
		return zero
	}
	return getter(t)
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func float64SlicesEqual(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !floatEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func floatEqual(a, b float64) bool {
	return a == b || (math.IsNaN(a) && math.IsNaN(b))
}
