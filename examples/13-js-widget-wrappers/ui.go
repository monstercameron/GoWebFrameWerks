package jswidgetwrappers

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// NewApp constructs the runnable showcase application demonstrating all four
// Strict-CSP JS widget wrappers backed by same-origin ES module adapters.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		quarter := rx.New(1)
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

		chartPolicy := demoScriptPolicy("/static/widgets/chart-adapter.js")
		editorPolicy := demoScriptPolicy("/static/widgets/code-editor-adapter.js")
		mapPolicy := demoScriptPolicy("/static/widgets/map-adapter.js")
		gridPolicy := demoScriptPolicy("/static/widgets/data-grid-adapter.js")

		return h.Main(
			h.H1(h.T("Strict-CSP JS Widget Wrappers")),
			h.P(
				h.TestID("snapshot-label"),
				h.BindText(func(t *rx.Track) string {
					return "Snapshot: Q" + strconv.Itoa(quarter.Get(t))
				}),
			),
			h.Div(
				h.Button(
					h.Type("button"),
					h.TestID("update-widgets"),
					h.Click(func() {
						next := quarter.Peek() + 1
						quarter.Set(next)
						scale := float64(next)
						chartProps.Set(ChartProps{
							Title:  "Requests / sec (Q" + strconv.Itoa(next) + ")",
							Labels: []string{"00s", "10s", "20s"},
							Values: []float64{410 + 25*scale, 525 + 25*scale, 498 + 25*scale},
							Kind:   "bar",
						})
						mapProps.Set(MapProps{
							Lat:         40.7128,
							Lng:         -74.0060,
							Zoom:        11,
							MarkerLabel: "New York",
						})
						gridProps.Set(GridProps{
							Columns:  []string{"Service", "Region", "Status"},
							RowCount: 120 + next*10,
							Filter:   "active",
						})
					}),
					h.T("Update widgets"),
				),
			),
			h.Section(
				h.H2(h.T("Chart")),
				ChartWidget(ctx, ChartConfig{
					Props:  chartProps.Get,
					Script: &chartPolicy,
					Attrs:  []h.Item{h.TestID("chart-host")},
				}),
			),
			h.Section(
				h.H2(h.T("Code Editor")),
				CodeEditorWidget(ctx, EditorConfig{
					Props:  editorProps.Get,
					Script: &editorPolicy,
					OnChange: func(next string) {
						editorProps.Update(func(p EditorProps) EditorProps {
							p.Value = next
							return p
						})
					},
					Attrs: []h.Item{h.TestID("editor-host")},
				}),
			),
			h.Section(
				h.H2(h.T("Map")),
				MapWidget(ctx, MapConfig{
					Props:  mapProps.Get,
					Script: &mapPolicy,
					Attrs:  []h.Item{h.TestID("map-host")},
				}),
			),
			h.Section(
				h.H2(h.T("Data Grid")),
				DataGridWidget(ctx, GridConfig{
					Props:  gridProps.Get,
					Script: &gridPolicy,
					Attrs:  []h.Item{h.TestID("grid-host")},
				}),
			),
		)
	})
	return app.New(mux)
}
