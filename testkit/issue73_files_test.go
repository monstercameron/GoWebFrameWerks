//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

func TestIssue73SelectFilesDeliversSelection(t *testing.T) {
	fixtures := []device.File{
		device.NewMemoryFile("same.txt", "text/plain", []byte("one")),
		device.NewMemoryFile("same.txt", "text/plain", []byte("two")),
		device.NewMemoryFile("empty", "", nil),
	}
	for _, tc := range []struct {
		name     string
		hydrate  bool
		disabled bool
	}{
		{name: "mount"},
		{name: "hydration", hydrate: true},
		{name: "mount disabled", disabled: true},
		{name: "hydration disabled", hydrate: true, disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bound []device.File
			var boundCalls int
			var counts []int
			build := func() h.Node {
				return h.Input(
					h.Type("file"),
					h.TestID("upload"),
					h.Disabled(tc.disabled),
					device.BindFiles(func(files []device.File) {
						bound = files
						boundCalls++
					}),
					h.On("change", func(ev h.Event) { counts = append(counts, ev.FilesCount()) }),
				)
			}
			var dom *testkit.TestDOM
			if tc.hydrate {
				mux := router.New()
				mux.Handle("/", func(context.Context, *router.Context) h.Node { return build() })
				dom = testkit.RoundTripHydrate(t, app.New(mux, app.WithBuildHash("issue73")), "/")
			} else {
				dom = testkit.Mount(t, func(context.Context) h.Node { return build() })
			}
			input := dom.ByTestID("upload")

			input.SelectFiles(fixtures...)
			if tc.disabled {
				if boundCalls != 0 || len(counts) != 0 {
					t.Errorf("got bind calls %d, change counts %v, want none for disabled input", boundCalls, counts)
				}
				return
			}
			if len(bound) != 3 || bound[0].Name != "same.txt" || bound[1].Name != "same.txt" || bound[1].Size != 3 || bound[2].Name != "empty" || bound[2].Size != 0 {
				t.Errorf("got bound files %#v, want ordered duplicate and empty fixtures", bound)
			}
			if len(counts) != 1 || counts[0] != 3 {
				t.Errorf("got change FilesCount %v, want [3]", counts)
			}

			input.SelectFiles()
			if len(bound) != 0 || len(counts) != 2 || counts[1] != 0 {
				t.Errorf("got cleared selection len=%d counts=%v, want len=0 counts=[3 0]", len(bound), counts)
			}
		})
	}
}
