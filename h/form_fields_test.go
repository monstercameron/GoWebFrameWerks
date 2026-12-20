package h_test

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type fieldsForm struct {
	Email string
	Age   int
	Score float64
}

func elementOf(t *testing.T, n h.Node) *view.ElementNode {
	t.Helper()
	el, ok := n.(*view.ElementNode)
	if !ok {
		t.Fatalf("got %T, want *view.ElementNode", n)
	}
	return el
}

func attrValues(el *view.ElementNode, name string) []string {
	var out []string
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == name {
			out = append(out, a.Value)
		}
	}
	return out
}

func TestDataValueFormatsScalars(t *testing.T) {
	tests := []struct {
		name string
		item h.Item
		key  string
		want string
	}{
		{"string", h.DataValue("data-s", "x y"), "data-s", "x y"},
		{"bool true", h.DataValue("data-b", true), "data-b", "true"},
		{"bool false", h.DataValue("data-b", false), "data-b", "false"},
		{"int negative", h.DataValue("data-i", -42), "data-i", "-42"},
		{"uint8 max", h.DataValue("data-u", uint8(255)), "data-u", "255"},
		{"float64", h.DataValue("data-f", 2.5), "data-f", "2.5"},
		{"float32 shortest", h.DataValue("data-f32", float32(0.1)), "data-f32", "0.1"},
		{"Data string unchanged", h.Data("data-d", "v"), "data-d", "v"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			el := elementOf(t, h.Div(tc.item))
			got := attrValues(el, tc.key)
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestButtonAndSubmitButtonDefaultType(t *testing.T) {
	tests := []struct {
		name string
		node h.Node
		want []string
	}{
		{"Button sets no type", h.Button(), nil},
		{"Button keeps explicit submit", h.Button(h.Type("submit")), []string{"submit"}},
		{"SubmitButton defaults to submit", h.SubmitButton(), []string{"submit"}},
		{"SubmitButton keeps explicit button", h.SubmitButton(h.Type("button")), []string{"button"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			el := elementOf(t, tc.node)
			got := attrValues(el, "type")
			if len(got) != len(tc.want) || (len(got) == 1 && got[0] != tc.want[0]) {
				t.Fatalf("got type %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBindIntAndFloatFieldWriteWithoutAdapter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if h.BindIntField(nil) != nil {
			t.Fatal("BindIntField(nil) got non-nil, want nil")
		}
		if h.BindFloatField(nil) != nil {
			t.Fatal("BindFloatField(nil) got non-nil, want nil")
		}

		ctx := context.Background()
		tf := validate.NewTypedForm(ctx, fieldsForm{Age: 21, Score: 3.5})
		age := validate.RegisterField(tf, "age", rx.NewLens(
			func(s fieldsForm) int { return s.Age },
			func(s *fieldsForm, v int) { s.Age = v },
		), validate.Range(18, 120, "invalid age"))
		score := validate.RegisterField(tf, "score", rx.NewLens(
			func(s fieldsForm) float64 { return s.Score },
			func(s *fieldsForm, v float64) { s.Score = v },
		), validate.Range(0.0, 10.0, "invalid score"))

		ageInput := elementOf(t, h.Input(h.BindIntField(age)))
		scoreInput := elementOf(t, h.Input(h.BindFloatField(score)))

		ageBind := findBind(t, ageInput)
		ageBind.Write("42")
		if got := age.Peek(); got != 42 {
			t.Fatalf("int field got %d, want 42", got)
		}
		ageBind.Write("not a number")
		if got := age.Peek(); got != 42 {
			t.Fatalf("int field after invalid input got %d, want 42 (unchanged)", got)
		}

		scoreBind := findBind(t, scoreInput)
		scoreBind.Write("7.5")
		if got := score.Peek(); got != 7.5 {
			t.Fatalf("float field got %v, want 7.5", got)
		}
		scoreBind.Write("NaN")
		if got := score.Peek(); got != 7.5 {
			t.Fatalf("float field after NaN got %v, want 7.5 (unchanged)", got)
		}

		blur := findBlur(t, ageInput)
		blur.Fn(view.EventData{})
		if !age.IsTouched(rx.Untracked()) {
			t.Fatal("blur did not mark int field touched")
		}
	})
}

func findBind(t *testing.T, el *view.ElementNode) view.BindValueItem {
	t.Helper()
	for _, it := range el.Items {
		if b, ok := it.(view.BindValueItem); ok {
			return b
		}
	}
	t.Fatal("no BindValueItem on input")
	return view.BindValueItem{}
}

func findBlur(t *testing.T, el *view.ElementNode) view.EventHandler {
	t.Helper()
	for _, it := range el.Items {
		if e, ok := it.(view.EventHandler); ok && e.Event == "blur" {
			return e
		}
	}
	t.Fatal("no blur handler on input")
	return view.EventHandler{}
}

func TestFieldGroupWiresLabelControlDescriptionAndError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if _, ok := h.FieldGroup(nil, "x", "L", h.Input(), "").(view.NoneNode); !ok {
			t.Fatal("FieldGroup(nil) want view.NoneNode")
		}
	})

	tests := []struct {
		name        string
		description string
		wantItems   int
	}{
		{"with description", "We never share it", 4},
		{"without description", "", 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tf := validate.NewTypedForm(context.Background(), fieldsForm{})
				email := validate.RegisterField(tf, "email", rx.NewLens(
					func(s fieldsForm) string { return s.Email },
					func(s *fieldsForm, v string) { s.Email = v },
				), validate.Required("email required"))

				group := elementOf(t, h.FieldGroup(email, "email-input", "Email",
					h.Input(h.ID("email-input"), h.BindField(email)), tc.description))
				if group.Tag != "div" || len(group.Items) != tc.wantItems {
					t.Fatalf("got tag %q with %d items, want div with %d", group.Tag, len(group.Items), tc.wantItems)
				}
				label := elementOf(t, group.Items[0].(h.Node))
				if label.Tag != "label" {
					t.Fatalf("got tag %q, want label", label.Tag)
				}
				if got := attrValues(label, "for"); len(got) != 1 || got[0] != "email-input" {
					t.Fatalf("label for got %q, want [email-input]", got)
				}
				errEl := elementOf(t, group.Items[len(group.Items)-1].(h.Node))
				if got := attrValues(errEl, "id"); len(got) != 1 || got[0] != email.ErrorID() {
					t.Fatalf("error id got %q, want [%s]", got, email.ErrorID())
				}
			})
		})
	}
}

func TestFieldGroupAcceptsNumericFields(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tf := validate.NewTypedForm(context.Background(), fieldsForm{})
		age := validate.RegisterField(tf, "age", rx.NewLens(
			func(s fieldsForm) int { return s.Age },
			func(s *fieldsForm, v int) { s.Age = v },
		), validate.Range(18, 120, "invalid age"))
		score := validate.RegisterField(tf, "score", rx.NewLens(
			func(s fieldsForm) float64 { return s.Score },
			func(s *fieldsForm, v float64) { s.Score = v },
		), validate.Range(0.0, 10.0, "invalid score"))
		cases := []struct {
			name  string
			id    string
			field h.FieldState
			input h.Node
		}{
			{"int", "age-input", age, h.Input(h.ID("age-input"), h.BindIntField(age))},
			{"float", "score-input", score, h.Input(h.ID("score-input"), h.BindFloatField(score))},
		}
		for _, tc := range cases {
			id := tc.id
			group := elementOf(t, h.FieldGroupOf(tc.field, id, "Label", tc.input, "Description"))
			label := elementOf(t, group.Items[0].(h.Node))
			if got := attrValues(label, "for"); len(got) != 1 || got[0] != id {
				t.Fatalf("label for got %q, want [%s]", got, id)
			}
			desc := elementOf(t, group.Items[2].(h.Node))
			if got := attrValues(desc, "id"); len(got) != 1 || got[0] != id+"-description" {
				t.Fatalf("description id got %q, want [%s-description]", got, id)
			}
			errEl := elementOf(t, group.Items[3].(h.Node))
			if got := attrValues(errEl, "id"); len(got) != 1 || got[0] != tc.field.ErrorID() {
				t.Fatalf("error id got %q, want [%s]", got, tc.field.ErrorID())
			}
		}
	})
}
