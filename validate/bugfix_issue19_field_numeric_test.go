package validate_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// bugfixIssue19Row carries one numeric field of kind N for Field round-trips.
type bugfixIssue19Row[N validate.Ordered] struct {
	V N
}

// bugfixIssue19Check builds a form over a Range rule for N, verifies the
// initial string of the field, then edits it to input and asserts the outcome.
func bugfixIssue19Check[N validate.Ordered](t *testing.T, initial N, wantInitial, input string, wantValid bool) {
	t.Helper()
	schema := validate.NewSchema(
		validate.Field("v", func(r bugfixIssue19Row[N]) N { return r.V }, validate.Range[N](0, 100, "range")),
	)
	form := validate.NewForm(context.Background(), bugfixIssue19Row[N]{V: initial}, schema)
	if got := form.FieldValue(rx.Untracked(), "v"); got != wantInitial {
		t.Fatalf("initial string: got %q, want %q", got, wantInitial)
	}
	form.SetField("v", input)
	if got := form.Validate(); got != wantValid {
		t.Fatalf("Validate after input %q: got %v, want %v (error %q)", input, got, wantValid, form.FieldError(rx.Untracked(), "v"))
	}
}

func TestBugfixIssue19FieldPredeclaredNumericKinds(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{name: "int8", run: func(t *testing.T) { bugfixIssue19Check[int8](t, 7, "7", "42", true) }},
		{name: "int8/out_of_range", run: func(t *testing.T) { bugfixIssue19Check[int8](t, 7, "7", "200", false) }},
		{name: "int16", run: func(t *testing.T) { bugfixIssue19Check[int16](t, 7, "7", "42", true) }},
		{name: "int32", run: func(t *testing.T) { bugfixIssue19Check[int32](t, 7, "7", "5", true) }},
		{name: "int32/bad_input", run: func(t *testing.T) { bugfixIssue19Check[int32](t, 7, "7", "x", false) }},
		{name: "uint8", run: func(t *testing.T) { bugfixIssue19Check[uint8](t, 7, "7", "5", true) }},
		{name: "uint8/negative_rejected", run: func(t *testing.T) { bugfixIssue19Check[uint8](t, 7, "7", "-1", false) }},
		{name: "uint16", run: func(t *testing.T) { bugfixIssue19Check[uint16](t, 7, "7", "5", true) }},
		{name: "uint32", run: func(t *testing.T) { bugfixIssue19Check[uint32](t, 7, "7", "5", true) }},
		{name: "uintptr", run: func(t *testing.T) { bugfixIssue19Check[uintptr](t, 7, "7", "5", true) }},
		{name: "float32", run: func(t *testing.T) { bugfixIssue19Check[float32](t, 7.5, "7.5", "2.25", true) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, tc.run)
	}
}

type bugfixIssue19Age int
type bugfixIssue19Level uint8
type bugfixIssue19Ratio float32

// bugfixIssue19NamedRow holds named numeric types that Field cannot recognise.
type bugfixIssue19NamedRow struct {
	Age   bugfixIssue19Age
	Level bugfixIssue19Level
	Ratio bugfixIssue19Ratio
}

func TestBugfixIssue19NumberFieldNamedTypes(t *testing.T) {
	schema := validate.NewSchema(
		validate.NumberField("age", func(r bugfixIssue19NamedRow) bugfixIssue19Age { return r.Age },
			validate.Range[bugfixIssue19Age](0, 120, "age range")),
		validate.NumberField("level", func(r bugfixIssue19NamedRow) bugfixIssue19Level { return r.Level },
			validate.Range[bugfixIssue19Level](1, 5, "level range")),
		validate.NumberField("ratio", func(r bugfixIssue19NamedRow) bugfixIssue19Ratio { return r.Ratio },
			validate.Range[bugfixIssue19Ratio](0, 1, "ratio range")),
	)
	initial := bugfixIssue19NamedRow{Age: 30, Level: 2, Ratio: 0.25}
	tests := []struct {
		name      string
		field     string
		input     string
		wantValid bool
		wantErr   string
	}{
		{name: "named int in range", field: "age", input: "41", wantValid: true},
		{name: "named int above range", field: "age", input: "121", wantValid: false, wantErr: "age range"},
		{name: "beyond int64 rejected", field: "age", input: "99999999999999999999", wantValid: false, wantErr: "invalid value"},
		{name: "named uint8 in range", field: "level", input: "5", wantValid: true},
		{name: "named uint8 negative rejected", field: "level", input: "-1", wantValid: false, wantErr: "invalid value"},
		{name: "named uint8 above uint8 max rejected", field: "level", input: "256", wantValid: false, wantErr: "invalid value"},
		{name: "named float32 in range", field: "ratio", input: "0.5", wantValid: true},
		{name: "named float32 overflow rejected", field: "ratio", input: "1e300", wantValid: false, wantErr: "invalid value"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			form := validate.NewForm(context.Background(), initial, schema)
			form.SetField(tc.field, tc.input)
			if got := form.Validate(); got != tc.wantValid {
				t.Fatalf("Validate: got %v, want %v", got, tc.wantValid)
			}
			if got := form.FieldError(rx.Untracked(), tc.field); got != tc.wantErr {
				t.Fatalf("FieldError(%q): got %q, want %q", tc.field, got, tc.wantErr)
			}
		})
	}
	form := validate.NewForm(context.Background(), initial, schema)
	if got := form.FieldValue(rx.Untracked(), "age"); got != "30" {
		t.Fatalf("initial age string: got %q, want %q", got, "30")
	}
	if got := form.FieldValue(rx.Untracked(), "ratio"); got != "0.25" {
		t.Fatalf("initial ratio string: got %q, want %q", got, "0.25")
	}
}
