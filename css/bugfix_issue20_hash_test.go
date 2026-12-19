package css

import (
	"hash/fnv"
	"strconv"
	"strings"
	"testing"
)

// bugfixIssue20FullHash returns the complete 64-bit FNV-1a sum of s, formatted as
// the 16-digit lowercase hex that a full-width class name must carry.
func bugfixIssue20FullHash(s string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	hex := strconv.FormatUint(h.Sum64(), 16)
	return "fw-" + strings.Repeat("0", 16-len(hex)) + hex
}

// TestBugfixIssue20HashUsesFull64Bits pins issue #20 UI-11: the class/rule hash
// must carry all 64 bits of the FNV-1a sum (19 characters), not a 48-bit prefix.
func TestBugfixIssue20HashUsesFull64Bits(t *testing.T) {
	inputs := []string{"", "a", "fw-base|.fw-x{color:red}", "layer|.fw-0000000000000000{padding:1px}"}
	for _, in := range inputs {
		got := hashRule(in)
		want := bugfixIssue20FullHash(in)
		if got != want {
			t.Errorf("hashRule(%q): got %q, want %q", in, got, want)
		}
	}
}

// TestBugfixIssue20ClassNameIsFullWidthAndStable checks the public class name
// produced by css.Style carries 16 hex digits and is identical on every call,
// so SSR and client-computed names (same pure code on native and js/wasm) agree.
func TestBugfixIssue20ClassNameIsFullWidthAndStable(t *testing.T) {
	cls := Style(Padding(Px(7))).ClassName()
	if len(cls) != 19 || !strings.HasPrefix(cls, "fw-") {
		t.Fatalf("ClassName: got %q (len %d), want fw- followed by 16 hex digits (len 19)", cls, len(cls))
	}
	for _, c := range cls[3:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			t.Fatalf("ClassName: got %q, want lowercase hex digits only", cls)
		}
	}
	if again := Style(Padding(Px(7))).ClassName(); again != cls {
		t.Fatalf("ClassName: got %q on second call, want stable %q", again, cls)
	}
}
