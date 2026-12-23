//go:build !js || !wasm

package observers

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// SetVisualViewport updates the simulated visual viewport and notifies
// subscribers. The entry is used as it is: set Covered to what the page should
// see, for example the height of a keyboard. Until the first call,
// VisualViewport follows SetViewportSize.
func (m *Mocks) SetVisualViewport(entry VisualViewportEntry) {
	m.mu.Lock()
	m.visualViewport = entry
	m.visualViewportSet = true
	sigs := append([]*rx.Signal[VisualViewportEntry](nil), m.visualViewportSigs...)
	m.mu.Unlock()
	for _, sig := range sigs {
		sig.Set(entry)
	}
}

// VisualViewport returns a getter tracking window.visualViewport, the part of
// the page that is not behind an on-screen keyboard or outside a pinch zoom. It
// changes at most once per frame, and stops when ctx ends or its rx.Owner is
// disposed. In a browser without visualViewport it is the layout viewport, with
// Scale 1 and Covered 0. On native builds it is what the Mocks in ctx say.
//
// To keep a bar above the keyboard, bind its bottom to Covered.
func VisualViewport(ctx context.Context) rx.Getter[VisualViewportEntry] {
	m := mocksFromContext(ctx)
	m.mu.Lock()
	initial := m.visualViewport
	if !m.visualViewportSet {
		initial = wholeViewport(m.viewportSize)
	}
	sig := rx.New(initial)
	m.visualViewportSigs = append(m.visualViewportSigs, sig)
	m.mu.Unlock()
	registerCleanup(ctx, func() {
		m.mu.Lock()
		for i, s := range m.visualViewportSigs {
			if s == sig {
				m.visualViewportSigs = append(m.visualViewportSigs[:i], m.visualViewportSigs[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}
