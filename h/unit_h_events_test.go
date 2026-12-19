package h_test

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type unitBasicHandle struct {
	mu        sync.Mutex
	connected bool
	rect      h.Rect
	focuses   int
	blurs     int
}

func (b *unitBasicHandle) Focus() {
	b.mu.Lock()
	b.focuses++
	b.mu.Unlock()
}
func (b *unitBasicHandle) Blur() {
	b.mu.Lock()
	b.blurs++
	b.mu.Unlock()
}
func (b *unitBasicHandle) ScrollIntoView(h.ScrollOpts) {}
func (b *unitBasicHandle) ShowModal()                  {}
func (b *unitBasicHandle) Close()                      {}
func (b *unitBasicHandle) Select()                     {}
func (b *unitBasicHandle) BoundingRect() h.Rect {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rect
}
func (b *unitBasicHandle) IsConnected() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connected
}
func (b *unitBasicHandle) RawJS() (any, bool) { return nil, false }

type unitQueryHandle struct {
	unitBasicHandle
	attrs          map[string]string
	findAllReturns []view.ElementHandle
	delegated      []unitDelegatedRec
}

type unitDelegatedRec struct {
	event    string
	selector string
	fn       func(view.EventData, view.ElementHandle)
	removed  int
	noRemove bool
}

func (q *unitQueryHandle) AddClass(...string)              {}
func (q *unitQueryHandle) RemoveClass(...string)           {}
func (q *unitQueryHandle) ToggleClass(string)              {}
func (q *unitQueryHandle) HasClass(string) bool            { return false }
func (q *unitQueryHandle) GetAttr(k string) (string, bool) { v, ok := q.attrs[k]; return v, ok }
func (q *unitQueryHandle) SetAttr(k, v string) {
	if q.attrs == nil {
		q.attrs = make(map[string]string)
	}
	q.attrs[k] = v
}
func (q *unitQueryHandle) Dataset() map[string]string        { return q.attrs }
func (q *unitQueryHandle) Closest(string) view.ElementHandle { return nil }
func (q *unitQueryHandle) Matches(string) bool               { return false }
func (q *unitQueryHandle) Find(string) view.ElementHandle    { return nil }
func (q *unitQueryHandle) FindAll(string) []view.ElementHandle {
	return q.findAllReturns
}
func (q *unitQueryHandle) AddListener(string, func(view.EventData), bool) func() { return nil }
func (q *unitQueryHandle) AddDelegatedListener(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
	idx := len(q.delegated)
	q.delegated = append(q.delegated, unitDelegatedRec{
		event:    event,
		selector: selector,
		fn:       fn,
	})
	return func() {
		q.delegated[idx].removed++
	}
}

var _ view.DOMQueryHandle = (*unitQueryHandle)(nil)

type unitNilRemoveQueryHandle struct {
	unitQueryHandle
	calls int
}

func (q *unitNilRemoveQueryHandle) AddDelegatedListener(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
	q.calls++
	return nil
}

type unitDatasetProviderMap map[string]string

func (m unitDatasetProviderMap) EventDataset() map[string]string { return m }

type unitBoundField struct {
	val     rx.Writable[string]
	errSig  rx.Read[string]
	touched *rx.Signal[bool]
	errID   string
	marks   int
}

func (f *unitBoundField) Get(t *rx.Track) string { return f.val.Get(t) }
func (f *unitBoundField) Peek() string           { return f.val.Peek() }
func (f *unitBoundField) Set(v string)           { f.val.Set(v) }
func (f *unitBoundField) Error(t *rx.Track) string {
	if f.errSig == nil {
		return ""
	}
	return f.errSig.Get(t)
}
func (f *unitBoundField) IsTouched(t *rx.Track) bool {
	return f.touched != nil && f.touched.Get(t)
}
func (f *unitBoundField) MarkTouched() {
	f.marks++
	if f.touched != nil {
		f.touched.Set(true)
	}
}
func (f *unitBoundField) ErrorID() string { return f.errID }

func unitFindBindAttr(t *testing.T, items []h.Item, name string) view.DynamicAttr {
	t.Helper()
	for _, it := range items {
		if ba, ok := it.(view.DynamicAttr); ok && ba.Name == name {
			return ba
		}
	}
	t.Fatalf("missing DynamicAttr %q in items", name)
	return view.DynamicAttr{}
}

func TestUnitEventDataIntAndOptionEdgeCases(t *testing.T) {
	t.Run("Data with nil/typed-nil/non-provider RawVal", func(t *testing.T) {
		var nilMap unitDatasetProviderMap
		cases := []struct {
			name string
			raw  any
			key  string
			want string
		}{
			{"nil RawVal", nil, "id", ""},
			{"non-provider string", "abc", "id", ""},
			{"non-provider int", 42, "id", ""},
			{"typed-nil map provider", nilMap, "id", ""},
			{"empty key on valid provider", unitDatasetProviderMap{"": "bad", "id": "7"}, "", ""},
			{"missing key on valid provider", unitDatasetProviderMap{"id": "7"}, "other", ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ev := h.NewEvent(view.EventData{RawVal: tc.raw})
				if got := ev.Data(tc.key); got != tc.want {
					t.Errorf("Data(%q) = got %q, want %q", tc.key, got, tc.want)
				}
			})
		}
	})

	t.Run("DataInt boundaries and malformed inputs", func(t *testing.T) {
		maxStr := strconv.Itoa(math.MaxInt)
		minStr := strconv.Itoa(math.MinInt)
		cases := []struct {
			name   string
			val    string
			wantN  int
			wantOK bool
		}{
			{"empty", "", 0, false},
			{"zero", "0", 0, true},
			{"negative zero", "-0", 0, true},
			{"plus sign", "+5", 5, true},
			{"leading space rejected", " 42", 0, false},
			{"trailing space rejected", "42 ", 0, false},
			{"float rejected", "3.14", 0, false},
			{"suffix rejected", "12px", 0, false},
			{"max int", maxStr, math.MaxInt, true},
			{"min int", minStr, math.MinInt, true},
			{"overflow", "999999999999999999999999999999", 0, false},
			{"underflow", "-999999999999999999999999999999", 0, false},
			{"unicode digits", "١٢٣", 0, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ev := h.NewEvent(view.EventData{RawVal: unitDatasetProviderMap{"n": tc.val}})
				gotN, gotOK := ev.DataInt("n")
				if gotN != tc.wantN || gotOK != tc.wantOK {
					t.Errorf("DataInt(%q) = got (%d, %v), want (%d, %v)", tc.val, gotN, gotOK, tc.wantN, tc.wantOK)
				}
			})
		}
	})

	t.Run("zero-value button semantics and HasButton(0)", func(t *testing.T) {
		var zero h.Event
		if !zero.IsPrimaryButton() {
			t.Errorf("zero Event.IsPrimaryButton() = got false, want true (MouseButtonPrimary == 0)")
		}
		if zero.HasButton(0) {
			t.Errorf("zero Event.HasButton(0) = got true, want false")
		}
		ev := h.NewEvent(view.EventData{Buttons: h.MouseButtonsPrimary | h.MouseButtonsSecondary})
		if ev.HasButton(0) {
			t.Errorf("HasButton(0) = got true, want false")
		}
		if !ev.HasButton(h.MouseButtonsSecondary | h.MouseButtonsForward) {
			t.Errorf("HasButton(combined mask) = got false, want true")
		}
	})

	t.Run("EventOption ordering, duplicates, and negative durations", func(t *testing.T) {
		// AllowDefault placed BEFORE Prevent still suppresses Prevent.
		eh := h.On("click", func(h.Event) {}, h.AllowDefault(), h.Prevent()).(view.EventHandler)
		if eh.Prevent {
			t.Errorf("On(AllowDefault, Prevent) Prevent = got true, want false")
		}
		ehSub := h.OnSubmit(func(h.Event) {}, h.AllowDefault(), h.Prevent()).(view.EventHandler)
		if ehSub.Prevent {
			t.Errorf("OnSubmit(AllowDefault, Prevent) Prevent = got true, want false")
		}

		// Duplicate Debounce/Throttle: last wins; negative values pass through untouched.
		ehTiming := h.On("input", func(h.Event) {},
			h.Debounce(10*time.Millisecond),
			h.Debounce(50*time.Millisecond),
			h.Throttle(5*time.Millisecond),
			h.Throttle(-1*time.Millisecond),
		).(view.EventHandler)
		if ehTiming.Debounce != 50*time.Millisecond {
			t.Errorf("Debounce = got %v, want 50ms", ehTiming.Debounce)
		}
		if ehTiming.Throttle != -1*time.Millisecond {
			t.Errorf("Throttle = got %v, want -1ms", ehTiming.Throttle)
		}

		// Multiple PreventDefault / StopPropagation calls forward every time.
		var preventCount, stopCount int
		ev := h.NewEvent(view.EventData{
			PreventFn: func() { preventCount++ },
			StopFn:    func() { stopCount++ },
		})
		ev.PreventDefault()
		ev.PreventDefault()
		ev.StopPropagation()
		ev.StopPropagation()
		if preventCount != 2 || stopCount != 2 {
			t.Errorf("Prevent/Stop counts = got (%d, %d), want (2, 2)", preventCount, stopCount)
		}
	})

	t.Run("OnMiddleClick button matrix and option combinations", func(t *testing.T) {
		// Explicit Prevent() sets unconditional EventHandler.Prevent.
		ehPrev := h.OnMiddleClick(func(h.Event) {}, nil, h.Prevent()).(view.EventHandler)
		if !ehPrev.Prevent {
			t.Errorf("OnMiddleClick(Prevent()) Prevent = got false, want true")
		}
		// AllowDefault() overrides Prevent().
		ehBoth := h.OnMiddleClick(func(h.Event) {}, h.AllowDefault(), h.Prevent()).(view.EventHandler)
		if ehBoth.Prevent {
			t.Errorf("OnMiddleClick(AllowDefault, Prevent) Prevent = got true, want false")
		}

		for _, btn := range []int{
			h.MouseButtonPrimary,
			h.MouseButtonAuxiliary,
			h.MouseButtonSecondary,
			h.MouseButtonBack,
			h.MouseButtonForward,
		} {
			called := 0
			prevented := false
			eh := h.OnMiddleClick(func(h.Event) { called++ }).(view.EventHandler)
			eh.Fn(view.EventData{
				Type:      "auxclick",
				Button:    btn,
				PreventFn: func() { prevented = true },
			})
			wantCalled := 0
			if btn == h.MouseButtonAuxiliary {
				wantCalled = 1
			}
			if called != wantCalled || prevented != (wantCalled == 1) {
				t.Errorf("button=%d: got (called=%d, prevented=%v), want (%d, %v)",
					btn, called, prevented, wantCalled, wantCalled == 1)
			}
		}
	})
}

func TestUnitDelegateGuardsAndDisposalEdgeCases(t *testing.T) {
	t.Run("invalid args return nil or no-op", func(t *testing.T) {
		fn := func(h.Event) {}
		if got := h.Delegate("", ".x", fn); got != nil {
			t.Errorf("Delegate empty event = got %#v, want nil", got)
		}
		if got := h.Delegate("click", "", fn); got != nil {
			t.Errorf("Delegate empty selector = got %#v, want nil", got)
		}
		if got := h.Delegate("click", ".x", nil); got != nil {
			t.Errorf("Delegate nil fn = got %#v, want nil", got)
		}

		called := false
		ctx := view.WithDocumentDelegator(context.Background(), func(string, string, func(view.EventData, view.ElementHandle)) func() {
			called = true
			return func() {}
		})
		h.DelegateDocument(ctx, "", ".x", fn)
		h.DelegateDocument(ctx, "click", "", fn)
		h.DelegateDocument(ctx, "click", ".x", nil)
		if called {
			t.Errorf("DelegateDocument invoked delegator on invalid args")
		}
	})

	t.Run("nil handle, non-DOMQueryHandle, nil remove func, no owner", func(t *testing.T) {
		mh := h.Delegate("click", ".row", func(h.Event) {}).(view.MountHook)
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		// Nil handle and non-query ElementHandle must no-op safely.
		mh.Fn(ctx, nil)
		mh.Fn(ctx, &unitBasicHandle{connected: true})

		// AddDelegatedListener returning nil remove func must not panic.
		nilRem := &unitNilRemoveQueryHandle{}
		mh.Fn(ctx, nilRem)
		if nilRem.calls != 1 {
			t.Errorf("AddDelegatedListener calls = got %d, want 1", nilRem.calls)
		}

		// Mounting without owner still registers listener without panicking.
		noOwnerHandle := &unitQueryHandle{}
		mh.Fn(context.Background(), noOwnerHandle)
		if len(noOwnerHandle.delegated) != 1 {
			t.Errorf("no-owner delegate count = got %d, want 1", len(noOwnerHandle.delegated))
		}
	})

	t.Run("matched nil, non-query matched handle, multiple listeners, double dispose", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		handle := &unitQueryHandle{}

		var gotEvs []h.Event
		mh1 := h.Delegate("click", ".a", func(e h.Event) { gotEvs = append(gotEvs, e) }).(view.MountHook)
		mh2 := h.Delegate("click", ".b", func(e h.Event) { gotEvs = append(gotEvs, e) }).(view.MountHook)
		mh1.Fn(ctx, handle)
		mh2.Fn(ctx, handle)

		if len(handle.delegated) != 2 {
			t.Fatalf("delegated len = got %d, want 2", len(handle.delegated))
		}

		// Callback with nil matched handle.
		handle.delegated[0].fn(view.EventData{Type: "click"}, nil)
		if gotEvs[0].MatchedEl() != nil || gotEvs[0].Data("id") != "" {
			t.Errorf("nil matched event unexpected: matched=%v data=%q", gotEvs[0].MatchedEl(), gotEvs[0].Data("id"))
		}

		// Callback with ElementHandle that does not implement DOMQueryHandle.
		handle.delegated[1].fn(view.EventData{Type: "click"}, &unitBasicHandle{connected: true})
		if gotEvs[1].MatchedEl() == nil || !gotEvs[1].MatchedEl().IsConnected() {
			t.Errorf("non-query matched handle should still populate MatchedEl")
		}
		if gotEvs[1].Data("id") != "" {
			t.Errorf("non-query matched handle Data(id) = got %q, want empty", gotEvs[1].Data("id"))
		}

		// Double Dispose invokes each remove callback exactly once.
		owner.Dispose()
		owner.Dispose()
		for i, d := range handle.delegated {
			if d.removed != 1 {
				t.Errorf("delegated[%d].removed = got %d, want 1", i, d.removed)
			}
		}
	})

	t.Run("DelegateDocument missing/nil delegator, nil remove, re-entrant dispose", func(t *testing.T) {
		// No delegator on native host (platformDocumentDelegator returns nil).
		h.DelegateDocument(context.Background(), "click", ".item", func(h.Event) {})

		// Explicit nil delegator on context.
		nilCtx := view.WithDocumentDelegator(context.Background(), nil)
		h.DelegateDocument(nilCtx, "click", ".item", func(h.Event) {})

		// Delegator returning nil remove func.
		nilRemCalled := false
		nilRemCtx := view.WithDocumentDelegator(context.Background(), func(string, string, func(view.EventData, view.ElementHandle)) func() {
			nilRemCalled = true
			return nil
		})
		ctx, owner := rx.NewRootContext(nilRemCtx)
		h.DelegateDocument(ctx, "click", ".item", func(h.Event) {})
		if !nilRemCalled {
			t.Errorf("nil-remove delegator was not invoked")
		}
		owner.Dispose()

		// Re-entrant Dispose inside delegated callback removes listener cleanly once.
		rCtx, rOwner := rx.NewRootContext(context.Background())
		var (
			fire    func(view.EventData, view.ElementHandle)
			removed int
		)
		docCtx := view.WithDocumentDelegator(rCtx, func(_ string, _ string, fn func(view.EventData, view.ElementHandle)) func() {
			fire = fn
			return func() { removed++ }
		})
		h.DelegateDocument(docCtx, "click", ".close", func(h.Event) {
			rOwner.Dispose()
		})
		fire(view.EventData{Type: "click"}, &unitQueryHandle{attrs: map[string]string{"data-id": "1"}})
		rOwner.Dispose()
		if removed != 1 {
			t.Errorf("re-entrant DelegateDocument removed = got %d, want 1", removed)
		}
	})
}

func TestUnitBindRadioSelectAndModifiers(t *testing.T) {
	t.Run("radio group pattern with BindCheckedFn", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		choice := rx.New("a")
		options := []string{"a", "b", "c"}
		radios := make([]view.BindCheckedItem, len(options))
		states := make([]bool, len(options))

		for i, opt := range options {
			val := opt
			radios[i] = h.BindCheckedFn(
				func(tr *rx.Track) bool { return choice.Get(tr) == val },
				func(on bool) {
					if on {
						choice.Set(val)
					}
				},
			).(view.BindCheckedItem)
			idx := i
			rx.WatchSync(ctx, func(tr *rx.Track) {
				states[idx] = radios[idx].Read(tr)
			})
		}

		if !states[0] || states[1] || states[2] {
			t.Fatalf("initial radio states = got %v, want [true false false]", states)
		}
		// Unchecking active radio does not clear group selection.
		radios[0].Write(false)
		if choice.Peek() != "a" || !states[0] {
			t.Fatalf("unchecking active radio cleared choice: %q %v", choice.Peek(), states)
		}
		// Selecting "b" unchecks "a".
		radios[1].Write(true)
		if choice.Peek() != "b" || states[0] || !states[1] || states[2] {
			t.Fatalf("after selecting b: choice=%q states=%v", choice.Peek(), states)
		}
		// Programmatic update selects "c".
		choice.Set("c")
		if states[0] || states[1] || !states[2] {
			t.Fatalf("after programmatic c: states=%v", states)
		}
	})

	t.Run("BindSelect reactive updates and empty value", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		sel := rx.New("")
		bs := h.BindSelect(sel).(view.BindSelectItem)
		var seen []string
		rx.WatchSync(ctx, func(tr *rx.Track) {
			seen = append(seen, bs.Read(tr))
		})
		bs.Write("alpha")
		sel.Set("beta")
		bs.Write("")
		if len(seen) != 4 || seen[0] != "" || seen[1] != "alpha" || seen[2] != "beta" || seen[3] != "" {
			t.Errorf("BindSelect history = got %v, want [ alpha beta ]", seen)
		}
	})

	t.Run("BindValueWith no-op modifiers and transform ordering", func(t *testing.T) {
		sig := rx.New("init")
		// Nil and zero/negative DebounceBind delegate directly to BindValueItem.
		item := h.BindValueWith(sig, nil, h.DebounceBind(0), h.DebounceBind(-50*time.Millisecond))
		bv, ok := item.(view.BindValueItem)
		if !ok {
			t.Fatalf("no-op modifiers returned %T, want view.BindValueItem", item)
		}
		bv.Write("  Mixed  ")
		if sig.Peek() != "  Mixed  " {
			t.Errorf("sig = got %q, want %q", sig.Peek(), "  Mixed  ")
		}

		// Read-only with Lazy + Trim + DebounceBind must stay plain read-only BindValueItem.
		ro := h.BindValueFnWith(sig.Get, nil, h.Lazy(), h.Trim(), h.DebounceBind(20*time.Millisecond))
		roBV, ok := ro.(view.BindValueItem)
		if !ok || roBV.Write != nil {
			t.Fatalf("read-only BindValueFnWith = got %#v, want BindValueItem with nil Write", ro)
		}

		// Transform order: Lowercase then Uppercase ends uppercase.
		s1 := rx.New("")
		h.BindValueWith(s1, h.Trim(), h.Lowercase(), h.Uppercase()).(view.BindValueItem).Write("\u00a0HeLLo\t\r\n")
		if s1.Peek() != "HELLO" {
			t.Errorf("Trim+Lower+Upper = got %q, want %q", s1.Peek(), "HELLO")
		}
		// Reverse order ends lowercase.
		s2 := rx.New("")
		h.BindValueWith(s2, h.Trim(), h.Uppercase(), h.Lowercase()).(view.BindValueItem).Write("  GoLang  ")
		if s2.Peek() != "golang" {
			t.Errorf("Trim+Upper+Lower = got %q, want %q", s2.Peek(), "golang")
		}
	})

	t.Run("BindNumber vs BindFloatValue and BindIntValue boundaries", func(t *testing.T) {
		num := rx.New(5.0)
		bn := h.BindNumber(num).(view.BindValueItem)
		for _, bad := range []string{"", " ", "-", "+", ".", "1.", "1. ", "-0.", "+1.", "NaN", "Inf", "-Inf", "1e309", "\xff\xfe"} {
			bn.Write(bad)
			if num.Peek() != 5.0 {
				t.Errorf("BindNumber(%q) clobbered signal to %v", bad, num.Peek())
			}
		}
		// strings.TrimSpace trims Unicode line separator U+2028, so "\u202842" parses as 42.
		bn.Write("\u202842")
		if num.Peek() != 42.0 {
			t.Errorf("BindNumber(U+2028+42) = got %v, want 42", num.Peek())
		}
		// BindFloatValue accepts trailing dot "1." whereas BindNumber rejects it mid-typing.
		fl := rx.New(5.0)
		bf := h.BindFloatValue(fl).(view.BindValueItem)
		bf.Write("1.")
		if fl.Peek() != 1.0 {
			t.Errorf("BindFloatValue(\"1.\") = got %v, want 1", fl.Peek())
		}

		// Valid BindNumber inputs (set non-zero before "-0" because +0.0 == -0.0 in rx.Signal).
		for _, tc := range []struct {
			in   string
			want float64
		}{
			{"+42.5", 42.5},
			{"1e-3", 0.001},
			{"-0", math.Copysign(0, -1)},
			{"0.0", 0.0},
		} {
			num.Set(5.0)
			bn.Write(tc.in)
			if math.Float64bits(num.Peek()) != math.Float64bits(tc.want) {
				t.Errorf("BindNumber(%q) = got %v (bits %x), want %v (bits %x)",
					tc.in, num.Peek(), math.Float64bits(num.Peek()), tc.want, math.Float64bits(tc.want))
			}
		}

		// BindIntValue MaxInt / MinInt / huge / null byte / unicode digits.
		iv := rx.New(7)
		bi := h.BindIntValue(iv).(view.BindValueItem)
		bi.Write(strconv.Itoa(math.MaxInt))
		if iv.Peek() != math.MaxInt {
			t.Errorf("BindIntValue(MaxInt) = got %d, want %d", iv.Peek(), math.MaxInt)
		}
		bi.Write(strconv.Itoa(math.MinInt))
		if iv.Peek() != math.MinInt {
			t.Errorf("BindIntValue(MinInt) = got %d, want %d", iv.Peek(), math.MinInt)
		}
		iv.Set(7)
		huge := strings.Repeat("9", 10000)
		for _, bad := range []string{huge, "\x00", "1\x002", "١٢٣", "\xff"} {
			bi.Write(bad)
			if iv.Peek() != 7 {
				t.Errorf("BindIntValue(bad len=%d) clobbered signal to %d", len(bad), iv.Peek())
			}
		}
	})

	t.Run("BindField state matrix, OnBlur, nil Error/Touched, and FieldError", func(t *testing.T) {
		val := rx.New("")
		errSig := rx.New("")
		touched := rx.New(false)
		fld := &unitBoundField{
			val:     val,
			errSig:  errSig,
			touched: touched,
			errID:   "email-err",
		}

		items := extractItems(h.BindField(fld))
		inv := unitFindBindAttr(t, items, "aria-invalid")
		desc := unitFindBindAttr(t, items, "aria-describedby")

		var blurHandler *view.EventHandler
		for _, it := range items {
			if eh, ok := it.(view.EventHandler); ok && eh.Event == "blur" {
				cp := eh
				blurHandler = &cp
			}
		}
		if blurHandler == nil {
			t.Fatal("BindField missing blur EventHandler")
		}

		// Untouched + no error.
		if inv.Eval(rx.Untracked()) != "" || desc.Eval(rx.Untracked()) != "" {
			t.Errorf("untouched/valid: inv=%q desc=%q", inv.Eval(rx.Untracked()), desc.Eval(rx.Untracked()))
		}
		// Untouched + error: aria-invalid stays "", aria-describedby points to errID.
		errSig.Set("required")
		if got := inv.Eval(rx.Untracked()); got != "" {
			t.Errorf("untouched/invalid aria-invalid = got %q, want empty", got)
		}
		if got := desc.Eval(rx.Untracked()); got != "email-err" {
			t.Errorf("untouched/invalid aria-describedby = got %q, want %q", got, "email-err")
		}
		// Blur marks touched -> aria-invalid flips to "true".
		blurHandler.Fn(view.EventData{Type: "blur"})
		if fld.marks != 1 || inv.Eval(rx.Untracked()) != "true" {
			t.Errorf("after blur: marks=%d aria-invalid=%q, want (1, true)", fld.marks, inv.Eval(rx.Untracked()))
		}
		// Clearing error while touched clears both.
		errSig.Set("")
		if inv.Eval(rx.Untracked()) != "" || desc.Eval(rx.Untracked()) != "" {
			t.Errorf("touched/valid: inv=%q desc=%q, want both empty", inv.Eval(rx.Untracked()), desc.Eval(rx.Untracked()))
		}

		// BoundField with nil Error() and Touched() must never panic.
		nilMetaField := &unitBoundField{val: rx.New("x"), errID: "e"}
		nmItems := extractItems(h.BindField(nilMetaField))
		if got := unitFindBindAttr(t, nmItems, "aria-invalid").Eval(rx.Untracked()); got != "" {
			t.Errorf("nil meta aria-invalid = got %q, want empty", got)
		}
		if got := unitFindBindAttr(t, nmItems, "aria-describedby").Eval(rx.Untracked()); got != "" {
			t.Errorf("nil meta aria-describedby = got %q, want empty", got)
		}

		// FieldError(nil) returns NoneNode; non-nil includes id, role=alert, extra items.
		if _, ok := h.FieldError(nil).(view.NoneNode); !ok {
			t.Errorf("FieldError(nil) = got %T, want view.NoneNode", h.FieldError(nil))
		}
		hostile := &unitBoundField{
			val:     rx.New(""),
			errSig:  rx.New("</script><img src=x onerror=alert(1)>"),
			touched: rx.New(true),
			errID:   "err-1",
		}
		fe := h.FieldError(hostile, h.TestID("fe")).(*view.ElementNode)
		attrs := elemAttrs(fe)
		if attrs["id"] != "err-1" || attrs["role"] != "alert" || attrs["data-testid"] != "fe" {
			t.Errorf("FieldError attrs = got %+v, want id=err-1 role=alert data-testid=fe", attrs)
		}
	})
}

func TestUnitRefAndUnmountLifecycle(t *testing.T) {
	t.Run("OnMount clears ref on owner disposal and handles nil ctx", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		var captured *h.ElRef
		mh := h.OnMount(func(_ context.Context, el *h.ElRef) {
			captured = el
		}).(view.MountHook)

		handle := &unitBasicHandle{connected: true, rect: h.Rect{Width: 50, Height: 25}}
		mh.Fn(ctx, handle)
		if !captured.IsConnected() {
			t.Fatal("expected mounted ElRef to be connected inside OnMount")
		}
		owner.Dispose()
		if captured.IsConnected() || captured.BoundingRect() != (h.Rect{}) {
			t.Errorf("expected OnMount ElRef to be cleared after owner.Dispose()")
		}

		// nil context must not panic.
		var nilCtxRef *h.ElRef
		mh2 := h.OnMount(func(_ context.Context, el *h.ElRef) { nilCtxRef = el }).(view.MountHook)
		mh2.Fn(nil, handle)
		if nilCtxRef == nil || !nilCtxRef.IsConnected() {
			t.Errorf("OnMount(nil ctx) did not pass connected ElRef")
		}
	})

	t.Run("OnUnmount nil safety, connected during fn, cleared on return and panic", func(t *testing.T) {
		if got := h.OnUnmount(nil); got != nil {
			t.Errorf("OnUnmount(nil) = got %#v, want nil", got)
		}

		handle := &unitBasicHandle{connected: true}
		var captured *h.ElRef
		uh := h.OnUnmount(func(el *h.ElRef) {
			captured = el
			if !el.IsConnected() {
				t.Errorf("expected ElRef connected inside OnUnmount")
			}
		}).(view.UnmountHook)
		uh.Fn(handle)
		if captured.IsConnected() {
			t.Errorf("expected ElRef cleared after OnUnmount returns")
		}

		var panicRef *h.ElRef
		uhPanic := h.OnUnmount(func(el *h.ElRef) {
			panicRef = el
			panic("unmount-boom")
		}).(view.UnmountHook)
		func() {
			defer func() { _ = recover() }()
			uhPanic.Fn(handle)
		}()
		if panicRef == nil || panicRef.IsConnected() {
			t.Errorf("expected ElRef cleared even when OnUnmount panics")
		}
	})

	t.Run("non-query handle, FindAll empty/nil, rebind, and concurrent access", func(t *testing.T) {
		basic := &unitBasicHandle{connected: true}
		ref := &h.ElRef{}
		ref.Bind(basic)

		if got := ref.AddClass("a").RemoveClass("b").ToggleClass("c").SetData("k", "v"); got != ref {
			t.Errorf("fluent chaining on non-query handle did not return receiver")
		}
		if ref.HasClass("a") || ref.Data("k") != "" || ref.Closest(".x") != nil || ref.Find(".x") != nil || ref.FindAll(".x") != nil {
			t.Errorf("non-query handle returned unexpected non-zero query result")
		}

		// FindAll with empty non-nil slice returns nil; slice with nil element keeps nil entry.
		q := &unitQueryHandle{
			attrs:          map[string]string{"data-max": strconv.Itoa(math.MaxInt), "data-sp": " 5 "},
			findAllReturns: []view.ElementHandle{},
		}
		ref.Bind(q)
		if got := ref.FindAll(".any"); got != nil {
			t.Errorf("FindAll empty slice = got %v, want nil", got)
		}
		q.findAllReturns = []view.ElementHandle{nil, basic}
		all := ref.FindAll(".mixed")
		if len(all) != 2 || all[0] != nil || !all[1].IsConnected() {
			t.Errorf("FindAll mixed slice = got %#v, want [nil, connected]", all)
		}
		if n, ok := ref.DataInt("max"); !ok || n != math.MaxInt {
			t.Errorf("DataInt(max) = got (%d, %v), want (%d, true)", n, ok, math.MaxInt)
		}
		if _, ok := ref.DataInt("sp"); ok {
			t.Errorf("DataInt with leading/trailing spaces should return ok=false")
		}

		// Concurrent Bind / Focus / IsConnected / BoundingRect must be safe.
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for j := 0; j < 50; j++ {
					if j%2 == 0 {
						ref.Bind(basic)
					} else {
						ref.Bind(nil)
					}
					ref.Focus()
					_ = ref.IsConnected()
					_ = ref.BoundingRect()
				}
			}(i)
		}
		wg.Wait()
	})
}

func TestUnitAttachAndActivityEdgeCases(t *testing.T) {
	t.Run("Attach nil ctx, nil handle, alternating cleanups, multiple signals", func(t *testing.T) {
		a := rx.New(1)
		b := rx.New(10)
		other := rx.New(100)
		var log []string

		ctx, owner := rx.NewRootContext(context.Background())
		mh := h.Attach(func(tr *rx.Track, el *h.ElRef) func() {
			va := a.Get(tr)
			vb := b.Get(tr)
			label := strconv.Itoa(va) + ":" + strconv.Itoa(vb)
			log = append(log, "run:"+label)
			if el.IsConnected() {
				log = append(log, "connected")
			}
			if va == 1 || va == 3 {
				return nil
			}
			return func() { log = append(log, "cleanup:"+label) }
		}).(view.MountHook)

		mh.Fn(ctx, nil) // nil handle: el is non-nil with IsConnected()==false
		other.Set(101)  // untracked: must not rerun
		a.Set(2)        // returns cleanup:2:10
		b.Set(20)       // runs cleanup:2:10, then run:2:20 (returns cleanup:2:20)
		a.Set(3)        // runs cleanup:2:20, then run:3:20 (returns nil)
		owner.Dispose() // no extra cleanup for run:3:20

		want := []string{
			"run:1:10",
			"run:2:10",
			"cleanup:2:10", "run:2:20",
			"cleanup:2:20", "run:3:20",
		}
		if len(log) != len(want) {
			t.Fatalf("attach log = got %v, want %v", log, want)
		}
		for i := range want {
			if log[i] != want[i] {
				t.Fatalf("attach log[%d] = got %q, want %q (full=%v)", i, log[i], want[i], log)
			}
		}

		// AttachContext with nil ctx runs once without panicking.
		ran := 0
		mhNil := h.AttachContext(func(c context.Context, _ *rx.Track, _ *h.ElRef) func() {
			if c == nil {
				t.Errorf("AttachContext replaced nil ctx expected non-nil")
			}
			ran++
			return func() {}
		}).(view.MountHook)
		mhNil.Fn(nil, &unitBasicHandle{connected: true})
		if ran != 1 {
			t.Errorf("AttachContext(nil ctx) runs = got %d, want 1", ran)
		}
	})

	t.Run("Attach re-entrant owner dispose inside callback runs returned cleanup", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		cleaned := false
		mh := h.Attach(func(_ *rx.Track, _ *h.ElRef) func() {
			owner.Dispose()
			return func() { cleaned = true }
		}).(view.MountHook)
		mh.Fn(ctx, &unitBasicHandle{connected: true})
		if !cleaned {
			t.Errorf("cleanup returned after re-entrant Dispose was not called")
		}
	})

	t.Run("ActivityLazy with nil visible mounts immediately and FormSubmit nil onSubmit", func(t *testing.T) {
		el := h.ActivityLazy(nil, func(childCtx context.Context) h.Node {
			if !h.ActivityVisible(childCtx)(rx.Untracked()) {
				t.Errorf("ActivityLazy(nil, ...) ActivityVisible = got false, want true")
			}
			return h.T("always")
		}).(*view.ElementNode)
		for _, it := range el.Items {
			if cond, ok := it.(*view.CondNode); ok {
				if !cond.When(rx.Untracked()) {
					t.Errorf("ActivityLazy(nil, ...) CondNode.When = got false, want true")
				}
			}
		}

		pending := rx.New(true)
		items := extractItems(h.FormSubmit(pending.Get, nil))
		var sub *view.EventHandler
		for _, it := range items {
			if eh, ok := it.(view.EventHandler); ok && eh.Event == "submit" {
				cp := eh
				sub = &cp
			}
		}
		if sub == nil || !sub.Prevent {
			t.Fatalf("FormSubmit missing Prevent submit handler: %+v", items)
		}
		// Must not panic while pending or idle with nil callback.
		sub.Fn(view.EventData{Type: "submit"})
		pending.Set(false)
		sub.Fn(view.EventData{Type: "submit"})

		busyAttr := unitFindBindAttr(t, items, "aria-busy")
		pending.Set(true)
		if got := busyAttr.Eval(rx.Untracked()); got != "true" {
			t.Errorf("FormSubmit aria-busy when pending = got %q, want %q", got, "true")
		}
		pending.Set(false)
		if got := busyAttr.Eval(rx.Untracked()); got != "" {
			t.Errorf("FormSubmit aria-busy when idle = got %q, want empty", got)
		}
	})
}

func TestUnitImageFormatMIMEURLAndHostileInputs(t *testing.T) {
	t.Run("all imageFormatMIME branches", func(t *testing.T) {
		cases := []struct {
			format string
			want   string
		}{
			{"avif", "image/avif"},
			{"webp", "image/webp"},
			{"jpg", "image/jpeg"},
			{"jpeg", "image/jpeg"},
			{"png", "image/png"},
			{"gif", "image/gif"},
			{"svg", "image/svg+xml"},
			{"jxl", "image/jxl"},
			{"heic", "image/heic"},
			{"heif", "image/heif"},
			{"bmp", "image/bmp"},
		}
		for _, tc := range cases {
			t.Run(tc.format, func(t *testing.T) {
				pic := h.Image("/img/a.png", "pic", h.ImageFormats(tc.format)).(*view.ElementNode)
				if pic.Tag != "picture" {
					t.Fatalf("expected <picture>, got <%s>", pic.Tag)
				}
				srcEl := childElements(pic)[0]
				if got := elemAttrs(srcEl)["type"]; got != tc.want {
					t.Errorf("format %q MIME = got %q, want %q", tc.format, got, tc.want)
				}
			})
		}
	})

	t.Run("defaultImageURL path edge cases", func(t *testing.T) {
		cases := []struct {
			name       string
			src        string
			wantSrcset string
		}{
			{"no extension", "/img/banner", "/img/banner-400w 400w"},
			{"dot in directory only", "/v1.2/banner", "/v1.2/banner-400w 400w"},
			{"multiple dots", "/img/my.photo.v2.png", "/img/my.photo.v2-400w.png 400w"},
			{"query and fragment", "/img/a.jpg?x=1&y=2#frag", "/img/a-400w.jpg?x=1&y=2#frag 400w"},
			{"relative path", "photo.jpg", "photo-400w.jpg 400w"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				el := h.Image(tc.src, "alt", h.ImageWidths(400)).(*view.ElementNode)
				if got := elemAttrs(el)["srcset"]; got != tc.wantSrcset {
					t.Errorf("srcset for %q = got %q, want %q", tc.src, got, tc.wantSrcset)
				}
			})
		}
	})

	t.Run("nil opts, empty src, whitespace sizes, empty formatter candidates, multi-call options", func(t *testing.T) {
		empty := h.Image("", "empty", nil, h.ImageWidths(320), h.ImageSizes("100vw"), h.ImageFormats("avif")).(*view.ElementNode)
		if empty.Tag != "img" {
			t.Errorf("empty src tag = got <%s>, want <img>", empty.Tag)
		}
		if _, ok := elemAttrs(empty)["srcset"]; ok {
			t.Errorf("empty src must not emit srcset")
		}
		if _, ok := elemAttrs(empty)["sizes"]; ok {
			t.Errorf("empty src must not emit sizes")
		}

		wsSizes := h.Image("/a.png", "a", h.ImageSizes("   \t ")).(*view.ElementNode)
		if _, ok := elemAttrs(wsSizes)["sizes"]; ok {
			t.Errorf("whitespace-only sizes should not be emitted")
		}

		noPosWidths := h.Image("/a.png", "a", h.ImageWidths(0, -1, -999)).(*view.ElementNode)
		if _, ok := elemAttrs(noPosWidths)["srcset"]; ok {
			t.Errorf("all non-positive widths should not emit srcset")
		}

		partial := h.Image("/a.png", "a", h.ImageWidths(200, 400, 600), h.ImageURLFormatter(func(src string, w int, _ string) string {
			if w == 400 {
				return ""
			}
			return "/c-" + strconv.Itoa(w) + ".png"
		})).(*view.ElementNode)
		if got, want := elemAttrs(partial)["srcset"], "/c-200.png 200w, /c-600.png 600w"; got != want {
			t.Errorf("partial formatter srcset = got %q, want %q", got, want)
		}

		multi := h.Image("/a.png", "a",
			h.ImageWidths(320),
			h.ImageWidths(320, 640),
			h.ImageSize(800, 600),
			h.ImageSize(1024, 0), // updates width, leaves height
		).(*view.ElementNode)
		ma := elemAttrs(multi)
		if ma["width"] != "1024" || ma["height"] != "600" {
			t.Errorf("multi ImageSize = got %sx%s, want 1024x600", ma["width"], ma["height"])
		}
		if ma["srcset"] != "/a-320w.png 320w, /a-640w.png 640w" {
			t.Errorf("multi ImageWidths srcset = got %q", ma["srcset"])
		}
	})

	t.Run("blur placeholder edge cases and hostile src/items", func(t *testing.T) {
		accepted := []string{
			"DATA:IMAGE/PNG;base64,AAAA",
			"  \t data:image/webp;base64,AA \r\n",
			"data:image/png,raw",
		}
		for _, u := range accepted {
			el := h.Image("/a.png", "a", h.ImageBlurPlaceholder(u)).(*view.ElementNode)
			if got := elemAttrs(el)["data-fw-blur"]; got == "" {
				t.Errorf("expected blur placeholder %q to be accepted", u)
			}
		}

		rejected := []string{
			"data:image/",
			"data:image/png\r;base64,AA",
			"data:image/png\x00;base64,AA",
			"data:image/png\x7f;base64,AA",
			"data:image/png\t;base64,AA",
			"data:image/png/extra,AA",
			"data:image/png ,AA",
			"data:image/png<x>,AA",
			"data:image/;foo,bar",
		}
		for _, u := range rejected {
			el := h.Image("/a.png", "a", h.ImageBlurPlaceholder(u)).(*view.ElementNode)
			if _, ok := elemAttrs(el)["data-fw-blur"]; ok {
				t.Errorf("expected blur placeholder %q to be rejected", u)
			}
		}

		var blockedItem h.Item
		var panicVal any
		func() {
			defer func() { panicVal = recover() }()
			blockedItem = h.Attr("onclick", "alert(1)")
		}()
		if panicVal != nil {
			err, ok := panicVal.(error)
			if !ok {
				t.Fatalf("blocked onclick panic = got %T (%v), want error", panicVal, panicVal)
			}
			var fwErr *errcode.Error
			if !errors.As(err, &fwErr) || fwErr.Code != errcode.SecUnsafeAttr {
				t.Fatalf("blocked onclick panic code = got %v, want %v", err, errcode.SecUnsafeAttr)
			}
		}
		hostile := h.Image("vbscript:msgbox(1)", "</script>", h.ImageItems(blockedItem)).(*view.ElementNode)
		ha := elemAttrs(hostile)
		if ha["src"] != "about:blank" {
			t.Errorf("vbscript src = got %q, want about:blank", ha["src"])
		}
		if _, hasOnClick := ha["onclick"]; hasOnClick {
			t.Errorf("blocked onclick attribute leaked onto Image")
		}
	})
}

func TestUnitFontFormatsZeroValueAndSanitization(t *testing.T) {
	t.Run("detectFontFormat and fontFormatMIME all branches", func(t *testing.T) {
		cases := []struct {
			name     string
			src      string
			wantFmt  string
			wantMIME string
		}{
			{"woff2 uppercase query frag", "/fonts/inter.WOFF2?v=1#hash", "woff2", "font/woff2"},
			{"woff uppercase query", "/fonts/inter.WOFF?cache=2", "woff", "font/woff"},
			{"ttf fragment", "/fonts/inter.TTF#frag", "truetype", "font/ttf"},
			{"otf query", "/fonts/inter.OTF?x=1", "opentype", "font/otf"},
			{"unknown ext defaults woff2", "/fonts/inter.eot", "woff2", "font/woff2"},
			{"no ext defaults woff2", "/fonts/inter", "woff2", "font/woff2"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := h.DefineFont("Test", tc.src)
				if f.Format != tc.wantFmt {
					t.Errorf("Format = got %q, want %q", f.Format, tc.wantFmt)
				}
				link := f.PreloadLink().(*view.ElementNode)
				attrs := elemAttrs(link)
				if attrs["type"] != tc.wantMIME || attrs["crossorigin"] != "anonymous" || attrs["as"] != "font" || attrs["rel"] != "preload" {
					t.Errorf("PreloadLink attrs = got %+v, want type=%q", attrs, tc.wantMIME)
				}
			})
		}

		// Explicit Format aliases and padded whitespace on manual FontSpec.
		aliasCases := []struct {
			format string
			want   string
		}{
			{"  TTF  ", "font/ttf"},
			{"otf", "font/otf"},
			{"truetype", "font/ttf"},
			{"opentype", "font/otf"},
			{"unknown", "font/woff2"},
			{"", "font/woff2"},
		}
		for _, tc := range aliasCases {
			f := h.FontSpec{Family: "A", Src: "/a.bin", Format: tc.format}
			el := f.PreloadLink().(*view.ElementNode)
			if got := elemAttrs(el)["type"]; got != tc.want {
				t.Errorf("FontSpec{Format:%q}.PreloadLink type = got %q, want %q", tc.format, got, tc.want)
			}
		}
	})

	t.Run("zero-value and manually constructed FontSpec re-sanitization", func(t *testing.T) {
		var zero h.FontSpec
		if got := zero.CSSRule(); got != "" {
			t.Errorf("zero CSSRule = got %q, want empty", got)
		}
		if _, ok := zero.PreloadLink().(view.NoneNode); !ok {
			t.Errorf("zero PreloadLink = got %T, want view.NoneNode", zero.PreloadLink())
		}
		if got := zero.Stack(); got != "system-ui, sans-serif" {
			t.Errorf("zero Stack = got %q, want %q", got, "system-ui, sans-serif")
		}

		manual := h.FontSpec{
			Family:    "Inter",
			Src:       "/fonts/inter.ttf",
			Display:   "bad;}",
			Fallbacks: []string{"Arial; }", ""},
		}
		css := manual.CSSRule()
		if !strings.Contains(css, "format('truetype')") || !strings.Contains(css, "font-display: swap;") {
			t.Errorf("manual CSSRule did not sanitize display or detect format:\n%s", css)
		}
		if got := manual.Stack(); got != "'Inter', system-ui, sans-serif" {
			t.Errorf("manual Stack = got %q, want %q", got, "'Inter', system-ui, sans-serif")
		}
	})

	t.Run("nil option, FontDisplay empty keeps previous, hostile URLs rejected", func(t *testing.T) {
		f := h.DefineFont("Inter", "/fonts/inter.woff2", nil, h.FontDisplay("block"), h.FontDisplay(""))
		if f.Display != "block" {
			t.Errorf("Display after empty override = got %q, want %q", f.Display, "block")
		}

		badSrcs := []string{
			"vbscript:alert(1)",
			"data:text/html,<script>alert(1)</script>",
			"/fonts/a(1).woff2",
			"/fonts/a).woff2",
			"/fonts/a'b.woff2",
			"/fonts/a</style>.woff2",
		}
		for _, bad := range badSrcs {
			bf := h.DefineFont("Inter", bad)
			if bf.Src != "" || bf.CSSRule() != "" {
				t.Errorf("DefineFont bad src %q was not rejected: %+v", bad, bf)
			}
			if _, ok := bf.PreloadLink().(view.NoneNode); !ok {
				t.Errorf("DefineFont bad src %q PreloadLink = got %T, want view.NoneNode", bad, bf.PreloadLink())
			}
		}
	})
}
