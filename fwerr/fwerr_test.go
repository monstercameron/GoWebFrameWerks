package fwerr

import (
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func resetCustomForTest(t *testing.T) {
	t.Helper()
	regMu.Lock()
	saved := custom
	custom = make(map[string]Entry)
	regMu.Unlock()
	t.Cleanup(func() {
		regMu.Lock()
		custom = saved
		regMu.Unlock()
	})
}

type customCoderErr struct {
	code string
	msg  string
}

func (e customCoderErr) Error() string  { return e.msg }
func (e customCoderErr) FWCode() string { return e.code }

func TestRegisterAndLookup(t *testing.T) {
	resetCustomForTest(t)

	invalid := []Code{"", "NOCODE", "myapp-bad", "123-BAD", "APP-", "-BAD", "APP--BAD", "APP-BAD-", "APP-bad", "APP_BAD-1"}
	for _, c := range invalid {
		if err := Register(Entry{Code: c, Headline: "bad"}); !errors.Is(err, ErrInvalidCode) {
			t.Errorf("Register(%q) = %v, want ErrInvalidCode", c, err)
		}
	}

	if err := Register(Entry{Code: "FW-CUSTOM-NOPE", Headline: "reserved"}); !errors.Is(err, ErrReservedCode) {
		t.Errorf("Register(FW-*) = %v, want ErrReservedCode", err)
	}
	if err := Register(Entry{Code: "FW-RX-CYCLE", Headline: "collision"}); !errors.Is(err, ErrReservedCode) {
		t.Errorf("Register(FW-RX-CYCLE) = %v, want ErrReservedCode", err)
	}
	if err := Register(Entry{Code: "MYAPP-EMPTY", Headline: ""}); !errors.Is(err, ErrEmptyHeadline) {
		t.Errorf("Register(empty headline) = %v, want ErrEmptyHeadline", err)
	}

	entry := Entry{
		Code:        "MYAPP-AUTH-DENIED",
		Recoverable: true,
		Headline:    "User lacks required role",
		Fix:         "Assign the required RBAC role.",
	}
	if err := Register(entry); err != nil {
		t.Fatalf("Register(valid) failed: %v", err)
	}
	if err := Register(entry); !errors.Is(err, ErrDuplicateCode) {
		t.Errorf("duplicate Register = %v, want ErrDuplicateCode", err)
	}

	got, ok := Lookup("MYAPP-AUTH-DENIED")
	if !ok {
		t.Fatalf("Lookup(MYAPP-AUTH-DENIED) not found")
	}
	if got.Family != "myapp" || got.ModeBehavior != "always-error" || got.Headline != entry.Headline || got.Fix != entry.Fix {
		t.Errorf("Lookup(MYAPP-AUTH-DENIED) = %+v, unexpected fields", got)
	}

	// Built-in lookup works seamlessly.
	fwEntry, ok := Lookup(string(errcode.RuntimeExit))
	if !ok || fwEntry.ModeBehavior != "fatal-exit" || fwEntry.Recoverable {
		t.Errorf("Lookup(FW-RUNTIME-EXIT) = (%+v, %v)", fwEntry, ok)
	}
}

func TestErrorAndCodeOfAndIs(t *testing.T) {
	resetCustomForTest(t)

	if err := Register(Entry{
		Code:     "BILLING-CARD-DECLINED",
		Headline: "Card declined by issuer",
		Fix:      "Use another payment method.",
	}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	root := errors.New("issuer 05")
	customErr := New("BILLING-CARD-DECLINED", "", root)
	if got, want := customErr.Error(), "[BILLING-CARD-DECLINED] Card declined by issuer"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(customErr, root) {
		t.Errorf("errors.Is(customErr, root) = false, want true")
	}
	if got := CodeOf(customErr); got != "BILLING-CARD-DECLINED" {
		t.Errorf("CodeOf(customErr) = %q, want BILLING-CARD-DECLINED", got)
	}

	// Nested fwerr -> errcode chain: CodeOf returns outermost, Is matches both.
	fwInner := errcode.New(errcode.RPCTimeout, "timed out", nil)
	wrapped := New("BILLING-CARD-DECLINED", "charge failed", fwInner)
	if got := CodeOf(wrapped); got != "BILLING-CARD-DECLINED" {
		t.Errorf("CodeOf(wrapped) = %q, want BILLING-CARD-DECLINED", got)
	}
	if !Is(wrapped, "BILLING-CARD-DECLINED") || !Is(wrapped, string(errcode.RPCTimeout)) {
		t.Errorf("Is() failed to match codes in chain")
	}
	if Is(wrapped, "NO-SUCH-CODE") || Is(wrapped, "") {
		t.Errorf("Is() matched unexpected code")
	}

	// Reverse nesting: errcode -> fwerr.
	rev := errcode.New(errcode.RPCInternal, "server error", customErr)
	if got := CodeOf(rev); got != string(errcode.RPCInternal) {
		t.Errorf("CodeOf(rev) = %q, want FW-RPC-INTERNAL", got)
	}
	if !Is(rev, "BILLING-CARD-DECLINED") || !Is(rev, string(errcode.RPCInternal)) {
		t.Errorf("Is(rev) failed to match codes in chain")
	}

	// Joined multi-error tree + typed nil skipped cleanly.
	var nilErr *Error
	joined := errors.Join(nilErr, errors.New("plain"), customCoderErr{code: "EXT-OK", msg: "ok"})
	if got := CodeOf(joined); got != "EXT-OK" {
		t.Errorf("CodeOf(joined) = %q, want EXT-OK", got)
	}
	if !Is(joined, "EXT-OK") {
		t.Errorf("Is(joined, EXT-OK) = false, want true")
	}

	// Nil receiver safety.
	if nilErr.Error() != "" || nilErr.Unwrap() != nil || nilErr.FWCode() != "" || CodeOf(nilErr) != "" || CodeOf(nil) != "" {
		t.Errorf("nil receiver safety failed")
	}
}

func TestAllEntriesSortedAndRenderMarkdownCatalog(t *testing.T) {
	resetCustomForTest(t)

	if err := Register(Entry{
		Code:         "ZAPP-LAST",
		Family:       "zapp",
		Recoverable:  false,
		ModeBehavior: "always-panic",
		Headline:     "Line1\nLine2 | pipe",
		Fix:          "Fix it | cleanly",
	}); err != nil {
		t.Fatalf("Register(ZAPP-LAST) failed: %v", err)
	}
	if err := Register(Entry{
		Code:     "AAPP-FIRST",
		Headline: "First app code",
		Fix:      "Handle gracefully.",
	}); err != nil {
		t.Fatalf("Register(AAPP-FIRST) failed: %v", err)
	}

	all := AllEntries()
	if len(all) != len(errcode.All())+2 {
		t.Fatalf("AllEntries() len = %d, want %d", len(all), len(errcode.All())+2)
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].Code >= all[i].Code {
			t.Errorf("AllEntries() not strictly sorted at %d: %q >= %q", i, all[i-1].Code, all[i].Code)
		}
	}

	md := RenderMarkdownCatalog()
	for _, want := range []string{
		"| Code | Family | Recoverable | Headline | Remediation | Mode Behavior |",
		"| `AAPP-FIRST` | `aapp` | false | First app code | Handle gracefully. | `always-error` |",
		"| `ZAPP-LAST` | `zapp` | false | Line1 Line2 \\| pipe | Fix it \\| cleanly | `always-panic` |",
		"| `FW-RUNTIME-EXIT` | `runtime` | false |",
		"| `FW-ROUTER-NOT-FOUND` | `router` | true |",
		"| `FW-PARALLEL-NO-CODEC` | `parallel` | true |",
		"| `FW-APP-INVALID-CONFIG` | `app` | false |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("RenderMarkdownCatalog() missing substring %q", want)
		}
	}
}
