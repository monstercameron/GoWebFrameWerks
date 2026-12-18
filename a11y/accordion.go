package a11y

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// AccordionOptions configures a headless WAI-ARIA APG Accordion controller.
type AccordionOptions struct {
	// Multiple allows multiple accordion sections to be open simultaneously.
	// When false (default), opening a section closes any other open section.
	Multiple bool
	// Collapsible allows closing the last remaining open section.
	// Defaults to true when nil.
	Collapsible *bool
	// InitialOpen specifies section indices that start open.
	// When Multiple is false, only the first valid enabled index is opened.
	InitialOpen []int
	// IDPrefix customizes the deterministic UseID prefix (defaults to "accordion").
	IDPrefix string
	// DisabledFn dynamically evaluates whether section idx is disabled.
	DisabledFn func(idx int, t *rx.Track) bool
	// Loop controls whether ArrowDown/ArrowUp wrap around between the first
	// and last enabled triggers. Defaults to true when nil.
	Loop *bool
	// OnChange is invoked whenever the set of open sections changes.
	OnChange func(openIndices []int)
}

// Accordion manages headless WAI-ARIA APG accordion state, deterministic IDs,
// single- or multi-expand behavior, reactive disabled skipping, and keyboard
// navigation across section headers without any CSS styling.
type Accordion struct {
	ctx          context.Context
	baseID       string
	count        int
	multiple     bool
	collapsible  bool
	loop         bool
	disabledFn   func(idx int, t *rx.Track) bool
	onChange     func(openIndices []int)
	open         []*rx.Signal[bool]
	triggerRefs  []*h.ElRef
	focusedIndex *rx.Signal[int]
}

// NewAccordion creates a new headless Accordion controller with count sections
// and deterministic IDs derived from ctx via UseID.
func NewAccordion(ctx context.Context, count int, opts ...AccordionOptions) *Accordion {
	var opt AccordionOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if count < 0 {
		count = 0
	}
	prefix := opt.IDPrefix
	if prefix == "" {
		prefix = "accordion"
	}
	baseID := UseID(ctx, prefix)

	openSigs := make([]*rx.Signal[bool], count)
	refs := make([]*h.ElRef, count)
	for i := 0; i < count; i++ {
		openSigs[i] = rx.New(false)
		refs[i] = &h.ElRef{}
	}

	a := &Accordion{
		ctx:         ctx,
		baseID:      baseID,
		count:       count,
		multiple:    opt.Multiple,
		collapsible: boolOrDefault(opt.Collapsible, true),
		loop:        boolOrDefault(opt.Loop, true),
		disabledFn:  opt.DisabledFn,
		onChange:    opt.OnChange,
		open:        openSigs,
		triggerRefs: refs,
	}

	for _, idx := range opt.InitialOpen {
		if idx < 0 || idx >= count || a.isDisabled(idx, rx.Untracked()) {
			continue
		}
		a.open[idx].Set(true)
		if !a.multiple {
			break
		}
	}

	a.focusedIndex = rx.New(a.firstEnabled())
	return a
}

// ID returns the deterministic accordion base ID.
func (a *Accordion) ID() string { return a.baseID }

// Count returns the number of sections managed by the accordion.
func (a *Accordion) Count() int { return a.count }

// TriggerID returns the deterministic element ID for section idx's trigger button.
func (a *Accordion) TriggerID(idx int) string {
	return a.baseID + "-trigger-" + strconv.Itoa(idx)
}

// PanelID returns the deterministic element ID for section idx's region panel.
func (a *Accordion) PanelID(idx int) string {
	return a.baseID + "-panel-" + strconv.Itoa(idx)
}

// FocusedIndex returns a reactive getter for the currently focused trigger index.
func (a *Accordion) FocusedIndex() rx.Getter[int] {
	return a.focusedIndex.Get
}

// IsOpen returns a reactive getter reporting whether section idx is currently open.
func (a *Accordion) IsOpen(idx int) rx.Getter[bool] {
	if idx < 0 || idx >= a.count {
		return func(_ *rx.Track) bool { return false }
	}
	sig := a.open[idx]
	return sig.Get
}

func (a *Accordion) isDisabled(idx int, t *rx.Track) bool {
	if idx < 0 || idx >= a.count {
		return true
	}
	if a.disabledFn != nil {
		if t == nil {
			t = rx.Untracked()
		}
		return a.disabledFn(idx, t)
	}
	return false
}

func (a *Accordion) openCount() int {
	n := 0
	for _, sig := range a.open {
		if sig.Peek() {
			n++
		}
	}
	return n
}

func (a *Accordion) openIndices() []int {
	out := make([]int, 0, len(a.open))
	for i, sig := range a.open {
		if sig.Peek() {
			out = append(out, i)
		}
	}
	return out
}

func (a *Accordion) notifyChange() {
	if a.onChange != nil {
		a.onChange(a.openIndices())
	}
}

// Open expands section idx. When Multiple is false, any other open sections are
// closed atomically. Disabled or out-of-range indices are ignored.
func (a *Accordion) Open(idx int) {
	if idx < 0 || idx >= a.count || a.isDisabled(idx, rx.Untracked()) {
		return
	}
	if a.open[idx].Peek() {
		return
	}
	rx.Batch(a.ctx, func() {
		if !a.multiple {
			for j, sig := range a.open {
				if j != idx && sig.Peek() {
					sig.Set(false)
				}
			}
		}
		a.open[idx].Set(true)
	})
	a.notifyChange()
}

// Close collapses section idx unless Collapsible is false and idx is the only
// open section. Disabled or out-of-range indices are ignored.
func (a *Accordion) Close(idx int) {
	if idx < 0 || idx >= a.count || a.isDisabled(idx, rx.Untracked()) {
		return
	}
	if !a.open[idx].Peek() {
		return
	}
	if !a.collapsible && a.openCount() <= 1 {
		return
	}
	a.open[idx].Set(false)
	a.notifyChange()
}

// Toggle opens section idx if closed, or closes it if open (subject to Collapsible).
func (a *Accordion) Toggle(idx int) {
	if idx < 0 || idx >= a.count || a.isDisabled(idx, rx.Untracked()) {
		return
	}
	if a.open[idx].Peek() {
		a.Close(idx)
		return
	}
	a.Open(idx)
}

func (a *Accordion) firstEnabled() int {
	for i := 0; i < a.count; i++ {
		if !a.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (a *Accordion) lastEnabled() int {
	for i := a.count - 1; i >= 0; i-- {
		if !a.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (a *Accordion) nextEnabled(from, step int) int {
	n := a.count
	if n == 0 {
		return -1
	}
	if from < 0 || from >= n {
		if step > 0 {
			return a.firstEnabled()
		}
		return a.lastEnabled()
	}
	for i := 1; i <= n; i++ {
		cand := from + step*i
		if a.loop {
			cand = ((cand % n) + n) % n
		} else if cand < 0 || cand >= n {
			if !a.isDisabled(from, rx.Untracked()) {
				return from
			}
			return -1
		}
		if !a.isDisabled(cand, rx.Untracked()) {
			return cand
		}
	}
	return -1
}

func (a *Accordion) moveFocus(next int) {
	if next < 0 || next >= a.count || a.isDisabled(next, rx.Untracked()) {
		return
	}
	a.focusedIndex.Set(next)
	rx.AfterCommit(a.ctx, func() {
		if next >= 0 && next < len(a.triggerRefs) && a.triggerRefs[next] != nil && a.triggerRefs[next].IsConnected() {
			a.triggerRefs[next].Focus()
		}
	})
}

// HandleKeyDown processes a keyboard key name on section idx's trigger button
// and reports whether the key was handled.
func (a *Accordion) HandleKeyDown(idx int, key string) bool {
	if a.count == 0 {
		return false
	}
	switch key {
	case "ArrowDown":
		a.moveFocus(a.nextEnabled(idx, 1))
		return true
	case "ArrowUp":
		a.moveFocus(a.nextEnabled(idx, -1))
		return true
	case "Home":
		a.moveFocus(a.firstEnabled())
		return true
	case "End":
		a.moveFocus(a.lastEnabled())
		return true
	case "Enter", " ", "Space":
		if idx >= 0 && idx < a.count && !a.isDisabled(idx, rx.Untracked()) {
			a.focusedIndex.Set(idx)
			a.Toggle(idx)
		}
		return true
	default:
		return false
	}
}

// TriggerItem returns a single composable h.Item wiring WAI-ARIA attributes,
// ElRef binding, click toggle, and keyboard navigation for section idx's trigger.
func (a *Accordion) TriggerItem(idx int) h.Item {
	if idx < 0 || idx >= a.count {
		return nil
	}
	return h.Group(
		h.ID(a.TriggerID(idx)),
		h.Ref(a.triggerRefs[idx]),
		h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(a.open[idx].Get(t))
		}),
		h.Aria("controls", a.PanelID(idx)),
		h.BindAttr("aria-disabled", func(t *rx.Track) string {
			return boolStr(a.isDisabled(idx, t))
		}),
		h.OnFocus(func(_ h.Event) {
			if !a.isDisabled(idx, rx.Untracked()) {
				a.focusedIndex.Set(idx)
			}
		}),
		h.On("click", func(_ h.Event) {
			if !a.isDisabled(idx, rx.Untracked()) {
				a.focusedIndex.Set(idx)
				a.Toggle(idx)
			}
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) {
				return
			}
			if a.HandleKeyDown(idx, e.Key()) {
				e.PreventDefault()
			}
		}),
	)
}

// PanelItem returns a single composable h.Item wiring WAI-ARIA region attributes
// and reactive HiddenIf visibility for section idx's content panel.
func (a *Accordion) PanelItem(idx int) h.Item {
	if idx < 0 || idx >= a.count {
		return nil
	}
	return h.Group(
		h.ID(a.PanelID(idx)),
		h.Role("region"),
		h.Aria("labelledby", a.TriggerID(idx)),
		h.HiddenIf(func(t *rx.Track) bool {
			return !a.open[idx].Get(t)
		}),
	)
}
