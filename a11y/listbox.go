package a11y

import (
	"context"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ListboxOption describes a selectable option in a headless WAI-ARIA APG Listbox.
type ListboxOption struct {
	ID    string
	Value string
	Label string
	// LabelFn, when non-nil, supplies the option's current label reactively
	// and takes precedence over Label for typeahead matching. Rendering stays
	// the caller's job (see Listbox.Option), so read LabelFn in the row content.
	LabelFn    func(*rx.Track) string
	Disabled   bool
	DisabledFn func(*rx.Track) bool
}

// listboxOptionLabel returns the option's current label, reading LabelFn
// through t when it is set and Label otherwise.
func listboxOptionLabel(opt ListboxOption, t *rx.Track) string {
	if opt.LabelFn != nil {
		return opt.LabelFn(t)
	}
	return opt.Label
}

// ListboxOptions configures a headless WAI-ARIA APG Listbox controller.
type ListboxOptions struct {
	Options      []ListboxOption
	InitialValue string
	Label        string
	// LabelFn, when non-nil, supplies the listbox's accessible name reactively
	// and takes precedence over Label, so a locale switch updates aria-label in
	// place. A nil LabelFn falls back to Label.
	LabelFn     func(*rx.Track) string
	Orientation Orientation
	Loop        *bool // default true
	OnChange    func(value string, idx int)
}

// Listbox manages headless WAI-ARIA APG listbox state, roving tabindex,
// real DOM focus movement, disabled-item skipping, and single-character typeahead.
type Listbox struct {
	id           string
	options      []ListboxOption
	label        string
	labelFn      func(*rx.Track) string
	orientation  Orientation
	loop         bool
	selected     *rx.Signal[string]
	focusedIndex *rx.Signal[int]
	optionRefs   []*h.ElRef
	onChange     func(value string, idx int)
}

// NewListbox creates a new headless Listbox controller with deterministic IDs
// derived from ctx via UseID.
func NewListbox(ctx context.Context, opts ListboxOptions) *Listbox {
	id := UseID(ctx, "listbox")
	options := make([]ListboxOption, len(opts.Options))
	copy(options, opts.Options)

	refs := make([]*h.ElRef, len(options))
	for i := range refs {
		refs[i] = &h.ElRef{}
	}

	lb := &Listbox{
		id:          id,
		options:     options,
		label:       opts.Label,
		labelFn:     opts.LabelFn,
		orientation: opts.Orientation,
		loop:        boolOrDefault(opts.Loop, true),
		optionRefs:  refs,
		onChange:    opts.OnChange,
	}

	initialFocused := -1
	if opts.InitialValue != "" {
		for i, opt := range options {
			if opt.Value == opts.InitialValue && !lb.isDisabled(i, rx.Untracked()) {
				initialFocused = i
				break
			}
		}
	}
	if initialFocused < 0 {
		initialFocused = lb.firstEnabled()
	}

	lb.selected = rx.New(opts.InitialValue)
	lb.focusedIndex = rx.New(initialFocused)
	return lb
}

// ID returns the deterministic listbox container ID.
func (lb *Listbox) ID() string { return lb.id }

// OptionID returns the deterministic element ID for option idx.
func (lb *Listbox) OptionID(idx int) string {
	if idx >= 0 && idx < len(lb.options) && lb.options[idx].ID != "" {
		return lb.options[idx].ID
	}
	return lb.id + "-option-" + strconv.Itoa(idx)
}

// SelectedSignal returns the reactive selected option value signal.
func (lb *Listbox) SelectedSignal() *rx.Signal[string] { return lb.selected }

// Selected returns the current selected and subscribes the track to its changes. SelectedSignal returns the writable signal.
func (lb *Listbox) Selected(t *rx.Track) string {
	return lb.SelectedSignal().Get(t)
}

// FocusedIndexSignal returns the reactive focused option index signal (for roving tabindex).
func (lb *Listbox) FocusedIndexSignal() *rx.Signal[int] { return lb.focusedIndex }

// FocusedIndex returns the current focused index and subscribes the track to its changes. FocusedIndexSignal returns the writable signal.
func (lb *Listbox) FocusedIndex(t *rx.Track) int {
	return lb.FocusedIndexSignal().Get(t)
}

func (lb *Listbox) isDisabled(idx int, t *rx.Track) bool {
	if idx < 0 || idx >= len(lb.options) {
		return true
	}
	opt := lb.options[idx]
	if opt.Disabled {
		return true
	}
	if opt.DisabledFn != nil {
		if t == nil {
			t = rx.Untracked()
		}
		return opt.DisabledFn(t)
	}
	return false
}

// Select selects enabled option idx, updates FocusedIndex, and invokes OnChange
// when the selected value changes.
func (lb *Listbox) Select(idx int) {
	if idx < 0 || idx >= len(lb.options) || lb.isDisabled(idx, rx.Untracked()) {
		return
	}
	val := lb.options[idx].Value
	changed := lb.selected.Peek() != val
	lb.selected.Set(val)
	lb.focusedIndex.Set(idx)
	if changed && lb.onChange != nil {
		lb.onChange(val, idx)
	}
}

// SelectValue selects the first enabled option whose Value equals val.
func (lb *Listbox) SelectValue(val string) {
	for i, opt := range lb.options {
		if opt.Value == val {
			if lb.isDisabled(i, rx.Untracked()) {
				return
			}
			lb.Select(i)
			return
		}
	}
}

func (lb *Listbox) firstEnabled() int {
	for i := range lb.options {
		if !lb.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (lb *Listbox) tabbableIndex(t *rx.Track) int {
	cur := lb.focusedIndex.Get(t)
	if cur >= 0 && cur < len(lb.options) && !lb.isDisabled(cur, t) {
		return cur
	}
	for i := range lb.options {
		if !lb.isDisabled(i, t) {
			return i
		}
	}
	return -1
}

func (lb *Listbox) lastEnabled() int {
	for i := len(lb.options) - 1; i >= 0; i-- {
		if !lb.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (lb *Listbox) nextEnabled(from, step int) int {
	n := len(lb.options)
	if n == 0 {
		return -1
	}
	if from < 0 || from >= n {
		if step > 0 {
			return lb.firstEnabled()
		}
		return lb.lastEnabled()
	}
	for i := 1; i <= n; i++ {
		cand := from + step*i
		if lb.loop {
			cand = ((cand % n) + n) % n
		} else if cand < 0 || cand >= n {
			if !lb.isDisabled(from, rx.Untracked()) {
				return from
			}
			return -1
		}
		if !lb.isDisabled(cand, rx.Untracked()) {
			return cand
		}
	}
	return -1
}

func (lb *Listbox) moveFocus(next int) {
	if next < 0 || next >= len(lb.options) {
		return
	}
	lb.focusedIndex.Set(next)
	lb.optionRefs[next].Focus()
}

func (lb *Listbox) typeahead(key string) bool {
	r, size := utf8.DecodeRuneInString(key)
	if size == 0 || size != len(key) || r == utf8.RuneError || !unicode.IsPrint(r) || unicode.IsSpace(r) {
		return false
	}
	n := len(lb.options)
	if n == 0 {
		return false
	}
	target := unicode.ToLower(r)
	start := 0
	if cur := lb.focusedIndex.Peek(); cur >= 0 && cur < n {
		start = (cur + 1) % n
	}
	for i := 0; i < n; i++ {
		idx := (start + i) % n
		if lb.isDisabled(idx, rx.Untracked()) {
			continue
		}
		label := strings.TrimSpace(listboxOptionLabel(lb.options[idx], rx.Untracked()))
		if label == "" {
			label = strings.TrimSpace(lb.options[idx].Value)
		}
		if label == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(label)
		if unicode.ToLower(first) == target {
			lb.moveFocus(idx)
			return true
		}
	}
	return false
}

// HandleKeyDown processes a keyboard key name on the listbox and reports
// whether the key was handled.
func (lb *Listbox) HandleKeyDown(key string) bool {
	switch key {
	case "ArrowDown":
		lb.moveFocus(lb.nextEnabled(lb.focusedIndex.Peek(), 1))
		return true
	case "ArrowUp":
		lb.moveFocus(lb.nextEnabled(lb.focusedIndex.Peek(), -1))
		return true
	case "ArrowRight":
		if lb.orientation != OrientationHorizontal {
			return false
		}
		lb.moveFocus(lb.nextEnabled(lb.focusedIndex.Peek(), 1))
		return true
	case "ArrowLeft":
		if lb.orientation != OrientationHorizontal {
			return false
		}
		lb.moveFocus(lb.nextEnabled(lb.focusedIndex.Peek(), -1))
		return true
	case "Home":
		lb.moveFocus(lb.firstEnabled())
		return true
	case "End":
		lb.moveFocus(lb.lastEnabled())
		return true
	case "Enter", " ", "Space":
		idx := lb.focusedIndex.Peek()
		if idx >= 0 && idx < len(lb.options) && !lb.isDisabled(idx, rx.Untracked()) {
			lb.Select(idx)
		}
		return true
	default:
		return lb.typeahead(key)
	}
}

// listboxItems builds the attributes and handlers that Listbox groups into one
// item.
func (lb *Listbox) listboxItems() []h.Item {
	items := make([]h.Item, 0, 5)
	items = append(items,
		h.ID(lb.id),
		h.Role("listbox"),
		h.Aria("orientation", lb.orientation.String()),
	)
	if lb.labelFn != nil {
		items = append(items, h.BindAttr("aria-label", lb.labelFn))
	} else if lb.label != "" {
		items = append(items, h.Aria("label", lb.label))
	}
	items = append(items, h.OnKeyDown(func(e h.Event) {
		if hasKeyModifier(e) {
			return
		}
		if lb.HandleKeyDown(e.Key()) {
			e.PreventDefault()
		}
	}))
	return items
}

// Listbox returns a single composable h.Item for the listbox container.
func (lb *Listbox) Listbox() h.Item {
	return h.Items(lb.listboxItems()...)
}

// optionItems builds the attributes and handlers that Option groups into one
// item.
func (lb *Listbox) optionItems(idx int) []h.Item {
	if idx < 0 || idx >= len(lb.options) {
		return nil
	}
	opt := lb.options[idx]
	return []h.Item{
		h.ID(lb.OptionID(idx)),
		h.Role("option"),
		h.Ref(lb.optionRefs[idx]),
		h.BindAttr("aria-selected", func(t *rx.Track) string {
			if opt.Value == "" {
				return "false"
			}
			return boolStr(lb.selected.Get(t) == opt.Value)
		}),
		h.BindAttr("aria-disabled", func(t *rx.Track) string {
			return boolStr(lb.isDisabled(idx, t))
		}),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if !lb.isDisabled(idx, t) && lb.tabbableIndex(t) == idx {
				return "0"
			}
			return "-1"
		}),
		h.BindAttr("data-active", func(t *rx.Track) string {
			return boolStr(!lb.isDisabled(idx, t) && lb.focusedIndex.Get(t) == idx)
		}),
		h.On("click", func(_ h.Event) {
			if !lb.isDisabled(idx, rx.Untracked()) {
				lb.Select(idx)
				lb.optionRefs[idx].Focus()
			}
		}),
		h.OnFocus(func(_ h.Event) {
			if !lb.isDisabled(idx, rx.Untracked()) {
				lb.focusedIndex.Set(idx)
			}
		}),
	}
}

// Option returns a single composable h.Item containing OptionAttrs(idx).
func (lb *Listbox) Option(idx int) h.Item {
	return h.Items(lb.optionItems(idx)...)
}
