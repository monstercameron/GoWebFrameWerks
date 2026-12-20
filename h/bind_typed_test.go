package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBindFnNilAndPartialSafety(t *testing.T) {
	t.Parallel()

	if h.BindValueFn(nil, nil) != nil {
		t.Fatalf("BindValueFn(nil, nil) must return nil")
	}
	if h.BindCheckedFn(nil, nil) != nil {
		t.Fatalf("BindCheckedFn(nil, nil) must return nil")
	}
	if h.BindIntValueFn(nil, nil) != nil {
		t.Fatalf("BindIntValueFn(nil, nil) must return nil")
	}
	if h.BindFloatValueFn(nil, nil) != nil {
		t.Fatalf("BindFloatValueFn(nil, nil) must return nil")
	}

	// Read-only fn bindings (set == nil)
	strSig := rx.New("ro")
	roStr := h.BindValueFn(strSig.Get, nil).(view.BindValueItem)
	if roStr.Read(nil) != "ro" || roStr.Peek() != "ro" || roStr.Write != nil {
		t.Fatalf("read-only BindValueFn mismatch")
	}

	boolSig := rx.New(true)
	roBool := h.BindCheckedFn(boolSig.Get, nil).(view.BindCheckedItem)
	if !roBool.Read(nil) || !roBool.Peek() || roBool.Write != nil {
		t.Fatalf("read-only BindCheckedFn mismatch")
	}

	intSig := rx.New(7)
	roInt := h.BindIntValueFn(intSig.Get, nil).(view.BindValueItem)
	if roInt.Read(nil) != "7" || roInt.Peek() != "7" || roInt.Write != nil {
		t.Fatalf("read-only BindIntValueFn mismatch")
	}

	floatSig := rx.New(2.5)
	roFloat := h.BindFloatValueFn(floatSig.Get, nil).(view.BindValueItem)
	if roFloat.Read(nil) != "2.5" || roFloat.Peek() != "2.5" || roFloat.Write != nil {
		t.Fatalf("read-only BindFloatValueFn mismatch")
	}

	// Write-only fn bindings (get == nil)
	var wroteStr string
	woStr := h.BindValueFn(nil, func(v string) { wroteStr = v }).(view.BindValueItem)
	if woStr.Read != nil || woStr.Peek != nil {
		t.Fatalf("write-only BindValueFn must have nil Read/Peek")
	}
	woStr.Write("typed")
	if wroteStr != "typed" {
		t.Fatalf("write-only BindValueFn wrote %q, want typed", wroteStr)
	}

	var wroteBool bool
	woBool := h.BindCheckedFn(nil, func(v bool) { wroteBool = v }).(view.BindCheckedItem)
	if woBool.Read != nil || woBool.Peek != nil {
		t.Fatalf("write-only BindCheckedFn must have nil Read/Peek")
	}
	woBool.Write(true)
	if !wroteBool {
		t.Fatalf("write-only BindCheckedFn did not call setter")
	}

	var wroteInt int
	woInt := h.BindIntValueFn(nil, func(v int) { wroteInt = v }).(view.BindValueItem)
	if woInt.Read != nil || woInt.Peek != nil {
		t.Fatalf("write-only BindIntValueFn must have nil Read/Peek")
	}
	woInt.Write("42")
	if wroteInt != 42 {
		t.Fatalf("write-only BindIntValueFn wrote %d, want 42", wroteInt)
	}

	var wroteFloat float64
	woFloat := h.BindFloatValueFn(nil, func(v float64) { wroteFloat = v }).(view.BindValueItem)
	if woFloat.Read != nil || woFloat.Peek != nil {
		t.Fatalf("write-only BindFloatValueFn must have nil Read/Peek")
	}
	woFloat.Write("3.25")
	if wroteFloat != 3.25 {
		t.Fatalf("write-only BindFloatValueFn wrote %v, want 3.25", wroteFloat)
	}
}

func TestBindNumberValueEmptyClearsBoundValue(t *testing.T) {
	t.Parallel()

	intSig := rx.New(5)
	intBinding := h.BindIntValue(intSig).(view.BindValueItem)
	intBinding.Write("")
	if got, want := intSig.Peek(), 0; got != want {
		t.Errorf("empty integer input = got %d, want %d", got, want)
	}
	intBinding.Write("-")
	if got, want := intSig.Peek(), 0; got != want {
		t.Errorf("incomplete integer input = got %d, want %d", got, want)
	}
	if got, want := intBinding.Read(nil), ""; got != want {
		t.Errorf("cleared integer box text = got %q, want %q", got, want)
	}
	intBinding.Write("7")
	if got, want := intBinding.Read(nil), "7"; got != want {
		t.Errorf("integer text after typing = got %q, want %q", got, want)
	}

	floatSig := rx.New(5.5)
	floatBinding := h.BindFloatValue(floatSig).(view.BindValueItem)
	floatBinding.Write("")
	if got, want := floatSig.Peek(), float64(0); got != want {
		t.Errorf("empty float input = got %v, want %v", got, want)
	}
	if got, want := floatBinding.Read(nil), ""; got != want {
		t.Errorf("cleared float box text = got %q, want %q", got, want)
	}
	floatBinding.Write("-")
	if got, want := floatSig.Peek(), float64(0); got != want {
		t.Errorf("incomplete float input = got %v, want %v", got, want)
	}
}

func TestBindValueFnAndBindCheckedFnWithKeyedList(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type todoRow struct {
		ID   int
		Text string
		Done bool
	}

	list := rx.NewKeyedList([]todoRow{
		{ID: 1, Text: "Buy milk", Done: false},
		{ID: 2, Text: "Walk dog", Done: true},
	}, func(r todoRow) int { return r.ID })

	row1 := rx.KeyedField(ctx, list, func(*rx.Track) int { return 1 }, rx.NewLens(
		func(r todoRow) todoRow { return r },
		func(r *todoRow, v todoRow) { *r = v },
	))
	row2 := rx.KeyedField(ctx, list, func(*rx.Track) int { return 2 }, rx.NewLens(
		func(r todoRow) todoRow { return r },
		func(r *todoRow, v todoRow) { *r = v },
	))

	toggle := func(id int, done bool) {
		list.UpdateKey(id, func(r *todoRow) { r.Done = done })
	}
	rename := func(id int, text string) {
		list.UpdateKey(id, func(r *todoRow) { r.Text = text })
	}

	row1TextEl := h.Input(h.BindValueFn(
		func(tr *rx.Track) string { return row1.Get(tr).Text },
		func(v string) { rename(1, v) },
	)).(*view.ElementNode)
	row1ChkEl := h.Input(h.BindCheckedFn(
		func(tr *rx.Track) bool { return row1.Get(tr).Done },
		func(v bool) { toggle(1, v) },
	)).(*view.ElementNode)
	row2ChkEl := h.Input(h.BindCheckedFn(
		func(tr *rx.Track) bool { return row2.Get(tr).Done },
		func(v bool) { toggle(2, v) },
	)).(*view.ElementNode)

	bv1 := row1TextEl.Items[0].(view.BindValueItem)
	bc1 := row1ChkEl.Items[0].(view.BindCheckedItem)
	bc2 := row2ChkEl.Items[0].(view.BindCheckedItem)

	var gotText1 string
	var gotDone1, gotDone2 bool
	runsText1, runsDone1, runsDone2 := 0, 0, 0

	rx.WatchSync(ctx, func(tr *rx.Track) { gotText1 = bv1.Read(tr); runsText1++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { gotDone1 = bc1.Read(tr); runsDone1++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { gotDone2 = bc2.Read(tr); runsDone2++ })

	if gotText1 != "Buy milk" || bv1.Peek() != "Buy milk" || gotDone1 || bc1.Peek() || !gotDone2 || !bc2.Peek() {
		t.Fatalf("initial keyed fn bindings mismatch: text1=%q done1=%v done2=%v", gotText1, gotDone1, gotDone2)
	}

	// Toggle row 1 checkbox: updates row 1 without triggering row 2 watcher.
	bc1.Write(true)
	if !gotDone1 || !bc1.Peek() {
		t.Fatalf("row 1 done did not update to true")
	}
	if row, ok := list.Peek(1); !ok || !row.Done {
		t.Fatalf("KeyedList row 1 not updated: %+v", row)
	}
	if runsDone1 != 2 || runsDone2 != 1 {
		t.Fatalf("row 1 toggle triggered row 2: runsDone1=%d runsDone2=%d", runsDone1, runsDone2)
	}

	// Edit row 1 text via BindValueFn.
	bv1.Write("Buy oat milk")
	if gotText1 != "Buy oat milk" || bv1.Peek() != "Buy oat milk" {
		t.Fatalf("row 1 text did not update: got %q", gotText1)
	}
	if runsDone2 != 1 {
		t.Fatalf("row 1 text edit triggered row 2: runsDone2=%d", runsDone2)
	}
}

func TestBindIntValueNilSafety(t *testing.T) {
	t.Parallel()

	var (
		nilSig   *rx.Signal[int]
		nilFld   *rx.FieldSignal[int]
		nilKF    *rx.KeyedFieldSignal[int]
		nilStore *rx.Store[int]
		nilCust  *customWritable[int]
		nilCheck *customNilCheckWritable[int]
	)

	if h.BindIntValue(nil) != nil || h.BindIntValue(nilSig) != nil {
		t.Fatalf("BindIntValue(nil) must return nil")
	}
	if h.BindIntValue(nil) != nil ||
		h.BindIntValue(nilSig) != nil ||
		h.BindIntValue(nilFld) != nil ||
		h.BindIntValue(nilKF) != nil ||
		h.BindIntValue(nilStore) != nil ||
		h.BindIntValue(nilCust) != nil ||
		h.BindIntValue(nilCheck) != nil {
		t.Fatalf("BindIntValue must return nil for untyped and typed nil writables")
	}
}

func TestBindIntValueSignalWritableAndFn(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// 1. *rx.Signal[int] via BindIntValue
	qty := rx.New(10)
	bi := h.BindIntValue(qty).(view.BindValueItem)

	var watched string
	runs := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watched = bi.Read(tr)
		runs++
	})

	if watched != "10" || bi.Peek() != "10" || runs != 1 {
		t.Fatalf("initial BindIntValue = (%q, peek=%q, runs=%d), want (10, 10, 1)", watched, bi.Peek(), runs)
	}

	// Valid inputs (including whitespace and negative/zero)
	bi.Write(" 42 ")
	if qty.Peek() != 42 || watched != "42" || bi.Peek() != "42" || runs != 2 {
		t.Fatalf("after ' 42 ': sig=%d watched=%q runs=%d", qty.Peek(), watched, runs)
	}
	bi.Write("-17")
	if qty.Peek() != -17 || watched != "-17" || runs != 3 {
		t.Fatalf("after '-17': sig=%d watched=%q runs=%d", qty.Peek(), watched, runs)
	}
	bi.Write("0")
	if qty.Peek() != 0 || watched != "0" || runs != 4 {
		t.Fatalf("after '0': sig=%d watched=%q runs=%d", qty.Peek(), watched, runs)
	}

	// Incomplete, non-numeric, or overflowing inputs must be ignored without clobbering or panicking
	qty.Set(99)
	runsBeforeBad := runs
	for _, bad := range []string{"-", "+", "abc", "12.5", "12px", "99999999999999999999999999999"} {
		bi.Write(bad)
		if qty.Peek() != 99 {
			t.Fatalf("invalid int input %q clobbered signal to %d", bad, qty.Peek())
		}
	}
	if runs != runsBeforeBad {
		t.Fatalf("invalid int inputs triggered reactive reruns: got %d, want %d", runs, runsBeforeBad)
	}

	// 2. rx.FieldSignal[int] via BindIntValue
	type cfgState struct {
		Port int
	}
	store := rx.NewStore(cfgState{Port: 8080})
	portField := rx.Field(store, rx.NewLens(
		func(c cfgState) int { return c.Port },
		func(c *cfgState, v int) { c.Port = v },
	))
	biTo := h.BindIntValue(portField).(view.BindValueItem)
	if biTo.Read(nil) != "8080" || biTo.Peek() != "8080" {
		t.Fatalf("BindIntValue initial mismatch: read=%q peek=%q", biTo.Read(nil), biTo.Peek())
	}
	biTo.Write("-")
	if store.Peek().Port != 8080 {
		t.Fatalf("BindIntValue clobbered port on '-': %d", store.Peek().Port)
	}
	biTo.Write("9090")
	if store.Peek().Port != 9090 || biTo.Peek() != "9090" {
		t.Fatalf("BindIntValue write failed: port=%d", store.Peek().Port)
	}

	// 3. Callback getter/setter via BindIntValueFn
	count := rx.New(5)
	setCalls := 0
	biFn := h.BindIntValueFn(count.Get, func(v int) {
		setCalls++
		count.Set(v)
	}).(view.BindValueItem)
	if biFn.Read(nil) != "5" || biFn.Peek() != "5" {
		t.Fatalf("BindIntValueFn initial mismatch")
	}
	biFn.Write("")
	if setCalls != 1 || count.Peek() != 0 {
		t.Fatalf("BindIntValueFn empty input = calls %d, value %d; want 1, 0", setCalls, count.Peek())
	}
	biFn.Write("-")
	if setCalls != 1 || count.Peek() != 0 {
		t.Fatalf("BindIntValueFn invoked setter on invalid input: calls=%d val=%d", setCalls, count.Peek())
	}
	biFn.Write("  -3  ")
	if setCalls != 2 || count.Peek() != -3 || biFn.Peek() != "-3" {
		t.Fatalf("BindIntValueFn valid write failed: calls=%d val=%d", setCalls, count.Peek())
	}
}

func TestBindFloatValueNilSafety(t *testing.T) {
	t.Parallel()

	var (
		nilSig   *rx.Signal[float64]
		nilFld   *rx.FieldSignal[float64]
		nilKF    *rx.KeyedFieldSignal[float64]
		nilStore *rx.Store[float64]
		nilCust  *customWritable[float64]
		nilCheck *customNilCheckWritable[float64]
	)

	if h.BindFloatValue(nil) != nil || h.BindFloatValue(nilSig) != nil {
		t.Fatalf("BindFloatValue(nil) must return nil")
	}
	if h.BindFloatValue(nil) != nil ||
		h.BindFloatValue(nilSig) != nil ||
		h.BindFloatValue(nilFld) != nil ||
		h.BindFloatValue(nilKF) != nil ||
		h.BindFloatValue(nilStore) != nil ||
		h.BindFloatValue(nilCust) != nil ||
		h.BindFloatValue(nilCheck) != nil {
		t.Fatalf("BindFloatValue must return nil for untyped and typed nil writables")
	}
}

func TestBindFloatValueSignalWritableAndFn(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// 1. *rx.Signal[float64] via BindFloatValue
	price := rx.New(19.95)
	bf := h.BindFloatValue(price).(view.BindValueItem)

	var watched string
	runs := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watched = bf.Read(tr)
		runs++
	})

	if watched != "19.95" || bf.Peek() != "19.95" || runs != 1 {
		t.Fatalf("initial BindFloatValue = (%q, peek=%q, runs=%d), want (19.95, 19.95, 1)", watched, bf.Peek(), runs)
	}

	// Formatting with 'f', -1, 64 (no scientific notation for large numbers, no trailing zeros)
	price.Set(1000000)
	if watched != "1000000" || bf.Peek() != "1000000" {
		t.Fatalf("FormatFloat 'f' mismatch for 1e6: got %q", watched)
	}
	price.Set(0)
	if watched != "0" || bf.Peek() != "0" {
		t.Fatalf("FormatFloat 'f' mismatch for 0: got %q", watched)
	}

	// Valid parses (trimmed, negative, decimal, scientific notation input)
	// Typed text that still parses to the bound value is kept as typed.
	bf.Write(" -3.125 ")
	if price.Peek() != -3.125 || watched != " -3.125 " {
		t.Fatalf("after ' -3.125 ': sig=%v watched=%q", price.Peek(), watched)
	}
	bf.Write("1.5e2")
	if price.Peek() != 150 || watched != "1.5e2" {
		t.Fatalf("after '1.5e2': sig=%v watched=%q", price.Peek(), watched)
	}

	// Incomplete, non-numeric, NaN, Inf, and overflow inputs must all be rejected!
	price.Set(42.5)
	runsBeforeBad := runs
	for _, bad := range []string{
		"-", "+", ".", "-.", "abc", "12.3.4",
		"NaN", "nan", "-NaN", "+NaN",
		"Inf", "+Inf", "-Inf", "inf", "Infinity", "-Infinity", "+Infinity",
		"1e999", "-1e999",
	} {
		bf.Write(bad)
		if price.Peek() != 42.5 {
			t.Fatalf("invalid float input %q clobbered signal to %v", bad, price.Peek())
		}
	}
	if runs != runsBeforeBad {
		t.Fatalf("invalid float inputs triggered reactive reruns: got %d, want %d", runs, runsBeforeBad)
	}

	// 2. rx.FieldSignal[float64] via BindFloatValue
	type metricState struct {
		Ratio float64
	}
	store := rx.NewStore(metricState{Ratio: 0.75})
	ratioField := rx.Field(store, rx.NewLens(
		func(m metricState) float64 { return m.Ratio },
		func(m *metricState, v float64) { m.Ratio = v },
	))
	bfTo := h.BindFloatValue(ratioField).(view.BindValueItem)
	if bfTo.Read(nil) != "0.75" || bfTo.Peek() != "0.75" {
		t.Fatalf("BindFloatValue initial mismatch: read=%q peek=%q", bfTo.Read(nil), bfTo.Peek())
	}
	bfTo.Write("NaN")
	bfTo.Write("Inf")
	bfTo.Write("-")
	if store.Peek().Ratio != 0.75 {
		t.Fatalf("BindFloatValue clobbered ratio on invalid input: %v", store.Peek().Ratio)
	}
	bfTo.Write("1.25")
	if store.Peek().Ratio != 1.25 || bfTo.Peek() != "1.25" {
		t.Fatalf("BindFloatValue write failed: ratio=%v", store.Peek().Ratio)
	}

	// 3. Callback getter/setter via BindFloatValueFn
	temp := rx.New(22.5)
	setCalls := 0
	bfFn := h.BindFloatValueFn(temp.Get, func(v float64) {
		setCalls++
		temp.Set(v)
	}).(view.BindValueItem)
	if bfFn.Read(nil) != "22.5" || bfFn.Peek() != "22.5" {
		t.Fatalf("BindFloatValueFn initial mismatch")
	}
	for _, bad := range []string{"", "-", ".", "NaN", "Inf", "-Infinity"} {
		bfFn.Write(bad)
	}
	if setCalls != 1 || temp.Peek() != 0 {
		t.Fatalf("BindFloatValueFn called setter on invalid input: calls=%d val=%v", setCalls, temp.Peek())
	}
	bfFn.Write("  -4.5  ")
	if setCalls != 2 || temp.Peek() != -4.5 || bfFn.Peek() != "-4.5" {
		t.Fatalf("BindFloatValueFn valid write failed: calls=%d val=%v", setCalls, temp.Peek())
	}
}
