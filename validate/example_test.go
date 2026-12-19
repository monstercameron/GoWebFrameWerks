package validate_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func ExampleNewSchema() {
	type user struct {
		Name  string
		Email string
		Age   int
	}

	schema := validate.NewSchema(
		validate.Field("name", func(u user) string { return u.Name },
			validate.Required("name is required"),
			validate.MinLen(2, "name too short"),
		),
		validate.Field("email", func(u user) string { return u.Email },
			validate.Required("email is required"),
			validate.Email("invalid email"),
		),
		validate.Field("age", func(u user) int { return u.Age },
			validate.Range(18, 120, "must be 18+"),
		),
	)

	errs := schema.Validate(user{Name: "A", Email: "not-an-email", Age: 15})
	fmt.Println(errs["name"])
	fmt.Println(errs["email"])
	fmt.Println(errs["age"])
	// Output:
	// name too short
	// invalid email
	// must be 18+
}

func ExampleNewForm() {
	type signup struct {
		Email string
	}

	schema := validate.NewSchema(
		validate.Field("email", func(s signup) string { return s.Email },
			validate.Required("email is required"),
			validate.Email("invalid email"),
		),
	)

	form := validate.NewForm(context.Background(), signup{}, schema)
	form.SetField("email", "bad")
	fmt.Println(form.Validate(), form.FieldError(rx.Untracked(), "email"))

	form.SetField("email", "ada@example.com")
	fmt.Println(form.Validate(), form.FieldError(rx.Untracked(), "email"))
	// Output:
	// false invalid email
	// true
}
