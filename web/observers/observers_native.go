//go:build !js || !wasm

package observers

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type mocksCtxKey struct{}

// Mocks provides context-injectable observer triggers for native and testkit tests.
type Mocks struct {
	mu              sync.Mutex
	intersections   map[any][]*rx.Signal[IntersectionEntry]
	resizes         map[any][]*rx.Signal[SizeEntry]
	resizeGroups    map[*ResizeGroup]struct{}
	mutations       map[any]map[uint64]func()
	nextMutID       uint64
	mediaState      map[string]bool
	mediaSigs       map[string][]*rx.Signal[bool]
	pageVisible     bool
	pageVisSigs     []*rx.Signal[bool]
	viewportSize    SizeEntry
	viewportSigs    []*rx.Signal[SizeEntry]
	windowFocused   bool
	windowFocusSigs []*rx.Signal[bool]

	visualViewport     VisualViewportEntry
	visualViewportSet  bool // SetVisualViewport was called
	visualViewportSigs []*rx.Signal[VisualViewportEntry]
}

// NewMocks creates a new isolated Mocks controller defaulting to pageVisible=true and windowFocused=true.
func NewMocks() *Mocks {
	return &Mocks{
		intersections: make(map[any][]*rx.Signal[IntersectionEntry]),
		resizes:       make(map[any][]*rx.Signal[SizeEntry]),
		mutations:     make(map[any]map[uint64]func()),
		mediaState:    make(map[string]bool),
		mediaSigs:     make(map[string][]*rx.Signal[bool]),
		pageVisible:   true,
		windowFocused: true,
	}
}

// WithMocks attaches m to ctx.
func WithMocks(ctx context.Context, m *Mocks) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, mocksCtxKey{}, m)
}

// mocksFromContext returns the Mocks attached to ctx. With none attached it
// returns a new one for this call only: no caller can reach it to trigger an
// update, so its signals keep their initial values and nothing retains them.
func mocksFromContext(ctx context.Context) *Mocks {
	if ctx != nil {
		if m, ok := ctx.Value(mocksCtxKey{}).(*Mocks); ok && m != nil {
			return m
		}
	}
	return NewMocks()
}

// TriggerIntersection pushes an IntersectionEntry update to observers of el.
func (m *Mocks) TriggerIntersection(el any, entry IntersectionEntry) {
	if !observable("Mocks.TriggerIntersection", el) {
		return
	}
	m.mu.Lock()
	sigs := append([]*rx.Signal[IntersectionEntry](nil), m.intersections[el]...)
	m.mu.Unlock()
	for _, sig := range sigs {
		sig.Set(entry)
	}
}

// TriggerResize pushes a SizeEntry update to observers of el.
func (m *Mocks) TriggerResize(el any, entry SizeEntry) {
	if !observable("Mocks.TriggerResize", el) {
		return
	}
	m.mu.Lock()
	sigs := append([]*rx.Signal[SizeEntry](nil), m.resizes[el]...)
	groups := make([]*ResizeGroup, 0, len(m.resizeGroups))
	for g := range m.resizeGroups {
		groups = append(groups, g)
	}
	m.mu.Unlock()
	for _, sig := range sigs {
		sig.Set(entry)
	}
	for _, g := range groups {
		g.trigger(el, entry)
	}
}

// TriggerMutation invokes registered mutation callbacks for el.
func (m *Mocks) TriggerMutation(el any) {
	if !observable("Mocks.TriggerMutation", el) {
		return
	}
	m.mu.Lock()
	cbs := make([]func(), 0, len(m.mutations[el]))
	for _, fn := range m.mutations[el] {
		cbs = append(cbs, fn)
	}
	m.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}

// SetMediaQuery updates the match state for query and notifies subscribers.
func (m *Mocks) SetMediaQuery(query string, matches bool) {
	m.mu.Lock()
	m.mediaState[query] = matches
	sigs := append([]*rx.Signal[bool](nil), m.mediaSigs[query]...)
	m.mu.Unlock()
	for _, sig := range sigs {
		sig.Set(matches)
	}
}

// SetReducedMotion updates the "(prefers-reduced-motion: reduce)" media query.
func (m *Mocks) SetReducedMotion(reduced bool) {
	m.SetMediaQuery(reducedMotionQuery, reduced)
}

// SetPrefersDark updates the "(prefers-color-scheme: dark)" media query.
func (m *Mocks) SetPrefersDark(dark bool) {
	m.SetMediaQuery(prefersDarkQuery, dark)
}

// SetPrefersHighContrast updates the "(prefers-contrast: more)" media query.
func (m *Mocks) SetPrefersHighContrast(highContrast bool) {
	m.SetMediaQuery(highContrastQuery, highContrast)
}

// SetViewportSize updates the simulated viewport dimensions and notifies
// subscribers, also those of VisualViewport until SetVisualViewport is called.
func (m *Mocks) SetViewportSize(size SizeEntry) {
	m.mu.Lock()
	m.viewportSize = size
	sigs := append([]*rx.Signal[SizeEntry](nil), m.viewportSigs...)
	var visual []*rx.Signal[VisualViewportEntry]
	if !m.visualViewportSet {
		visual = append(visual, m.visualViewportSigs...)
	}
	m.mu.Unlock()
	for _, sig := range sigs {
		sig.Set(size)
	}
	for _, sig := range visual {
		sig.Set(wholeViewport(size))
	}
}

// SetWindowFocused updates the simulated window focus state and notifies subscribers.
func (m *Mocks) SetWindowFocused(focused bool) {
	m.mu.Lock()
	m.windowFocused = focused
	sigs := append([]*rx.Signal[bool](nil), m.windowFocusSigs...)
	m.mu.Unlock()
	for _, sig := range sigs {
		sig.Set(focused)
	}
}

// SetPageVisible updates the simulated document visibility state.
func (m *Mocks) SetPageVisible(visible bool) {
	m.mu.Lock()
	m.pageVisible = visible
	sigs := append([]*rx.Signal[bool](nil), m.pageVisSigs...)
	m.mu.Unlock()
	for _, sig := range sigs {
		sig.Set(visible)
	}
}

// ObserveIntersection returns a getter for the IntersectionEntry of el, as sent
// by Mocks.TriggerIntersection. el is the *h.ElRef from h.OnMount. A value of a
// type that a browser cannot observe is refused: standard error gets a line, and
// the getter keeps its zero value, so a test on native Go finds the mistake.
func ObserveIntersection(ctx context.Context, el any, opts IntersectionOpts) rx.Getter[IntersectionEntry] {
	sig := rx.New(IntersectionEntry{})
	_ = observable("ObserveIntersection Root", opts.Root) // the viewport replaces a bad Root
	if !observable("ObserveIntersection", el) {
		return sig.Get
	}
	m := mocksFromContext(ctx)
	m.mu.Lock()
	m.intersections[el] = append(m.intersections[el], sig)
	m.mu.Unlock()
	registerCleanup(ctx, func() {
		m.mu.Lock()
		list := m.intersections[el]
		for i, s := range list {
			if s == sig {
				m.intersections[el] = append(list[:i], list[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}

// ObserveResize returns a getter for the SizeEntry of el, as sent by
// Mocks.TriggerResize. It refuses the same values as ObserveIntersection.
func ObserveResize(ctx context.Context, el any) rx.Getter[SizeEntry] {
	sig := rx.New(SizeEntry{})
	if !observable("ObserveResize", el) {
		return sig.Get
	}
	m := mocksFromContext(ctx)
	m.mu.Lock()
	m.resizes[el] = append(m.resizes[el], sig)
	m.mu.Unlock()
	registerCleanup(ctx, func() {
		m.mu.Lock()
		list := m.resizes[el]
		for i, s := range list {
			if s == sig {
				m.resizes[el] = append(list[:i], list[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}

// ObserveMutation registers fn to run when el mutates, returning a stop function.
// It refuses the same values as ObserveIntersection.
func ObserveMutation(ctx context.Context, el any, _ MutationOpts, fn func()) func() {
	if fn == nil || !observable("ObserveMutation", el) {
		return func() {}
	}
	m := mocksFromContext(ctx)
	m.mu.Lock()
	m.nextMutID++
	id := m.nextMutID
	if m.mutations[el] == nil {
		m.mutations[el] = make(map[uint64]func())
	}
	m.mutations[el][id] = fn
	m.mu.Unlock()

	var once sync.Once
	stop := func() {
		once.Do(func() {
			m.mu.Lock()
			if subs := m.mutations[el]; subs != nil {
				delete(subs, id)
				if len(subs) == 0 {
					delete(m.mutations, el)
				}
			}
			m.mu.Unlock()
		})
	}
	registerCleanup(ctx, stop)
	return stop
}

// MediaQuery returns a getter tracking the CSS media query.
func MediaQuery(ctx context.Context, query string) rx.Getter[bool] {
	m := mocksFromContext(ctx)
	m.mu.Lock()
	initial := m.mediaState[query]
	sig := rx.New(initial)
	m.mediaSigs[query] = append(m.mediaSigs[query], sig)
	m.mu.Unlock()
	registerCleanup(ctx, func() {
		m.mu.Lock()
		list := m.mediaSigs[query]
		for i, s := range list {
			if s == sig {
				m.mediaSigs[query] = append(list[:i], list[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}

// PageVisibility returns a getter that is true when the page is visible.
func PageVisibility(ctx context.Context) rx.Getter[bool] {
	m := mocksFromContext(ctx)
	m.mu.Lock()
	initial := m.pageVisible
	sig := rx.New(initial)
	m.pageVisSigs = append(m.pageVisSigs, sig)
	m.mu.Unlock()
	registerCleanup(ctx, func() {
		m.mu.Lock()
		for i, s := range m.pageVisSigs {
			if s == sig {
				m.pageVisSigs = append(m.pageVisSigs[:i], m.pageVisSigs[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}

// ViewportSize returns a getter tracking window viewport dimensions.
func ViewportSize(ctx context.Context) rx.Getter[SizeEntry] {
	m := mocksFromContext(ctx)
	m.mu.Lock()
	initial := m.viewportSize
	sig := rx.New(initial)
	m.viewportSigs = append(m.viewportSigs, sig)
	m.mu.Unlock()
	registerCleanup(ctx, func() {
		m.mu.Lock()
		for i, s := range m.viewportSigs {
			if s == sig {
				m.viewportSigs = append(m.viewportSigs[:i], m.viewportSigs[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}

// WindowFocused returns a getter tracking whether the window has focus.
func WindowFocused(ctx context.Context) rx.Getter[bool] {
	m := mocksFromContext(ctx)
	m.mu.Lock()
	initial := m.windowFocused
	sig := rx.New(initial)
	m.windowFocusSigs = append(m.windowFocusSigs, sig)
	m.mu.Unlock()
	registerCleanup(ctx, func() {
		m.mu.Lock()
		for i, s := range m.windowFocusSigs {
			if s == sig {
				m.windowFocusSigs = append(m.windowFocusSigs[:i], m.windowFocusSigs[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}
