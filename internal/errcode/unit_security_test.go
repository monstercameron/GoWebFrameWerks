package errcode

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestUnitSecurityFWCodeAndZeroValue(t *testing.T) {
	tests := []struct {
		name     string
		err      *Error
		wantCode string
		wantMsg  string
	}{
		{name: "nil_receiver", err: nil, wantCode: "", wantMsg: ""},
		{name: "zero_value", err: &Error{}, wantCode: "", wantMsg: "[]"},
		{name: "empty_code_with_message", err: &Error{Message: "oops"}, wantCode: "", wantMsg: "[] oops"},
		{name: "known_code_custom_message", err: New(SecUnsafeURL, "blocked javascript:", nil), wantCode: "FW-SEC-UNSAFE-URL", wantMsg: "[FW-SEC-UNSAFE-URL] blocked javascript:"},
		{name: "unknown_code_custom_message", err: New(Code("FW-TEST-CUSTOM"), "detail", nil), wantCode: "FW-TEST-CUSTOM", wantMsg: "[FW-TEST-CUSTOM] detail"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.FWCode(); got != tc.wantCode {
				t.Errorf("FWCode() = %q, want %q", got, tc.wantCode)
			}
			if got := tc.err.Error(); got != tc.wantMsg {
				t.Errorf("Error() = %q, want %q", got, tc.wantMsg)
			}
		})
	}

	t.Run("zero_value_code_of", func(t *testing.T) {
		got, ok := CodeOf(&Error{})
		if !ok || got != "" {
			t.Errorf("CodeOf(&Error{}) = (%q, %v), want (%q, true)", got, ok, "")
		}
	})

	t.Run("unknown_code_empty_hint_and_preserves_cause", func(t *testing.T) {
		cause := errors.New("underlying")
		err := New(Code("FW-UNKNOWN-99"), "msg", cause)
		if err.Hint != "" {
			t.Errorf("Hint = %q, want empty", err.Hint)
		}
		if err.Unwrap() != cause {
			t.Errorf("Unwrap() = %v, want %v", err.Unwrap(), cause)
		}
		if !errors.Is(err, cause) {
			t.Errorf("errors.Is(err, cause) = false, want true")
		}
	})

	t.Run("non_nil_error_nil_cause_unwrap", func(t *testing.T) {
		err := New(RXNoOwner, "missing", nil)
		if got := err.Unwrap(); got != nil {
			t.Errorf("Unwrap() = %v, want nil", got)
		}
		spec, ok := Lookup(RXNoOwner)
		if !ok {
			t.Fatalf("Lookup(%q) = false, want true", RXNoOwner)
		}
		wantHint := spec.Remediation
		if errcodeCatalogStripped {
			wantHint = "" // js/wasm production omits the remediation catalog
		}
		if err.Hint != wantHint {
			t.Errorf("Hint = %q, want %q", err.Hint, wantHint)
		}
	})
}

func TestUnitSecurityErrorsAsAndJoinChains(t *testing.T) {
	sentinel := errors.New("sentinel")
	inner := New(SecUnsafeAttr, "onclick blocked", sentinel)
	outer := New(ConcPanic, "recovered", inner)

	t.Run("nested_errcode_code_of_returns_outermost", func(t *testing.T) {
		code, ok := CodeOf(outer)
		if !ok || code != ConcPanic {
			t.Errorf("CodeOf(outer) = (%q, %v), want (%q, true)", code, ok, ConcPanic)
		}
		if !errors.Is(outer, sentinel) {
			t.Errorf("errors.Is(outer, sentinel) = false, want true")
		}
		if !errors.Is(outer, inner) {
			t.Errorf("errors.Is(outer, inner) = false, want true")
		}
	})

	t.Run("deep_fmt_wrap", func(t *testing.T) {
		wrapped := fmt.Errorf("layer2: %w", fmt.Errorf("layer1: %w", inner))
		var target *Error
		if !errors.As(wrapped, &target) {
			t.Fatalf("errors.As(wrapped, &target) = false, want true")
		}
		if target.Code != SecUnsafeAttr {
			t.Errorf("target.Code = %q, want %q", target.Code, SecUnsafeAttr)
		}
		if got := target.FWCode(); got != string(SecUnsafeAttr) {
			t.Errorf("target.FWCode() = %q, want %q", got, SecUnsafeAttr)
		}
	})

	t.Run("errors_join_multiple", func(t *testing.T) {
		joined := errors.Join(errors.New("plain"), inner, outer)
		code, ok := CodeOf(joined)
		if !ok || code != SecUnsafeAttr {
			t.Errorf("CodeOf(joined) = (%q, %v), want (%q, true)", code, ok, SecUnsafeAttr)
		}
	})

	t.Run("errors_join_typed_nil_then_real", func(t *testing.T) {
		var nilErr *Error
		joined := errors.Join(nilErr, inner)
		code, ok := CodeOf(joined)
		// errors.As matches the first assignable *Error (typed nil), so CodeOf returns ("", false).
		if ok || code != "" {
			t.Errorf("CodeOf(join(typedNil, inner)) = (%q, %v), want (%q, false)", code, ok, "")
		}
	})
}

func TestUnitSecurityRegistryUniquenessAndFamilyAlignment(t *testing.T) {
	all := All()
	if len(all) == 0 {
		t.Fatal("All() returned empty catalog")
	}
	unique := make(map[Code]struct{}, len(all))
	for _, s := range all {
		unique[s.Code] = struct{}{}
	}
	if len(all) != len(unique) {
		t.Errorf("len(All()) = %d, unique codes = %d (duplicate catalog code)", len(all), len(unique))
	}
	if _, ok := Lookup(Code("")); ok {
		t.Errorf("Lookup(\"\") = true, want false")
	}

	seen := make(map[Code]bool, len(all))
	for _, spec := range all {
		if seen[spec.Code] {
			t.Errorf("duplicate code in catalog: %q", spec.Code)
		}
		seen[spec.Code] = true

		rest := strings.TrimPrefix(string(spec.Code), "FW-")
		parts := strings.SplitN(rest, "-", 2)
		if len(parts) < 2 {
			t.Errorf("code %q missing family prefix", spec.Code)
			continue
		}
		wantFamily := strings.ToLower(parts[0])
		if spec.Family != wantFamily {
			t.Errorf("code %q has Family=%q, want %q", spec.Code, spec.Family, wantFamily)
		}
	}

	// Ensure repeated calls to All() return identical snapshots with independent backing arrays.
	all2 := All()
	if len(all2) != len(all) {
		t.Fatalf("second All() length = %d, want %d", len(all2), len(all))
	}
	for i := range all {
		if all[i] != all2[i] {
			t.Errorf("All()[%d] = %+v, second call = %+v", i, all[i], all2[i])
		}
	}
}

func TestUnitSecurityRegistryConcurrentReads(t *testing.T) {
	const workers = 8
	const iters = 100
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				all := All()
				if len(all) == 0 {
					t.Errorf("All() returned empty slice")
					return
				}
				spec, ok := Lookup(all[i%len(all)].Code)
				if !ok || spec.Code != all[i%len(all)].Code {
					t.Errorf("Lookup(%q) failed: (%+v, %v)", all[i%len(all)].Code, spec, ok)
					return
				}
				err := New(spec.Code, "", nil)
				if code, ok := CodeOf(err); !ok || code != spec.Code {
					t.Errorf("CodeOf(New(%q)) = (%q, %v)", spec.Code, code, ok)
					return
				}
			}
		}()
	}
	wg.Wait()
}
