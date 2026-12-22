package a11y

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// DatePickerOptions configures a headless WAI-ARIA APG Date Picker Dialog
// controller.
type DatePickerOptions struct {
	// Initial specifies the initially selected date, if any.
	Initial *CalendarDate
	// Min specifies the inclusive minimum selectable date, if any.
	Min *CalendarDate
	// Max specifies the inclusive maximum selectable date, if any.
	Max *CalendarDate
	// DisabledFn dynamically evaluates whether date d is disabled.
	DisabledFn func(d CalendarDate, t *rx.Track) bool
	// FirstDayOfWeek sets the first column of the calendar grid (defaults to time.Sunday).
	FirstDayOfWeek time.Weekday
	// IDPrefix customizes the deterministic UseID prefix (defaults to "datepicker").
	IDPrefix string
	// OnSelect is invoked whenever an enabled date is selected.
	OnSelect func(CalendarDate)
}

// DatePicker manages headless WAI-ARIA APG Date Picker Dialog state, a 42-cell
// reactive month grid, [Min, Max] clamping, disabled-date skipping, keyboard
// navigation, and focus restoration without any CSS styling.
type DatePicker struct {
	ctx            context.Context
	baseID         string
	min            *CalendarDate
	max            *CalendarDate
	disabledFn     func(d CalendarDate, t *rx.Track) bool
	firstDayOfWeek time.Weekday
	onSelect       func(CalendarDate)

	open      *rx.Signal[bool]
	selected  *rx.Signal[*CalendarDate]
	focused   *rx.Signal[CalendarDate]
	viewMonth *rx.Signal[CalendarDate]
	monthGrid *rx.Memo[[]CalendarCell]

	triggerRef *h.ElRef
	dialogRef  *h.ElRef

	mu       sync.Mutex
	cellRefs map[CalendarDate]*h.ElRef
}

// NewDatePicker creates a new headless DatePicker controller with deterministic
// IDs derived from ctx via UseID.
func NewDatePicker(ctx context.Context, opts DatePickerOptions) *DatePicker {
	prefix := opts.IDPrefix
	if prefix == "" {
		prefix = "datepicker"
	}
	baseID := UseID(ctx, prefix)
	firstDay := time.Weekday(((int(opts.FirstDayOfWeek) % 7) + 7) % 7)

	memoCtx := ctx
	if _, ok := rx.OwnerFromContext(memoCtx); !ok {
		memoCtx, _ = rx.NewRootContext(memoCtx)
	}

	dp := &DatePicker{
		ctx:            ctx,
		baseID:         baseID,
		min:            cloneCalendarDatePtr(opts.Min),
		max:            cloneCalendarDatePtr(opts.Max),
		disabledFn:     opts.DisabledFn,
		firstDayOfWeek: firstDay,
		onSelect:       opts.OnSelect,
		open:           rx.New(false),
		triggerRef:     &h.ElRef{},
		dialogRef:      &h.ElRef{},
		cellRefs:       make(map[CalendarDate]*h.ElRef, calendarGridCells),
	}

	initialSel := cloneCalendarDatePtr(opts.Initial)
	initialFocus := Today()
	if initialSel != nil {
		initialFocus = *initialSel
	}
	if resolved, ok := dp.resolveDate(initialFocus, 1); ok {
		initialFocus = resolved
	} else if !dp.hasEmptyRange() {
		initialFocus = dp.clampDate(initialFocus)
	}

	dp.selected = rx.NewEqual(initialSel, equalCalendarDatePtr)
	dp.focused = rx.New(initialFocus)
	dp.viewMonth = rx.New(firstOfMonth(initialFocus))

	dp.monthGrid = rx.NewMemoEqual(memoCtx, slices.Equal[[]CalendarCell], func(t *rx.Track) []CalendarCell {
		vm := dp.viewMonth.Get(t)
		sel := dp.selected.Get(t)
		focused := dp.focused.Get(t)
		today := Today()

		offset := (int(vm.Weekday()) - int(dp.firstDayOfWeek) + 7) % 7
		start := vm.AddDays(-offset)

		cells := make([]CalendarCell, calendarGridCells)
		for i := 0; i < calendarGridCells; i++ {
			d := start.AddDays(i)
			cells[i] = CalendarCell{
				Date:     d,
				InMonth:  d.Year == vm.Year && d.Month == vm.Month,
				Disabled: dp.isDisabled(d, t),
				Selected: sel != nil && d.Equal(*sel),
				Focused:  d.Equal(focused),
				Today:    d.Equal(today),
			}
		}
		return cells
	})

	return dp
}

// ID returns the deterministic date picker base ID.
func (dp *DatePicker) ID() string { return dp.baseID }

// TriggerID returns the deterministic trigger button element ID.
func (dp *DatePicker) TriggerID() string { return dp.baseID + "-trigger" }

// DialogID returns the deterministic popup dialog element ID.
func (dp *DatePicker) DialogID() string { return dp.baseID + "-dialog" }

// GridID returns the deterministic calendar grid element ID.
func (dp *DatePicker) GridID() string { return dp.baseID + "-grid" }

// CellID returns the deterministic element ID for calendar date d.
func (dp *DatePicker) CellID(d CalendarDate) string {
	return dp.baseID + "-cell-" + d.ISO()
}

// openGetter returns a reactive getter reporting whether the date picker dialog is open.
func (dp *DatePicker) openGetter() rx.Getter[bool] { return dp.open.Get }

// Selected returns the currently selected date (or nil).
func (dp *DatePicker) Selected(t *rx.Track) *CalendarDate {
	return cloneCalendarDatePtr(dp.selected.Get(t))
}

// Focused returns the currently focused calendar date.
func (dp *DatePicker) Focused(t *rx.Track) CalendarDate { return dp.focused.Get(t) }

// ViewMonth returns the first day of the displayed month.
func (dp *DatePicker) ViewMonth(t *rx.Track) CalendarDate { return dp.viewMonth.Get(t) }

// SetViewMonth displays d's month and moves focus to the nearest enabled day
// in that month without changing the selected date or invoking OnSelect. When
// that month is already displayed and the focused day is still enabled, focus
// is kept. It reports false, leaving state unchanged, when d is invalid or no
// enabled day exists in its month within [Min, Max].
func (dp *DatePicker) SetViewMonth(d CalendarDate) bool {
	if !d.Valid() {
		return false
	}
	target := firstOfMonth(d)
	if cur := dp.focused.Peek(); dp.viewMonth.Peek().Equal(target) && cur.Valid() &&
		cur.Year == target.Year && cur.Month == target.Month && !dp.isDisabled(cur, rx.Untracked()) {
		return true
	}
	resolved, ok := dp.resolveMonthDate(target, 1)
	if !ok || resolved.Year != target.Year || resolved.Month != target.Month {
		return false
	}
	dp.moveFocusTo(resolved, false)
	return true
}

// MonthGrid returns the complete 42-cell (6-week)
// calendar grid for the currently displayed month.
func (dp *DatePicker) MonthGrid(t *rx.Track) []CalendarCell { return dp.monthGrid.Get(t) }

func (dp *DatePicker) hasEmptyRange() bool {
	return dp.min != nil && dp.max != nil && dp.min.After(*dp.max)
}

func (dp *DatePicker) clampDate(d CalendarDate) CalendarDate {
	if dp.min != nil && d.Before(*dp.min) {
		d = *dp.min
	}
	if dp.max != nil && d.After(*dp.max) {
		d = *dp.max
	}
	return d
}

func (dp *DatePicker) isDisabled(d CalendarDate, t *rx.Track) bool {
	if !d.Valid() {
		return true
	}
	if dp.min != nil && d.Before(*dp.min) {
		return true
	}
	if dp.max != nil && d.After(*dp.max) {
		return true
	}
	if dp.disabledFn != nil {
		if t == nil {
			t = rx.Untracked()
		}
		return dp.disabledFn(d, t)
	}
	return false
}

func (dp *DatePicker) scanEnabled(start CalendarDate, step int) (CalendarDate, bool) {
	for i := 1; i <= maxDisabledSkipDays; i++ {
		cand := start.AddDays(step * i)
		if dp.min != nil && cand.Before(*dp.min) {
			return CalendarDate{}, false
		}
		if dp.max != nil && cand.After(*dp.max) {
			return CalendarDate{}, false
		}
		if !dp.isDisabled(cand, rx.Untracked()) {
			return cand, true
		}
	}
	return CalendarDate{}, false
}

// resolveDate clamps target to [Min, Max] and, if disabled, scans in direction
// dir (+1 or -1) first before falling back to the opposite direction.
func (dp *DatePicker) resolveDate(target CalendarDate, dir int) (CalendarDate, bool) {
	if dp.hasEmptyRange() || !target.Valid() {
		return CalendarDate{}, false
	}
	if dir >= 0 {
		dir = 1
	} else {
		dir = -1
	}
	clamped := dp.clampDate(target)
	if !dp.isDisabled(clamped, rx.Untracked()) {
		return clamped, true
	}
	if found, ok := dp.scanEnabled(clamped, dir); ok {
		return found, true
	}
	if found, ok := dp.scanEnabled(clamped, -dir); ok {
		return found, true
	}
	return CalendarDate{}, false
}

// resolveMonthDate resolves a month/year jump target, preferring an enabled
// date within the clamped target month before scanning outside that month.
func (dp *DatePicker) resolveMonthDate(target CalendarDate, dir int) (CalendarDate, bool) {
	if dp.hasEmptyRange() || !target.Valid() {
		return CalendarDate{}, false
	}
	clamped := dp.clampDate(target)
	if !dp.isDisabled(clamped, rx.Untracked()) {
		return clamped, true
	}
	days := DaysInMonth(clamped.Year, clamped.Month)
	for offset := 1; offset < days; offset++ {
		if clamped.Day-offset >= 1 {
			cand := CalendarDate{Year: clamped.Year, Month: clamped.Month, Day: clamped.Day - offset}
			if !dp.isDisabled(cand, rx.Untracked()) {
				return cand, true
			}
		}
		if clamped.Day+offset <= days {
			cand := CalendarDate{Year: clamped.Year, Month: clamped.Month, Day: clamped.Day + offset}
			if !dp.isDisabled(cand, rx.Untracked()) {
				return cand, true
			}
		}
	}
	return dp.resolveDate(clamped, dir)
}

func (dp *DatePicker) bindCellRef(d CalendarDate) *h.ElRef {
	ref := &h.ElRef{}
	dp.mu.Lock()
	if dp.cellRefs == nil {
		dp.cellRefs = make(map[CalendarDate]*h.ElRef, calendarGridCells)
	}
	dp.cellRefs[d] = ref
	dp.mu.Unlock()
	return ref
}

func (dp *DatePicker) unbindCellRef(d CalendarDate, ref *h.ElRef) {
	dp.mu.Lock()
	if dp.cellRefs[d] == ref {
		delete(dp.cellRefs, d)
	}
	dp.mu.Unlock()
}

func (dp *DatePicker) focusCell(d CalendarDate) {
	dp.mu.Lock()
	ref := dp.cellRefs[d]
	dp.mu.Unlock()
	if ref != nil && ref.IsConnected() {
		ref.Focus()
	}
}

func (dp *DatePicker) focusTrigger() {
	if dp.triggerRef != nil && dp.triggerRef.IsConnected() {
		dp.triggerRef.Focus()
	}
}

func (dp *DatePicker) moveFocusTo(target CalendarDate, focusDOM bool) {
	rx.Batch(dp.ctx, func() {
		dp.focused.Set(target)
		dp.viewMonth.Set(firstOfMonth(target))
	})
	if focusDOM {
		rx.AfterCommit(dp.ctx, func() {
			if dp.focused.Peek().Equal(target) {
				dp.focusCell(target)
			}
		})
	}
}

// Show opens the calendar dialog and schedules DOM focus on the selected
// date (or the current focused/today date when none is selected).
func (dp *DatePicker) Show() {
	target := dp.focused.Peek()
	if sel := dp.selected.Peek(); sel != nil && !dp.isDisabled(*sel, rx.Untracked()) {
		target = *sel
	} else if !target.Valid() || dp.isDisabled(target, rx.Untracked()) {
		if resolved, ok := dp.resolveDate(Today(), 1); ok {
			target = resolved
		}
	}

	rx.Batch(dp.ctx, func() {
		if target.Valid() {
			dp.focused.Set(target)
			dp.viewMonth.Set(firstOfMonth(target))
		}
		dp.open.Set(true)
	})
	rx.AfterCommit(dp.ctx, func() {
		if dp.open.Peek() {
			dp.focusCell(dp.focused.Peek())
		}
	})
}

// Close closes the calendar dialog and schedules focus restoration to the trigger.
func (dp *DatePicker) Close() {
	if !dp.open.Peek() {
		return
	}
	dp.open.Set(false)
	rx.AfterCommit(dp.ctx, func() {
		if !dp.open.Peek() {
			dp.focusTrigger()
		}
	})
}

// Toggle opens the calendar dialog when closed or closes it when open.
func (dp *DatePicker) Toggle() {
	if dp.open.Peek() {
		dp.Close()
		return
	}
	dp.Show()
}

// Select selects date d if it is valid and enabled, closes the dialog, restores
// trigger focus when the dialog was open, invokes OnSelect, and reports whether
// d was selected.
func (dp *DatePicker) Select(d CalendarDate) bool {
	if !d.Valid() || dp.isDisabled(d, rx.Untracked()) {
		return false
	}
	picked := d
	wasOpen := dp.open.Peek()
	rx.Batch(dp.ctx, func() {
		dp.selected.Set(&picked)
		dp.focused.Set(picked)
		dp.viewMonth.Set(firstOfMonth(picked))
		dp.open.Set(false)
	})
	if wasOpen {
		rx.AfterCommit(dp.ctx, func() {
			if !dp.open.Peek() {
				dp.focusTrigger()
			}
		})
	}
	if dp.onSelect != nil {
		dp.onSelect(picked)
	}
	return true
}

func (dp *DatePicker) shiftMonths(delta int, focusDOM bool) {
	cur := dp.focused.Peek()
	if !cur.Valid() {
		cur = Today()
	}
	dir := 1
	if delta < 0 {
		dir = -1
	}
	target := addMonths(cur, delta)
	if resolved, ok := dp.resolveMonthDate(target, dir); ok {
		dp.moveFocusTo(resolved, focusDOM)
	}
}

// NextMonth advances the displayed month and focused date by one month,
// clamping within [Min, Max] and skipping disabled dates.
func (dp *DatePicker) NextMonth() {
	dp.shiftMonths(1, false)
}

// PrevMonth moves the displayed month and focused date back by one month,
// clamping within [Min, Max] and skipping disabled dates.
func (dp *DatePicker) PrevMonth() {
	dp.shiftMonths(-1, false)
}

// NextYear advances the displayed month and focused date by one year,
// clamping within [Min, Max] and skipping disabled dates.
func (dp *DatePicker) NextYear() {
	dp.shiftMonths(12, false)
}

// PrevYear moves the displayed month and focused date back by one year,
// clamping within [Min, Max] and skipping disabled dates.
func (dp *DatePicker) PrevYear() {
	dp.shiftMonths(-12, false)
}
