package a11y

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ComboboxOption describes a selectable option in a headless WAI-ARIA APG Combobox.
type ComboboxOption struct {
	Value string
	Label string
	// LabelFn, when non-nil, supplies the rendered label reactively and takes
	// precedence over Label. Label stays the static fallback and is still used
	// for the query text after a selection, which reads the label untracked.
	LabelFn  func(*rx.Track) string
	Disabled bool
	OnSelect func()
}

// ComboboxOptions configures a headless WAI-ARIA APG Combobox controller.
type ComboboxOptions struct {
	Options      []ComboboxOption
	InitialQuery string
	InitialValue string
	// Filter controls which options match the current query.
	// Defaults to a case-insensitive substring match on Label without regexp.
	// When an option has a LabelFn, opt.Label holds its current text, so the
	// filter matches what is displayed and re-runs when the locale changes.
	Filter     func(opt ComboboxOption, query string) bool
	PanelAttrs []h.Item
	OnSelect   func(opt ComboboxOption)
}

// Combobox manages headless WAI-ARIA APG combobox state, reactive option
// filtering, aria-activedescendant tracking, and keyboard navigation.
type Combobox struct {
	baseID      string
	listboxID   string
	options     []ComboboxOption
	panelAttrs  []h.Item
	filter      func(opt ComboboxOption, query string) bool
	open        *rx.Signal[bool]
	query       *rx.Signal[string]
	selected    *rx.Signal[string]
	activeIndex *rx.Signal[int]
	filtered    *rx.Memo[[]int]
	onSelect    func(opt ComboboxOption)
}

// comboboxOptionLabel returns the option's current label, reading LabelFn
// through t when it is set and Label otherwise.
func comboboxOptionLabel(opt ComboboxOption, t *rx.Track) string {
	if opt.LabelFn != nil {
		return opt.LabelFn(t)
	}
	return opt.Label
}

func defaultComboboxFilter(opt ComboboxOption, query string) bool {
	if query == "" {
		return true
	}
	return strings.Contains(strings.ToLower(opt.Label), strings.ToLower(query))
}

// NewCombobox creates a new headless Combobox controller with deterministic IDs
// derived from ctx via UseID.
func NewCombobox(ctx context.Context, opts ComboboxOptions) *Combobox {
	base := UseID(ctx, "combobox")
	options := make([]ComboboxOption, len(opts.Options))
	copy(options, opts.Options)
	var panelAttrs []h.Item
	if len(opts.PanelAttrs) > 0 {
		panelAttrs = make([]h.Item, len(opts.PanelAttrs))
		copy(panelAttrs, opts.PanelAttrs)
	}

	filterFn := opts.Filter
	if filterFn == nil {
		filterFn = defaultComboboxFilter
	}

	memoCtx := ctx
	if _, ok := rx.OwnerFromContext(memoCtx); !ok {
		memoCtx, _ = rx.NewRootContext(memoCtx)
	}

	c := &Combobox{
		baseID:      base,
		listboxID:   base + "-listbox",
		options:     options,
		panelAttrs:  panelAttrs,
		filter:      filterFn,
		open:        rx.New(false),
		query:       rx.New(opts.InitialQuery),
		selected:    rx.New(opts.InitialValue),
		activeIndex: rx.New(-1),
		onSelect:    opts.OnSelect,
	}
	c.filtered = rx.NewMemoEqual(memoCtx, slices.Equal[[]int], func(t *rx.Track) []int {
		q := c.query.Get(t)
		out := make([]int, 0, len(c.options))
		for i, opt := range c.options {
			// Resolve LabelFn here so the filter sees the displayed text and the
			// memo re-runs when the signals LabelFn reads change.
			if opt.LabelFn != nil {
				opt.Label = opt.LabelFn(t)
			}
			if c.filter(opt, q) {
				out = append(out, i)
			}
		}
		return out
	})
	return c
}

// OpenSignal returns the reactive listbox open-state signal.
func (c *Combobox) OpenSignal() *rx.Signal[bool] { return c.open }

// Show opens the option popup.
func (c *Combobox) Show() { c.open.Set(true) }

// Close closes the option popup.
func (c *Combobox) Close() { c.open.Set(false) }

// Toggle opens the option popup when it is closed and closes it when it is
// open.
func (c *Combobox) Toggle() { c.open.Set(!c.open.Peek()) }

// QuerySignal returns the reactive text input query signal.
func (c *Combobox) QuerySignal() *rx.Signal[string] { return c.query }

// Query returns the current query and subscribes the track to its changes. QuerySignal returns the writable signal.
func (c *Combobox) Query(t *rx.Track) string {
	return c.QuerySignal().Get(t)
}

// SelectedSignal returns the reactive selected option value signal.
func (c *Combobox) SelectedSignal() *rx.Signal[string] { return c.selected }

// Selected returns the current selected and subscribes the track to its changes. SelectedSignal returns the writable signal.
func (c *Combobox) Selected(t *rx.Track) string {
	return c.SelectedSignal().Get(t)
}

// ActiveIndexSignal returns the reactive active option index signal (index into
// Options, or -1 when no option is active).
func (c *Combobox) ActiveIndexSignal() *rx.Signal[int] { return c.activeIndex }

// ActiveIndex returns the current active index and subscribes the track to its changes. ActiveIndexSignal returns the writable signal.
func (c *Combobox) ActiveIndex(t *rx.Track) int {
	return c.ActiveIndexSignal().Get(t)
}

// Filtered returns the reactive memo of option indices matching Query.
func (c *Combobox) Filtered(t *rx.Track) []int { return c.filtered.Get(t) }

// ListboxID returns the deterministic listbox element ID.
func (c *Combobox) ListboxID() string { return c.listboxID }

// Options returns a copy of the configured combobox options.
func (c *Combobox) Options() []ComboboxOption {
	out := make([]ComboboxOption, len(c.options))
	copy(out, c.options)
	return out
}

// OptionID returns the deterministic element ID for optionIdx.
func (c *Combobox) OptionID(optionIdx int) string {
	return c.baseID + "-option-" + strconv.Itoa(optionIdx)
}

// SelectOption selects enabled option optionIdx, updates Query and Selected,
// closes the listbox, and invokes OnSelect.
func (c *Combobox) SelectOption(optionIdx int) {
	if optionIdx < 0 || optionIdx >= len(c.options) || c.options[optionIdx].Disabled {
		return
	}
	opt := c.options[optionIdx]
	c.selected.Set(opt.Value)
	c.query.Set(comboboxOptionLabel(opt, rx.Untracked()))
	c.open.Set(false)
	c.activeIndex.Set(-1)
	if opt.OnSelect != nil {
		opt.OnSelect()
	}
	if c.onSelect != nil {
		c.onSelect(opt)
	}
}

func (c *Combobox) firstEnabledIn(filtered []int) int {
	for _, idx := range filtered {
		if idx >= 0 && idx < len(c.options) && !c.options[idx].Disabled {
			return idx
		}
	}
	return -1
}

func (c *Combobox) lastEnabledIn(filtered []int) int {
	for i := len(filtered) - 1; i >= 0; i-- {
		idx := filtered[i]
		if idx >= 0 && idx < len(c.options) && !c.options[idx].Disabled {
			return idx
		}
	}
	return -1
}

func (c *Combobox) stepEnabledIn(filtered []int, currentOptIdx, step int) int {
	n := len(filtered)
	if n == 0 {
		return -1
	}
	pos := slices.Index(filtered, currentOptIdx)
	if pos < 0 {
		if step > 0 {
			return c.firstEnabledIn(filtered)
		}
		return c.lastEnabledIn(filtered)
	}
	for i := 1; i <= n; i++ {
		candPos := ((pos+step*i)%n + n) % n
		idx := filtered[candPos]
		if idx >= 0 && idx < len(c.options) && !c.options[idx].Disabled {
			return idx
		}
	}
	return -1
}

// HandleKeyDown processes a keyboard key name for the combobox input and
// reports whether the key was handled.
func (c *Combobox) HandleKeyDown(key string) bool {
	switch key {
	case "ArrowDown":
		filtered := c.filtered.Peek()
		if !c.open.Peek() {
			c.open.Set(true)
			c.activeIndex.Set(c.firstEnabledIn(filtered))
			return true
		}
		c.activeIndex.Set(c.stepEnabledIn(filtered, c.activeIndex.Peek(), 1))
		return true
	case "ArrowUp":
		filtered := c.filtered.Peek()
		if !c.open.Peek() {
			c.open.Set(true)
			c.activeIndex.Set(c.lastEnabledIn(filtered))
			return true
		}
		c.activeIndex.Set(c.stepEnabledIn(filtered, c.activeIndex.Peek(), -1))
		return true
	case "Home":
		if !c.open.Peek() {
			return false
		}
		c.activeIndex.Set(c.firstEnabledIn(c.filtered.Peek()))
		return true
	case "End":
		if !c.open.Peek() {
			return false
		}
		c.activeIndex.Set(c.lastEnabledIn(c.filtered.Peek()))
		return true
	case "Enter":
		if !c.open.Peek() {
			return false
		}
		idx := c.activeIndex.Peek()
		filtered := c.filtered.Peek()
		if idx >= 0 && idx < len(c.options) && !c.options[idx].Disabled && slices.Contains(filtered, idx) {
			c.SelectOption(idx)
			return true
		}
		return false
	case "Escape":
		if !c.open.Peek() {
			return false
		}
		c.open.Set(false)
		c.activeIndex.Set(-1)
		return true
	case "Tab":
		if c.open.Peek() {
			c.open.Set(false)
			c.activeIndex.Set(-1)
		}
		return false
	default:
		return false
	}
}

// inputItems builds the attributes and handlers that Input groups into one
// item.
func (c *Combobox) inputItems() []h.Item {
	return []h.Item{
		h.Role("combobox"),
		h.Aria("autocomplete", "list"),
		h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(c.open.Get(t))
		}),
		h.Aria("controls", c.listboxID),
		h.BindAttr("aria-activedescendant", func(t *rx.Track) string {
			if !c.open.Get(t) {
				return ""
			}
			idx := c.activeIndex.Get(t)
			filtered := c.filtered.Get(t)
			if idx < 0 || idx >= len(c.options) || c.options[idx].Disabled || !slices.Contains(filtered, idx) {
				return ""
			}
			return c.OptionID(idx)
		}),
		h.BindValue(c.query),
		h.OnInput(func(e h.Event) {
			c.query.Set(e.Value())
			c.open.Set(true)
			c.activeIndex.Set(c.firstEnabledIn(c.filtered.Peek()))
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.IsComposing() || hasKeyModifier(e) {
				return
			}
			if c.HandleKeyDown(e.Key()) {
				e.PreventDefault()
			}
		}),
	}
}

// Input returns InputAttrs grouped into a single composable h.Item.
func (c *Combobox) Input() h.Item {
	return h.Group(c.inputItems()...)
}

// listboxItems builds the attributes and handlers that Listbox groups into one
// item.
func (c *Combobox) listboxItems() []h.Item {
	return []h.Item{
		h.ID(c.listboxID),
		h.Role("listbox"),
	}
}

// Listbox returns ListboxAttrs grouped into a single composable h.Item.
func (c *Combobox) Listbox() h.Item {
	return h.Group(c.listboxItems()...)
}

// optionItems builds the attributes and handlers that Option groups into one
// item.
func (c *Combobox) optionItems(optionIdx int) []h.Item {
	if optionIdx < 0 || optionIdx >= len(c.options) {
		return nil
	}
	opt := c.options[optionIdx]
	disabled := opt.Disabled
	return []h.Item{
		h.ID(c.OptionID(optionIdx)),
		h.Role("option"),
		h.BindAttr("aria-selected", func(t *rx.Track) string {
			if opt.Value == "" {
				return "false"
			}
			return boolStr(c.selected.Get(t) == opt.Value)
		}),
		h.Aria("disabled", boolStr(disabled)),
		h.BindAttr("data-active", func(t *rx.Track) string {
			if disabled || !c.open.Get(t) {
				return "false"
			}
			return boolStr(c.activeIndex.Get(t) == optionIdx && slices.Contains(c.filtered.Get(t), optionIdx))
		}),
		h.On("click", func(_ h.Event) {
			if !disabled {
				c.SelectOption(optionIdx)
			}
		}),
	}
}

// Option returns OptionAttrs(optionIdx) grouped into a single composable h.Item.
func (c *Combobox) Option(optionIdx int) h.Item {
	return h.Group(c.optionItems(optionIdx)...)
}

// Panel renders a conditionally mounted WAI-ARIA listbox popup (<ul>) whenever
// the combobox is open, reactively rendering the currently filtered options.
// Each matching option is rendered via renderOption(optIdx, opt) when non-nil,
// or a default <li> carrying c.Option(optIdx) and opt.Label when nil. Any
// panelAttrs are applied directly to the outer <ul> container.
func (c *Combobox) Panel(renderOption func(idx int, opt ComboboxOption) h.Node, panelAttrs ...h.Item) h.Node {
	attrsCopy := make([]h.Item, 0, len(c.panelAttrs)+len(panelAttrs))
	attrsCopy = append(attrsCopy, c.panelAttrs...)
	attrsCopy = append(attrsCopy, panelAttrs...)
	return h.If(c.open.Get, func(_ context.Context) h.Node {
		ulItems := make([]h.Item, 0, 2+len(attrsCopy))
		ulItems = append(ulItems, c.Listbox())
		ulItems = append(ulItems, attrsCopy...)
		ulItems = append(ulItems, h.ForSlice(
			c.filtered.Get,
			func(optIdx int) int { return optIdx },
			func(a, b int) bool { return a == b },
			func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
				optIdx := item.Peek()
				if optIdx < 0 || optIdx >= len(c.options) {
					return h.None()
				}
				opt := c.options[optIdx]
				if renderOption != nil {
					if node := renderOption(optIdx, opt); node != nil {
						return node
					}
					return h.None()
				}
				if opt.LabelFn != nil {
					return h.Li(c.Option(optIdx), h.Text(opt.LabelFn))
				}
				return h.Li(c.Option(optIdx), h.T(opt.Label))
			},
		))
		return h.Ul(ulItems...)
	})
}

// PanelPortal renders the filtered listbox in targetSelector, allowing callers
// to place it outside transformed or clipping ancestors while retaining its
// stable ID and the input's ARIA relationships. The target must exist when the
// portal mounts (or be provided by an app.PortalSlot during SSR).
//
// Occlusion is a stacking problem, separate from geometry: a listbox inside an
// independent stacking context (any element with z-index and position, opacity
// below 1, or a filter) can be covered by later siblings in that context. Point
// targetSelector at a root-level overlay element that is a later sibling of the
// app root and has its own z-index, so the listbox sits above the field's
// stacking context.
func (c *Combobox) PanelPortal(targetSelector string, renderOption func(idx int, opt ComboboxOption) h.Node, panelAttrs ...h.Item) h.Node {
	return h.Portal(targetSelector, func(context.Context) h.Node {
		return c.Panel(renderOption, panelAttrs...)
	})
}

// Select renders a complete headless accessible combobox/select widget (text
// <input> + conditionally mounted filtered WAI-ARIA listbox <ul>) in a single
// call. Per-option handlers live on ComboboxOption.OnSelect or opts.OnSelect.
// Extra inputAttrs are applied directly to the <input> element.
func Select(ctx context.Context, opts ComboboxOptions, inputAttrs ...h.Item) h.Node {
	c := NewCombobox(ctx, opts)
	inItems := make([]h.Item, 0, 1+len(inputAttrs))
	inItems = append(inItems, c.Input())
	inItems = append(inItems, inputAttrs...)
	return h.Div(
		h.Input(inItems...),
		c.Panel(nil),
	)
}
