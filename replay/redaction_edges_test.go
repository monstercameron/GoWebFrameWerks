package replay

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRedactStringBoundaries(t *testing.T) {
	const r = redactedPlaceholder
	cases := []struct{ name, in, want string }{
		{"one letter TLD is not an address", "mail a@b.c now", "mail a@b.c now"},
		{"punycode TLD", "ada@example.xn--p1ai.", r + "."},
		{"punycode TLD with a trailing dash", "ada@example.xn--p1ai-", r + "-"},
		{"full width stop ends an address", "ada@example.com\uff0eext", r + "\uff0eext"},
		{"no-break space ends an address", "x\u00a0ada@example.com", "x\u00a0" + r},
		{"ideographic stop ends an address", "ada@example.com\u3002", r + "\u3002"},
		{"address without a domain", "ada@ and ada@-x", "ada@ and ada@-x"},
		{"domain label of dashes", "ada@ex.-- ", "ada@ex.-- "},
		{"suffix after the TLD", "ada@example.com-extra", r + "-extra"},
		{"JSON secret with an escaped quote", `{"password": "a\"b"}`, `{"password": "` + r + `"}`},
		{"unterminated JSON value is left to the line rule", "\"password\": \"a\nb", "\"password\": \"a\nb"},
		{"bearer with tabs", "Bearer\t \tabc.def", r},
		{"bearer without a token", "Bearer )", "Bearer )"},
		{"already redacted bearer", "Bearer " + r, "Bearer " + r},
		{"two part JWT is kept", "eyJhbGci.payload", "eyJhbGci.payload"},
		{"JWT with an empty middle", "eyJhbGci..sig", "eyJhbGci..sig"},
		{"JWT without a signature", "eyJhbGci.payload. x", "eyJhbGci.payload. x"},
		{"query pair ends at a space", "?token=abc def", "?token=" + r + " def"},
		{"percent without hex digits", "100% sure %zz", "100% sure %zz"},
		{"lower case hex", "ada%40example%2ecom", r},
		{"percent encoded secret key", "?pass%77ord=hunter2", "?pass%77ord=" + r},
		{"blank key", "?%20=v", "?%20=v"},
		{"exact token inside a longer word", "?compass=north&surpass=1", "?compass=north&surpass=1"},
		{"exact token after a false start", "?xauth_auth=k", "?xauth_auth=" + r},
		{"empty input", "", ""},
	}
	p := DefaultRedactPolicy()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactString(tc.in, p); got != tc.want {
				t.Errorf("RedactString(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRedactStringSkipsBlankSelectorPatterns(t *testing.T) {
	p := RedactPolicy{RedactSelectors: []string{"  "}}
	if matchesRedactSelector("#anything", p.RedactSelectors) {
		t.Error("a blank pattern matched every selector")
	}
	if got := RedactString("?a=1&b=2", p); got != "?a=1&b=2" {
		t.Errorf("got %q", got)
	}
}

// applySpans is the one place text is cut, so it must hold for any span list.
func TestApplySpansClampsAndMerges(t *testing.T) {
	const r = redactedPlaceholder
	cases := []struct {
		name  string
		spans []textSpan
		want  string
	}{
		{"out of range on both sides", []textSpan{{-4, 2}, {4, 40}}, r + "cd" + r},
		{"empty and inverted spans", []textSpan{{3, 3}, {5, 1}}, "abcdef"},
		{"same start keeps the longer", []textSpan{{1, 4}, {1, 2}, {1, 3}, {1, 3}}, "a" + r + "ef"},
		{"overlap extends", []textSpan{{2, 5}, {0, 3}}, r + "f"},
	}
	for _, tc := range cases {
		if got := applySpans("abcdef", tc.spans); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestNilFlightRecorderIsInert(t *testing.T) {
	var fr *FlightRecorder
	fr.Record(Step{Kind: EventClick})
	if fr.Len() != 0 || fr.Cap() != 0 {
		t.Error("nil recorder holds steps")
	}
	got := fr.Snapshot(errors.New("boom for ada@example.com"))
	if got.InitialURL != "/" || len(got.Steps) != 0 || got.ExpectedError != "boom for "+redactedPlaceholder {
		t.Errorf("got %+v", got)
	}
	if fr.Snapshot(nil).ExpectedError != "" {
		t.Error("a nil error produced a message")
	}
	raw, err := fr.ExportCrashReport(nil)
	if err != nil || !strings.Contains(string(raw), `"steps":[]`) {
		t.Errorf("got %s, %v", raw, err)
	}
}

func TestFlightRecorderClampsAClockThatWentBack(t *testing.T) {
	fr := NewFlightRecorder(context.Background(), FlightOptions{})
	fr.nowMs = func() int64 { return fr.startMs - 500 }
	fr.Record(Step{Kind: EventClick})
	if got := fr.Snapshot(nil).Steps[0].OffsetMs; got != 0 {
		t.Errorf("got offset %d, want 0", got)
	}
}
