// Package forms implements Example 03: Typed Forms & Validation using
// GoWebFrameWerks's zero-reflection validate.Schema, validate.Form, two-way
// input bindings, accessible IDs and announcements, head.Title, typed CSS
// design tokens, and anim SpringSignal + Presence feedback.
package forms

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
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
		css.MinHeightScreen(),
		css.Padding(css.Var("--space-lg")),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.FontSans(),
	)

	cardStyle = css.Style(
		css.MaxWidth(css.Px(520)),
		css.MarginAuto(),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-lg")),
		css.Padding(css.Var("--space-lg")),
		css.Shadow("0 1px 3px rgba(15, 23, 42, 0.08)"),
	)

	headerGroupStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)

	headingStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("var(--fg)"),
		css.Margin(css.Zero),
	)

	subtitleStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)

	progressHeaderStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FontSizeXS(),
		css.Color("var(--muted)"),
	)

	progressTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(8)),
		css.Bg("var(--surface-subtle)"),
		css.RadiusFull(),
		css.Overflow("hidden"),
	)

	progressFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Var("--form-progress")),
		css.Bg("var(--accent)"),
		css.RadiusFull(),
	)

	formBodyStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
	)

	fieldStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)

	checkboxRowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
	)

	labelStyle = css.Style(
		css.FontMedium(),
		css.FontSizeSM(),
		css.Color("var(--fg)"),
	)

	inputStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Bg("var(--surface)"),
		css.Color("var(--fg)"),
		css.Border("1px solid var(--border-strong)"),
		css.Radius(css.Var("--radius-sm")),
		css.FontSizeSM(),
		css.Outline("none"),
		css.TransitionAll(),
		css.Focus(css.BorderColor("var(--accent)")),
	)

	errorTextStyle = css.Style(
		css.Color("var(--danger)"),
		css.FontSizeXS(),
		css.FontMedium(),
		css.Margin(css.Zero),
	)

	actionsStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Var("--space-md")),
		css.PaddingTop(css.Var("--space-xs")),
	)

	submitBtnStyle = css.Style(
		css.Bg("var(--accent)"),
		css.Color("var(--accent-fg)"),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--accent)"),
		css.FontSemibold(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--accent-hover)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent-hover)")),
	)

	resetBtnStyle = css.Style(
		css.Bg("var(--surface-subtle)"),
		css.Color("var(--fg)"),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border-strong)"),
		css.FontMedium(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--border)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent)")),
	)

	statusErrorStyle = css.Style(
		css.Padding(css.Var("--space-md")),
		css.Radius(css.Var("--radius-sm")),
		css.Bg("var(--danger-bg)"),
		css.Color("var(--danger)"),
		css.Border("1px solid var(--danger-border)"),
		css.FontMedium(),
		css.FontSizeSM(),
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

func (f *SignupForm) completionPct(t *rx.Track) float64 {
	ready := 0
	if len(strings.TrimSpace(f.nameSig.Get(t))) >= 2 {
		ready++
	}
	if email := strings.TrimSpace(f.emailSig.Get(t)); strings.Contains(email, "@") && strings.Contains(email, ".") {
		ready++
	}
	if len(f.passwordSig.Get(t)) >= 8 {
		ready++
	}
	if age, err := strconv.Atoi(strings.TrimSpace(f.ageSig.Get(t))); err == nil && age >= 18 && age <= 120 {
		ready++
	}
	if strings.TrimSpace(f.roleSig.Get(t)) != "" {
		ready++
	}
	if f.termsSig.Get(t) {
		ready++
	}
	return float64(ready) * 100.0 / 6.0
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
			css.When(f.hasFieldError(field), css.BorderColor("var(--danger)"), css.Bg("var(--danger-bg)")),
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

	completionSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, f.completionPct)
	statusTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(6px)"},
			{"opacity": "1", "transform": "translateY(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px)"},
			{"opacity": "0", "transform": "translateY(6px)"},
		},
		Duration: 200 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	return h.Main(
		pageStyle,
		head.Title("Typed Forms & Validation | GoWebFrameWerks"),
		h.Section(
			cardStyle,
			h.Div(
				headerGroupStyle,
				h.H1(headingStyle, h.Text("Create Your Profile")),
				h.P(subtitleStyle, h.Text("Shared client/server validation with accessible announcements.")),
			),
			h.Div(
				fieldStyle,
				h.Div(
					progressHeaderStyle,
					h.Span(h.Text("Profile completion")),
					h.Span(
						h.TestID("form-progress-label"),
						h.BindText(func(t *rx.Track) string {
							return strconv.Itoa(int(f.completionPct(t))) + "%"
						}),
					),
				),
				h.Div(
					progressTrackStyle,
					h.Div(
						progressFillStyle,
						h.TestID("form-progress-fill"),
						h.Role("progressbar"),
						h.Aria("label", "Form completion"),
						h.Aria("valuemin", "0"),
						h.Aria("valuemax", "100"),
						h.BindAttr("aria-valuenow", func(t *rx.Track) string {
							return strconv.Itoa(int(f.completionPct(t)))
						}),
						css.When(
							func(t *rx.Track) bool { return f.completionPct(t) >= 100 },
							css.Bg("var(--success)"),
						),
						css.BindPercent("--form-progress", completionSpring.Get),
					),
				),
			),
			h.Form(
				formBodyStyle,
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
						css.When(f.hasFieldError("role"), css.BorderColor("var(--danger)"), css.Bg("var(--danger-bg)")),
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
				anim.Presence(
					func(t *rx.Track) bool {
						return f.statusMsg.Get(t) != ""
					},
					statusTransition,
					func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
						return h.Div(
							h.Role("status"),
							h.TestID("form-status"),
							statusErrorStyle,
							css.When(
								func(t *rx.Track) bool { return f.submitted.Get(t) },
								css.Bg("var(--success-bg)"),
								css.Color("var(--success)"),
								css.BorderColor("var(--success-border)"),
							),
							h.BindText(func(t *rx.Track) string {
								return f.statusMsg.Get(t)
							}),
						)
					},
				),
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
	return app.New(
		mux,
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box"), css.Margin(css.Zero)),
			css.RootVars(
				css.VarDecl{Name: "--bg", Value: "#f8fafc"},
				css.VarDecl{Name: "--surface", Value: "#ffffff"},
				css.VarDecl{Name: "--surface-subtle", Value: "#f3f4f6"},
				css.VarDecl{Name: "--border", Value: "#e5e7eb"},
				css.VarDecl{Name: "--border-strong", Value: "#d1d5db"},
				css.VarDecl{Name: "--fg", Value: "#111827"},
				css.VarDecl{Name: "--muted", Value: "#4b5563"},
				css.VarDecl{Name: "--accent", Value: "#2563eb"},
				css.VarDecl{Name: "--accent-hover", Value: "#1d4ed8"},
				css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fef2f2"},
				css.VarDecl{Name: "--danger-border", Value: "#fecaca"},
				css.VarDecl{Name: "--success", Value: "#065f46"},
				css.VarDecl{Name: "--success-bg", Value: "#ecfdf5"},
				css.VarDecl{Name: "--success-border", Value: "#a7f3d0"},
				css.VarDecl{Name: "--space-xs", Value: "0.375rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.5rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
				css.VarDecl{Name: "--radius-sm", Value: "6px"},
				css.VarDecl{Name: "--radius-md", Value: "8px"},
				css.VarDecl{Name: "--radius-lg", Value: "12px"},
			),
			css.Theme(`[data-theme="dark"]`,
				css.VarDecl{Name: "--bg", Value: "#0f172a"},
				css.VarDecl{Name: "--surface", Value: "#1e293b"},
				css.VarDecl{Name: "--surface-subtle", Value: "#334155"},
				css.VarDecl{Name: "--border", Value: "#334155"},
				css.VarDecl{Name: "--border-strong", Value: "#475569"},
				css.VarDecl{Name: "--fg", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#3b82f6"},
				css.VarDecl{Name: "--accent-hover", Value: "#60a5fa"},
				css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
				css.VarDecl{Name: "--danger", Value: "#f87171"},
				css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
				css.VarDecl{Name: "--danger-border", Value: "#7f1d1d"},
				css.VarDecl{Name: "--success", Value: "#34d399"},
				css.VarDecl{Name: "--success-bg", Value: "#064e3b"},
				css.VarDecl{Name: "--success-border", Value: "#065f46"},
			),
		),
	)
}
