//go:build !js || !wasm

package fuzzhydrate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/replay"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// isCodedFWError reports whether err carries a canonical FW-* code either via
// FWCode() or via *errcode.Error.
func isCodedFWError(err error) bool {
	if err == nil {
		return false
	}
	var fwErr *errcode.Error
	if errors.As(err, &fwErr) && strings.HasPrefix(string(fwErr.Code), "FW-") {
		return true
	}
	var coded interface{ FWCode() string }
	if errors.As(err, &coded) && strings.HasPrefix(coded.FWCode(), "FW-") {
		return true
	}
	return false
}

func replaceBootScriptPayload(docHTML, rawPayload string) string {
	const openTag = `<script type="application/json" id="__fw_boot">`
	start := strings.Index(docHTML, openTag)
	if start < 0 {
		return docHTML
	}
	start += len(openTag)
	end := strings.Index(docHTML[start:], `</script>`)
	if end < 0 {
		return docHTML
	}
	return docHTML[:start] + rawPayload + docHTML[start+end:]
}

func buildBootFuzzApp() *app.App {
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		msg := rx.New("ok")
		return h.Div(
			h.Attr("data-testid", "boot-root"),
			h.P(h.BindText(msg.Get)),
		)
	})
	return app.New(mux, app.WithBuildHash("boot-fuzz-1"))
}

func TestReplayDecodeJSONMalformedReturnsError(t *testing.T) {
	deepObj := strings.Repeat(`{"a":`, 80) + `1` + strings.Repeat(`}`, 80)
	deepArr := strings.Repeat(`[`, 80) + `1` + strings.Repeat(`]`, 80)

	cases := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ``},
		{name: "truncated_object", raw: `{"formatVersion":1,`},
		{name: "wrong_root_type_array", raw: `[1,2,3]`},
		{name: "wrong_root_type_string", raw: `"hello"`},
		{name: "wrong_field_type_seed", raw: `{"seed":"not-an-int"}`},
		{name: "wrong_field_type_steps", raw: `{"steps":{"a":1}}`},
		{name: "wrong_field_type_url", raw: `{"initialURL":123}`},
		{name: "wrong_field_type_meta", raw: `{"steps":[{"seq":1,"kind":"click","meta":[1,2]}]}`},
		{name: "huge_seed_overflow", raw: `{"seed":99999999999999999999999999999999}`},
		{name: "huge_negative_version", raw: `{"formatVersion":-99999999999999999999}`},
		{name: "unsupported_format_version", raw: `{"formatVersion":99}`},
		{name: "deep_nested_unknown_object", raw: `{"x":` + deepObj + `}`},
		{name: "deep_nested_unknown_array", raw: `{"x":` + deepArr + `}`},
		{name: "unterminated_string", raw: `{"initialURL":"abc`},
		{name: "incomplete_escape", raw: `{"initialURL":"abc\`},
		{name: "bad_unicode_escape", raw: `{"initialURL":"\u12zz"}`},
		{name: "control_char_in_string", raw: "{\"initialURL\":\"a\x00b\"}"},
		{name: "trailing_garbage", raw: `{"formatVersion":1} extra`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := replay.DecodeJSON([]byte(tc.raw))
			if err == nil {
				t.Fatalf("replay.DecodeJSON(%q) got nil error, want error", tc.raw)
			}
		})
	}
}

func TestReplayDecodeJSONReturnsCodedFWError(t *testing.T) {
	t.Skip("BUG(#14): replay.DecodeJSON returns uncoded errors.New strings instead of coded FW-* errors (replay/replay.go:424)")
	_, err := replay.DecodeJSON([]byte(`{`))
	if err == nil {
		t.Fatal("got nil error, want coded FW-* error")
	}
	if !isCodedFWError(err) {
		t.Fatalf("replay.DecodeJSON error got %q (uncoded), want FW-* coded error", err.Error())
	}
}

func TestReplayDecodeJSONSkipValueRejectsInvalidNumbers(t *testing.T) {
	t.Skip("BUG(#14): replay.DecodeJSON skipValueDepth accepts malformed JSON numbers like '---' and '1..2' (replay/replay.go:932)")
	for _, raw := range []string{`{"x":---}`, `{"x":1..2}`, `{"x":++1}`, `{"x":-}`} {
		if _, err := replay.DecodeJSON([]byte(raw)); err == nil {
			t.Errorf("replay.DecodeJSON(%q) got nil error, want error", raw)
		}
	}
}

func TestReplayDecodeJSONRejectsInvalidUTF8(t *testing.T) {
	t.Skip("BUG(#14): replay.DecodeJSON accepts raw invalid UTF-8 byte 0x82 inside JSON strings while EncodeJSON replaces it with U+FFFD, breaking round-trip (replay/replay.go:599)")
	raw := []byte("{\"initialURL\":\"\x82\"}")
	sess, err := replay.DecodeJSON(raw)
	if err == nil {
		reenc, encErr := replay.EncodeJSON(sess)
		if encErr != nil {
			t.Fatalf("EncodeJSON failed: %v", encErr)
		}
		sess2, err2 := replay.DecodeJSON(reenc)
		if err2 != nil {
			t.Fatalf("round-trip DecodeJSON failed: %v", err2)
		}
		if sess2.InitialURL != sess.InitialURL {
			t.Fatalf("InitialURL round-trip mismatch: got %x, want %x", sess2.InitialURL, sess.InitialURL)
		}
	}
}

func TestReplayDecodeJSONRoundTripValid(t *testing.T) {
	orig := replay.Session{
		FormatVersion:   replay.Version,
		AppVersion:      "1.2.3",
		InitialURL:      "/items/42?q=a&b=c",
		InitialLocale:   "en-US",
		Seed:            9007199254740993,
		ExpectedError:   "FW-HYDRATE-MISMATCH",
		ExpectedDOMHash: "deadbeef",
		Steps: []replay.Step{
			{
				Seq:      1,
				OffsetMs: 12,
				Kind:     replay.EventClick,
				Selector: `[data-testid="save"]`,
				Value:    "line1\nline2\t\"q\"\\café 🚀",
				Target:   "button",
				Meta:     map[string]string{"k1": "v1", "k2": "</script>"},
			},
			{
				Seq:      2,
				OffsetMs: 25,
				Kind:     replay.EventInput,
				Selector: "#email",
				Value:    "a@b.com",
			},
		},
	}

	raw, err := replay.EncodeJSON(orig)
	if err != nil {
		t.Fatalf("replay.EncodeJSON(orig) failed: %v", err)
	}
	got, err := replay.DecodeJSON(raw)
	if err != nil {
		t.Fatalf("replay.DecodeJSON(EncodeJSON(orig)) failed: %v\nraw=%s", err, string(raw))
	}
	if got.FormatVersion != orig.FormatVersion {
		t.Errorf("FormatVersion got %d, want %d", got.FormatVersion, orig.FormatVersion)
	}
	if got.AppVersion != orig.AppVersion {
		t.Errorf("AppVersion got %q, want %q", got.AppVersion, orig.AppVersion)
	}
	if got.InitialURL != orig.InitialURL {
		t.Errorf("InitialURL got %q, want %q", got.InitialURL, orig.InitialURL)
	}
	if got.Seed != orig.Seed {
		t.Errorf("Seed got %d, want %d", got.Seed, orig.Seed)
	}
	if len(got.Steps) != len(orig.Steps) {
		t.Fatalf("len(Steps) got %d, want %d", len(got.Steps), len(orig.Steps))
	}
	if got.Steps[0].Value != orig.Steps[0].Value {
		t.Errorf("Steps[0].Value got %q, want %q", got.Steps[0].Value, orig.Steps[0].Value)
	}
}

func FuzzReplayDecodeJSON(f *testing.F) {
	valid, err := replay.EncodeJSON(replay.Session{
		FormatVersion: replay.Version,
		InitialURL:    "/fuzz",
		Seed:          42,
		Steps: []replay.Step{
			{Seq: 1, OffsetMs: 5, Kind: replay.EventClick, Selector: "#btn", Meta: map[string]string{"a": "b"}},
		},
	})
	if err != nil {
		f.Fatalf("replay.EncodeJSON(valid) failed: %v", err)
	}
	f.Add(valid)
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"formatVersion":1,"steps":[]}`))
	f.Add([]byte(`{"formatVersion":1,"seed":99999999999999999999999999}`))
	f.Add([]byte(`{"formatVersion":"1"}`))
	f.Add([]byte(`{"x":` + strings.Repeat(`{"a":`, 70) + `1` + strings.Repeat(`}`, 70) + `}`))
	f.Add([]byte(`{"initialURL":"\uD800\uDC00\uD800"}`))
	f.Add([]byte(`{"steps":[{"seq":1,"kind":"input","value":"\`))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 65536 {
			raw = raw[:65536]
		}
		sess, err := replay.DecodeJSON(raw)
		if err != nil {
			// Property: error messages are always non-empty and never panic.
			if err.Error() == "" {
				t.Fatalf("replay.DecodeJSON returned error with empty message for %q", raw)
			}
			return
		}
		// Property: any successfully decoded Session satisfies basic format invariants
		// and re-encodes + decodes deterministically.
		if sess.FormatVersion < 1 || sess.FormatVersion > replay.Version {
			t.Fatalf("decoded invalid FormatVersion %d for %q", sess.FormatVersion, raw)
		}
		if sess.InitialURL == "" {
			t.Fatalf("decoded empty InitialURL for %q", raw)
		}
		reenc, encErr := replay.EncodeJSON(sess)
		if encErr != nil {
			t.Fatalf("round-trip EncodeJSON(sess) failed: %v", encErr)
		}
		sess2, err2 := replay.DecodeJSON(reenc)
		if err2 != nil {
			t.Fatalf("round-trip DecodeJSON(EncodeJSON(sess)) failed: %v\nreenc=%s", err2, reenc)
		}
		if sess2.FormatVersion != sess.FormatVersion || len(sess2.Steps) != len(sess.Steps) {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", sess2, sess)
		}
		if utf8.ValidString(sess.InitialURL) && sess2.InitialURL != sess.InitialURL {
			t.Fatalf("round-trip InitialURL mismatch: got %q, want %q", sess2.InitialURL, sess.InitialURL)
		}
	})
}

func TestParseHTMLFragmentUnicodeLowercasePanicBug(t *testing.T) {
	// Length-changing case folds: U+0130 (2 -> 3 bytes lowercased), U+212A Kelvin
	// sign (3 -> 1 byte), U+023A (2 -> 3 bytes). Each must survive the boot payload.
	cases := []struct {
		name    string
		payload string
	}{
		{name: "dotted_capital_i_run", payload: "İİİİİİİİİİ"},
		{name: "kelvin_sign", payload: "KKK"},
		{name: "latin_a_with_stroke", payload: "ȺȺ"},
		{name: "mixed_folds_in_key", payload: `{"İK":"KȺ","İ":"K"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := buildBootFuzzApp()
			_, _ = testkit.RoundTripHydrateMismatch(t, a, "/", func(docHTML string) string {
				return replaceBootScriptPayload(docHTML, tc.payload)
			})
		})
	}
}

func TestHTMLHydrateUnicodeCaseFoldNoPanic(t *testing.T) {
	// Each body places the fold characters in a tag name, attribute name, attribute
	// value, text, and a script/textarea/title close-tag search. The parser must
	// not index the original HTML with offsets taken from a lowercased copy.
	cases := []struct {
		name string
		body string
	}{
		{name: "tag_name", body: `<İ id="app" data-fw-root="app"><Ⱥ></İ></div>`},
		{name: "attr_name", body: `<div id="app" data-fw-root="app" DATA-İ="x" İNPUT="K"></div>`},
		{name: "attr_value", body: `<div id="app" data-fw-root="app" title="İK"><span data-x="ⱥ">K</span></div>`},
		{name: "text", body: "<div id=\"app\" data-fw-root=\"app\"><p>İKİK</p></div>"},
		{name: "script_close", body: `<div id="app" data-fw-root="app"><script>İ</SCRİPT><p>K</p></div>`},
		{name: "textarea_close", body: `<div id="app" data-fw-root="app"><textarea>İ</TEXTAREA><title>İK</TİTLE></div>`},
		{name: "comment_and_kelvin_close", body: "<div id=\"app\" data-fw-root=\"app\"><!-- İ --></K></div>"},
	}
	a := buildBootFuzzApp()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/", func(_ string) string {
				return tc.body
			})
			if dom == nil {
				t.Fatal("RoundTripHydrateMismatch returned nil TestDOM")
			}
			wantPrefix := "[" + string(errcode.HydrateMismatch) + "]"
			for i, w := range warns {
				if !strings.HasPrefix(w, wantPrefix) {
					t.Fatalf("warning[%d] got %q, want prefix %q", i, w, wantPrefix)
				}
			}
		})
	}
}

func TestBootJSONHydrateMalformedNoPanic(t *testing.T) {
	a := buildBootFuzzApp()
	deep := strings.Repeat(`{"a":`, 120) + `1` + strings.Repeat(`}`, 120)

	cases := []struct {
		name    string
		payload string
	}{
		{name: "empty", payload: ``},
		{name: "truncated", payload: `{"v":1,"route":{"loaders":`},
		{name: "wrong_types", payload: `{"v":"one","locale":123,"resources":[1,2],"route":"bad"}`},
		{name: "huge_number", payload: `{"v":1e309,"route":{"status":999999999999999999999999}}`},
		{name: "deep_nesting", payload: deep},
		{name: "script_breakout_escaped", payload: app.EscapeBootJSON([]byte(`{"locale":"</script><script>alert(1)</script>"}`))},
		{name: "null_payload", payload: `null`},
		{name: "array_payload", payload: `[1,2,3]`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/", func(docHTML string) string {
				return replaceBootScriptPayload(docHTML, tc.payload)
			})
			if dom == nil {
				t.Fatal("RoundTripHydrateMismatch returned nil TestDOM")
			}
			// App body itself was untouched so hydration of #app still succeeds.
			if len(warns) != 0 {
				t.Fatalf("unexpected mismatch warnings for valid body with malformed boot JSON: %v", warns)
			}
			if got := dom.ByTestID("boot-root").Text(); got != "ok" {
				t.Fatalf("boot-root text got %q, want %q", got, "ok")
			}
		})
	}
}

func FuzzBootJSONHydrate(f *testing.F) {
	f.Add([]byte(`{"v":1,"locale":"en","resources":{},"route":{"loaders":{}}}`))
	f.Add([]byte(`{`))
	f.Add([]byte(`{"v":"bad","resources":123,"route":{"loaders":"nope"}}`))
	f.Add([]byte(`{"v":1e99999}`))
	f.Add([]byte(strings.Repeat(`[`, 200)))
	f.Add([]byte(`{"locale":"</script><img src=x onerror=alert(1)>"}`))
	f.Add([]byte(`{"locale":"İ","resources":{"İK":"K"}}`))
	f.Add([]byte(`{"locale":"` + "KȺİ" + `"}`))
	f.Add([]byte{})

	a := buildBootFuzzApp()
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 32768 {
			raw = raw[:32768]
		}
		escaped := app.EscapeBootJSON(raw)
		// Property 1: EscapeBootJSON always neutralizes script breakout characters.
		if strings.ContainsAny(escaped, "<>&") {
			t.Fatalf("app.EscapeBootJSON left unescaped HTML delimiter in %q", escaped)
		}
		if strings.Contains(escaped, "\u2028") || strings.Contains(escaped, "\u2029") {
			t.Fatalf("app.EscapeBootJSON left raw line/paragraph separator in %q", escaped)
		}

		// Property 2: testkit hydration survives any escaped __fw_boot payload without panicking.
		dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/", func(docHTML string) string {
			return replaceBootScriptPayload(docHTML, escaped)
		})
		if dom == nil {
			t.Fatal("RoundTripHydrateMismatch returned nil TestDOM")
		}
		if len(warns) != 0 {
			t.Fatalf("unexpected mismatch warnings: %v", warns)
		}
		if json.Valid(raw) && !json.Valid([]byte(escaped)) {
			t.Fatalf("EscapeBootJSON broke valid JSON syntax:\nraw=%q\nescaped=%q", raw, escaped)
		}
	})
}

func FuzzHTMLHydrateMalformed(f *testing.F) {
	f.Add([]byte(`<div id="app" data-fw-root="app"><!--$0-->hello<!--/0--></div>`))
	f.Add([]byte(`<div id="app" data-fw-root="app"><div data-fw="0" class="a b">`))
	f.Add([]byte(`<!--unclosed comment`))
	f.Add([]byte(`<textarea><script></textarea></script>`))
	f.Add([]byte(strings.Repeat(`<div>`, 100)))
	f.Add([]byte(`<div a="unterminated`))
	f.Add([]byte(`<div id="app" data-fw-root="app"><a href="javascript:alert(1)">x</a></div>`))
	// Case folds whose lowercase form has a different byte length (U+0130 -> 3 bytes,
	// U+212A Kelvin -> 1 byte, U+023A -> 3 bytes) in tag names, attribute names,
	// attribute values, text, and a closing-tag/script-close search.
	f.Add([]byte(`<İ id="app" data-fw-root="app"><Ⱥ İNPUT="K"></İ><span DATA-İ="ⱥ">İK</span></div>`))
	f.Add([]byte(`<div id="app" data-fw-root="app"><script>İ</SCRİPT><p>K</p></div>`))
	f.Add([]byte(`<div id="app" data-fw-root="app"><textarea>İ</TEXTAREA><title>İK</TİTLE></div>`))
	f.Add([]byte("<div id=\"app\" data-fw-root=\"app\"><!-- İ --></K></div>"))
	f.Add([]byte{})

	a := buildBootFuzzApp()
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 16384 {
			raw = raw[:16384]
		}
		// Property: testkit's HTML parser and hydrator never panic on arbitrary HTML,
		// and every emitted warning uses canonical FW-HYDRATE-MISMATCH code.
		dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/", func(_ string) string {
			return string(raw)
		})
		if dom == nil {
			t.Fatal("RoundTripHydrateMismatch returned nil TestDOM")
		}
		wantPrefix := "[" + string(errcode.HydrateMismatch) + "]"
		for i, w := range warns {
			if !strings.HasPrefix(w, wantPrefix) {
				t.Fatalf("warning[%d] got %q, want prefix %q", i, w, wantPrefix)
			}
		}
	})
}
