package a11y

import (
	"context"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func formatNumber(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// SliderOptions configures a headless WAI-ARIA APG Slider controller.
type SliderOptions struct {
	Min         float64
	Max         float64
	Step        float64
	Value       float64
	Orientation Orientation
	Label       string
	OnChange    func(value float64)
}

// Slider manages headless WAI-ARIA APG slider state, value clamping/stepping,
// and keyboard navigation (Arrow keys, PageUp/PageDown, Home/End).
type Slider struct {
	id          string
	min         float64
	max         float64
	step        float64
	orientation Orientation
	label       string
	value       *rx.Signal[float64]
	onChange    func(value float64)
}

// NewSlider creates a new headless Slider controller with deterministic ID
// derived from ctx via UseID.
func NewSlider(ctx context.Context, opts SliderOptions) *Slider {
	minVal := opts.Min
	maxVal := opts.Max
	if minVal == 0 && maxVal == 0 {
		maxVal = 100
	}
	if maxVal < minVal {
		maxVal = minVal
	}
	step := opts.Step
	if step <= 0 {
		step = 1
	}
	s := &Slider{
		id:          UseID(ctx, "slider"),
		min:         minVal,
		max:         maxVal,
		step:        step,
		orientation: opts.Orientation,
		label:       opts.Label,
		onChange:    opts.OnChange,
	}
	s.value = rx.New(s.clamp(opts.Value))
	return s
}

func (s *Slider) clamp(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, -1) {
		if s.min == 0 {
			return 0
		}
		return s.min
	}
	if math.IsInf(v, 1) {
		if s.max == 0 {
			return 0
		}
		return s.max
	}
	if s.step > 0 && s.max > s.min {
		snapped := math.Round((v-s.min)/s.step)*s.step + s.min
		// Avoid tiny IEEE-754 drift (e.g. 0.30000000000000004) when snapping.
		v = math.Round(snapped*1e9) / 1e9
	}
	if v < s.min {
		v = s.min
	}
	if v > s.max {
		v = s.max
	}
	if v == 0 {
		return 0
	}
	return v
}

// ID returns the deterministic slider element ID.
func (s *Slider) ID() string { return s.id }

// ValueSignal returns the reactive slider value signal.
func (s *Slider) ValueSignal() *rx.Signal[float64] { return s.value }

// Value returns the current value and subscribes the track to its changes. ValueSignal returns the writable signal.
func (s *Slider) Value(t *rx.Track) float64 {
	return s.ValueSignal().Get(t)
}

// SetValue clamps and updates the slider value.
func (s *Slider) SetValue(v float64) {
	next := s.clamp(v)
	if next == s.value.Peek() {
		return
	}
	s.value.Set(next)
	if s.onChange != nil {
		s.onChange(next)
	}
}

// Percent returns the current value as a percentage in [0, 100].
func (s *Slider) Percent(t *rx.Track) float64 {
	span := s.max - s.min
	if span <= 0 {
		return 0
	}
	pct := (s.value.Get(t) - s.min) / span * 100
	return clampFloat(pct, 0, 100)
}

// HandleKeyDown processes WAI-ARIA slider keyboard navigation and reports
// whether the key was handled.
func (s *Slider) HandleKeyDown(key string) bool {
	cur := s.value.Peek()
	switch key {
	case "ArrowRight", "ArrowUp":
		s.SetValue(cur + s.step)
		return true
	case "ArrowLeft", "ArrowDown":
		s.SetValue(cur - s.step)
		return true
	case "PageUp":
		s.SetValue(cur + s.step*10)
		return true
	case "PageDown":
		s.SetValue(cur - s.step*10)
		return true
	case "Home":
		s.SetValue(s.min)
		return true
	case "End":
		s.SetValue(s.max)
		return true
	default:
		return false
	}
}

// Thumb returns a single composable h.Item with role="slider", ARIA bounds,
// reactive aria-valuenow, and keyboard handlers for the slider thumb element.
func (s *Slider) Thumb() h.Item {
	items := make([]h.Item, 0, 9)
	items = append(items,
		h.ID(s.id),
		h.Role("slider"),
		h.TabIndex(0),
		h.Aria("orientation", s.orientation.String()),
		h.Aria("valuemin", formatNumber(s.min)),
		h.Aria("valuemax", formatNumber(s.max)),
		h.BindAttr("aria-valuenow", func(t *rx.Track) string {
			return formatNumber(s.value.Get(t))
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			if s.HandleKeyDown(e.Key()) {
				e.PreventDefault()
			}
		}),
	)
	if s.label != "" {
		items = append(items, h.Aria("label", s.label))
	}
	return h.Group(items...)
}

// ProgressOptions configures a headless WAI-ARIA ProgressBar controller.
type ProgressOptions struct {
	Min           float64
	Max           float64
	Value         float64
	Indeterminate bool
	Label         string
}

// ProgressBar manages headless WAI-ARIA progressbar state and attributes.
type ProgressBar struct {
	id            string
	min           float64
	max           float64
	label         string
	value         *rx.Signal[float64]
	indeterminate *rx.Signal[bool]
}

// NewProgressBar creates a new headless ProgressBar controller with a
// deterministic ID derived from ctx via UseID.
func NewProgressBar(ctx context.Context, opts ProgressOptions) *ProgressBar {
	minVal := opts.Min
	maxVal := opts.Max
	if minVal == 0 && maxVal == 0 {
		maxVal = 100
	}
	if maxVal < minVal {
		maxVal = minVal
	}
	return &ProgressBar{
		id:            UseID(ctx, "progress"),
		min:           minVal,
		max:           maxVal,
		label:         opts.Label,
		value:         rx.New(clampFloat(opts.Value, minVal, maxVal)),
		indeterminate: rx.New(opts.Indeterminate),
	}
}

// ID returns the deterministic progressbar element ID.
func (p *ProgressBar) ID() string { return p.id }

// ValueSignal returns the reactive progress value signal.
func (p *ProgressBar) ValueSignal() *rx.Signal[float64] { return p.value }

// Value returns the current value and subscribes the track to its changes. ValueSignal returns the writable signal.
func (p *ProgressBar) Value(t *rx.Track) float64 {
	return p.ValueSignal().Get(t)
}

// IndeterminateSignal returns the reactive indeterminate-mode signal.
func (p *ProgressBar) IndeterminateSignal() *rx.Signal[bool] { return p.indeterminate }

// IsIndeterminate reports whether indeterminate is set and subscribes the track to its changes. IndeterminateSignal returns the writable signal.
func (p *ProgressBar) IsIndeterminate(t *rx.Track) bool {
	return p.IndeterminateSignal().Get(t)
}

// Percent returns progress in [0, 100], or 0 when indeterminate or degenerate.
func (p *ProgressBar) Percent(t *rx.Track) float64 {
	if p.indeterminate.Get(t) {
		return 0
	}
	span := p.max - p.min
	if span <= 0 {
		return 0
	}
	return clampFloat((p.value.Get(t)-p.min)/span*100, 0, 100)
}

// Bar returns a single composable h.Item with role="progressbar" and reactive
// aria-valuenow (omitted while indeterminate).
func (p *ProgressBar) Bar() h.Item {
	items := make([]h.Item, 0, 6)
	items = append(items,
		h.ID(p.id),
		h.Role("progressbar"),
		h.Aria("valuemin", formatNumber(p.min)),
		h.Aria("valuemax", formatNumber(p.max)),
		h.BindAttr("aria-valuenow", func(t *rx.Track) string {
			if p.indeterminate.Get(t) {
				return ""
			}
			return formatNumber(clampFloat(p.value.Get(t), p.min, p.max))
		}),
	)
	if p.label != "" {
		items = append(items, h.Aria("label", p.label))
	}
	return h.Group(items...)
}

// DrawerSide specifies the viewport edge from which a Drawer slides in.
type DrawerSide uint8

const (
	// DrawerLeft anchors the drawer to the left edge (sidenav).
	DrawerLeft DrawerSide = iota
	// DrawerRight anchors the drawer to the right edge (inspector/panel).
	DrawerRight
	// DrawerBottom anchors the drawer to the bottom edge (bottom sheet).
	DrawerBottom
)

// String returns the canonical drawer side identifier.
func (s DrawerSide) String() string {
	switch s {
	case DrawerLeft:
		return "left"
	case DrawerRight:
		return "right"
	case DrawerBottom:
		return "bottom"
	default:
		return "left"
	}
}

// DrawerOptions configures a headless Drawer (sidenav or bottom sheet) built on
// top of Dialog for focus trapping, background inert, scroll locking, and Escape.
type DrawerOptions struct {
	Side            DrawerSide
	InitialOpen     bool
	CloseOnBackdrop bool
	CloseOnEscape   *bool
	Title           string
	BackdropAttrs   []h.Item
	PanelAttrs      []h.Item
	OnOpenChange    func(open bool)
}

// Drawer wraps Dialog with edge placement metadata covering left/right sidenav
// drawers and bottom sheets.
type Drawer struct {
	dialog       *Dialog
	side         DrawerSide
	defaultTitle string
}

// NewDrawer creates a new headless Drawer controller backed by NewDialog.
func NewDrawer(ctx context.Context, opts DrawerOptions) *Drawer {
	panelAttrs := make([]h.Item, 0, len(opts.PanelAttrs)+1)
	panelAttrs = append(panelAttrs, h.Data("fw-drawer-side", opts.Side.String()))
	panelAttrs = append(panelAttrs, opts.PanelAttrs...)
	dlg := NewDialog(ctx, DialogOptions{
		InitialOpen:     opts.InitialOpen,
		CloseOnBackdrop: opts.CloseOnBackdrop,
		CloseOnEscape:   opts.CloseOnEscape,
		AnnounceTitle:   opts.Title,
		BackdropAttrs:   opts.BackdropAttrs,
		PanelAttrs:      panelAttrs,
		OnOpenChange:    opts.OnOpenChange,
	})
	return &Drawer{
		dialog:       dlg,
		side:         opts.Side,
		defaultTitle: opts.Title,
	}
}

// ID returns the deterministic drawer surface element ID.
func (dr *Drawer) ID() string { return dr.dialog.ID() }

// TitleID returns the deterministic drawer title element ID.
func (dr *Drawer) TitleID() string { return dr.dialog.TitleID() }

// DescID returns the deterministic drawer description element ID.
func (dr *Drawer) DescID() string { return dr.dialog.DescID() }

// Side returns the configured drawer edge.
func (dr *Drawer) Side() DrawerSide { return dr.side }

// OpenSignal returns the reactive open-state signal.
func (dr *Drawer) OpenSignal() *rx.Signal[bool] { return dr.dialog.OpenSignal() }

// Show opens the drawer.
func (dr *Drawer) Show() { dr.dialog.Show() }

// Close closes the drawer.
func (dr *Drawer) Close() { dr.dialog.Close() }

// Toggle toggles the drawer open state.
func (dr *Drawer) Toggle() { dr.dialog.Toggle() }

// HandleKeyDown delegates keyboard handling (Escape) to the underlying Dialog.
func (dr *Drawer) HandleKeyDown(key string) bool { return dr.dialog.HandleKeyDown(key) }

// Trigger returns trigger attributes and click handler as a single h.Item.
func (dr *Drawer) Trigger() h.Item { return dr.dialog.Trigger() }

// Backdrop returns backdrop attributes and click handler as a single h.Item.
func (dr *Drawer) Backdrop() h.Item { return dr.dialog.Backdrop() }

// Panel renders the conditionally mounted drawer backdrop and surface. When
// title is empty, DrawerOptions.Title is used if configured.
func (dr *Drawer) Panel(title string, body func(ctx context.Context) h.Node, attrs ...h.Item) h.Node {
	if title == "" {
		title = dr.defaultTitle
	}
	return dr.dialog.Panel(title, body, attrs...)
}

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

// ChipListOptions configures a headless tag/chip list input controller.
type ChipListOptions struct {
	Initial         []string
	Max             int
	AllowDuplicates bool
	OnChange        func(chips []string)
}

// ChipList manages a reactive list of tags/chips with duplicate filtering,
// max count enforcement, and keyboard entry/removal bindings.
type ChipList struct {
	id              string
	chips           *rx.Signal[[]string]
	max             int
	allowDuplicates bool
	onChange        func(chips []string)
}

func copyStrings(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

// NewChipList creates a new headless ChipList controller with deterministic IDs
// derived from ctx via UseID.
func NewChipList(ctx context.Context, opts ChipListOptions) *ChipList {
	c := &ChipList{
		id:              UseID(ctx, "chips"),
		max:             opts.Max,
		allowDuplicates: opts.AllowDuplicates,
		onChange:        opts.OnChange,
	}
	initial := make([]string, 0, len(opts.Initial))
	for _, raw := range opts.Initial {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if c.max > 0 && len(initial) >= c.max {
			break
		}
		if !c.allowDuplicates && containsString(initial, tag) {
			continue
		}
		initial = append(initial, tag)
	}
	c.chips = rx.NewEqual(initial, slices.Equal)
	return c
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

// ID returns the deterministic chip list ID.
func (c *ChipList) ID() string { return c.id }

// ChipsSignal returns the reactive slice of chip values.
func (c *ChipList) ChipsSignal() *rx.Signal[[]string] { return c.chips }

// Chips returns the current chips and subscribes the track to its changes. ChipsSignal returns the writable signal.
func (c *ChipList) Chips(t *rx.Track) []string {
	return c.ChipsSignal().Get(t)
}

// Add appends tag (trimmed) if non-empty, under Max, and unique (unless
// AllowDuplicates is true). Returns true when added.
func (c *ChipList) Add(tag string) bool {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return false
	}
	cur := c.chips.Peek()
	if c.max > 0 && len(cur) >= c.max {
		return false
	}
	if !c.allowDuplicates && containsString(cur, tag) {
		return false
	}
	next := make([]string, len(cur)+1)
	copy(next, cur)
	next[len(cur)] = tag
	c.chips.Set(next)
	if c.onChange != nil {
		c.onChange(copyStrings(next))
	}
	return true
}

// Remove deletes the chip at idx. Returns true if a chip was removed.
func (c *ChipList) Remove(idx int) bool {
	cur := c.chips.Peek()
	if idx < 0 || idx >= len(cur) {
		return false
	}
	next := make([]string, 0, len(cur)-1)
	next = append(next, cur[:idx]...)
	next = append(next, cur[idx+1:]...)
	c.chips.Set(next)
	if c.onChange != nil {
		c.onChange(copyStrings(next))
	}
	return true
}

// RemoveValue deletes the first chip matching tag. Returns true if removed.
func (c *ChipList) RemoveValue(tag string) bool {
	cur := c.chips.Peek()
	for i, s := range cur {
		if s == tag {
			return c.Remove(i)
		}
	}
	return false
}

// Input returns reactive value binding (when draft is non-nil) and
// keyboard handlers for chip entry (Enter/Comma) and Backspace removal.
func (c *ChipList) Input(draft *rx.Signal[string]) h.Item {
	items := make([]h.Item, 0, 2)
	if draft != nil {
		items = append(items, h.BindValue(draft))
	}
	items = append(items, h.OnKeyDown(func(e h.Event) {
		if hasKeyModifier(e) {
			return
		}
		switch e.Key() {
		case "Enter", ",":
			if draft != nil {
				if c.Add(draft.Peek()) {
					draft.Set("")
				}
			}
			e.PreventDefault()
		case "Backspace":
			if draft == nil || draft.Peek() == "" {
				cur := c.chips.Peek()
				if len(cur) > 0 {
					c.Remove(len(cur) - 1)
					e.PreventDefault()
				}
			}
		}
	}))
	return h.Group(items...)
}

// Chip returns deterministic identity attributes for chip i.
func (c *ChipList) Chip(i int) h.Item {
	return h.Group(
		h.ID(c.id+"-chip-"+strconv.Itoa(i)),
		h.Data("fw-chip-index", strconv.Itoa(i)),
	)
}

// RemoveButton returns button attributes and click handler to remove chip i.
func (c *ChipList) RemoveButton(i int) h.Item {
	return h.Group(
		h.Type("button"),
		h.BindAttr("aria-label", func(t *rx.Track) string {
			cur := c.chips.Get(t)
			if i >= 0 && i < len(cur) {
				return "Remove " + cur[i]
			}
			return "Remove"
		}),
		h.On("click", func(_ h.Event) {
			c.Remove(i)
		}),
	)
}

// TreeNode describes a node in a headless WAI-ARIA TreeView hierarchy.
type TreeNode struct {
	ID       string
	Label    string
	Children []TreeNode
	Disabled bool
}

// TreeOptions configures a headless WAI-ARIA APG TreeView controller.
type TreeOptions struct {
	Nodes           []TreeNode
	MultiSelect     bool
	InitialExpanded []string
	InitialSelected []string
	Label           string
	OnSelect        func(id string, selected bool)
	OnToggle        func(id string, expanded bool)
}

type indexedTreeNode struct {
	node   TreeNode
	parent string
	level  int
}

// TreeView manages headless WAI-ARIA APG tree state, expand/collapse,
// single or multi-selection, roving tabindex, and keyboard navigation.
type TreeView struct {
	id          string
	label       string
	nodes       []TreeNode
	multiSelect bool
	expanded    *rx.Signal[map[string]bool]
	selected    *rx.Signal[map[string]bool]
	focused     *rx.Signal[string]
	index       map[string]indexedTreeNode
	nodeRefs    map[string]*h.ElRef
	onSelect    func(id string, selected bool)
	onToggle    func(id string, expanded bool)
}

func cloneTreeNodes(src []TreeNode) []TreeNode {
	if len(src) == 0 {
		return nil
	}
	out := make([]TreeNode, len(src))
	for i, n := range src {
		out[i] = TreeNode{
			ID:       n.ID,
			Label:    n.Label,
			Disabled: n.Disabled,
			Children: cloneTreeNodes(n.Children),
		}
	}
	return out
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	out := make(map[string]bool, len(src))
	for k, v := range src {
		if v {
			out[k] = true
		}
	}
	return out
}

// NewTreeView creates a new headless TreeView controller with deterministic IDs
// derived from ctx via UseID.
func NewTreeView(ctx context.Context, opts TreeOptions) *TreeView {
	nodes := cloneTreeNodes(opts.Nodes)
	idx := make(map[string]indexedTreeNode)
	var walk func(list []TreeNode, parent string, level int)
	walk = func(list []TreeNode, parent string, level int) {
		for _, n := range list {
			idx[n.ID] = indexedTreeNode{node: n, parent: parent, level: level}
			if len(n.Children) > 0 {
				walk(n.Children, n.ID, level+1)
			}
		}
	}
	walk(nodes, "", 1)

	exp := make(map[string]bool, len(opts.InitialExpanded))
	for _, id := range opts.InitialExpanded {
		if entry, ok := idx[id]; ok && len(entry.node.Children) > 0 {
			exp[id] = true
		}
	}
	sel := make(map[string]bool, len(opts.InitialSelected))
	for _, id := range opts.InitialSelected {
		if entry, ok := idx[id]; ok && !entry.node.Disabled {
			sel[id] = true
			if !opts.MultiSelect {
				break
			}
		}
	}

	initialFocus := ""
	if len(nodes) > 0 {
		initialFocus = nodes[0].ID
	}

	return &TreeView{
		id:          UseID(ctx, "tree"),
		label:       opts.Label,
		nodes:       nodes,
		multiSelect: opts.MultiSelect,
		expanded:    rx.NewEqual(exp, maps.Equal),
		selected:    rx.NewEqual(sel, maps.Equal),
		focused:     rx.New(initialFocus),
		index:       idx,
		nodeRefs:    make(map[string]*h.ElRef, len(idx)),
		onSelect:    opts.OnSelect,
		onToggle:    opts.OnToggle,
	}
}

// ID returns the deterministic tree container element ID.
func (tv *TreeView) ID() string { return tv.id }

// NodeID returns the deterministic element ID for tree node id.
func (tv *TreeView) NodeID(id string) string { return tv.id + "-node-" + id }

// FocusedIDSignal returns the reactive focused node ID signal for roving tabindex.
func (tv *TreeView) FocusedIDSignal() *rx.Signal[string] { return tv.focused }

// FocusedID returns the current focused and subscribes the track to its changes. FocusedIDSignal returns the writable signal.
func (tv *TreeView) FocusedID(t *rx.Track) string {
	return tv.FocusedIDSignal().Get(t)
}

// IsExpanded reports whether node id is currently expanded.
func (tv *TreeView) IsExpanded(t *rx.Track, id string) bool {
	return tv.expanded.Get(t)[id]
}

// IsSelected reports whether node id is currently selected.
func (tv *TreeView) IsSelected(t *rx.Track, id string) bool {
	return tv.selected.Get(t)[id]
}

// Toggle toggles the expanded state of node id when it has children and returns
// the resulting expanded state.
func (tv *TreeView) Toggle(id string) bool {
	entry, ok := tv.index[id]
	if !ok || len(entry.node.Children) == 0 {
		return false
	}
	next := cloneBoolMap(tv.expanded.Peek())
	isExp := !next[id]
	if isExp {
		next[id] = true
	} else {
		delete(next, id)
	}
	tv.expanded.Set(next)
	if tv.onToggle != nil {
		tv.onToggle(id, isExp)
	}
	return isExp
}

// Select selects (or toggles in MultiSelect mode) node id and returns its new
// selected state.
func (tv *TreeView) Select(id string) bool {
	entry, ok := tv.index[id]
	if !ok || entry.node.Disabled {
		return false
	}
	var next map[string]bool
	var isSel bool
	if tv.multiSelect {
		next = cloneBoolMap(tv.selected.Peek())
		isSel = !next[id]
		if isSel {
			next[id] = true
		} else {
			delete(next, id)
		}
	} else {
		next = map[string]bool{id: true}
		isSel = true
	}
	tv.focused.Set(id)
	tv.selected.Set(next)
	if tv.onSelect != nil {
		tv.onSelect(id, isSel)
	}
	return isSel
}

func (tv *TreeView) visibleOrder(exp map[string]bool) []string {
	out := make([]string, 0, len(tv.index))
	var walk func(list []TreeNode)
	walk = func(list []TreeNode) {
		for _, n := range list {
			out = append(out, n.ID)
			if len(n.Children) > 0 && exp[n.ID] {
				walk(n.Children)
			}
		}
	}
	walk(tv.nodes)
	return out
}

func (tv *TreeView) focusNode(id string) {
	if id == "" {
		return
	}
	tv.focused.Set(id)
	if ref := tv.nodeRefs[id]; ref != nil && ref.IsConnected() {
		ref.Focus()
	}
}

func (tv *TreeView) ensureRef(id string) *h.ElRef {
	ref := tv.nodeRefs[id]
	if ref == nil {
		ref = &h.ElRef{}
		tv.nodeRefs[id] = ref
	}
	return ref
}

// HandleKeyDown processes WAI-ARIA tree keyboard navigation (ArrowUp/Down/Left/
// Right, Home/End, Enter/Space) and reports whether the key was handled.
func (tv *TreeView) HandleKeyDown(key string) bool {
	exp := tv.expanded.Peek()
	vis := tv.visibleOrder(exp)
	if len(vis) == 0 {
		return false
	}
	curIdx := 0
	curID := tv.focused.Peek()
	for i, id := range vis {
		if id == curID {
			curIdx = i
			break
		}
	}
	curID = vis[curIdx]
	entry := tv.index[curID]

	switch key {
	case "ArrowDown":
		if curIdx+1 < len(vis) {
			tv.focusNode(vis[curIdx+1])
		}
		return true
	case "ArrowUp":
		if curIdx-1 >= 0 {
			tv.focusNode(vis[curIdx-1])
		}
		return true
	case "ArrowRight":
		if len(entry.node.Children) > 0 {
			if !exp[curID] {
				tv.Toggle(curID)
			} else {
				tv.focusNode(entry.node.Children[0].ID)
			}
		}
		return true
	case "ArrowLeft":
		if len(entry.node.Children) > 0 && exp[curID] {
			tv.Toggle(curID)
		} else if entry.parent != "" {
			tv.focusNode(entry.parent)
		}
		return true
	case "Home":
		tv.focusNode(vis[0])
		return true
	case "End":
		tv.focusNode(vis[len(vis)-1])
		return true
	case "Enter", " ", "Space":
		tv.Select(curID)
		return true
	default:
		return false
	}
}

// Tree returns a single composable h.Item for the role="tree" container.
func (tv *TreeView) Tree() h.Item {
	items := make([]h.Item, 0, 4)
	items = append(items, h.ID(tv.id), h.Role("tree"))
	if tv.label != "" {
		items = append(items, h.Aria("label", tv.label))
	}
	if tv.multiSelect {
		items = append(items, h.Aria("multiselectable", "true"))
	}
	return h.Group(items...)
}

// Item returns a single composable h.Item for tree node id with role="treeitem",
// aria-level, aria-expanded (when expandable), aria-selected, roving tabindex,
// and click/keyboard handlers.
func (tv *TreeView) Item(id string) h.Item {
	entry, ok := tv.index[id]
	if !ok {
		return nil
	}
	hasChildren := len(entry.node.Children) > 0
	items := make([]h.Item, 0, 11)
	items = append(items,
		h.ID(tv.NodeID(id)),
		h.Role("treeitem"),
		h.Ref(tv.ensureRef(id)),
		h.Aria("level", strconv.Itoa(entry.level)),
		h.BindAttr("aria-selected", func(t *rx.Track) string {
			return boolStr(tv.IsSelected(t, id))
		}),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if tv.focused.Get(t) == id {
				return "0"
			}
			return "-1"
		}),
		h.On("click", func(e h.Event) {
			e.StopPropagation()
			tv.focused.Set(id)
			if !entry.node.Disabled {
				tv.Select(id)
			}
		}),
		h.OnFocus(func(_ h.Event) {
			tv.focused.Set(id)
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			tv.focused.Set(id)
			if tv.HandleKeyDown(e.Key()) {
				e.PreventDefault()
				e.StopPropagation()
			}
		}),
	)
	if hasChildren {
		items = append(items, h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(tv.IsExpanded(t, id))
		}))
	}
	if entry.node.Disabled {
		items = append(items, h.Aria("disabled", "true"))
	}
	return h.Group(items...)
}
