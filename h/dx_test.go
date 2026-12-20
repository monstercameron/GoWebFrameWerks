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

func TestDXClickAndSubmit(t *testing.T) {
	if h.Click(nil) != nil {
		t.Fatalf("Click(nil) got non-nil, want nil")
	}
	if h.Submit(nil) != nil {
		t.Fatalf("Submit(nil) got non-nil, want nil")
	}

	var clicked int
	clickItem := h.Click(func() { clicked++ })
	clickHandler, ok := clickItem.(view.EventHandler)
	if !ok {
		t.Fatalf("Click returned %T, want view.EventHandler", clickItem)
	}
	if clickHandler.Event != "click" {
		t.Fatalf("got event %q, want %q", clickHandler.Event, "click")
	}
	if clickHandler.Prevent {
		t.Fatalf("got Prevent=true, want false for Click")
	}
	clickHandler.Fn(view.EventData{})
	if clicked != 1 {
		t.Fatalf("got clicked=%d, want 1", clicked)
	}

	var submitted int
	submitItem := h.Submit(func() { submitted++ })
	submitHandler, ok := submitItem.(view.EventHandler)
	if !ok {
		t.Fatalf("Submit returned %T, want view.EventHandler", submitItem)
	}
	if submitHandler.Event != "submit" {
		t.Fatalf("got event %q, want %q", submitHandler.Event, "submit")
	}
	if !submitHandler.Prevent {
		t.Fatalf("got Prevent=false, want true for Submit")
	}
	submitHandler.Fn(view.EventData{})
	if submitted != 1 {
		t.Fatalf("got submitted=%d, want 1", submitted)
	}
}

func TestDXTextAndElementComposition(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{name: "plain", in: "Increment"},
		{name: "empty", in: ""},
		{name: "special_chars", in: "<hello & world>"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotNode := h.T(tc.in)
			got, ok := gotNode.(view.TextNode)
			if !ok {
				t.Fatalf("T returned %T, want view.TextNode", gotNode)
			}
			if got.Content != tc.in {
				t.Fatalf("got %q, want %q", got.Content, tc.in)
			}
		})
	}

	var clicks, submits int
	form := h.Form(
		h.Submit(func() { submits++ }),
		h.Button(h.Click(func() { clicks++ }), h.T("Increment")),
		h.Button(h.Click(nil), h.T("Disabled")),
	).(*view.ElementNode)

	if form.Tag != "form" || len(form.Items) != 3 {
		t.Fatalf("got form tag=%q items=%d, want form with 3 items", form.Tag, len(form.Items))
	}
	form.Items[0].(view.EventHandler).Fn(view.EventData{})

	btn1 := form.Items[1].(*view.ElementNode)
	if len(btn1.Items) != 2 {
		t.Fatalf("got btn1 items=%d, want 2", len(btn1.Items))
	}
	btn1.Items[0].(view.EventHandler).Fn(view.EventData{})
	if txt := btn1.Items[1].(view.TextNode).Content; txt != "Increment" {
		t.Fatalf("got btn1 text %q, want %q", txt, "Increment")
	}

	// Nil handler from Click(nil) must be compacted out of element items.
	btn2 := form.Items[2].(*view.ElementNode)
	if len(btn2.Items) != 1 {
		t.Fatalf("got btn2 items=%d, want 1 (nil handler compacted)", len(btn2.Items))
	}

	if clicks != 1 || submits != 1 {
		t.Fatalf("got clicks=%d submits=%d, want 1, 1", clicks, submits)
	}
}

type testSignup struct {
	Email string
	Age   int
	Score float64
}

var (
	_ h.BoundField = (*validate.TypedField[testSignup, string])(nil)
	_ h.BoundField = (*validate.StringFieldAdapter[testSignup, int])(nil)
	_ h.BoundField = (*validate.StringFieldAdapter[testSignup, float64])(nil)
)

func TestBindFieldFieldErrorAndTypedFormEndToEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if h.BindField(nil) != nil {
			t.Fatal("BindField(nil) want nil")
		}
		if _, ok := h.FieldError(nil).(view.NoneNode); !ok {
			t.Fatalf("FieldError(nil) got %T, want view.NoneNode", h.FieldError(nil))
		}

		ctx := context.Background()
		emailLens := rx.NewLens(
			func(s testSignup) string { return s.Email },
			func(s *testSignup, v string) { s.Email = v },
		)
		ageLens := rx.NewLens(
			func(s testSignup) int { return s.Age },
			func(s *testSignup, v int) { s.Age = v },
		)
		scoreLens := rx.NewLens(
			func(s testSignup) float64 { return s.Score },
			func(s *testSignup, v float64) { s.Score = v },
		)

		tf := validate.NewTypedForm(ctx, testSignup{Age: 21, Score: 3.5})
		email := validate.RegisterField(tf, "email", emailLens,
			validate.Required("email required"),
			validate.Email("invalid email"),
		)
		age := validate.RegisterField(tf, "age", ageLens,
			validate.Range(18, 120, "invalid age"),
		)
		score := validate.RegisterField(tf, "score", scoreLens,
			validate.Range(0.0, 10.0, "invalid score"),
		)

		var gotSubmitted testSignup
		var submitCount int
		formEl := h.Form(
			h.Submit(tf.Submit(ctx, func(_ context.Context, v testSignup) error {
				submitCount++
				if !tf.IsSubmitting(rx.Untracked()) {
					t.Error("expected Submitting()==true during submit callback")
				}
				gotSubmitted = v
				if v.Email == "taken@example.com" {
					return validate.Errors{"email": "email taken"}
				}
				return nil
			})),
			h.Input(h.Type("email"), h.BindField(email)),
			h.FieldError(email, h.Attr("class", "err-msg")),
			h.Input(h.Type("number"), h.BindField(validate.IntFieldAdapter(age))),
			h.Input(h.Type("text"), h.BindField(validate.FloatFieldAdapter(score))),
		).(*view.ElementNode)

		input := formEl.Items[1].(*view.ElementNode)
		errSpan := formEl.Items[2].(*view.ElementNode)

		var (
			bindVal     view.BindValueItem
			blurHandler view.EventHandler
			ariaInvalid view.DynamicAttr
			ariaDesc    view.DynamicAttr
		)
		for _, it := range input.Items {
			switch x := it.(type) {
			case view.BindValueItem:
				bindVal = x
			case view.EventHandler:
				if x.Event == "blur" {
					blurHandler = x
				}
			case view.DynamicAttr:
				if x.Name == "aria-invalid" {
					ariaInvalid = x
				}
				if x.Name == "aria-describedby" {
					ariaDesc = x
				}
			}
		}

		if bindVal.Read == nil || bindVal.Write == nil || blurHandler.Fn == nil || ariaInvalid.Eval == nil || ariaDesc.Eval == nil {
			t.Fatal("BindField missing expected bindings on input element")
		}

		// Verify FieldError element structure.
		var errID, errRole, errClass string
		var errText *view.BindTextNode
		for _, it := range errSpan.Items {
			switch x := it.(type) {
			case view.Attr:
				switch x.Name {
				case "id":
					errID = x.Value
				case "role":
					errRole = x.Value
				case "class":
					errClass = x.Value
				}
			case *view.BindTextNode:
				errText = x
			}
		}
		if errSpan.Tag != "span" || errID != "fw-err-email" || errRole != "alert" || errClass != "err-msg" || errText == nil {
			t.Fatalf("unexpected FieldError span: tag=%q id=%q role=%q class=%q text=%v", errSpan.Tag, errID, errRole, errClass, errText)
		}

		// Initially untouched and no error.
		if got := ariaInvalid.Eval(rx.Untracked()); got != "" {
			t.Fatalf("initial aria-invalid = %q, want empty", got)
		}
		if got := ariaDesc.Eval(rx.Untracked()); got != "" {
			t.Fatalf("initial aria-describedby = %q, want empty", got)
		}
		if got := errText.Eval(rx.Untracked()); got != "" {
			t.Fatalf("initial FieldError text = %q, want empty", got)
		}

		// Blur empty required field -> touched + error + ARIA wired.
		blurHandler.Fn(view.EventData{})
		if got := ariaInvalid.Eval(rx.Untracked()); got != "true" {
			t.Fatalf("aria-invalid after blur = %q, want %q", got, "true")
		}
		if got := ariaDesc.Eval(rx.Untracked()); got != "fw-err-email" {
			t.Fatalf("aria-describedby after blur = %q, want %q", got, "fw-err-email")
		}
		if got := errText.Eval(rx.Untracked()); got != "email required" {
			t.Fatalf("FieldError text after blur = %q, want %q", got, "email required")
		}

		// Typing valid email via BindValueItem clears error and updates Dirty() + Store.
		bindVal.Write("taken@example.com")
		if !tf.IsDirty(rx.Untracked()) {
			t.Fatal("Dirty() = false after input write, want true")
		}
		if got := bindVal.Read(rx.Untracked()); got != "taken@example.com" {
			t.Fatalf("BindValueItem Read = %q, want %q", got, "taken@example.com")
		}
		if got := ariaInvalid.Eval(rx.Untracked()); got != "" {
			t.Fatalf("aria-invalid after fix = %q, want empty", got)
		}
		if got := ariaDesc.Eval(rx.Untracked()); got != "" {
			t.Fatalf("aria-describedby after fix = %q, want empty", got)
		}

		// Submit triggers RPC error mapping onto email field.
		formEl.Items[0].(view.EventHandler).Fn(view.EventData{})
		synctest.Wait()
		if submitCount != 1 {
			t.Fatalf("submitCount = %d, want 1", submitCount)
		}
		if gotSubmitted.Email != "taken@example.com" || gotSubmitted.Age != 21 || gotSubmitted.Score != 3.5 {
			t.Fatalf("gotSubmitted = %+v", gotSubmitted)
		}
		if tf.IsSubmitting(rx.Untracked()) {
			t.Fatal("Submitting() = true after submit returned, want false")
		}
		if got := errText.Eval(rx.Untracked()); got != "email taken" {
			t.Fatalf("FieldError text after RPC error = %q, want %q", got, "email taken")
		}
		if got := ariaInvalid.Eval(rx.Untracked()); got != "true" {
			t.Fatalf("aria-invalid after RPC error = %q, want %q", got, "true")
		}
		if got := ariaDesc.Eval(rx.Untracked()); got != "fw-err-email" {
			t.Fatalf("aria-describedby after RPC error = %q, want %q", got, "fw-err-email")
		}
	})
}

func TestDXTextFieldTextForEachAndEach(t *testing.T) {
	// Text
	msg := rx.New("hello")
	tn := h.Text(func(t *rx.Track) string { return msg.Get(t) }).(*view.BindTextNode)
	if got := tn.Eval(rx.Untracked()); got != "hello" {
		t.Fatalf("Text() = %q, want %q", got, "hello")
	}

	// Text over a projection of one field
	type user struct{ Name string }
	u := rx.New(user{Name: "Alice"})
	ft := h.Text(rx.View(u.Get, func(x user) string { return x.Name })).(*view.BindTextNode)
	if got := ft.Eval(rx.Untracked()); got != "Alice" {
		t.Fatalf("Text(View) got %q, want %q", got, "Alice")
	}
	u.Set(user{Name: "Bob"})
	if got := ft.Eval(rx.Untracked()); got != "Bob" {
		t.Fatalf("Text(View) after update got %q, want %q", got, "Bob")
	}

	// ForEach
	if _, ok := h.ForEach[int, string](nil, func(context.Context, rx.Read[string]) h.Node { return h.None() }).(view.NoneNode); !ok {
		t.Fatal("ForEach(nil, ...) want view.NoneNode")
	}
	kl := rx.NewKeyedList([]string{"one", "two"}, func(s string) string { return s })
	fe := h.ForEach(kl, func(_ context.Context, item rx.Read[string]) h.Node {
		return h.Text(item.Get)
	}).(*view.ForNode)
	rows := fe.Rows(rx.Untracked())
	if len(rows) != 2 || rows[0].Key != "one" || rows[1].Key != "two" {
		t.Fatalf("ForEach rows = %+v, want keys one, two", rows)
	}
	r0 := rows[0].Render(context.Background()).(*view.BindTextNode)
	if got := r0.Eval(rx.Untracked()); got != "one" {
		t.Fatalf("ForEach row 0 text = %q, want %q", got, "one")
	}

	// Each
	if _, ok := h.ForValues[string](nil, func(context.Context, string) h.Node { return h.None() }).(view.NoneNode); !ok {
		t.Fatal("ForValues(nil, ...) want view.NoneNode")
	}
	items := rx.NewEqual([]string{"a", "b"}, nil)
	eachNode := h.ForValues(items.Get, func(_ context.Context, s string) h.Node {
		return h.T(s)
	}).(*view.ForNode)
	firstRows := eachNode.Rows(rx.Untracked())
	if len(firstRows) != 2 {
		t.Fatalf("Each len = %d, want 2", len(firstRows))
	}
	if got := firstRows[0].Render(context.Background()).(view.TextNode).Content; got != "a" {
		t.Fatalf("Each row 0 = %q, want %q", got, "a")
	}
	if got := firstRows[1].Render(context.Background()).(view.TextNode).Content; got != "b" {
		t.Fatalf("Each row 1 = %q, want %q", got, "b")
	}

	// Updating slice yields new generation keys so changed items re-render.
	items.Set([]string{"c", "b"})
	secondRows := eachNode.Rows(rx.Untracked())
	if len(secondRows) != 2 {
		t.Fatalf("Each second len = %d, want 2", len(secondRows))
	}
	if secondRows[0].Key == firstRows[0].Key {
		t.Fatalf("Each keys did not advance across updates: %q == %q", secondRows[0].Key, firstRows[0].Key)
	}
	if got := secondRows[0].Render(context.Background()).(view.TextNode).Content; got != "c" {
		t.Fatalf("Each updated row 0 = %q, want %q", got, "c")
	}
}
