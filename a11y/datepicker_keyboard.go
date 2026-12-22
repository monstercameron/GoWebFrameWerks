package a11y

import (
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
