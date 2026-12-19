package h

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type lowercaseNilWritable struct {
	nilFlag bool
	val     string
}

func (w *lowercaseNilWritable) IsNil() bool          { return w == nil || w.nilFlag }
func (w *lowercaseNilWritable) Get(*rx.Track) string { return w.val }
func (w *lowercaseNilWritable) Peek() string         { return w.val }
func (w *lowercaseNilWritable) Set(v string)         { w.val = v }

type panickingPeekWritable struct{}

func (p *panickingPeekWritable) Get(*rx.Track) string { return "ok" }
func (p *panickingPeekWritable) Peek() string         { panic("boom") }
func (p *panickingPeekWritable) Set(string)           {}

type spyQueryHandle struct {
	calls int
	attrs map[string]string
}

func (s *spyQueryHandle) Focus()                    { s.calls++ }
func (s *spyQueryHandle) Blur()                     { s.calls++ }
func (s *spyQueryHandle) ScrollIntoView(ScrollOpts) { s.calls++ }
func (s *spyQueryHandle) ShowModal()                { s.calls++ }
func (s *spyQueryHandle) Close()                    { s.calls++ }
func (s *spyQueryHandle) Select()                   { s.calls++ }
func (s *spyQueryHandle) BoundingRect() Rect        { s.calls++; return Rect{} }
func (s *spyQueryHandle) IsConnected() bool         { s.calls++; return true }
func (s *spyQueryHandle) RawJS() (any, bool)        { return nil, false }
func (s *spyQueryHandle) AddClass(...string)        { s.calls++ }
func (s *spyQueryHandle) RemoveClass(...string)     { s.calls++ }
func (s *spyQueryHandle) ToggleClass(string)        { s.calls++ }
func (s *spyQueryHandle) HasClass(string) bool      { s.calls++; return false }
func (s *spyQueryHandle) GetAttr(k string) (string, bool) {
	s.calls++
	v, ok := s.attrs[k]
	return v, ok
}
func (s *spyQueryHandle) SetAttr(k, v string) {
	s.calls++
	if s.attrs == nil {
		s.attrs = make(map[string]string)
	}
	s.attrs[k] = v
}
func (s *spyQueryHandle) Dataset() map[string]string          { s.calls++; return s.attrs }
func (s *spyQueryHandle) Closest(string) view.ElementHandle   { s.calls++; return nil }
func (s *spyQueryHandle) Matches(string) bool                 { s.calls++; return false }
func (s *spyQueryHandle) Find(string) view.ElementHandle      { s.calls++; return nil }
func (s *spyQueryHandle) FindAll(string) []view.ElementHandle { s.calls++; return nil }
func (s *spyQueryHandle) AddListener(string, func(view.EventData), bool) func() {
	s.calls++
	return nil
}
func (s *spyQueryHandle) AddDelegatedListener(string, string, func(view.EventData, view.ElementHandle)) func() {
	s.calls++
	return nil
}

var _ view.DOMQueryHandle = (*spyQueryHandle)(nil)

type unitDatasetProvider map[string]string

func (p unitDatasetProvider) EventDataset() map[string]string { return p }

func TestUnitActivityInternalCompositionAndPeek(t *testing.T) {
	t.Run("activityVisibleRead truth table and short circuit", func(t *testing.T) {
		parentSig := rx.New(true)
		childSig := rx.New(true)
		childReads := 0
		childGetter := func(tr *rx.Track) bool {
			childReads++
			return childSig.Get(tr)
		}

		cases := []struct {
			name         string
			parent       rx.Read[bool]
			visible      rx.Getter[bool]
			setParent    bool
			setChild     bool
			wantVal      bool
			wantChildGet bool
		}{
			{"nil parent nil visible", nil, nil, true, true, true, false},
			{"nil parent true visible", nil, childGetter, true, true, true, true},
			{"nil parent false visible", nil, childGetter, true, false, false, true},
			{"true parent nil visible", parentSig, nil, true, true, true, false},
			{"false parent nil visible", parentSig, nil, false, true, false, false},
			{"true parent true visible", parentSig, childGetter, true, true, true, true},
			{"true parent false visible", parentSig, childGetter, true, false, false, true},
			{"false parent true visible short circuits", parentSig, childGetter, false, true, false, false},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				parentSig.Set(tc.setParent)
				childSig.Set(tc.setChild)
				r := activityVisibleRead{parent: tc.parent, visible: tc.visible}

				childReads = 0
				if got := r.Get(rx.Untracked()); got != tc.wantVal {
					t.Errorf("Get() = got %v, want %v", got, tc.wantVal)
				}
				if gotCalled := childReads > 0; gotCalled != tc.wantChildGet {
					t.Errorf("Get() childCalled = got %v, want %v", gotCalled, tc.wantChildGet)
				}

				childReads = 0
				if got := r.Peek(); got != tc.wantVal {
					t.Errorf("Peek() = got %v, want %v", got, tc.wantVal)
				}
				if gotCalled := childReads > 0; gotCalled != tc.wantChildGet {
					t.Errorf("Peek() childCalled = got %v, want %v", gotCalled, tc.wantChildGet)
				}
			})
		}
	})

	t.Run("withActivityVisible nil visible preserves parent or sets alwaysVisible", func(t *testing.T) {
		base := context.Background()
		ctxNoParent := withActivityVisible(base, nil)
		if got := ActivityVisible(ctxNoParent)(rx.Untracked()); !got {
			t.Errorf("ActivityVisible(no parent, nil) = got %v, want %v", got, true)
		}

		outer := rx.New(false)
		ctxWithParent := withActivityVisible(base, outer.Get)
		ctxSame := withActivityVisible(ctxWithParent, nil)
		if got := ActivityVisible(ctxSame)(rx.Untracked()); got {
			t.Errorf("ActivityVisible(parent=false, nil) = got %v, want %v", got, false)
		}
		if ctxSame != ctxWithParent {
			t.Errorf("withActivityVisible with parent and nil visible returned new context")
		}
	})

	t.Run("three-level nested composition", func(t *testing.T) {
		top := rx.New(true)
		mid := rx.New(true)
		bot := rx.New(true)

		ctx := withActivityVisible(context.Background(), top.Get)
		ctx = withActivityVisible(ctx, mid.Get)
		ctx = withActivityVisible(ctx, bot.Get)
		vis := ActivityVisible(ctx)

		if got := vis(rx.Untracked()); !got {
			t.Fatalf("all true: got %v, want true", got)
		}
		mid.Set(false)
		if got := vis(rx.Untracked()); got {
			t.Fatalf("mid false: got %v, want false", got)
		}
		mid.Set(true)
		top.Set(false)
		if got := vis(rx.Untracked()); got {
			t.Fatalf("top false: got %v, want false", got)
		}
		top.Set(true)
		bot.Set(false)
		if got := vis(rx.Untracked()); got {
			t.Fatalf("bot false: got %v, want false", got)
		}
	})

	t.Run("wrong type in context falls back to alwaysVisible", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), activityVisibleKey{}, "not-a-reader")
		if got := ActivityVisible(ctx)(rx.Untracked()); !got {
			t.Errorf("wrong type ctx value: got %v, want true", got)
		}
	})

	t.Run("notGetter and ariaBusyGetter nil safety", func(t *testing.T) {
		if got := notGetter(nil); got != nil {
			t.Errorf("notGetter(nil) = got %p, want nil", got)
		}
		if got := ariaBusyGetter(nil); got != nil {
			t.Errorf("ariaBusyGetter(nil) = got %p, want nil", got)
		}
	})
}

func TestUnitIsNilWritableInternalBranches(t *testing.T) {
	t.Run("lowercase isNil interface", func(t *testing.T) {
		var typedNil *lowercaseNilWritable
		if got := unitNilWritable(typedNil); !got {
			t.Errorf("typed nil lowercaseNilWritable: got %v, want true", got)
		}
		if got := unitNilWritable(&lowercaseNilWritable{nilFlag: true}); !got {
			t.Errorf("flagged lowercaseNilWritable: got %v, want true", got)
		}
		if got := unitNilWritable(&lowercaseNilWritable{nilFlag: false, val: "hi"}); got {
			t.Errorf("live lowercaseNilWritable: got %v, want false", got)
		}
	})

	t.Run("panicking Peek treated as nil", func(t *testing.T) {
		if got := unitNilWritable(&panickingPeekWritable{}); !got {
			t.Errorf("panicking Peek writable: got %v, want true", got)
		}
	})
}

func TestUnitEventDataPrecedence(t *testing.T) {
	matched := &spyQueryHandle{attrs: map[string]string{
		"data-k":        "from-matched",
		"data-only-el":  "el-val",
		"data-empty-el": "",
	}}
	provider := unitDatasetProvider{
		"k":       "from-provider",
		"only-el": "provider-shadowed",
		"only-p":  "p-val",
	}

	ev := Event{
		data: view.EventData{RawVal: provider},
		dataset: map[string]string{
			"k":     "from-dataset",
			"empty": "",
		},
		matchedEl: newElRef(matched),
	}

	cases := []struct {
		name string
		key  string
		want string
	}{
		{"empty key", "", ""},
		{"dataset wins over matchedEl and provider", "k", "from-dataset"},
		{"dataset explicit empty value does not fall through", "empty", ""},
		{"matchedEl wins over provider when absent in dataset", "only-el", "el-val"},
		{"matchedEl set stops fallback to provider", "only-p", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ev.Data(tc.key); got != tc.want {
				t.Errorf("Data(%q) = got %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

func TestUnitElRefEmptyArgGuardsDoNotTouchHandle(t *testing.T) {
	spy := &spyQueryHandle{}
	ref := newElRef(spy)

	ref.AddClass()
	ref.RemoveClass()
	ref.ToggleClass("")
	_ = ref.HasClass("")
	_ = ref.Data("")
	_, _ = ref.DataInt("")
	ref.SetData("", "value")
	_ = ref.Closest("")
	_ = ref.Find("")
	_ = ref.FindAll("")

	if spy.calls != 0 {
		t.Errorf("empty-arg ElRef calls touched handle: got %d, want 0", spy.calls)
	}
}

func TestUnitNormalizeImageFormatEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"whitespace", "   \t ", ""},
		{"single dot", ".", ""},
		{"leading dot stripped", ".AVIF", "avif"},
		{"plus hyphen allowed", "svg+xml-2", "svg+xml-2"},
		{"double dot rejected (RFC 6838 leading alphanumeric)", "..", ""},
		{"slash rejected", "image/webp", ""},
		{"semicolon rejected", "webp;q=1", ""},
		{"angle bracket rejected", "avif>", ""},
		{"trailing newline trimmed", "avif\n", "avif"},
		{"embedded newline rejected", "av\nif", ""},
		{"space in middle rejected", "a b", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeImageFormat(tc.raw); got != tc.want {
				t.Errorf("normalizeImageFormat(%q) = got %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	t.Run("BUG double-dot format is non-idempotent and emits invalid MIME", func(t *testing.T) {
		first := normalizeImageFormat("..")
		second := normalizeImageFormat(first)
		if first != "" || second != first {
			t.Fatalf("normalizeImageFormat(\"..\") = got %q -> %q, want \"\" (idempotent)", first, second)
		}
	})
}

func TestUnitCleanFontControlAndDelimiterSweep(t *testing.T) {
	t.Run("ASCII control characters rejected", func(t *testing.T) {
		for c := byte(0); c < 0x20; c++ {
			tok := "Inter" + string(c) + "Sans"
			if got := cleanCSSFontToken(tok); got != "" {
				t.Errorf("cleanCSSFontToken with 0x%02x = got %q, want empty", c, got)
			}
			src := "/fonts/a" + string(c) + ".woff2"
			gotSrc := cleanFontSrc(src)
			if c == '\t' || c == '\n' || c == '\r' {
				// WHATWG sanitize.URL strips ASCII tab/LF/CR before cleanFontSrc scans.
				if gotSrc != "/fonts/a.woff2" {
					t.Errorf("cleanFontSrc with 0x%02x = got %q, want %q", c, gotSrc, "/fonts/a.woff2")
				}
			} else if gotSrc != "" {
				t.Errorf("cleanFontSrc with 0x%02x = got %q, want empty", c, gotSrc)
			}
		}
		if got := cleanCSSFontToken("Inter\x7f"); got != "" {
			t.Errorf("cleanCSSFontToken with 0x7f = got %q, want empty", got)
		}
		if got := cleanFontSrc("/fonts/a\x7f.woff2"); got != "" {
			t.Errorf("cleanFontSrc with 0x7f = got %q, want empty", got)
		}
	})

	t.Run("CSS delimiters rejected", func(t *testing.T) {
		for _, ch := range []string{"{", "}", ";", `"`, `'`, `\`, "<", ">"} {
			if got := cleanCSSFontToken("a" + ch + "b"); got != "" {
				t.Errorf("cleanCSSFontToken with %q = got %q, want empty", ch, got)
			}
			if got := cleanFontSrc("/fonts/a" + ch + ".woff2"); got != "" {
				t.Errorf("cleanFontSrc with %q = got %q, want empty", ch, got)
			}
		}
		for _, ch := range []string{"(", ")"} {
			if got := cleanFontSrc("/fonts/a" + ch + ".woff2"); got != "" {
				t.Errorf("cleanFontSrc with %q = got %q, want empty", ch, got)
			}
		}
	})

	t.Run("leading and trailing whitespace trimmed", func(t *testing.T) {
		if got := cleanCSSFontToken("  Inter  "); got != "Inter" {
			t.Errorf("cleanCSSFontToken trim = got %q, want %q", got, "Inter")
		}
		if got := cleanCSSFontToken("  \t\n  "); got != "" {
			t.Errorf("cleanCSSFontToken whitespace-only = got %q, want empty", got)
		}
	})

	t.Run("detectFontFormat empty src", func(t *testing.T) {
		if got := detectFontFormat(""); got != "" {
			t.Errorf("detectFontFormat(\"\") = got %q, want empty", got)
		}
	})
}

// unitNilWritable applies the nil check the string binders use.
func unitNilWritable(w rx.Writable[string]) bool {
	return w == nil || nilWritable(w, func() { w.Peek() })
}
