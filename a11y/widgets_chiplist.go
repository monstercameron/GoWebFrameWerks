package a11y

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
