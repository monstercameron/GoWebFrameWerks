package validate_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type faRow struct{ Name string }

func faSchema() *validate.Schema[faRow] {
	return validate.NewSchema(
		validate.Field("name", func(r faRow) string { return r.Name },
			validate.Required("name required")),
	)
}

func TestFieldArrayMutationsAndErrors(t *testing.T) {
	fa := validate.NewFieldArray([]faRow{{Name: "a"}, {Name: ""}}, faSchema())
	if got := fa.Len(rx.Untracked()); got != 2 {
		t.Fatalf("Len() = %d, want 2", got)
	}

	fa.Append(faRow{Name: ""})
	fa.Remove(0) // drops "a"; rows are now ["", ""]
	if got := fa.Len(rx.Untracked()); got != 2 {
		t.Fatalf("Len() after Append+Remove = %d, want 2", got)
	}
	fa.Set(0, faRow{Name: "x"})
	fa.Update(1, func(r *faRow) { r.Name = "y" })
	fa.Move(0, 1) // rows are now ["y", "x"]
	items := fa.Items(rx.Untracked())
	if len(items) != 2 || items[0].Name != "y" || items[1].Name != "x" {
		t.Fatalf("Items() = %+v, want [y x]", items)
	}

	// Out-of-range mutations must leave the rows untouched and not panic.
	fa.Set(9, faRow{Name: "z"})
	fa.Update(-1, func(r *faRow) { r.Name = "z" })
	fa.Remove(9)
	if got := fa.Len(rx.Untracked()); got != 2 {
		t.Fatalf("Len() after out-of-range ops = %d, want 2", got)
	}
}

func TestFieldArrayValidateAllReportsPerItem(t *testing.T) {
	tests := []struct {
		name       string
		rows       []faRow
		wantValid  bool
		wantErrIdx []int
	}{
		{"all rows valid", []faRow{{Name: "a"}, {Name: "b"}}, true, nil},
		{"one empty row", []faRow{{Name: "a"}, {Name: ""}}, false, []int{1}},
		{"two empty rows", []faRow{{Name: ""}, {Name: ""}}, false, []int{0, 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fa := validate.NewFieldArray(tc.rows, faSchema())
			if got := fa.ValidateAll(); got != tc.wantValid {
				t.Fatalf("ValidateAll() = %v, want %v", got, tc.wantValid)
			}
			errs := fa.Errors(rx.Untracked())
			if len(errs) != len(tc.rows) {
				t.Fatalf("Errors() length = %d, want %d", len(errs), len(tc.rows))
			}
			for i := range tc.rows {
				want := ""
				for _, idx := range tc.wantErrIdx {
					if idx == i {
						want = "name required"
					}
				}
				if got := fa.ItemError(rx.Untracked(), i)["name"]; got != want {
					t.Fatalf("ItemError(%d)[name] = %q, want %q", i, got, want)
				}
			}
		})
	}

	fa := validate.NewFieldArray([]faRow{{Name: ""}}, faSchema())
	fa.ValidateAll()
	if got := fa.ItemError(rx.Untracked(), -1); got != nil {
		t.Fatalf("ItemError(-1) = %v, want nil", got)
	}
	if got := fa.ItemError(rx.Untracked(), 9); got != nil {
		t.Fatalf("ItemError(9) = %v, want nil", got)
	}
	// Errors returns a copy: mutating it must not change the array's state.
	errs := fa.Errors(rx.Untracked())
	errs[0]["name"] = "tampered"
	if got := fa.ItemError(rx.Untracked(), 0)["name"]; got != "name required" {
		t.Fatalf("ItemError after mutating Errors() copy = %q, want name required", got)
	}
}

func TestNilFieldArrayIsSafe(t *testing.T) {
	var fa *validate.FieldArray[faRow]
	if fa.Items(rx.Untracked()) != nil {
		t.Fatal("nil Items() != nil")
	}
	if got := fa.Len(rx.Untracked()); got != 0 {
		t.Fatalf("nil Len() = %d, want 0", got)
	}
	if !fa.ValidateAll() {
		t.Fatal("nil ValidateAll() = false, want true")
	}
	if fa.Errors(rx.Untracked()) != nil || fa.ItemError(rx.Untracked(), 0) != nil {
		t.Fatal("nil Errors/ItemError are not nil")
	}
}
