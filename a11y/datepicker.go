package a11y

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	calendarGridCells   = 42
	maxDisabledSkipDays = 366 * 4
)

// CalendarDate represents a timezone-independent Gregorian calendar date
// (year, month, day).
type CalendarDate struct {
	Year  int
	Month time.Month
	Day   int
}

// Today returns the current local calendar date.
func Today() CalendarDate {
	y, m, d := time.Now().Date()
	return CalendarDate{Year: y, Month: m, Day: d}
}

// IsZero reports whether d is the zero CalendarDate value.
func (d CalendarDate) IsZero() bool {
	return d.Year == 0 && d.Month == 0 && d.Day == 0
}

// Valid reports whether d represents a valid Gregorian calendar date.
func (d CalendarDate) Valid() bool {
	return d.Month >= time.January && d.Month <= time.December &&
		d.Day >= 1 && d.Day <= DaysInMonth(d.Year, d.Month)
}

// Equal reports whether d and other represent the same calendar date.
func (d CalendarDate) Equal(other CalendarDate) bool {
	return d.Year == other.Year && d.Month == other.Month && d.Day == other.Day
}

// Before reports whether d precedes other chronologically.
func (d CalendarDate) Before(other CalendarDate) bool {
	if d.Year != other.Year {
		return d.Year < other.Year
	}
	if d.Month != other.Month {
		return d.Month < other.Month
	}
	return d.Day < other.Day
}

// After reports whether d follows other chronologically.
func (d CalendarDate) After(other CalendarDate) bool {
	return other.Before(d)
}

// AddDays returns the calendar date n days after (or before, when negative) d.
func (d CalendarDate) AddDays(n int) CalendarDate {
	t := time.Date(d.Year, d.Month, d.Day+n, 0, 0, 0, 0, time.UTC)
	y, m, day := t.Date()
	return CalendarDate{Year: y, Month: m, Day: day}
}

// Weekday returns the day of the week for d.
func (d CalendarDate) Weekday() time.Weekday {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC).Weekday()
}

// ISO formats d as an ISO-8601 date string ("YYYY-MM-DD").
func (d CalendarDate) ISO() string {
	m := int(d.Month)
	day := d.Day
	if d.Year >= 0 && d.Year <= 9999 && m >= 0 && m <= 99 && day >= 0 && day <= 99 {
		var buf [10]byte
		buf[0] = byte('0' + (d.Year/1000)%10)
		buf[1] = byte('0' + (d.Year/100)%10)
		buf[2] = byte('0' + (d.Year/10)%10)
		buf[3] = byte('0' + d.Year%10)
		buf[4] = '-'
		buf[5] = byte('0' + (m/10)%10)
		buf[6] = byte('0' + m%10)
		buf[7] = '-'
		buf[8] = byte('0' + (day/10)%10)
		buf[9] = byte('0' + day%10)
		return string(buf[:])
	}
	var out []byte
	out = strconv.AppendInt(out, int64(d.Year), 10)
	out = append(out, '-')
	if m >= 0 && m < 10 {
		out = append(out, '0')
	}
	out = strconv.AppendInt(out, int64(m), 10)
	out = append(out, '-')
	if day >= 0 && day < 10 {
		out = append(out, '0')
	}
	out = strconv.AppendInt(out, int64(day), 10)
	return string(out)
}

// ParseISO parses a strict ISO-8601 date string ("YYYY-MM-DD") and reports
// whether it represents a valid Gregorian calendar date.
func ParseISO(s string) (CalendarDate, bool) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return CalendarDate{}, false
	}
	year, ok := parseASCIIDigits(s[0:4])
	if !ok {
		return CalendarDate{}, false
	}
	month, ok := parseASCIIDigits(s[5:7])
	if !ok {
		return CalendarDate{}, false
	}
	day, ok := parseASCIIDigits(s[8:10])
	if !ok {
		return CalendarDate{}, false
	}
	d := CalendarDate{Year: year, Month: time.Month(month), Day: day}
	if !d.Valid() {
		return CalendarDate{}, false
	}
	return d, true
}

func parseASCIIDigits(s string) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func isLeapYear(year int) bool {
	return (year%4 == 0 && year%100 != 0) || year%400 == 0
}

// DaysInMonth returns the number of days in the given Gregorian year and month,
// or 0 if month is outside time.January..time.December.
func DaysInMonth(year int, month time.Month) int {
	switch month {
	case time.January, time.March, time.May, time.July, time.August, time.October, time.December:
		return 31
	case time.April, time.June, time.September, time.November:
		return 30
	case time.February:
		if isLeapYear(year) {
			return 29
		}
		return 28
	default:
		return 0
	}
}

func firstOfMonth(d CalendarDate) CalendarDate {
	return CalendarDate{Year: d.Year, Month: d.Month, Day: 1}
}

func addMonths(d CalendarDate, deltaMonths int) CalendarDate {
	total := d.Year*12 + int(d.Month-1) + deltaMonths
	year := total / 12
	rem := total % 12
	if rem < 0 {
		rem += 12
		year--
	}
	month := time.Month(rem + 1)
	day := d.Day
	if maxDay := DaysInMonth(year, month); day > maxDay {
		day = maxDay
	}
	return CalendarDate{Year: year, Month: month, Day: day}
}

func cloneCalendarDatePtr(p *CalendarDate) *CalendarDate {
	if p == nil || !p.Valid() {
		return nil
	}
	cp := *p
	return &cp
}

func equalCalendarDatePtr(a, b *CalendarDate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// CalendarCell describes a single day cell in a 6-week (42-cell) calendar grid.
type CalendarCell struct {
	Date     CalendarDate
	InMonth  bool
	Disabled bool
	Selected bool
	Focused  bool
	Today    bool
}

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

func (dp *DatePicker) stepFocus(deltaDays int) {
	cur := dp.focused.Peek()
	if !cur.Valid() {
		cur = Today()
	}
	dir := 1
	if deltaDays < 0 {
		dir = -1
	}
	if resolved, ok := dp.resolveDate(cur.AddDays(deltaDays), dir); ok {
		dp.moveFocusTo(resolved, true)
	}
}

// HandleGridKeyDown processes a WAI-ARIA Date Picker calendar grid key event
// and reports whether the key was handled.
func (dp *DatePicker) HandleGridKeyDown(key string, shift bool) bool {
	switch key {
	case "ArrowRight":
		if shift {
			return false
		}
		dp.stepFocus(1)
		return true
	case "ArrowLeft":
		if shift {
			return false
		}
		dp.stepFocus(-1)
		return true
	case "ArrowDown":
		if shift {
			return false
		}
		dp.stepFocus(7)
		return true
	case "ArrowUp":
		if shift {
			return false
		}
		dp.stepFocus(-7)
		return true
	case "Home":
		if shift {
			return false
		}
		cur := dp.focused.Peek()
		if !cur.Valid() {
			cur = Today()
		}
		dayOffset := (int(cur.Weekday()) - int(dp.firstDayOfWeek) + 7) % 7
		if resolved, ok := dp.resolveDate(cur.AddDays(-dayOffset), 1); ok {
			dp.moveFocusTo(resolved, true)
		}
		return true
	case "End":
		if shift {
			return false
		}
		cur := dp.focused.Peek()
		if !cur.Valid() {
			cur = Today()
		}
		dayOffset := (int(cur.Weekday()) - int(dp.firstDayOfWeek) + 7) % 7
		if resolved, ok := dp.resolveDate(cur.AddDays(6-dayOffset), -1); ok {
			dp.moveFocusTo(resolved, true)
		}
		return true
	case "PageUp":
		if shift {
			dp.shiftMonths(-12, true)
		} else {
			dp.shiftMonths(-1, true)
		}
		return true
	case "PageDown":
		if shift {
			dp.shiftMonths(12, true)
		} else {
			dp.shiftMonths(1, true)
		}
		return true
	case "Enter", " ", "Space":
		if shift {
			return false
		}
		dp.Select(dp.focused.Peek())
		return true
	case "Escape":
		if shift {
			return false
		}
		dp.Close()
		return true
	default:
		return false
	}
}

func (dp *DatePicker) isTabbable(d CalendarDate, t *rx.Track) bool {
	if dp.isDisabled(d, t) {
		return false
	}
	focused := dp.focused.Get(t)
	if focused.Equal(d) {
		return true
	}
	if !dp.isDisabled(focused, t) {
		return false
	}
	for _, cell := range dp.monthGrid.Get(t) {
		if !cell.Disabled {
			return cell.Date.Equal(d)
		}
	}
	return false
}

// Trigger returns a single composable h.Item wiring WAI-ARIA attributes,
// trigger ElRef binding, click toggle, and keyboard shortcuts onto the trigger.
func (dp *DatePicker) Trigger() h.Item {
	return h.Group(
		h.ID(dp.TriggerID()),
		h.Ref(dp.triggerRef),
		h.Aria("haspopup", "dialog"),
		h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(dp.open.Get(t))
		}),
		h.Aria("controls", dp.DialogID()),
		h.On("mousedown", func(e h.Event) {
			e.StopPropagation()
		}),
		h.On("click", func(_ h.Event) {
			dp.Toggle()
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) || e.ShiftKey() {
				return
			}
			switch e.Key() {
			case "ArrowDown":
				dp.Show()
				e.PreventDefault()
			case "Escape":
				if dp.open.Peek() {
					dp.Close()
					e.PreventDefault()
				}
			}
		}),
	)
}

// Dialog returns a single composable h.Item wiring WAI-ARIA dialog
// attributes, reactive HiddenIf visibility, outside-click dismissal, and
// Escape handling onto the popup dialog container.
func (dp *DatePicker) Dialog() h.Item {
	return h.Group(
		h.ID(dp.DialogID()),
		h.Ref(dp.dialogRef),
		h.Role("dialog"),
		h.Aria("modal", "true"),
		h.Aria("labelledby", dp.TriggerID()),
		h.HiddenIf(func(t *rx.Track) bool {
			return !dp.open.Get(t)
		}),
		h.On("mousedown", func(e h.Event) {
			e.StopPropagation()
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) || e.ShiftKey() {
				return
			}
			if e.Key() == "Escape" && dp.open.Peek() {
				dp.Close()
				e.PreventDefault()
			}
		}),
		h.OnDocument("mousedown", func(e h.Event) {
			if e.Button() == 0 && dp.open.Peek() {
				dp.Close()
			}
		}),
	)
}

// Grid returns a single composable h.Item wiring role="grid" and WAI-ARIA
// calendar keyboard navigation onto the calendar grid element.
func (dp *DatePicker) Grid() h.Item {
	return h.Group(
		h.ID(dp.GridID()),
		h.Role("grid"),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) {
				return
			}
			if dp.HandleGridKeyDown(e.Key(), e.ShiftKey()) {
				e.PreventDefault()
			}
		}),
	)
}

// Cell returns a single composable h.Item wiring WAI-ARIA gridcell
// attributes, roving tabindex, ElRef binding, click selection, and focus
// synchronization for calendar date d.
func (dp *DatePicker) Cell(d CalendarDate) h.Item {
	if !d.Valid() {
		return nil
	}
	ref := dp.bindCellRef(d)
	return h.Group(
		h.ID(dp.CellID(d)),
		h.Role("gridcell"),
		h.Attr("data-date", d.ISO()),
		h.Ref(ref),
		h.OnMount(func(mountCtx context.Context, _ *h.ElRef) {
			if owner, ok := rx.OwnerFromContext(mountCtx); ok {
				owner.OnCleanup(func() {
					dp.unbindCellRef(d, ref)
				})
			}
		}),
		h.BindAttr("aria-selected", func(t *rx.Track) string {
			sel := dp.selected.Get(t)
			return boolStr(sel != nil && sel.Equal(d))
		}),
		h.BindAttr("aria-disabled", func(t *rx.Track) string {
			return boolStr(dp.isDisabled(d, t))
		}),
		h.BindAttr("aria-current", func(_ *rx.Track) string {
			if d.Equal(Today()) {
				return "date"
			}
			return ""
		}),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if dp.isTabbable(d, t) {
				return "0"
			}
			return "-1"
		}),
		h.On("click", func(_ h.Event) {
			dp.Select(d)
		}),
		h.OnFocus(func(_ h.Event) {
			if !dp.isDisabled(d, rx.Untracked()) {
				dp.focused.Set(d)
			}
		}),
	)
}
