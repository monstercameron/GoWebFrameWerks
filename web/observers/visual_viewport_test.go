package observers

import (
	"math"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// A phone with a layout viewport of 400x800 and, where there is one, a keyboard
// of 300px. The visible part ends at OffsetTop+Height, so a bar that Covered
// moves up must end there.
func TestCoveredPixels(t *testing.T) {
	phone := SizeEntry{Width: 400, Height: 800}
	tests := []struct {
		name   string
		layout SizeEntry
		v      VisualViewportEntry
		want   float64
	}{
		{name: "nothing", layout: phone, v: VisualViewportEntry{Width: 400, Height: 800, Scale: 1}},
		{name: "keyboard", layout: phone, v: VisualViewportEntry{Width: 400, Height: 500, Scale: 1}, want: 300},
		{name: "keyboard, page moved up", layout: phone, v: VisualViewportEntry{Width: 400, Height: 500, OffsetTop: 120, Scale: 1}, want: 180},
		{name: "keyboard, page moved to its end", layout: phone, v: VisualViewportEntry{Width: 400, Height: 500, OffsetTop: 300, Scale: 1}},
		{name: "keyboard, page bounces", layout: phone, v: VisualViewportEntry{Width: 400, Height: 500, OffsetTop: -40, Scale: 1}, want: 300},
		{name: "zoom at the top", layout: phone, v: VisualViewportEntry{Width: 200, Height: 400, Scale: 2}},
		{name: "zoom in the middle", layout: phone, v: VisualViewportEntry{Width: 200, Height: 400, OffsetTop: 200, OffsetLeft: 90, Scale: 2}},
		{name: "strong zoom", layout: SizeEntry{Width: 393, Height: 851}, v: VisualViewportEntry{Width: 78.545, Height: 170.18, OffsetTop: 11.3, Scale: 5}},
		{name: "zoom and keyboard at the top", layout: phone, v: VisualViewportEntry{Width: 200, Height: 250, Scale: 2}, want: 550},
		{name: "zoom and keyboard in the middle", layout: phone, v: VisualViewportEntry{Width: 200, Height: 250, OffsetTop: 300, Scale: 2}, want: 250},
		{name: "zoom and keyboard at the end", layout: phone, v: VisualViewportEntry{Width: 200, Height: 250, OffsetTop: 550, Scale: 2}},
		{name: "small keyboard bar in a strong zoom", layout: phone, v: VisualViewportEntry{Width: 100, Height: 185, OffsetTop: 100, Scale: 4}, want: 515},
		{name: "wide page, zoomed in from a small scale", layout: SizeEntry{Width: 980, Height: 1700}, v: VisualViewportEntry{Width: 653.3, Height: 1133.3, Scale: 0.6}},
		{name: "wide page with keyboard", layout: SizeEntry{Width: 980, Height: 1700}, v: VisualViewportEntry{Width: 980, Height: 950, Scale: 0.4}, want: 750},
		{name: "horizontal scrollbar", layout: SizeEntry{Width: 1200, Height: 817}, v: VisualViewportEntry{Width: 1200, Height: 800, Scale: 1}},
		{name: "no layout yet", v: VisualViewportEntry{Width: 400, Height: 500, Scale: 1}},
		{name: "no visible part yet", layout: phone},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := coveredPixels(tc.layout, tc.v)
			if math.Abs(got-tc.want) > 0.001 {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLayoutViewport(t *testing.T) {
	tests := []struct {
		name                string
		inner, client, want SizeEntry
	}{
		{"same", SizeEntry{400, 800}, SizeEntry{400, 800}, SizeEntry{400, 800}},
		{"no document", SizeEntry{400, 800}, SizeEntry{}, SizeEntry{400, 800}},
		{"scrollbars", SizeEntry{1215, 815}, SizeEntry{1200, 800}, SizeEntry{1200, 800}},
		{"address bar away", SizeEntry{400, 800}, SizeEntry{400, 744}, SizeEntry{400, 800}},
		{"iOS zoom", SizeEntry{200, 400}, SizeEntry{400, 800}, SizeEntry{400, 800}},
		{"iOS address bar", SizeEntry{400, 700}, SizeEntry{400, 780}, SizeEntry{400, 700}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := layoutViewport(tc.inner, tc.client); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestVisualViewportMock(t *testing.T) {
	if isWasmTarget() {
		return // The mocks do nothing there; see visual_viewport_wasm_test.go.
	}
	ctx, m, owner := testObserverCtx(t)
	if got := VisualViewport(ctx)(rx.Untracked()); got != (VisualViewportEntry{Scale: 1}) {
		t.Errorf("initial: got %+v, want only Scale 1", got)
	}
	m.SetViewportSize(SizeEntry{Width: 390, Height: 844})
	view := VisualViewport(ctx)
	var got VisualViewportEntry
	rx.WatchSync(ctx, func(tr *rx.Track) { got = view(tr) })
	if want := (VisualViewportEntry{Width: 390, Height: 844, Scale: 1}); got != want {
		t.Errorf("after SetViewportSize: got %+v, want %+v", got, want)
	}
	m.SetViewportSize(SizeEntry{Width: 844, Height: 390})
	if want := (VisualViewportEntry{Width: 844, Height: 390, Scale: 1}); got != want {
		t.Errorf("after a second SetViewportSize: got %+v, want %+v", got, want)
	}
	keyboard := VisualViewportEntry{Width: 390, Height: 500, Scale: 1, Covered: 344}
	m.SetVisualViewport(keyboard)
	m.SetViewportSize(SizeEntry{Width: 390, Height: 844})
	if got != keyboard {
		t.Errorf("after SetVisualViewport: got %+v, want %+v", got, keyboard)
	}
	if late := VisualViewport(ctx)(rx.Untracked()); late != keyboard {
		t.Errorf("a later caller: got %+v, want %+v", late, keyboard)
	}
	owner.Dispose()
	m.SetVisualViewport(VisualViewportEntry{Scale: 1})
	if got != keyboard {
		t.Errorf("after disposal: got %+v, want no change", got)
	}
}
