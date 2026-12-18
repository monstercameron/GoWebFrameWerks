package a11y

import (
	"context"
	"strconv"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// SortableListOptions configures a headless WAI-ARIA keyboard-accessible
// sortable/reorderable list controller.
type SortableListOptions struct {
	// Label sets aria-label on the list container when non-empty.
	Label string
	// IDPrefix customizes the deterministic UseID prefix (defaults to "sortable").
	IDPrefix string
	// Loop controls whether ArrowUp/ArrowDown wrap around during non-grabbed
	// roving focus navigation. Defaults to false.
	Loop bool
}

// SortableList manages headless WAI-ARIA keyboard-accessible drag/reorder state,
// roving tabindex focus, live-region movement announcements, Escape cancel
// rollback, and HTML5 drag-and-drop handlers delegating to onMove.
type SortableList struct {
	ctx          context.Context
	id           string
	label        string
	loop         bool
	countGetter  rx.Getter[int]
	onMove       func(from, to int)
	grabbedIndex *rx.Signal[int]
	focusedIndex *rx.Signal[int]

	mu          sync.Mutex
	originIndex int
	dragFrom    int
	rowRefs     map[int]*h.ElRef
}

// NewSortableList creates a new headless SortableList controller backed by a
// reactive item count getter and an onMove(from, to) reordering callback.
func NewSortableList(
	ctx context.Context,
	countGetter rx.Getter[int],
	onMove func(from, to int),
	opts ...SortableListOptions,
) *SortableList {
	var opt SortableListOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	prefix := opt.IDPrefix
	if prefix == "" {
		prefix = "sortable"
	}

	s := &SortableList{
		ctx:          ctx,
		id:           UseID(ctx, prefix),
		label:        opt.Label,
		loop:         opt.Loop,
		countGetter:  countGetter,
		onMove:       onMove,
		grabbedIndex: rx.New(-1),
		originIndex:  -1,
		dragFrom:     -1,
		rowRefs:      make(map[int]*h.ElRef),
	}

	initialFocus := -1
	if s.count(rx.Untracked()) > 0 {
		initialFocus = 0
	}
	s.focusedIndex = rx.New(initialFocus)
	return s
}

// ID returns the deterministic sortable list container ID.
func (s *SortableList) ID() string { return s.id }

// RowID returns the deterministic element ID for sortable row idx.
func (s *SortableList) RowID(idx int) string {
	return s.id + "-item-" + strconv.Itoa(idx)
}

// GrabbedIndex returns a reactive getter for the currently grabbed item index
// (-1 when no item is grabbed).
func (s *SortableList) GrabbedIndex() rx.Getter[int] {
	return s.grabbedIndex.Get
}

// FocusedIndex returns a reactive getter for the currently focused row index
// (-1 when the list is empty).
func (s *SortableList) FocusedIndex() rx.Getter[int] {
	return s.focusedIndex.Get
}

func (s *SortableList) count(t *rx.Track) int {
	if s.countGetter == nil {
		return 0
	}
	if t == nil {
		t = rx.Untracked()
	}
	n := s.countGetter(t)
	if n < 0 {
		return 0
	}
	return n
}

func (s *SortableList) refFor(idx int) *h.ElRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	ref, ok := s.rowRefs[idx]
	if !ok {
		ref = &h.ElRef{}
		s.rowRefs[idx] = ref
	}
	return ref
}

func (s *SortableList) focusRow(idx int) {
	s.mu.Lock()
	ref := s.rowRefs[idx]
	s.mu.Unlock()
	if ref != nil && ref.IsConnected() {
		ref.Focus()
	}
}

func (s *SortableList) tabbableIndex(t *rx.Track) int {
	n := s.count(t)
	if n <= 0 {
		return -1
	}
	cur := s.focusedIndex.Get(t)
	if cur >= 0 && cur < n {
		return cur
	}
	return 0
}

func (s *SortableList) moveFocus(next int) {
	n := s.count(rx.Untracked())
	if next < 0 || next >= n {
		return
	}
	s.focusedIndex.Set(next)
	rx.AfterCommit(s.ctx, func() {
		s.focusRow(next)
	})
}

// Grab picks up item idx for keyboard reordering and announces its position.
func (s *SortableList) Grab(idx int) {
	n := s.count(rx.Untracked())
	if idx < 0 || idx >= n {
		return
	}
	if s.grabbedIndex.Peek() == idx {
		return
	}
	s.mu.Lock()
	s.originIndex = idx
	s.mu.Unlock()

	s.focusedIndex.Set(idx)
	s.grabbedIndex.Set(idx)
	Announce(s.ctx, "Grabbed item "+strconv.Itoa(idx+1)+" of "+strconv.Itoa(n), Polite)
}

func (s *SortableList) moveGrabbed(from, to, n int) {
	s.grabbedIndex.Set(to)
	s.focusedIndex.Set(to)
	if s.onMove != nil {
		s.onMove(from, to)
	}
	Announce(s.ctx, "Moved item "+strconv.Itoa(to+1)+" of "+strconv.Itoa(n), Polite)
	rx.AfterCommit(s.ctx, func() {
		s.focusRow(to)
	})
}

// MoveUp moves the currently grabbed item one position toward index 0.
func (s *SortableList) MoveUp() {
	cur := s.grabbedIndex.Peek()
	n := s.count(rx.Untracked())
	if cur <= 0 || cur >= n {
		return
	}
	s.moveGrabbed(cur, cur-1, n)
}

// MoveDown moves the currently grabbed item one position toward the end of the list.
func (s *SortableList) MoveDown() {
	cur := s.grabbedIndex.Peek()
	n := s.count(rx.Untracked())
	if cur < 0 || cur >= n-1 {
		return
	}
	s.moveGrabbed(cur, cur+1, n)
}

// Drop releases the currently grabbed item at its current index and announces
// its final position.
func (s *SortableList) Drop() {
	cur := s.grabbedIndex.Peek()
	if cur < 0 {
		return
	}
	n := s.count(rx.Untracked())
	s.mu.Lock()
	s.originIndex = -1
	s.mu.Unlock()

	s.grabbedIndex.Set(-1)
	Announce(s.ctx, "Dropped item "+strconv.Itoa(cur+1)+" of "+strconv.Itoa(n), Polite)
	rx.AfterCommit(s.ctx, func() {
		s.focusRow(cur)
	})
}

// Cancel aborts an active keyboard reorder, restores the item to its original
// index via onMove if it moved, and announces cancellation.
func (s *SortableList) Cancel() {
	cur := s.grabbedIndex.Peek()
	if cur < 0 {
		return
	}
	n := s.count(rx.Untracked())

	s.mu.Lock()
	orig := s.originIndex
	s.originIndex = -1
	s.mu.Unlock()

	s.grabbedIndex.Set(-1)
	target := cur
	if orig >= 0 && orig < n && orig != cur {
		target = orig
		s.focusedIndex.Set(orig)
		if s.onMove != nil {
			s.onMove(cur, orig)
		}
	} else if cur >= 0 && cur < n {
		s.focusedIndex.Set(cur)
	}
	Announce(s.ctx, "Reorder cancelled", Polite)
	if target >= 0 && target < n {
		rx.AfterCommit(s.ctx, func() {
			s.focusRow(target)
		})
	}
}

func (s *SortableList) startDrag(idx int) {
	n := s.count(rx.Untracked())
	if idx < 0 || idx >= n {
		return
	}
	s.mu.Lock()
	s.dragFrom = idx
	s.mu.Unlock()
	s.focusedIndex.Set(idx)
}

func (s *SortableList) isDragging() bool {
	s.mu.Lock()
	dragging := s.dragFrom >= 0
	s.mu.Unlock()
	return dragging
}

func (s *SortableList) finishDrop(targetIdx int) {
	s.mu.Lock()
	from := s.dragFrom
	s.dragFrom = -1
	s.mu.Unlock()

	n := s.count(rx.Untracked())
	if from < 0 || from >= n || targetIdx < 0 || targetIdx >= n || from == targetIdx {
		return
	}
	s.focusedIndex.Set(targetIdx)
	if s.onMove != nil {
		s.onMove(from, targetIdx)
	}
	Announce(s.ctx, "Moved item "+strconv.Itoa(targetIdx+1)+" of "+strconv.Itoa(n), Polite)
	rx.AfterCommit(s.ctx, func() {
		s.focusRow(targetIdx)
	})
}

func (s *SortableList) endDrag() {
	s.mu.Lock()
	s.dragFrom = -1
	s.mu.Unlock()
}

// HandleKeyDown processes a keyboard key name on row idx and reports whether
// the key was handled.
func (s *SortableList) HandleKeyDown(idx int, key string) bool {
	n := s.count(rx.Untracked())
	if n == 0 {
		return false
	}
	grabbed := s.grabbedIndex.Peek()

	switch key {
	case " ", "Space", "Enter":
		if grabbed >= 0 {
			s.Drop()
			return true
		}
		target := idx
		if target < 0 || target >= n {
			target = s.focusedIndex.Peek()
		}
		if target >= 0 && target < n {
			s.Grab(target)
		}
		return true

	case "Escape":
		if grabbed >= 0 {
			s.Cancel()
			return true
		}
		return false

	case "ArrowUp":
		if grabbed >= 0 {
			s.MoveUp()
			return true
		}
		cur := idx
		if cur < 0 || cur >= n {
			cur = s.focusedIndex.Peek()
		}
		next := cur - 1
		if next < 0 {
			if s.loop {
				next = n - 1
			} else {
				next = 0
			}
		}
		s.moveFocus(next)
		return true

	case "ArrowDown":
		if grabbed >= 0 {
			s.MoveDown()
			return true
		}
		cur := idx
		if cur < 0 || cur >= n {
			cur = s.focusedIndex.Peek()
		}
		next := cur + 1
		if next >= n {
			if s.loop {
				next = 0
			} else {
				next = n - 1
			}
		}
		s.moveFocus(next)
		return true

	case "Home":
		if grabbed >= 0 {
			return false
		}
		s.moveFocus(0)
		return true

	case "End":
		if grabbed >= 0 {
			return false
		}
		s.moveFocus(n - 1)
		return true

	default:
		return false
	}
}

// ListItem returns a single composable h.Item wiring WAI-ARIA sortable list
// semantics onto the list container element.
func (s *SortableList) ListItem() h.Item {
	items := make([]h.Item, 0, 4)
	items = append(items,
		h.ID(s.id),
		h.Role("list"),
		h.Aria("roledescription", "sortable"),
	)
	if s.label != "" {
		items = append(items, h.Aria("label", s.label))
	}
	return h.Group(items...)
}

// RowItem returns a single composable h.Item wiring WAI-ARIA sortable row
// attributes, roving tabindex, keyboard reorder handlers, and HTML5 drag/drop
// handlers delegating to onMove for row idx.
func (s *SortableList) RowItem(idx int) h.Item {
	if idx < 0 {
		return nil
	}
	return h.Group(
		h.ID(s.RowID(idx)),
		h.Role("listitem"),
		h.Aria("roledescription", "sortable"),
		h.Ref(s.refFor(idx)),
		h.Attr("draggable", "true"),
		h.BindAttr("aria-grabbed", func(t *rx.Track) string {
			return boolStr(s.grabbedIndex.Get(t) == idx)
		}),
		h.BindAttr("data-grabbed", func(t *rx.Track) string {
			return boolStr(s.grabbedIndex.Get(t) == idx)
		}),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if s.tabbableIndex(t) == idx {
				return "0"
			}
			return "-1"
		}),
		h.OnFocus(func(_ h.Event) {
			if idx >= 0 && idx < s.count(rx.Untracked()) {
				s.focusedIndex.Set(idx)
			}
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) {
				return
			}
			if s.HandleKeyDown(idx, e.Key()) {
				e.PreventDefault()
			}
		}),
		h.OnDragStart(func(_ h.Event) {
			s.startDrag(idx)
		}),
		h.OnDragOver(func(e h.Event) {
			if s.isDragging() {
				e.PreventDefault()
			}
		}),
		h.OnDrop(func(e h.Event) {
			e.PreventDefault()
			s.finishDrop(idx)
		}),
		h.OnDragEnd(func(_ h.Event) {
			s.endDrag()
		}),
	)
}
