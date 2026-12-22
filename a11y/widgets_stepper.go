package a11y

import (
	"context"
	"slices"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// StepDef describes a single step within a headless Stepper widget.
type StepDef struct {
	ID       string
	Label    string
	Optional bool
	Disabled bool
}

// StepperOptions configures a headless Stepper controller.
type StepperOptions struct {
	Steps       []StepDef
	Linear      bool
	InitialStep int
	OnChange    func(idx int)
}

// Stepper manages headless multi-step workflow navigation, optional linear
// completion enforcement, and WAI-ARIA step/panel linkage.
type Stepper struct {
	baseID    string
	steps     []StepDef
	linear    bool
	active    *rx.Signal[int]
	completed *rx.Signal[[]bool]
	onChange  func(idx int)
}

// NewStepper creates a new headless Stepper controller with deterministic IDs
// derived from ctx via UseID.
func NewStepper(ctx context.Context, opts StepperOptions) *Stepper {
	steps := make([]StepDef, len(opts.Steps))
	copy(steps, opts.Steps)
	initial := -1
	if opts.InitialStep >= 0 && opts.InitialStep < len(steps) && !steps[opts.InitialStep].Disabled {
		initial = opts.InitialStep
	} else {
		for i, st := range steps {
			if !st.Disabled {
				initial = i
				break
			}
		}
	}
	return &Stepper{
		baseID:    UseID(ctx, "stepper"),
		steps:     steps,
		linear:    opts.Linear,
		active:    rx.New(initial),
		completed: rx.NewEqual(make([]bool, len(steps)), slices.Equal),
		onChange:  opts.OnChange,
	}
}

// ID returns the deterministic stepper ID.
func (st *Stepper) ID() string { return st.baseID }

// StepID returns the deterministic element ID for step i.
func (st *Stepper) StepID(i int) string {
	if i >= 0 && i < len(st.steps) && st.steps[i].ID != "" {
		return st.steps[i].ID
	}
	return st.baseID + "-step-" + strconv.Itoa(i)
}

// PanelID returns the deterministic element ID for step panel i.
func (st *Stepper) PanelID(i int) string {
	if i >= 0 && i < len(st.steps) && st.steps[i].ID != "" {
		return st.steps[i].ID + "-panel"
	}
	return st.baseID + "-panel-" + strconv.Itoa(i)
}

// ActiveIndexSignal returns the reactive active step index signal.
func (st *Stepper) ActiveIndexSignal() *rx.Signal[int] { return st.active }

// ActiveIndex returns the current active and subscribes the track to its changes. ActiveIndexSignal returns the writable signal.
func (st *Stepper) ActiveIndex(t *rx.Track) int {
	return st.ActiveIndexSignal().Get(t)
}

// IsCompleted reports whether step i is marked completed.
func (st *Stepper) IsCompleted(t *rx.Track, i int) bool {
	comp := st.completed.Get(t)
	if i < 0 || i >= len(comp) {
		return false
	}
	return comp[i]
}

// CompleteCurrent marks the currently active step as completed.
func (st *Stepper) CompleteCurrent() {
	idx := st.active.Peek()
	if idx < 0 || idx >= len(st.steps) {
		return
	}
	cur := st.completed.Peek()
	if cur[idx] {
		return
	}
	next := make([]bool, len(cur))
	copy(next, cur)
	next[idx] = true
	st.completed.Set(next)
}

func (st *Stepper) canGoToTracked(i int, t *rx.Track) bool {
	if i < 0 || i >= len(st.steps) || st.steps[i].Disabled {
		return false
	}
	if !st.linear {
		return true
	}
	comp := st.completed.Get(t)
	for j := 0; j < i; j++ {
		if !st.steps[j].Optional && !st.steps[j].Disabled && !comp[j] {
			return false
		}
	}
	return true
}

// GoTo activates step i if it is in bounds, enabled, and satisfies the linear
// completion check when Linear is enabled.
func (st *Stepper) GoTo(i int) bool {
	if !st.canGoToTracked(i, rx.Untracked()) {
		return false
	}
	if st.active.Peek() == i {
		return true
	}
	st.active.Set(i)
	if st.onChange != nil {
		st.onChange(i)
	}
	return true
}

// Next advances to the next enabled step if permitted by GoTo.
func (st *Stepper) Next() bool {
	cur := st.active.Peek()
	for i := cur + 1; i < len(st.steps); i++ {
		if !st.steps[i].Disabled {
			return st.GoTo(i)
		}
	}
	return false
}

// Prev moves back to the previous enabled step.
func (st *Stepper) Prev() bool {
	cur := st.active.Peek()
	for i := cur - 1; i >= 0; i-- {
		if !st.steps[i].Disabled {
			return st.GoTo(i)
		}
	}
	return false
}

// Step returns a single composable h.Item for step trigger i with
// reactive aria-current="step", aria-disabled, completion data attribute, and
// click handler.
func (st *Stepper) Step(i int) h.Item {
	if i < 0 || i >= len(st.steps) {
		return nil
	}
	return h.Group(
		h.ID(st.StepID(i)),
		h.Aria("controls", st.PanelID(i)),
		h.BindAttr("aria-current", func(t *rx.Track) string {
			if st.active.Get(t) == i {
				return "step"
			}
			return ""
		}),
		h.BindAttr("aria-disabled", func(t *rx.Track) string {
			if !st.canGoToTracked(i, t) {
				return "true"
			}
			return ""
		}),
		h.BindAttr("data-fw-step-completed", func(t *rx.Track) string {
			if st.IsCompleted(t, i) {
				return "true"
			}
			return ""
		}),
		h.On("click", func(_ h.Event) {
			st.GoTo(i)
		}),
	)
}

// Panel conditionally renders node wrapped in a step panel element while step i
// is active.
func (st *Stepper) Panel(i int, node h.Node) h.Node {
	if i < 0 || i >= len(st.steps) {
		return nil
	}
	return h.If(func(t *rx.Track) bool {
		return st.active.Get(t) == i
	}, func(_ context.Context) h.Node {
		return h.Div(
			h.ID(st.PanelID(i)),
			h.Role("tabpanel"),
			h.Aria("labelledby", st.StepID(i)),
			node,
		)
	})
}
