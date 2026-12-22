package a11y

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Orientation specifies the layout and arrow-key axis of a WAI-ARIA widget.
type Orientation uint8

const (
	// OrientationHorizontal navigates with ArrowLeft/ArrowRight and sets
	// aria-orientation="horizontal".
	OrientationHorizontal Orientation = iota
	// OrientationVertical navigates with ArrowUp/ArrowDown and sets
	// aria-orientation="vertical".
	OrientationVertical
)

// String returns the WAI-ARIA aria-orientation attribute value.
func (o Orientation) String() string {
	if o == OrientationVertical {
		return "vertical"
	}
	return "horizontal"
}

// TabItem describes a single tab within a headless WAI-ARIA APG Tabs widget.
type TabItem struct {
	ID       string
	Label    string
	Disabled bool
}

// TabsOptions configures a headless WAI-ARIA APG Tabs controller.
type TabsOptions struct {
	Items            []TabItem
	InitialIndex     int
	Orientation      Orientation
	ManualActivation bool
	Loop             *bool // default true
	OnChange         func(idx int)
}

// Tabs manages headless WAI-ARIA APG tablist, tab, and tabpanel state,
// roving tabindex, automatic or manual activation, and keyboard navigation.
type Tabs struct {
	baseID           string
	items            []TabItem
	orientation      Orientation
	manualActivation bool
	loop             bool
	active           *rx.Signal[int]
	focused          *rx.Signal[int]
	tabRefs          []*h.ElRef
	onChange         func(idx int)
}

// NewTabs creates a new headless Tabs controller with deterministic IDs
// derived from ctx via UseID.
func NewTabs(ctx context.Context, opts TabsOptions) *Tabs {
	base := UseID(ctx, "tabs")
	items := make([]TabItem, len(opts.Items))
	copy(items, opts.Items)
	tabRefs := make([]*h.ElRef, len(items))
	for i := range tabRefs {
		tabRefs[i] = &h.ElRef{}
	}

	t := &Tabs{
		baseID:           base,
		items:            items,
		orientation:      opts.Orientation,
		manualActivation: opts.ManualActivation,
		loop:             boolOrDefault(opts.Loop, true),
		tabRefs:          tabRefs,
		onChange:         opts.OnChange,
	}

	initial := -1
	if opts.InitialIndex >= 0 && opts.InitialIndex < len(items) && !items[opts.InitialIndex].Disabled {
		initial = opts.InitialIndex
	} else {
		initial = t.firstEnabled()
	}
	t.active = rx.New(initial)
	t.focused = rx.New(initial)
	return t
}

// ActiveIndexSignal returns the reactive active (selected) tab index signal.
func (t *Tabs) ActiveIndexSignal() *rx.Signal[int] { return t.active }

// ActiveIndex returns the current active and subscribes the track to its changes. ActiveIndexSignal returns the writable signal.
func (t *Tabs) ActiveIndex(tk *rx.Track) int {
	return t.ActiveIndexSignal().Get(tk)
}

// FocusedIndexSignal returns the reactive focused tab index signal (for roving tabindex).
func (t *Tabs) FocusedIndexSignal() *rx.Signal[int] { return t.focused }

// FocusedIndex returns the current focused and subscribes the track to its changes. FocusedIndexSignal returns the writable signal.
func (t *Tabs) FocusedIndex(tk *rx.Track) int {
	return t.FocusedIndexSignal().Get(tk)
}

// TabID returns the deterministic element ID for tab idx.
func (t *Tabs) TabID(idx int) string {
	if idx >= 0 && idx < len(t.items) && t.items[idx].ID != "" {
		return t.items[idx].ID
	}
	return t.baseID + "-tab-" + strconv.Itoa(idx)
}

// PanelID returns the deterministic element ID for tabpanel idx.
func (t *Tabs) PanelID(idx int) string {
	if idx >= 0 && idx < len(t.items) && t.items[idx].ID != "" {
		return t.items[idx].ID + "-panel"
	}
	return t.baseID + "-panel-" + strconv.Itoa(idx)
}

// Select activates enabled tab idx and synchronizes Focused.
func (t *Tabs) Select(idx int) {
	if idx < 0 || idx >= len(t.items) || t.items[idx].Disabled {
		return
	}
	changed := t.active.Peek() != idx
	t.active.Set(idx)
	t.focused.Set(idx)
	if changed && t.onChange != nil {
		t.onChange(idx)
	}
}

func (t *Tabs) firstEnabled() int {
	for i := range t.items {
		if !t.items[i].Disabled {
			return i
		}
	}
	return -1
}

func (t *Tabs) lastEnabled() int {
	for i := len(t.items) - 1; i >= 0; i-- {
		if !t.items[i].Disabled {
			return i
		}
	}
	return -1
}

func (t *Tabs) nextEnabled(from, step int) int {
	n := len(t.items)
	if n == 0 {
		return -1
	}
	if from < 0 || from >= n {
		if step > 0 {
			return t.firstEnabled()
		}
		return t.lastEnabled()
	}
	for i := 1; i <= n; i++ {
		cand := from + step*i
		if t.loop {
			cand = ((cand % n) + n) % n
		} else if cand < 0 || cand >= n {
			if !t.items[from].Disabled {
				return from
			}
			return -1
		}
		if !t.items[cand].Disabled {
			return cand
		}
	}
	return -1
}

func (t *Tabs) moveFocus(next int) {
	if next < 0 {
		return
	}
	t.focused.Set(next)
	if !t.manualActivation {
		t.Select(next)
	}
	if next < len(t.tabRefs) && t.tabRefs[next] != nil && t.tabRefs[next].IsConnected() {
		t.tabRefs[next].Focus()
	}
}

// HandleKeyDown processes a keyboard key name on the tablist and reports
// whether the key was handled.
func (t *Tabs) HandleKeyDown(key string) bool {
	nextKey, prevKey := "ArrowRight", "ArrowLeft"
	if t.orientation == OrientationVertical {
		nextKey, prevKey = "ArrowDown", "ArrowUp"
	}

	switch key {
	case nextKey:
		t.moveFocus(t.nextEnabled(t.focused.Peek(), 1))
		return true
	case prevKey:
		t.moveFocus(t.nextEnabled(t.focused.Peek(), -1))
		return true
	case "Home":
		t.moveFocus(t.firstEnabled())
		return true
	case "End":
		t.moveFocus(t.lastEnabled())
		return true
	case "Enter", " ", "Space":
		idx := t.focused.Peek()
		if idx >= 0 && idx < len(t.items) && !t.items[idx].Disabled {
			t.Select(idx)
		}
		return true
	default:
		return false
	}
}

// listItems builds the attributes and handlers that List groups into one
// item.
func (t *Tabs) listItems() []h.Item {
	return []h.Item{
		h.Role("tablist"),
		h.Aria("orientation", t.orientation.String()),
	}
}

// List returns ListAttrs grouped into a single composable h.Item.
func (t *Tabs) List() h.Item {
	return h.Group(t.listItems()...)
}

// tabItems builds the attributes and handlers that Tab groups into one
// item.
func (t *Tabs) tabItems(idx int) []h.Item {
	if idx < 0 || idx >= len(t.items) {
		return nil
	}
	disabled := t.items[idx].Disabled
	return []h.Item{
		h.ID(t.TabID(idx)),
		h.Role("tab"),
		h.Ref(t.tabRefs[idx]),
		h.BindAttr("aria-selected", func(tr *rx.Track) string {
			return boolStr(t.active.Get(tr) == idx)
		}),
		h.Aria("controls", t.PanelID(idx)),
		h.BindAttr("tabindex", func(tr *rx.Track) string {
			if !disabled && t.focused.Get(tr) == idx {
				return "0"
			}
			return "-1"
		}),
		h.Aria("disabled", boolStr(disabled)),
		h.On("click", func(_ h.Event) {
			if !disabled {
				t.Select(idx)
			}
		}),
		h.OnFocus(func(_ h.Event) {
			if !disabled {
				t.focused.Set(idx)
			}
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			if t.HandleKeyDown(e.Key()) {
				e.PreventDefault()
			}
		}),
	}
}

// Tab returns TabAttrs(idx) grouped into a single composable h.Item.
func (t *Tabs) Tab(idx int) h.Item {
	return h.Group(t.tabItems(idx)...)
}

// panelItems builds the attributes and handlers that Panel groups into one
// item.
func (t *Tabs) panelItems(idx int) []h.Item {
	if idx < 0 || idx >= len(t.items) {
		return nil
	}
	return []h.Item{
		h.ID(t.PanelID(idx)),
		h.Role("tabpanel"),
		h.Aria("labelledby", t.TabID(idx)),
		h.TabIndex(0),
		h.BindBoolAttr("hidden", func(tr *rx.Track) bool {
			return t.active.Get(tr) != idx
		}),
	}
}

// Panel returns PanelAttrs(idx) grouped into a single composable h.Item.
func (t *Tabs) Panel(idx int) h.Item {
	return h.Group(t.panelItems(idx)...)
}
