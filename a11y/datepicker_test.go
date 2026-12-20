//go:build !js || !wasm

package a11y_test

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func cd(y int, m time.Month, d int) a11y.CalendarDate {
	return a11y.CalendarDate{Year: y, Month: m, Day: d}
}

func cdPtr(y int, m time.Month, d int) *a11y.CalendarDate {
	v := cd(y, m, d)
	return &v
}

func TestCalendarDateHelpersAndLeapYears(t *testing.T) {
	t.Run("Today returns valid local date", func(t *testing.T) {
		nowY, nowM, nowD := time.Now().Date()
		got := a11y.Today()
		want := cd(nowY, nowM, nowD)
		if !got.Valid() {
			t.Fatalf("Today() returned invalid date: %+v", got)
		}
		// Allow midnight rollover between time.Now() and Today() by checking equal or +1 day.
		if !got.Equal(want) && !got.Equal(want.AddDays(1)) {
			t.Fatalf("Today() = %+v, want %+v", got, want)
		}
	})

	t.Run("DaysInMonth covers all months, leap years, century rules, and invalid months", func(t *testing.T) {
		cases := []struct {
			year  int
			month time.Month
			want  int
		}{
			{2024, time.January, 31},
			{2024, time.February, 29}, // divisible by 4
			{2025, time.February, 28}, // common year
			{1900, time.February, 28}, // divisible by 100, not 400
			{2000, time.February, 29}, // divisible by 400
			{2100, time.February, 28}, // divisible by 100, not 400
			{2024, time.March, 31},
			{2024, time.April, 30},
			{2024, time.May, 31},
			{2024, time.June, 30},
			{2024, time.July, 31},
			{2024, time.August, 31},
			{2024, time.September, 30},
			{2024, time.October, 31},
			{2024, time.November, 30},
			{2024, time.December, 31},
			{2024, time.Month(0), 0},
			{2024, time.Month(13), 0},
		}
		for _, tc := range cases {
			if got := a11y.DaysInMonth(tc.year, tc.month); got != tc.want {
				t.Errorf("DaysInMonth(%d, %v) = %d, want %d", tc.year, tc.month, got, tc.want)
			}
		}
	})

	t.Run("Equal, Before, After comparisons", func(t *testing.T) {
		a := cd(2025, time.December, 31)
		b := cd(2026, time.January, 1)
		c := cd(2026, time.January, 2)
		d := cd(2026, time.February, 1)

		if !a.Equal(cd(2025, time.December, 31)) || a.Equal(b) {
			t.Fatal("Equal mismatch")
		}
		if !a.Before(b) || !b.Before(c) || !c.Before(d) || b.Before(a) || a.Before(a) {
			t.Fatal("Before mismatch")
		}
		if !d.After(c) || !c.After(b) || !b.After(a) || a.After(b) || a.After(a) {
			t.Fatal("After mismatch")
		}
	})

	t.Run("AddDays handles leap days, month rollovers, and year rollovers", func(t *testing.T) {
		if got := cd(2024, time.February, 28).AddDays(1); !got.Equal(cd(2024, time.February, 29)) {
			t.Fatalf("leap Feb 28 + 1 = %v, want 2024-02-29", got)
		}
		if got := cd(2024, time.February, 28).AddDays(2); !got.Equal(cd(2024, time.March, 1)) {
			t.Fatalf("leap Feb 28 + 2 = %v, want 2024-03-01", got)
		}
		if got := cd(2024, time.March, 1).AddDays(-1); !got.Equal(cd(2024, time.February, 29)) {
			t.Fatalf("leap Mar 1 - 1 = %v, want 2024-02-29", got)
		}
		if got := cd(2025, time.February, 28).AddDays(1); !got.Equal(cd(2025, time.March, 1)) {
			t.Fatalf("non-leap Feb 28 + 1 = %v, want 2025-03-01", got)
		}
		if got := cd(2025, time.December, 31).AddDays(1); !got.Equal(cd(2026, time.January, 1)) {
			t.Fatalf("Dec 31 + 1 = %v, want 2026-01-01", got)
		}
		if got := cd(2026, time.January, 1).AddDays(-1); !got.Equal(cd(2025, time.December, 31)) {
			t.Fatalf("Jan 1 - 1 = %v, want 2025-12-31", got)
		}
	})

	t.Run("Weekday matches known Gregorian weekdays", func(t *testing.T) {
		if got := cd(2024, time.February, 29).Weekday(); got != time.Thursday {
			t.Fatalf("2024-02-29 weekday = %v, want Thursday", got)
		}
		if got := cd(2026, time.March, 1).Weekday(); got != time.Sunday {
			t.Fatalf("2026-03-01 weekday = %v, want Sunday", got)
		}
		if got := cd(2000, time.January, 1).Weekday(); got != time.Saturday {
			t.Fatalf("2000-01-01 weekday = %v, want Saturday", got)
		}
	})

	t.Run("ISO and ParseISO round-trip and reject invalid strings", func(t *testing.T) {
		validCases := []struct {
			d   a11y.CalendarDate
			iso string
		}{
			{cd(2024, time.February, 29), "2024-02-29"},
			{cd(2000, time.February, 29), "2000-02-29"},
			{cd(2026, time.March, 5), "2026-03-05"},
			{cd(50, time.January, 9), "0050-01-09"},
		}
		for _, tc := range validCases {
			if got := tc.d.ISO(); got != tc.iso {
				t.Errorf("%+v.ISO() = %q, want %q", tc.d, got, tc.iso)
			}
			parsed, ok := a11y.ParseISO(tc.iso)
			if !ok || !parsed.Equal(tc.d) {
				t.Errorf("ParseISO(%q) = (%+v, %v), want (%+v, true)", tc.iso, parsed, ok, tc.d)
			}
		}

		// Out-of-4-digit fallback still produces formatted ISO string.
		if got := cd(10000, time.January, 5).ISO(); got != "10000-01-05" {
			t.Errorf("5-digit year ISO = %q, want 10000-01-05", got)
		}

		invalid := []string{
			"",
			"2024-2-5",
			"2024/02/05",
			"2025-02-29", // non-leap year
			"1900-02-29", // century non-leap year
			"2024-02-30",
			"2024-04-31",
			"2024-00-10",
			"2024-13-10",
			"2024-01-00",
			"abcd-01-01",
			"2024-01-01T00:00:00Z",
		}
		for _, s := range invalid {
			if d, ok := a11y.ParseISO(s); ok {
				t.Errorf("ParseISO(%q) unexpectedly succeeded with %+v", s, d)
			}
		}
	})
}

func TestDatePickerMonthGridAndFirstDayOfWeek(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	t.Run("default Sunday start produces 42-cell grid with accurate flags", func(t *testing.T) {
		// 2026-01-01 is Thursday -> 4 leading days (Sun Dec 28..Wed Dec 31).
		initDate := cd(2026, time.January, 15)
		dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
			Initial: &initDate,
		})

		grid := dp.MonthGrid(rx.Untracked())
		if len(grid) != 42 {
			t.Fatalf("MonthGrid len = %d, want 42", len(grid))
		}
		if !grid[0].Date.Equal(cd(2025, time.December, 28)) || grid[0].Date.Weekday() != time.Sunday {
			t.Fatalf("grid[0] = %v (%v), want 2025-12-28 (Sunday)", grid[0].Date.ISO(), grid[0].Date.Weekday())
		}
		if grid[0].InMonth || grid[3].InMonth {
			t.Fatal("expected leading December cells to have InMonth=false")
		}
		if !grid[4].Date.Equal(cd(2026, time.January, 1)) || !grid[4].InMonth {
			t.Fatalf("grid[4] = %+v, want 2026-01-01 InMonth=true", grid[4])
		}
		if !grid[34].Date.Equal(cd(2026, time.January, 31)) || !grid[34].InMonth {
			t.Fatalf("grid[34] = %+v, want 2026-01-31 InMonth=true", grid[34])
		}
		if !grid[35].Date.Equal(cd(2026, time.February, 1)) || grid[35].InMonth {
			t.Fatalf("grid[35] = %+v, want 2026-02-01 InMonth=false", grid[35])
		}
		if !grid[41].Date.Equal(cd(2026, time.February, 7)) {
			t.Fatalf("grid[41] = %v, want 2026-02-07", grid[41].Date.ISO())
		}

		// Verify contiguity and single Selected/Focused cell on 2026-01-15.
		selectedCount, focusedCount := 0, 0
		for i, cell := range grid {
			if i > 0 && !cell.Date.Equal(grid[i-1].Date.AddDays(1)) {
				t.Fatalf("non-contiguous cell at %d: %v after %v", i, cell.Date.ISO(), grid[i-1].Date.ISO())
			}
			if cell.Selected {
				selectedCount++
				if !cell.Date.Equal(initDate) {
					t.Fatalf("unexpected selected cell %v", cell.Date.ISO())
				}
			}
			if cell.Focused {
				focusedCount++
				if !cell.Date.Equal(initDate) {
					t.Fatalf("unexpected focused cell %v", cell.Date.ISO())
				}
			}
		}
		if selectedCount != 1 || focusedCount != 1 {
			t.Fatalf("selectedCount=%d focusedCount=%d, want 1 and 1", selectedCount, focusedCount)
		}
	})

	t.Run("Monday FirstDayOfWeek shifts leading days accurately", func(t *testing.T) {
		// 2026-03-01 is Sunday -> with Monday start, 6 leading days (Mon Feb 23..Sat Feb 28).
		dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
			Initial:        cdPtr(2026, time.March, 10),
			FirstDayOfWeek: time.Monday,
		})
		grid := dp.MonthGrid(rx.Untracked())
		if len(grid) != 42 {
			t.Fatalf("len(grid) = %d, want 42", len(grid))
		}
		if !grid[0].Date.Equal(cd(2026, time.February, 23)) || grid[0].Date.Weekday() != time.Monday {
			t.Fatalf("grid[0] = %v (%v), want 2026-02-23 (Monday)", grid[0].Date.ISO(), grid[0].Date.Weekday())
		}
		if !grid[6].Date.Equal(cd(2026, time.March, 1)) || !grid[6].InMonth {
			t.Fatalf("grid[6] = %+v, want 2026-03-01 InMonth=true", grid[6])
		}
	})

	t.Run("Today cell flag is marked when current month is displayed", func(t *testing.T) {
		today := a11y.Today()
		dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{})
		grid := dp.MonthGrid(rx.Untracked())
		todayCount := 0
		for _, cell := range grid {
			if cell.Today {
				todayCount++
				if !cell.Date.Equal(today) {
					t.Fatalf("cell.Today set on %v, want %v", cell.Date.ISO(), today.ISO())
				}
			}
		}
		if todayCount != 1 {
			t.Fatalf("todayCount = %d, want 1", todayCount)
		}
	})
}

func TestDatePickerMonthYearRolloverAndLeapYearNavigation(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
		Initial: cdPtr(2024, time.January, 31),
	})

	// Jan 31, 2024 -> NextMonth -> Feb 29, 2024 (leap year day clamp).
	dp.NextMonth()
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.February, 29)) {
		t.Fatalf("NextMonth from 2024-01-31 focused = %v, want 2024-02-29", got.ISO())
	}
	if got := dp.ViewMonth(rx.Untracked()); !got.Equal(cd(2024, time.February, 1)) {
		t.Fatalf("ViewMonth = %v, want 2024-02-01", got.ISO())
	}

	// Feb 29, 2024 -> NextYear -> Feb 28, 2025 (leap to non-leap clamp).
	dp.NextYear()
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2025, time.February, 28)) {
		t.Fatalf("NextYear from 2024-02-29 focused = %v, want 2025-02-28", got.ISO())
	}
	if got := dp.ViewMonth(rx.Untracked()); !got.Equal(cd(2025, time.February, 1)) {
		t.Fatalf("ViewMonth = %v, want 2025-02-01", got.ISO())
	}

	// PrevYear -> Feb 28, 2024.
	dp.PrevYear()
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.February, 28)) {
		t.Fatalf("PrevYear focused = %v, want 2024-02-28", got.ISO())
	}

	// Jan 15, 2025 -> PrevMonth -> Dec 15, 2024 (year rollover backward).
	dp2 := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
		Initial: cdPtr(2025, time.January, 15),
	})
	dp2.PrevMonth()
	if got := dp2.Focused(rx.Untracked()); !got.Equal(cd(2024, time.December, 15)) {
		t.Fatalf("PrevMonth year rollover = %v, want 2024-12-15", got.ISO())
	}
	// Dec 15, 2024 -> NextMonth -> Jan 15, 2025 (year rollover forward).
	dp2.NextMonth()
	if got := dp2.Focused(rx.Untracked()); !got.Equal(cd(2025, time.January, 15)) {
		t.Fatalf("NextMonth year rollover = %v, want 2025-01-15", got.ISO())
	}

	// Non-leap Jan 31, 2025 -> NextMonth -> Feb 28, 2025.
	dp3 := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
		Initial: cdPtr(2025, time.January, 31),
	})
	dp3.NextMonth()
	if got := dp3.Focused(rx.Untracked()); !got.Equal(cd(2025, time.February, 28)) {
		t.Fatalf("non-leap NextMonth from 2025-01-31 = %v, want 2025-02-28", got.ISO())
	}
}

func TestDatePickerSetViewMonth(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	var selected []a11y.CalendarDate
	dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
		Initial: cdPtr(2024, time.January, 31),
		Min:     cdPtr(2024, time.February, 10),
		Max:     cdPtr(2025, time.December, 20),
		DisabledFn: func(d a11y.CalendarDate, _ *rx.Track) bool {
			return d.Equal(cd(2024, time.February, 29))
		},
		OnSelect: func(d a11y.CalendarDate) { selected = append(selected, d) },
	})

	if !dp.SetViewMonth(cd(2024, time.February, 1)) {
		t.Fatal("SetViewMonth should accept a month with enabled dates")
	}
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.February, 10)) {
		t.Fatalf("focused = %v, want 2024-02-10 (clamped to Min)", got.ISO())
	}
	if got := dp.ViewMonth(rx.Untracked()); !got.Equal(cd(2024, time.February, 1)) {
		t.Fatalf("view month = %v, want 2024-02-01", got.ISO())
	}
	if got := dp.Selected(rx.Untracked()); got == nil || !got.Equal(cd(2024, time.January, 31)) {
		t.Fatalf("selected = %v, want preserved 2024-01-31", got)
	}
	if len(selected) != 0 {
		t.Fatalf("selection callbacks = %d, want 0", len(selected))
	}
	if !dp.SetViewMonth(cd(2025, time.January, 1)) {
		t.Fatal("SetViewMonth should jump across years")
	}
	dp.HandleGridKeyDown("ArrowRight", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2025, time.January, 2)) {
		t.Fatalf("keyboard focus after jump = %v, want 2025-01-02", got.ISO())
	}
	if !dp.SetViewMonth(cd(2025, time.January, 31)) || !dp.Focused(rx.Untracked()).Equal(cd(2025, time.January, 2)) {
		t.Fatal("setting unchanged month should preserve valid focus")
	}
	if dp.SetViewMonth(cd(2023, time.December, 1)) {
		t.Fatal("out-of-bounds month should be rejected")
	}
}

func TestDatePickerSetViewMonthFocusResolution(t *testing.T) {
	tests := []struct {
		name     string
		target   a11y.CalendarDate
		disabled a11y.CalendarDate
		want     a11y.CalendarDate
	}{
		{name: "leap-year February skips a disabled first day", target: cd(2024, time.February, 1), disabled: cd(2024, time.February, 1), want: cd(2024, time.February, 2)},
		{name: "non-leap February focuses its first day", target: cd(2025, time.February, 20), want: cd(2025, time.February, 1)},
		{name: "disabled first day moves to next enabled day", target: cd(2025, time.March, 15), disabled: cd(2025, time.March, 1), want: cd(2025, time.March, 2)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()
			dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
				Initial: cdPtr(2020, time.January, 1),
				DisabledFn: func(d a11y.CalendarDate, _ *rx.Track) bool {
					return tc.disabled.Valid() && d.Equal(tc.disabled)
				},
			})
			if !dp.SetViewMonth(tc.target) {
				t.Fatalf("SetViewMonth(%s) = false, want true", tc.target.ISO())
			}
			if got := dp.Focused(rx.Untracked()); !got.Equal(tc.want) {
				t.Fatalf("focused = %s, want %s", got.ISO(), tc.want.ISO())
			}
		})
	}
}

func TestDatePickerKeyboardNavigation(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	var picked []a11y.CalendarDate
	dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
		Initial:        cdPtr(2024, time.February, 28), // Wednesday
		FirstDayOfWeek: time.Sunday,
		OnSelect: func(d a11y.CalendarDate) {
			picked = append(picked, d)
		},
	})
	dp.Show()

	// ArrowRight: 2024-02-28 -> 2024-02-29 (leap day) -> 2024-03-01 (month rollover).
	if !dp.HandleGridKeyDown("ArrowRight", false) {
		t.Fatal("expected ArrowRight handled")
	}
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.February, 29)) {
		t.Fatalf("ArrowRight 1 = %v, want 2024-02-29", got.ISO())
	}
	dp.HandleGridKeyDown("ArrowRight", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.March, 1)) {
		t.Fatalf("ArrowRight 2 = %v, want 2024-03-01", got.ISO())
	}
	if got := dp.ViewMonth(rx.Untracked()); !got.Equal(cd(2024, time.March, 1)) {
		t.Fatalf("ViewMonth after ArrowRight rollover = %v, want 2024-03-01", got.ISO())
	}

	// ArrowLeft: 2024-03-01 -> 2024-02-29.
	dp.HandleGridKeyDown("ArrowLeft", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.February, 29)) {
		t.Fatalf("ArrowLeft = %v, want 2024-02-29", got.ISO())
	}

	// ArrowDown (+7 days): 2024-02-29 -> 2024-03-07.
	dp.HandleGridKeyDown("ArrowDown", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.March, 7)) {
		t.Fatalf("ArrowDown = %v, want 2024-03-07", got.ISO())
	}

	// ArrowUp (-7 days): 2024-03-07 -> 2024-02-29.
	dp.HandleGridKeyDown("ArrowUp", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.February, 29)) {
		t.Fatalf("ArrowUp = %v, want 2024-02-29", got.ISO())
	}

	// Home (start of week, Sunday): 2024-02-29 (Thu) -> 2024-02-25 (Sun).
	dp.HandleGridKeyDown("Home", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.February, 25)) {
		t.Fatalf("Home = %v, want 2024-02-25", got.ISO())
	}

	// End (end of week, Saturday): 2024-02-25 (Sun) -> 2024-03-02 (Sat, rolls month!).
	dp.HandleGridKeyDown("End", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.March, 2)) {
		t.Fatalf("End = %v, want 2024-03-02", got.ISO())
	}

	// PageDown (next month): 2024-03-02 -> 2024-04-02.
	dp.HandleGridKeyDown("PageDown", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.April, 2)) {
		t.Fatalf("PageDown = %v, want 2024-04-02", got.ISO())
	}

	// PageUp (prev month): 2024-04-02 -> 2024-03-02.
	dp.HandleGridKeyDown("PageUp", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.March, 2)) {
		t.Fatalf("PageUp = %v, want 2024-03-02", got.ISO())
	}

	// Shift+PageDown (next year): 2024-03-02 -> 2025-03-02.
	dp.HandleGridKeyDown("PageDown", true)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2025, time.March, 2)) {
		t.Fatalf("Shift+PageDown = %v, want 2025-03-02", got.ISO())
	}

	// Shift+PageUp (prev year): 2025-03-02 -> 2024-03-02.
	dp.HandleGridKeyDown("PageUp", true)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2024, time.March, 2)) {
		t.Fatalf("Shift+PageUp = %v, want 2024-03-02", got.ISO())
	}

	// Unhandled key returns false.
	if dp.HandleGridKeyDown("a", false) || dp.HandleGridKeyDown("ArrowRight", true) {
		t.Fatal("expected unhandled keys to return false")
	}

	// Enter selects focused date (2024-03-02), closes dialog, invokes OnSelect.
	if !dp.HandleGridKeyDown("Enter", false) {
		t.Fatal("expected Enter handled")
	}
	if dp.IsOpen(rx.Untracked()) {
		t.Fatal("expected popup closed after Enter")
	}
	sel := dp.Selected(rx.Untracked())
	if sel == nil || !sel.Equal(cd(2024, time.March, 2)) {
		t.Fatalf("Selected after Enter = %v, want 2024-03-02", sel)
	}
	if len(picked) != 1 || !picked[0].Equal(cd(2024, time.March, 2)) {
		t.Fatalf("OnSelect calls = %v, want [2024-03-02]", picked)
	}

	// Mutating returned *CalendarDate must not mutate internal selection.
	sel.Day = 99
	if got := dp.Selected(rx.Untracked()); got == nil || got.Day != 2 {
		t.Fatalf("internal selection was mutated via returned pointer: %+v", got)
	}

	// Re-open, move with ArrowRight, then Escape closes without changing Selected.
	dp.Show()
	dp.HandleGridKeyDown("ArrowRight", false)
	if !dp.HandleGridKeyDown("Escape", false) {
		t.Fatal("expected Escape handled")
	}
	if dp.IsOpen(rx.Untracked()) {
		t.Fatal("expected popup closed after Escape")
	}
	if got := dp.Selected(rx.Untracked()); got == nil || !got.Equal(cd(2024, time.March, 2)) {
		t.Fatalf("Selected changed on Escape: %+v", got)
	}

	// Space selects focused date on reopen.
	dp.Show()
	dp.HandleGridKeyDown("ArrowRight", false) // 2024-03-03
	if !dp.HandleGridKeyDown(" ", false) {
		t.Fatal("expected Space handled")
	}
	if got := dp.Selected(rx.Untracked()); got == nil || !got.Equal(cd(2024, time.March, 3)) {
		t.Fatalf("Selected after Space = %+v, want 2024-03-03", got)
	}
}

func TestDatePickerHomeEndMondayWeekStart(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	// 2026-03-11 is Wednesday. With Monday start: Home -> Mon 2026-03-09, End -> Sun 2026-03-15.
	dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
		Initial:        cdPtr(2026, time.March, 11),
		FirstDayOfWeek: time.Monday,
	})
	dp.HandleGridKeyDown("Home", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2026, time.March, 9)) {
		t.Fatalf("Monday-week Home = %v, want 2026-03-09", got.ISO())
	}
	dp.HandleGridKeyDown("End", false)
	if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2026, time.March, 15)) {
		t.Fatalf("Monday-week End = %v, want 2026-03-15", got.ISO())
	}
}

func TestDatePickerMinMaxClampingAndDisabledSkipping(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	t.Run("clamps all navigation within [Min, Max] and rejects out-of-range Select", func(t *testing.T) {
		minDate := cd(2026, time.June, 10)
		maxDate := cd(2026, time.June, 20)
		dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
			Initial: cdPtr(2026, time.June, 12),
			Min:     &minDate,
			Max:     &maxDate,
		})

		if dp.Select(cd(2026, time.June, 9)) {
			t.Fatal("expected Select(<Min) to return false")
		}
		if dp.Select(cd(2026, time.June, 21)) {
			t.Fatal("expected Select(>Max) to return false")
		}
		if dp.Select(a11y.CalendarDate{}) {
			t.Fatal("expected Select(zero) to return false")
		}

		// ArrowUp (-7 from June 12 = June 5) clamps to Min (June 10).
		dp.HandleGridKeyDown("ArrowUp", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(minDate) {
			t.Fatalf("ArrowUp clamped = %v, want %v", got.ISO(), minDate.ISO())
		}
		// ArrowLeft at Min stays at Min.
		dp.HandleGridKeyDown("ArrowLeft", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(minDate) {
			t.Fatalf("ArrowLeft at Min = %v, want %v", got.ISO(), minDate.ISO())
		}
		// PageUp clamps to Min.
		dp.HandleGridKeyDown("PageUp", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(minDate) {
			t.Fatalf("PageUp clamped = %v, want %v", got.ISO(), minDate.ISO())
		}

		// PageDown clamps to Max (June 20).
		dp.HandleGridKeyDown("PageDown", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(maxDate) {
			t.Fatalf("PageDown clamped = %v, want %v", got.ISO(), maxDate.ISO())
		}
		// Shift+PageDown clamps to Max.
		dp.HandleGridKeyDown("PageDown", true)
		if got := dp.Focused(rx.Untracked()); !got.Equal(maxDate) {
			t.Fatalf("Shift+PageDown clamped = %v, want %v", got.ISO(), maxDate.ISO())
		}
		// ArrowRight at Max stays at Max.
		dp.HandleGridKeyDown("ArrowRight", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(maxDate) {
			t.Fatalf("ArrowRight at Max = %v, want %v", got.ISO(), maxDate.ISO())
		}

		// Selecting exact boundary Min succeeds.
		if !dp.Select(minDate) {
			t.Fatal("expected Select(Min) to succeed")
		}
		if got := dp.Selected(rx.Untracked()); got == nil || !got.Equal(minDate) {
			t.Fatalf("Selected = %+v, want %v", got, minDate.ISO())
		}
	})

	t.Run("skips disabled dates via DisabledFn across arrows, Home/End, and month jumps", func(t *testing.T) {
		disableWeekends := func(d a11y.CalendarDate, _ *rx.Track) bool {
			wd := d.Weekday()
			return wd == time.Saturday || wd == time.Sunday
		}
		// 2026-06-12 is Friday.
		dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
			Initial:        cdPtr(2026, time.June, 12),
			DisabledFn:     disableWeekends,
			FirstDayOfWeek: time.Sunday,
		})

		// Selecting Saturday is rejected.
		if dp.Select(cd(2026, time.June, 13)) {
			t.Fatal("expected disabled Saturday Select to return false")
		}

		// ArrowRight from Fri June 12 skips Sat 13 & Sun 14 -> lands on Mon June 15.
		dp.HandleGridKeyDown("ArrowRight", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2026, time.June, 15)) {
			t.Fatalf("ArrowRight skip weekend = %v, want 2026-06-15", got.ISO())
		}

		// ArrowLeft from Mon June 15 skips Sun 14 & Sat 13 -> lands on Fri June 12.
		dp.HandleGridKeyDown("ArrowLeft", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2026, time.June, 12)) {
			t.Fatalf("ArrowLeft skip weekend = %v, want 2026-06-12", got.ISO())
		}

		// Home on week of June 7 (Sun, disabled)..June 13 (Sat, disabled) -> Mon June 8.
		dp.HandleGridKeyDown("Home", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2026, time.June, 8)) {
			t.Fatalf("Home skip disabled Sunday = %v, want 2026-06-08", got.ISO())
		}

		// End on week of June 7..June 13 -> Fri June 12 (skips disabled Saturday).
		dp.HandleGridKeyDown("End", false)
		if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2026, time.June, 12)) {
			t.Fatalf("End skip disabled Saturday = %v, want 2026-06-12", got.ISO())
		}

		// PageDown from 2026-01-31 with weekends disabled -> Feb 28 is Sat, so stays in Feb on Fri Feb 27!
		dpMonth := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
			Initial:    cdPtr(2026, time.January, 30), // Fri Jan 30
			DisabledFn: disableWeekends,
		})
		dpMonth.HandleGridKeyDown("PageDown", false) // target Feb 28 (Sat, disabled) -> Feb 27 (Fri)
		if got := dpMonth.Focused(rx.Untracked()); !got.Equal(cd(2026, time.February, 27)) {
			t.Fatalf("PageDown into disabled month-end = %v, want 2026-02-27", got.ISO())
		}
		if got := dpMonth.ViewMonth(rx.Untracked()); !got.Equal(cd(2026, time.February, 1)) {
			t.Fatalf("ViewMonth = %v, want 2026-02-01", got.ISO())
		}
	})

	t.Run("all-disabled and inverted Min/Max ranges terminate safely", func(t *testing.T) {
		dpAll := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
			Initial: cdPtr(2026, time.June, 10),
			DisabledFn: func(_ a11y.CalendarDate, _ *rx.Track) bool {
				return true
			},
		})
		dpAll.HandleGridKeyDown("ArrowRight", false)
		dpAll.HandleGridKeyDown("PageDown", false)
		if dpAll.Select(cd(2026, time.June, 10)) {
			t.Fatal("expected Select to fail when all dates are disabled")
		}

		dpInv := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
			Min: cdPtr(2026, time.June, 20),
			Max: cdPtr(2026, time.June, 10),
		})
		dpInv.HandleGridKeyDown("ArrowRight", false)
		if dpInv.Select(cd(2026, time.June, 15)) {
			t.Fatal("expected Select to fail for inverted Min > Max")
		}
	})
}

func TestDatePickerARIADOMIntegrationAndFocusRestoration(t *testing.T) {
	t.Run("full mount, ARIA attributes, reactive DisabledFn, keyboard focus & trigger restoration", func(t *testing.T) {
		blockJune16 := rx.New(true)
		var dp *a11y.DatePicker
		var selectedDates []a11y.CalendarDate

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			dp = a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
				Initial:  cdPtr(2026, time.June, 15),
				IDPrefix: "booking",
				DisabledFn: func(d a11y.CalendarDate, tr *rx.Track) bool {
					if d.Equal(cd(2026, time.June, 16)) {
						return blockJune16.Get(tr)
					}
					return false
				},
				OnSelect: func(d a11y.CalendarDate) {
					selectedDates = append(selectedDates, d)
				},
			})
			return h.Div(
				h.Button(dp.Trigger(), h.TestID("dp-trigger"), h.T("Pick date")),
				h.Div(
					dp.Dialog(),
					h.TestID("dp-dialog"),
					h.Div(
						dp.Grid(),
						h.TestID("dp-grid"),
						h.ForSlice(
							dp.MonthGrid,
							func(cell a11y.CalendarCell) string { return cell.Date.ISO() },
							func(a, b a11y.CalendarCell) bool { return a == b },
							func(_ context.Context, cell rx.Read[a11y.CalendarCell], _ rx.Read[int]) h.Node {
								d := cell.Peek().Date
								return h.Button(
									dp.Cell(d),
									h.TestID("cell-"+d.ISO()),
									h.T(d.ISO()),
								)
							},
						),
					),
				),
			)
		})

		// Deterministic IDs with custom IDPrefix.
		if dp.ID() != "booking-1" ||
			dp.TriggerID() != "booking-1-trigger" ||
			dp.DialogID() != "booking-1-dialog" ||
			dp.GridID() != "booking-1-grid" ||
			dp.CellID(cd(2026, time.June, 15)) != "booking-1-cell-2026-06-15" {
			t.Fatalf("unexpected IDs: id=%q trigger=%q dialog=%q grid=%q cell=%q",
				dp.ID(), dp.TriggerID(), dp.DialogID(), dp.GridID(), dp.CellID(cd(2026, time.June, 15)))
		}

		// Invalid CellItem returns nil.
		if dp.Cell(a11y.CalendarDate{}) != nil {
			t.Fatal("expected CellItem(zero) to return nil")
		}

		trigger := dom.ByTestID("dp-trigger")
		dialog := dom.ByTestID("dp-dialog")
		grid := dom.ByTestID("dp-grid")

		if v, _ := trigger.Attr("aria-haspopup"); v != "dialog" {
			t.Fatalf("trigger aria-haspopup = %q, want dialog", v)
		}
		if v, _ := trigger.Attr("aria-expanded"); v != "false" {
			t.Fatalf("trigger aria-expanded = %q, want false", v)
		}
		if v, _ := trigger.Attr("aria-controls"); v != dp.DialogID() {
			t.Fatalf("trigger aria-controls = %q, want %q", v, dp.DialogID())
		}
		if v, _ := dialog.Attr("role"); v != "dialog" {
			t.Fatalf("dialog role = %q, want dialog", v)
		}
		if v, _ := dialog.Attr("aria-modal"); v != "true" {
			t.Fatalf("dialog aria-modal = %q, want true", v)
		}
		if v, _ := dialog.Attr("aria-labelledby"); v != dp.TriggerID() {
			t.Fatalf("dialog aria-labelledby = %q, want %q", v, dp.TriggerID())
		}
		if _, hidden := dialog.Attr("hidden"); !hidden {
			t.Fatal("expected closed dialog to have hidden attribute")
		}
		if v, _ := grid.Attr("role"); v != "grid" {
			t.Fatalf("grid role = %q, want grid", v)
		}

		// Click trigger -> opens dialog and focuses selected cell (2026-06-15).
		trigger.Click()
		if !dp.IsOpen(rx.Untracked()) {
			t.Fatal("expected dialog open after trigger click")
		}
		if v, _ := trigger.Attr("aria-expanded"); v != "true" {
			t.Fatalf("trigger aria-expanded = %q, want true", v)
		}
		if _, hidden := dialog.Attr("hidden"); hidden {
			t.Fatal("expected open dialog not to have hidden attribute")
		}
		if got := dom.FocusedID(); got != dp.CellID(cd(2026, time.June, 15)) {
			t.Fatalf("FocusedID on open = %q, want %q", got, dp.CellID(cd(2026, time.June, 15)))
		}

		cell15 := dom.ByTestID("cell-2026-06-15")
		cell16 := dom.ByTestID("cell-2026-06-16")
		cell17 := dom.ByTestID("cell-2026-06-17")

		if v, _ := cell15.Attr("role"); v != "gridcell" {
			t.Fatalf("cell15 role = %q, want gridcell", v)
		}
		if v, _ := cell15.Attr("aria-selected"); v != "true" {
			t.Fatalf("cell15 aria-selected = %q, want true", v)
		}
		if v, _ := cell15.Attr("tabindex"); v != "0" {
			t.Fatalf("cell15 tabindex = %q, want 0", v)
		}
		if v, _ := cell16.Attr("aria-disabled"); v != "true" {
			t.Fatalf("cell16 aria-disabled = %q, want true", v)
		}
		if v, _ := cell17.Attr("tabindex"); v != "-1" {
			t.Fatalf("cell17 tabindex = %q, want -1", v)
		}

		// Clicking disabled cell16 does nothing.
		cell16.Click()
		if !dp.IsOpen(rx.Untracked()) {
			t.Fatal("clicking disabled cell should not close dialog")
		}

		// ArrowRight from cell15 skips reactively disabled June 16 -> focuses June 17!
		cell15.KeyDown("ArrowRight")
		if got := dom.FocusedID(); got != dp.CellID(cd(2026, time.June, 17)) {
			t.Fatalf("FocusedID after ArrowRight skipping disabled = %q, want %q", got, dp.CellID(cd(2026, time.June, 17)))
		}
		if v, _ := cell17.Attr("tabindex"); v != "0" {
			t.Fatalf("cell17 tabindex = %q, want 0", v)
		}
		if v, _ := cell15.Attr("tabindex"); v != "-1" {
			t.Fatalf("cell15 tabindex = %q, want -1", v)
		}

		// Reactively re-enable June 16 -> aria-disabled updates and ArrowLeft lands on June 16!
		blockJune16.Set(false)
		dom.Flush()
		if v, _ := cell16.Attr("aria-disabled"); v != "false" {
			t.Fatalf("cell16 aria-disabled after reactive enable = %q, want false", v)
		}
		cell17.KeyDown("ArrowLeft")
		if got := dom.FocusedID(); got != dp.CellID(cd(2026, time.June, 16)) {
			t.Fatalf("FocusedID after ArrowLeft to newly enabled cell16 = %q, want %q", got, dp.CellID(cd(2026, time.June, 16)))
		}

		// PageDown crosses into July 2026 -> newly mounted July 16 cell receives DOM focus!
		cell16.KeyDown("PageDown")
		if got := dp.ViewMonth(rx.Untracked()); !got.Equal(cd(2026, time.July, 1)) {
			t.Fatalf("ViewMonth after PageDown = %v, want 2026-07-01", got.ISO())
		}
		if got := dom.FocusedID(); got != dp.CellID(cd(2026, time.July, 16)) {
			t.Fatalf("FocusedID after PageDown = %q, want %q", got, dp.CellID(cd(2026, time.July, 16)))
		}

		// Press Enter on July 16 -> selects it, closes dialog, restores focus to trigger!
		dom.ByTestID("cell-2026-07-16").KeyDown("Enter")
		if dp.IsOpen(rx.Untracked()) {
			t.Fatal("expected dialog closed after Enter")
		}
		if got := dom.FocusedID(); got != dp.TriggerID() {
			t.Fatalf("FocusedID after Enter selection = %q, want trigger %q", got, dp.TriggerID())
		}
		if len(selectedDates) != 1 || !selectedDates[0].Equal(cd(2026, time.July, 16)) {
			t.Fatalf("selectedDates = %v, want [2026-07-16]", selectedDates)
		}

		// Re-open with ArrowDown on trigger, then press Escape -> closes & returns focus to trigger.
		trigger.KeyDown("ArrowDown")
		if !dp.IsOpen(rx.Untracked()) {
			t.Fatal("expected ArrowDown on trigger to open popup")
		}
		if got := dom.FocusedID(); got != dp.CellID(cd(2026, time.July, 16)) {
			t.Fatalf("FocusedID on reopen = %q, want selected cell %q", got, dp.CellID(cd(2026, time.July, 16)))
		}
		dom.ByTestID("cell-2026-07-16").KeyDown("Escape")
		if dp.IsOpen(rx.Untracked()) {
			t.Fatal("expected Escape to close popup")
		}
		if got := dom.FocusedID(); got != dp.TriggerID() {
			t.Fatalf("FocusedID after Escape = %q, want trigger %q", got, dp.TriggerID())
		}
	})

	t.Run("aria-current='date' is set only on today's cell", func(t *testing.T) {
		today := a11y.Today()
		tomorrow := today.AddDays(1)
		var dp *a11y.DatePicker

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			dp = a11y.NewDatePicker(ctx, a11y.DatePickerOptions{})
			return h.Div(
				dp.Grid(),
				h.Button(dp.Cell(today), h.TestID("today-cell"), h.T("Today")),
				h.Button(dp.Cell(tomorrow), h.TestID("tomorrow-cell"), h.T("Tomorrow")),
			)
		})

		todayCell := dom.ByTestID("today-cell")
		tomorrowCell := dom.ByTestID("tomorrow-cell")
		if v, _ := todayCell.Attr("aria-current"); v != "date" {
			t.Fatalf("today aria-current = %q, want date", v)
		}
		if v, ok := tomorrowCell.Attr("aria-current"); ok || v != "" {
			t.Fatalf("non-today aria-current = (%q, %v), want absent", v, ok)
		}
	})

	t.Run("modifier keys and DefaultPrevented are respected on GridItem", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		dp := a11y.NewDatePicker(ctx, a11y.DatePickerOptions{
			Initial: cdPtr(2026, time.June, 15),
		})
		gridH := mountHarness(t, ctx, h.Div(dp.Grid()))

		// Ctrl+ArrowRight is ignored.
		if gridH.fire("keydown", view.EventData{Key: "ArrowRight", CtrlKey: true}) {
			t.Fatal("Ctrl+ArrowRight should not call PreventDefault")
		}
		if !dp.Focused(rx.Untracked()).Equal(cd(2026, time.June, 15)) {
			t.Fatal("Ctrl+ArrowRight should not move focus")
		}

		// Meta+PageDown is ignored.
		if gridH.fire("keydown", view.EventData{Key: "PageDown", MetaKey: true}) {
			t.Fatal("Meta+PageDown should not call PreventDefault")
		}

		// Alt+Home is ignored.
		if gridH.fire("keydown", view.EventData{Key: "Home", AltKey: true}) {
			t.Fatal("Alt+Home should not call PreventDefault")
		}

		// Pre-prevented keydown event is ignored.
		gridH.fire("keydown", view.EventData{Key: "ArrowRight", DefaultPrevented: true})
		if !dp.Focused(rx.Untracked()).Equal(cd(2026, time.June, 15)) {
			t.Fatal("DefaultPrevented keydown should be ignored")
		}

		// Shift+PageDown advances a full year and calls PreventDefault.
		if !gridH.fire("keydown", view.EventData{Key: "PageDown", ShiftKey: true}) {
			t.Fatal("Shift+PageDown should call PreventDefault")
		}
		if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2027, time.June, 15)) {
			t.Fatalf("Shift+PageDown focused = %v, want 2027-06-15", got.ISO())
		}

		// Shift+PageUp moves back a full year and calls PreventDefault.
		if !gridH.fire("keydown", view.EventData{Key: "PageUp", ShiftKey: true}) {
			t.Fatal("Shift+PageUp should call PreventDefault")
		}
		if got := dp.Focused(rx.Untracked()); !got.Equal(cd(2026, time.June, 15)) {
			t.Fatalf("Shift+PageUp focused = %v, want 2026-06-15", got.ISO())
		}
	})
}
