// Package forms implements Example 03: Typed Forms & Validation using
// GoWebFrameWerks's zero-reflection validate.Schema, validate.Form, two-way
// input bindings, accessible IDs and announcements, head.Title, and css.When
// reactive error styling.
package forms

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// SignupData holds the typed fields for the signup and profile form.
type SignupData struct {
	Name     string
	Email    string
	Password string
	Age      int
	Role     string
	Terms    bool
}

// SignupSchema defines the shared client-and-server validation rules for SignupData.
var SignupSchema = validate.NewSchema[SignupData](
	validate.Field("name", func(d SignupData) string { return d.Name },
		validate.Required("name is required"),
		validate.MinLen(2, "name must be at least 2 characters"),
	),
	validate.Field("email", func(d SignupData) string { return d.Email },
		validate.Required("email is required"),
		validate.Email("enter a valid email address"),
	),
	validate.Field("password", func(d SignupData) string { return d.Password },
		validate.Required("password is required"),
		validate.MinLen(8, "password must be at least 8 characters"),
	),
	validate.Field("age", func(d SignupData) int { return d.Age },
		validate.Range(18, 120, "age must be between 18 and 120"),
	),
	validate.Field("role", func(d SignupData) string { return d.Role },
		validate.Required("role is required"),
	),
	validate.Field("terms", func(d SignupData) bool { return d.Terms },
		validate.Custom(func(accepted bool) string {
			if !accepted {
				return "you must accept the terms"
			}
			return ""
		}),
	),
)

// ServerFieldError is a structural error implementing FieldErrors() map[string]string
// for testing and demonstrating validate.Form.ApplyRPCError without importing rpc.
type ServerFieldError struct {
	Message string
	Fields  map[string]string
}

// Error implements the error interface.
func (e ServerFieldError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "server validation failed"
}

// FieldErrors returns per-field validation errors from the server.
func (e ServerFieldError) FieldErrors() map[string]string {
	return e.Fields
}

var (
	pageStyle = css.Style(
		css.MaxWidth(css.Px(520)),
		css.MarginAuto(),
		css.Padding(css.Px(24)),
		css.FontSans(),
	)
	cardStyle = css.Style(
		css.Bg("#ffffff"),
		css.Border("1px solid #e5e7eb"),
		css.Radius(css.Px(12)),
		css.Padding(css.Px(24)),
		css.Shadow("0 1px 3px rgba(0,0,0,0.08)"),
	)
	headingStyle = css.Style(
		css.FontSize(css.Px(24)),
		css.FontBold(),
		css.Color("#111827"),
		css.RawDecl("margin", "0 0 8px 0"),
	)
	subtitleStyle = css.Style(
		css.FontSize(css.Px(14)),
		css.Color("#4b5563"),
		css.RawDecl("margin", "0 0 20px 0"),
	)
	fieldStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Px(6)),
		css.RawDecl("margin-bottom", "16px"),
	)
	checkboxRowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Px(8)),
		css.RawDecl("margin-bottom", "16px"),
	)
	labelStyle = css.Style(
		css.FontMedium(),
		css.FontSize(css.Px(14)),
		css.Color("#111827"),
	)
	inputStyle = css.Style(
		css.PaddingX(css.Px(12)),
		css.PaddingY(css.Px(8)),
		css.Border("1px solid #d1d5db"),
		css.Radius(css.Px(6)),
		css.FontSize(css.Px(14)),
		css.Outline("none"),
		css.Focus(css.BorderColor("#2563eb")),
	)
	errorTextStyle = css.Style(
		css.Color("#dc2626"),
		css.FontSize(css.Px(13)),
		css.FontMedium(),
		css.RawDecl("margin", "0"),
	)
	actionsStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Px(12)),
		css.RawDecl("margin-top", "8px"),
	)
	submitBtnStyle = css.Style(
		css.Bg("#2563eb"),
		css.Color("#ffffff"),
		css.PaddingX(css.Px(16)),
		css.PaddingY(css.Px(10)),
		css.Radius(css.Px(6)),
		css.Border("none"),
		css.FontSemibold(),
		css.CursorPointer(),
		css.Hover(css.Bg("#1d4ed8")),
	)
	resetBtnStyle = css.Style(
		css.Bg("#f3f4f6"),
		css.Color("#111827"),
		css.PaddingX(css.Px(16)),
		css.PaddingY(css.Px(10)),
		css.Radius(css.Px(6)),
		css.Border("1px solid #d1d5db"),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.Bg("#e5e7eb")),
	)
	statusErrorStyle = css.Style(
		css.RawDecl("margin-top", "16px"),
		css.Padding(css.Px(12)),
		css.Radius(css.Px(6)),
		css.Bg("#fef2f2"),
		css.Color("#991b1b"),
		css.Border("1px solid #fecaca"),
		css.FontMedium(),
	)
)

// SignupForm manages the reactive state and view for the signup/profile form.
type SignupForm struct {
	form        *validate.Form[SignupData]
	nameSig     *rx.Signal[string]
	emailSig    *rx.Signal[string]
	passwordSig *rx.Signal[string]
	ageSig      *rx.Signal[string]
	roleSig     *rx.Signal[string]
	termsSig    *rx.Signal[bool]
	submitted   *rx.Signal[bool]
	statusMsg   *rx.Signal[string]
}

// NewSignupForm creates a new SignupForm bound to ctx's reactive lifecycle.
func NewSignupForm(ctx context.Context) *SignupForm {
	initial := SignupData{Age: 18}
	return &SignupForm{
		form:        validate.NewForm(ctx, initial, SignupSchema),
		nameSig:     rx.NewSignal(initial.Name),
		emailSig:    rx.NewSignal(initial.Email),
		passwordSig: rx.NewSignal(initial.Password),
		ageSig:      rx.NewSignal(strconv.Itoa(initial.Age)),
		roleSig:     rx.NewSignal(initial.Role),
		termsSig:    rx.NewSignal(initial.Terms),
		submitted:   rx.NewSignal(false),
		statusMsg:   rx.NewSignal(""),
	}
}

// Form returns the underlying validate.Form[SignupData].
func (f *SignupForm) Form() *validate.Form[SignupData] {
	return f.form
}

// Data returns a typed SignupData snapshot of the current input signals.
func (f *SignupForm) Data() SignupData {
	age, _ := strconv.Atoi(f.ageSig.Peek())
	return SignupData{
		Name:     f.nameSig.Peek(),
		Email:    f.emailSig.Peek(),
		Password: f.passwordSig.Peek(),
		Age:      age,
		Role:     f.roleSig.Peek(),
		Terms:    f.termsSig.Peek(),
	}
}

func (f *SignupForm) syncAllFields() {
	f.form.SetField("name", f.nameSig.Peek())
	f.form.SetField("email", f.emailSig.Peek())
	f.form.SetField("password", f.passwordSig.Peek())
	f.form.SetField("age", f.ageSig.Peek())
	f.form.SetField("role", f.roleSig.Peek())
	if f.termsSig.Peek() {
		f.form.SetField("terms", "true")
	} else {
		f.form.SetField("terms", "false")
	}
}

// Submit validates the form, simulates a server RPC field-error response for
// "taken@example.com", and announces the outcome to screen readers.
func (f *SignupForm) Submit(ctx context.Context) bool {
	f.syncAllFields()
	for _, field := range []string{"name", "email", "password", "age", "role", "terms"} {
		f.form.TouchField(field)
	}

	if !f.form.Validate() {
		f.submitted.Set(false)
		f.statusMsg.Set("Please fix the validation errors below.")
		a11y.Announce(ctx, "Form has validation errors. Please review the highlighted fields.", a11y.Assertive)
		return false
	}

	if f.emailSig.Peek() == "taken@example.com" {
		rpcErr := ServerFieldError{
			Message: "account conflict",
			Fields: map[string]string{
				"email": "email is already registered",
			},
		}
		f.form.ApplyRPCError(rpcErr)
		f.submitted.Set(false)
		f.statusMsg.Set("Server rejected submission: email is already registered.")
		a11y.Announce(ctx, "Server validation failed: email is already registered.", a11y.Assertive)
		return false
	}

	f.submitted.Set(true)
	f.statusMsg.Set("Profile saved for " + f.nameSig.Peek() + ".")
	a11y.Announce(ctx, "Signup form submitted successfully.", a11y.Polite)
	return true
}

// Reset restores all inputs and validation states to their initial defaults.
func (f *SignupForm) Reset(ctx context.Context) {
	f.nameSig.Set("")
	f.emailSig.Set("")
	f.passwordSig.Set("")
	f.ageSig.Set("18")
	f.roleSig.Set("")
	f.termsSig.Set(false)
	f.form.Reset()
	f.submitted.Set(false)
	f.statusMsg.Set("")
	a11y.Announce(ctx, "Form reset.", a11y.Polite)
}

func (f *SignupForm) hasFieldError(field string) rx.Getter[bool] {
	return func(t *rx.Track) bool {
		return f.form.FieldError(field).Get(t) != ""
	}
}

func (f *SignupForm) fieldInvalidAttr(field string) rx.Getter[string] {
	return func(t *rx.Track) string {
		if f.form.FieldError(field).Get(t) != "" {
			return "true"
		}
		return "false"
	}
}

func (f *SignupForm) renderError(field, errID string) h.Node {
	return h.If(f.hasFieldError(field), func(_ context.Context) h.Node {
		return h.P(
			h.ID(errID),
			h.Role("alert"),
			h.TestID("error-"+field),
			errorTextStyle,
			h.BindText(func(t *rx.Track) string {
				return f.form.FieldError(field).Get(t)
			}),
		)
	})
}

func (f *SignupForm) renderTextField(
	ctx context.Context,
	field, label, inputType, placeholder string,
	sig *rx.Signal[string],
) h.Node {
	inputID := a11y.UseID(ctx, "signup-"+field)
	errID := a11y.UseID(ctx, "signup-"+field+"-err")

	return h.Div(
		fieldStyle,
		h.Label(
			labelStyle,
			h.HtmlFor(inputID),
			h.Text(label),
		),
		h.Input(
			inputStyle,
			css.When(f.hasFieldError(field), css.BorderColor("#dc2626"), css.Bg("#fef2f2")),
			h.ID(inputID),
			h.Name(field),
			h.Type(inputType),
			h.Placeholder(placeholder),
			h.BindValue(sig),
			h.Aria("describedby", errID),
			h.BindAttr("aria-invalid", f.fieldInvalidAttr(field)),
			h.OnInput(func(_ h.Event) {
				f.form.SetField(field, sig.Peek())
				if f.form.FieldTouched(field).Peek() {
					f.form.Validate()
				}
			}),
			h.OnBlur(func(_ h.Event) {
				f.form.SetField(field, sig.Peek())
				f.form.TouchField(field)
				f.form.Validate()
			}),
		),
		f.renderError(field, errID),
	)
}

// View renders the complete signup/profile form and <head> title directive.
func (f *SignupForm) View(ctx context.Context) h.Node {
	nameField := f.renderTextField(ctx, "name", "Full Name", "text", "Ada Lovelace", f.nameSig)
	emailField := f.renderTextField(ctx, "email", "Email Address", "email", "ada@example.com", f.emailSig)
	passwordField := f.renderTextField(ctx, "password", "Password", "password", "Minimum 8 characters", f.passwordSig)
	ageField := f.renderTextField(ctx, "age", "Age", "number", "18", f.ageSig)
	roleID := a11y.UseID(ctx, "signup-role")
	roleErrID := a11y.UseID(ctx, "signup-role-err")
	termsID := a11y.UseID(ctx, "signup-terms")
	termsErrID := a11y.UseID(ctx, "signup-terms-err")

	return h.Main(
		pageStyle,
		head.Title("Typed Forms & Validation | GoWebFrameWerks"),
		h.Section(
			cardStyle,
			h.H1(headingStyle, h.Text("Create Your Profile")),
			h.P(subtitleStyle, h.Text("Shared client/server validation with accessible announcements.")),
			h.Form(
				h.Attr("novalidate", "novalidate"),
				h.TestID("signup-form"),
				h.OnSubmit(func(ev h.Event) {
					ev.PreventDefault()
					f.Submit(ctx)
				}),
				nameField,
				emailField,
				passwordField,
				ageField,
				h.Div(
					fieldStyle,
					h.Label(
						labelStyle,
						h.HtmlFor(roleID),
						h.Text("Role"),
					),
					h.Select(
						inputStyle,
						css.When(f.hasFieldError("role"), css.BorderColor("#dc2626"), css.Bg("#fef2f2")),
						h.ID(roleID),
						h.Name("role"),
						h.BindSelect(f.roleSig),
						h.Aria("describedby", roleErrID),
						h.BindAttr("aria-invalid", f.fieldInvalidAttr("role")),
						h.OnChange(func(_ h.Event) {
							f.form.SetField("role", f.roleSig.Peek())
							f.form.TouchField("role")
							f.form.Validate()
						}),
						h.Option(h.Value(""), h.Text("Select a role...")),
						h.Option(h.Value("developer"), h.Text("Developer")),
						h.Option(h.Value("designer"), h.Text("Designer")),
						h.Option(h.Value("manager"), h.Text("Manager")),
					),
					f.renderError("role", roleErrID),
				),
				h.Div(
					fieldStyle,
					h.Div(
						checkboxRowStyle,
						h.Input(
							h.ID(termsID),
							h.Name("terms"),
							h.Type("checkbox"),
							h.BindChecked(f.termsSig),
							h.Aria("describedby", termsErrID),
							h.BindAttr("aria-invalid", f.fieldInvalidAttr("terms")),
							h.OnChange(func(_ h.Event) {
								if f.termsSig.Peek() {
									f.form.SetField("terms", "true")
								} else {
									f.form.SetField("terms", "false")
								}
								f.form.TouchField("terms")
								f.form.Validate()
							}),
						),
						h.Label(
							labelStyle,
							h.HtmlFor(termsID),
							h.Text("I accept the terms of service"),
						),
					),
					f.renderError("terms", termsErrID),
				),
				h.Div(
					actionsStyle,
					h.Button(
						submitBtnStyle,
						h.Type("submit"),
						h.TestID("submit-btn"),
						h.Text("Create Account"),
					),
					h.Button(
						resetBtnStyle,
						h.Type("button"),
						h.TestID("reset-btn"),
						h.Text("Reset"),
						h.OnClick(func(_ h.Event) {
							f.Reset(ctx)
						}),
					),
				),
				h.If(func(t *rx.Track) bool {
					return f.statusMsg.Get(t) != ""
				}, func(_ context.Context) h.Node {
					return h.Div(
						h.Role("status"),
						h.TestID("form-status"),
						statusErrorStyle,
						css.When(func(t *rx.Track) bool { return f.submitted.Get(t) },
							css.Bg("#ecfdf5"),
							css.Color("#065f46"),
							css.BorderColor("#a7f3d0"),
						),
						h.BindText(func(t *rx.Track) string {
							return f.statusMsg.Get(t)
						}),
					)
				}),
			),
		),
	)
}

// NewApp constructs the shared CSR + SSR *app.App for Example 03.
func NewApp() *app.App {
	mux := router.New()
	mux.Handle("/", router.Page(func(ctx context.Context, _ *router.Context) router.Component {
		return NewSignupForm(ctx)
	}))
	return app.New(mux)
}
