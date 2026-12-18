---
name: adopt-typed-forms
description: Migrate string-keyed forms and manual signal syncing to validate.NewTypedForm[T], rx.Lens fields, h.BindField, h.FieldError, h.FormSubmit, and rpc.DefineForm/rpc.UseForm.
version: "1.3.0"
---

# Adopt Unified Typed Forms

Use this skill when migrating string-keyed form maps or manually synchronized input signals to GoWebFrameWerks' unified typed form stack.

## When to use

- Forms store field values in `map[string]string` or loosely coupled per-input `*rx.Signal[string]` variables.
- Input wiring duplicates `BindValueTo`, `OnBlur`, `aria-invalid`, `aria-describedby`, and error-span markup on every field.
- Form submission does not guard against duplicate submits, map server field errors back to inputs, or work progressively via HTTP POST before Wasm hydrates.

## Step-by-step workflow

1. Define a typed payload struct (for example `ProfileInput`) shared between client and server.
2. Construct a `*validate.TypedForm[T]` via `validate.NewTypedForm[T](ctx, initial)`.
3. Register each field using an `rx.NewLens` getter/setter and `validate.RegisterField`, passing `validate.FieldRule[V]` validators (such as `validate.Required`, `validate.Email`, `validate.MinLen`).
   - For non-string fields (such as `int`), call `tf.StringAdapter(parse, format)` so the adapted handle satisfies `h.BoundField`.
4. Define the progressive remote form endpoint with `rpc.DefineForm[In, Out](name, opts...)` and wire it in the component with `rpc.UseForm(ctx, proc, buildInput, opts...)`.
5. Replace per-input attribute boilerplate with:
   - `h.BindField(field)` on inputs (IME-safe binding, touch-on-blur, reactive `aria-invalid` and `aria-describedby`).
   - `h.FieldError(field)` for the matching `role="alert"` live-region error message.
   - `h.FormSubmit(pending, onSubmit)` on forms (prevents duplicate submits and sets `aria-busy="true"` while pending).
6. Map server validation errors onto fields with `form.ApplyRPCError(err)` (automatically called by `form.Submit`).
7. Verify with `fw check` and `fw test`.

## Before / after

### Before: string-keyed signals and manual ARIA/submit wiring

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func formBefore(ctx context.Context, submit func(email string)) h.Node {
	email := rx.New("")
	emailErr := rx.New("")
	busy := rx.New(false)

	return h.Form(
		h.OnSubmit(func(e h.Event) {
			e.PreventDefault()
			if email.Peek() == "" {
				emailErr.Set("email is required")
				return
			}
			emailErr.Set("")
			submit(email.Peek())
		}),
		h.Input(
			h.Type("email"),
			h.BindValueTo(email),
		),
		h.Span(h.Role("alert"), h.TextOf(emailErr)),
		h.Button(h.Type("submit"), h.DisabledWhile(busy), h.Text("Save")),
	)
}
```

### After: `validate.NewTypedForm[T]` + `rx.Lens` + `h.BindField` + `rpc.DefineForm` / `rpc.UseForm`

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type ProfileInput struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

type ProfileResult struct {
	Saved bool `json:"saved"`
}

var SaveProfile = rpc.DefineForm[ProfileInput, ProfileResult]("profile.save")

var (
	emailLens = rx.NewLens(
		func(p ProfileInput) string { return p.Email },
		func(p *ProfileInput, v string) { p.Email = v },
	)
	nameLens = rx.NewLens(
		func(p ProfileInput) string { return p.Name },
		func(p *ProfileInput, v string) { p.Name = v },
	)
)

func formAfter(ctx context.Context) h.Node {
	form := validate.NewTypedForm(ctx, ProfileInput{})
	emailField := validate.RegisterField(form, "email", emailLens,
		validate.Required("email is required"),
		validate.Email("enter a valid email"),
	)
	nameField := validate.RegisterField(form, "name", nameLens,
		validate.Required("name is required"),
		validate.MinLen(2, "name must be at least 2 characters"),
	)

	remote := rpc.UseForm(ctx, SaveProfile, func() (ProfileInput, error) {
		return form.Peek(), nil
	}, rpc.OnFormError[ProfileResult](func(err error) {
		form.ApplyRPCError(err)
	}))

	onSubmit := form.Submit(ctx, func(_ context.Context, _ ProfileInput) error {
		remote.Submit()
		return nil
	})

	pending := func(t *rx.Track) bool {
		return form.Submitting().Get(t) || remote.Pending().Get(t)
	}

	return h.Form(
		remote.Attrs(),
		h.FormSubmit(pending, onSubmit),
		h.Label(h.Text("Email")),
		h.Input(h.Type("email"), h.Name("email"), h.BindField(emailField)),
		h.FieldError(emailField),
		h.Label(h.Text("Name")),
		h.Input(h.Type("text"), h.Name("name"), h.BindField(nameField)),
		h.FieldError(nameField),
		h.Button(h.Type("submit"), h.DisabledWhile(pending), h.Text("Save")),
	)
}
```

## Notes on non-string fields

For numeric or custom typed fields, register the typed field and adapt it for `h.BindField` and `h.FieldError`:

```go
package example

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type QtyForm struct {
	Quantity int
}

var qtyLens = rx.NewLens(
	func(q QtyForm) int { return q.Quantity },
	func(q *QtyForm, v int) { q.Quantity = v },
)

func bindQuantity(form *validate.TypedForm[QtyForm]) h.Node {
	qtyField := validate.RegisterField(form, "quantity", qtyLens,
		validate.Range(1, 99, "quantity must be between 1 and 99"),
	)
	qtyText := qtyField.StringAdapter(strconv.Atoi, strconv.Itoa)
	return h.Div(
		h.Input(h.Type("number"), h.Name("quantity"), h.BindField(qtyText)),
		h.FieldError(qtyText),
	)
}
```

## Verification commands

```sh
fw vet
fw test
fw check
```

## References

- [docs/03-html-css-a11y.md](../../docs/03-html-css-a11y.md)
- [docs/05-rpc-grpcws-parallel.md](../../docs/05-rpc-grpcws-parallel.md)
- [validate/typed_form.go](../../validate/typed_form.go)
- [h/bind_field.go](../../h/bind_field.go)
- [rpc/form.go](../../rpc/form.go)
