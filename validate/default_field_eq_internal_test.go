package validate

import "testing"

// defaultFieldEq backs RegisterField's change detection for comparable scalar
// types. Each row checks that equal values compare equal and different values
// do not. Non-scalar types get no default and fall back to the caller's eq.
func TestDefaultFieldEqScalarTypes(t *testing.T) {
	tests := []struct {
		name string
		fn   func() bool
	}{
		{"string", func() bool { return defaultFieldEq[string]()("x", "x") && !defaultFieldEq[string]()("x", "y") }},
		{"int", func() bool { return defaultFieldEq[int]()(1, 1) && !defaultFieldEq[int]()(1, 2) }},
		{"int8", func() bool { return defaultFieldEq[int8]()(1, 1) && !defaultFieldEq[int8]()(1, 2) }},
		{"int16", func() bool { return defaultFieldEq[int16]()(1, 1) && !defaultFieldEq[int16]()(1, 2) }},
		{"int32", func() bool { return defaultFieldEq[int32]()(1, 1) && !defaultFieldEq[int32]()(1, 2) }},
		{"int64", func() bool { return defaultFieldEq[int64]()(1, 1) && !defaultFieldEq[int64]()(1, 2) }},
		{"uint", func() bool { return defaultFieldEq[uint]()(1, 1) && !defaultFieldEq[uint]()(1, 2) }},
		{"uint8", func() bool { return defaultFieldEq[uint8]()(1, 1) && !defaultFieldEq[uint8]()(1, 2) }},
		{"uint16", func() bool { return defaultFieldEq[uint16]()(1, 1) && !defaultFieldEq[uint16]()(1, 2) }},
		{"uint32", func() bool { return defaultFieldEq[uint32]()(1, 1) && !defaultFieldEq[uint32]()(1, 2) }},
		{"uint64", func() bool { return defaultFieldEq[uint64]()(1, 1) && !defaultFieldEq[uint64]()(1, 2) }},
		{"uintptr", func() bool { return defaultFieldEq[uintptr]()(1, 1) && !defaultFieldEq[uintptr]()(1, 2) }},
		{"float32", func() bool { return defaultFieldEq[float32]()(1.5, 1.5) && !defaultFieldEq[float32]()(1.5, 2.5) }},
		{"float64", func() bool { return defaultFieldEq[float64]()(1.5, 1.5) && !defaultFieldEq[float64]()(1.5, 2.5) }},
		{"bool", func() bool { return defaultFieldEq[bool]()(true, true) && !defaultFieldEq[bool]()(true, false) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.fn() {
				t.Fatalf("defaultFieldEq[%s] did not compare equal and different values correctly", tc.name)
			}
		})
	}
	t.Run("non-scalar has no default", func(t *testing.T) {
		if defaultFieldEq[[]string]() != nil {
			t.Fatal("defaultFieldEq([]string) != nil, want nil")
		}
	})
}
