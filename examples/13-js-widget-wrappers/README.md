# Example 13: Strict-CSP JS Widget Wrappers (`web/interop.Widget[P]`)

Maintained reference Go wrappers in `package jswidgetwrappers` built on [`web/interop.Widget`](../../web/interop/interop.go) for four third-party JavaScript widget categories:

| Go Wrapper | Props Struct | Equality Guard | SSR Fallback | Global Bridge |
| :--- | :--- | :--- | :--- | :--- |
| `ChartWidget` | `ChartProps{Title, Labels, Values, Kind}` | `chartPropsEqual` | `<figure>` / `<figcaption>` + data summary | `window.__FW_CHART_WIDGET__` |
| `CodeEditorWidget` | `EditorProps{Language, Value, ReadOnly, Theme}` | `editorPropsEqual` | `<pre><code class="language-...">` | `window.__FW_CODE_EDITOR_WIDGET__` |
| `MapWidget` | `MapProps{Lat, Lng, Zoom, MarkerLabel}` | `mapPropsEqual` (`coordsEqual`) | Accessible location summary (`role="status"`) | `window.__FW_MAP_WIDGET__` |
| `DataGridWidget` | `GridProps{Columns, RowCount, Filter}` | `gridPropsEqual` | Accessible grid summary (`role="status"`) | `window.__FW_DATA_GRID_WIDGET__` |

## Design Guarantees

- **Portable SSR + `js/wasm`**: Zero `reflect`, zero `encoding/json`, zero `fmt`, zero `net/http`, zero `regexp`, zero `rpc`, and zero `parallel`.
- **Strict-CSP + Explicit SRI**: Every widget enforces `ValidateStrictScriptPolicy` (`interop.ValidateScriptPolicy` plus a required `sha256-`/`sha384-`/`sha512-` `Integrity` digest) and permits only same-origin relative URLs or allowlisted `https://` origins. Replace the placeholder `sha384-...` strings in `Default*ScriptPolicy()` with your pinned bundle's real SRI digest before deploying.
- **Zero Inline `style=` or `<script>`**: All SSR fallback and host elements use semantic HTML attributes and CSS classes only.
- **Leak-Free Disposal**: `rx.WatchSync` subscriptions and widget `Unmount` (`destroy()`) hooks are tied to the owning `rx.Owner`.

## Go Usage

```go
func DashboardView(ctx context.Context) h.Node {
	chartProps := rx.NewEqual(ChartProps{
		Title:  "Requests / sec",
		Labels: []string{"00s", "10s", "20s"},
		Values: []float64{410, 525, 498},
		Kind:   "line",
	}, chartPropsEqual)

	editorProps := rx.New(EditorProps{
		Language: "go",
		Value:    "package main\nfunc main() {}",
		Theme:    "dark",
	})

	mapProps := rx.New(MapProps{
		Lat:         37.7749,
		Lng:         -122.4194,
		Zoom:        12,
		MarkerLabel: "San Francisco",
	})

	gridProps := rx.NewEqual(GridProps{
		Columns:  []string{"Service", "Region", "Status"},
		RowCount: 120,
		Filter:   "healthy",
	}, gridPropsEqual)

	return h.Main(
		ChartWidget(ctx, ChartConfig{Props: chartProps.Get}),
		CodeEditorWidget(ctx, EditorConfig{
			Props: editorProps.Get,
			OnChange: func(next string) {
				editorProps.Update(func(p EditorProps) EditorProps {
					p.Value = next
					return p
				})
			},
		}),
		MapWidget(ctx, MapConfig{Props: mapProps.Get}),
		DataGridWidget(ctx, GridConfig{Props: gridProps.Get}),
	)
}
```

## JavaScript Adapter Contract

Each external script (same-origin ES module or allowlisted CDN + local adapter) registers a bridge object on `window` implementing `mount(hostEl) -> instance` with `update(props)` and `destroy()`:

```js
"use strict";

// Example adapter contract for ChartWidget (__FW_CHART_WIDGET__),
// MapWidget (__FW_MAP_WIDGET__), and DataGridWidget (__FW_DATA_GRID_WIDGET__).
window.__FW_CHART_WIDGET__ = {
  mount(hostEl) {
    hostEl.textContent = "";
    const canvas = document.createElement("canvas");
    hostEl.appendChild(canvas);
    const chart = new window.Chart(canvas.getContext("2d"), { type: "bar", data: { labels: [], datasets: [] } });
    return {
      update(props) {
        // props: { title, kind, labels, values }
        chart.config.type = props.kind;
        chart.data.labels = props.labels;
        chart.data.datasets = [{ label: props.title, data: props.values }];
        chart.update();
      },
      destroy() {
        chart.destroy();
      }
    };
  }
};

// CodeEditorWidget (__FW_CODE_EDITOR_WIDGET__) propagates edits back to Go's
// OnChange callback by setting hostEl.value and dispatching a standard "change" event.
window.__FW_CODE_EDITOR_WIDGET__ = {
  mount(hostEl) {
    hostEl.textContent = "";
    const view = createCodeEditor(hostEl, {
      onUserEdit(nextCode) {
        hostEl.value = nextCode;
        hostEl.dispatchEvent(new Event("change", { bubbles: true }));
      }
    });
    return {
      update(props) {
        // props: { language, value, readOnly, theme }
        view.configure(props);
      },
      destroy() {
        view.dispose();
      }
    };
  }
};
```

## Verification

```powershell
go test -v -count=1 ./examples/13-js-widget-wrappers
$env:GOOS="js"; $env:GOARCH="wasm"; go vet ./examples/13-js-widget-wrappers; go build ./examples/13-js-widget-wrappers
gofmt -l examples/13-js-widget-wrappers
```
