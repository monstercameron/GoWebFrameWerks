package main

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

// -----------------------------------------------------------------------------
// Demo 01: Minimal Reactive Counter + Spring Meter + Presence Milestone
// -----------------------------------------------------------------------------

var (
	d1HeroNumStyle = css.Style(
		css.FontMono(),
		css.FontBold(),
		css.FontSize(css.Rem(3.5)),
		css.Color(tokCyanHi),
		css.LineHeight("1.1"),
	)
	d1StatBoxStyle = css.Style(
		css.Bg(tokBg),
		css.Border("1px solid "+tokBorder),
		css.Radius(css.Var("--fw-radius-md")),
		css.Padding(css.Rem(0.85)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-xs")),
	)
	d1MeterFillStyle = css.Style(
		meterFillBaseStyle,
		css.Width(css.Length("var(--site-d1-pct, 0%)")),
	)
)

func renderDemo01Counter(ctx context.Context) h.Node {
	count := rx.New(0)
	step := rx.New(1)
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})
	parity := rx.NewMemo(ctx, func(t *rx.Track) string {
		v := count.Get(t)
		sign := "zero"
		if v > 0 {
			sign = "positive"
		} else if v < 0 {
			sign = "negative"
		}
		if v%2 == 0 {
			return "even · " + sign
		}
		return "odd · " + sign
	})

	countSpring := anim.NewSpringSignal(ctx, anim.SpringBouncy, func(t *rx.Track) float64 {
		mag := math.Abs(float64(count.Get(t))) * 4.0
		if mag > 100 {
			return 100
		}
		return mag
	})

	steps := []int{1, 5, 10, 25}
	stepBtns := make([]h.Item, 0, len(steps))
	for _, s := range steps {
		sv := s
		stepBtns = append(stepBtns, h.Button(
			btnSmallStyle,
			h.Type("button"),
			css.When(func(t *rx.Track) bool { return step.Get(t) == sv },
				css.Bg(tokCyan), css.Color(tokCyanInk), css.BorderColor(tokCyanHi),
			),
			h.Click(func() { step.Set(sv) }),
			h.T("±"+strconv.Itoa(sv)),
		))
	}

	return h.Div(
		colStackStyle,
		h.Div(
			surfacePanelStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.Div(
					colTightStyle,
					h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("rx.Signal[int]")),
					h.Div(
						rowWrapStyle,
						h.Div(d1HeroNumStyle, h.TestID("demo01-count"), h.BindInt(count.Get)),
						anim.Presence(
							func(t *rx.Track) bool { return count.Get(t) != 0 },
							sitePillTrans,
							func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
								return h.Span(
									badgeEmeraldStyle,
									css.When(func(t *rx.Track) bool { return count.Get(t) < 0 },
										css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber),
									),
									h.BindText(func(t *rx.Track) string {
										v := count.Get(t)
										label := "Non-Zero Active"
										if v >= 25 {
											label = "Milestone 25+!"
										} else if v >= 10 {
											label = "Milestone 10+"
										} else if v <= -10 {
											label = "Sub-Zero -10"
										}
										return label + " · " + phase.Get(t).String()
									}),
								)
							},
						),
					),
				),
				h.Div(
					rowWrapStyle,
					h.Button(
						btnSecondaryStyle,
						h.Type("button"),
						h.TestID("demo01-dec"),
						h.Click(func() {
							delta := step.Peek()
							count.Update(func(n int) int { return n - delta })
						}),
						h.BindText(func(t *rx.Track) string { return "-" + strconv.Itoa(step.Get(t)) }),
					),
					h.Button(
						btnSecondaryStyle,
						h.Type("button"),
						h.TestID("demo01-reset"),
						h.Click(func() { count.Set(0) }),
						h.T("Reset"),
					),
					h.Button(
						btnPrimaryStyle,
						h.Type("button"),
						h.TestID("demo01-inc"),
						h.Click(func() {
							delta := step.Peek()
							count.Update(func(n int) int { return n + delta })
						}),
						h.BindText(func(t *rx.Track) string { return "+" + strconv.Itoa(step.Get(t)) }),
					),
				),
			),
			h.Div(
				colTightStyle,
				h.Div(
					rowBetweenStyle,
					h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.T("anim.NewSpringSignal Magnitude Meter (css.BindPercent)")),
					h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
						return strconv.Itoa(int(math.Round(countSpring.Get(t)))) + "%"
					})),
				),
				h.Div(
					meterTrackStyle,
					h.Div(
						d1MeterFillStyle,
						h.Role("progressbar"),
						h.Aria("label", "Counter magnitude spring meter"),
						css.BindPercent("--site-d1-pct", countSpring.Get),
					),
				),
			),
		),
		h.Div(
			grid3Style,
			h.Div(
				d1StatBoxStyle,
				h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T("rx.Memo Doubled")),
				h.Span(css.Style(css.FontMono(), css.FontSizeXL(), css.FontBold(), css.Color(tokFg)), h.TestID("demo01-doubled"), h.BindInt(doubled.Get)),
			),
			h.Div(
				d1StatBoxStyle,
				h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T("rx.Memo Parity")),
				h.Span(css.Style(css.FontMono(), css.FontSizeBase(), css.FontSemibold(), css.Color(tokEmeraldHi)), h.BindText(parity.Get)),
			),
			h.Div(
				d1StatBoxStyle,
				h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T("Step Granularity")),
				h.Div(rowWrapStyle, h.Fragment(stepBtns...)),
			),
		),
	)
}

// -----------------------------------------------------------------------------
// Demo 02: Todo List + 7-Layer Typed CSS + anim.ForFLIP + anim.Presence
// -----------------------------------------------------------------------------

type demoTodoFilter uint8

const (
	demoFilterAll demoTodoFilter = iota
	demoFilterActive
	demoFilterCompleted
)

func (f demoTodoFilter) String() string {
	switch f {
	case demoFilterActive:
		return "Active"
	case demoFilterCompleted:
		return "Completed"
	default:
		return "All"
	}
}

type demoTodoItem struct {
	ID        int
	Title     string
	Completed bool
}

var (
	d2FillStyle = css.Style(
		meterFillBaseStyle,
		css.Width(css.Length("var(--site-todo-pct, 0%)")),
	)
	d2ListStyle = css.Style(
		css.ListStyle("none"),
		css.Padding(css.Zero),
		css.Margin(css.Zero),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-sm")),
		css.Position("relative"),
	)
	d2RowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Var("--fw-space-sm")),
		css.PaddingX(css.Rem(0.85)),
		css.PaddingY(css.Var("--fw-space-sm")),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokBg),
		css.Border("1px solid "+tokBorder),
	)
)

func renderDemo02Todo(ctx context.Context) h.Node {
	var nextID atomic.Int64
	nextID.Store(4)

	initialItems := []demoTodoItem{
		{ID: 1, Title: "Compile GoWebFrameWerks to pure Wasm", Completed: true},
		{ID: 2, Title: "Style with CSS design tokens & css.When", Completed: true},
		{ID: 3, Title: "Animate reorders & removals with anim.ForFLIP", Completed: false},
		{ID: 4, Title: "Drive progress bar via spring css.BindPercent", Completed: false},
	}

	items := rx.NewKeyedList(initialItems, func(it demoTodoItem) int { return it.ID })
	visibleItems := rx.NewKeyedList(initialItems, func(it demoTodoItem) int { return it.ID })

	filter := rx.New(demoFilterAll)
	filterSel := rx.NewSelector(ctx, filter.Get)
	draft := rx.New("")

	total := rx.NewMemo(ctx, func(t *rx.Track) int { return items.Len(t) })
	remaining := rx.NewMemo(ctx, func(t *rx.Track) int {
		n := 0
		for _, it := range items.All(t) {
			if !it.Completed {
				n++
			}
		}
		return n
	})
	completed := rx.NewMemo(ctx, func(t *rx.Track) int {
		return total.Get(t) - remaining.Get(t)
	})
	progressPct := rx.NewMemo(ctx, func(t *rx.Track) float64 {
		tot := total.Get(t)
		if tot == 0 {
			return 0
		}
		return float64(completed.Get(t)) * 100.0 / float64(tot)
	})
	progressSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, progressPct.Get)

	rx.Watch(ctx, func(t *rx.Track) {
		all := items.All(t)
		fAll := filterSel.Is(t, demoFilterAll)
		fActive := filterSel.Is(t, demoFilterActive)
		out := make([]demoTodoItem, 0, len(all))
		for _, it := range all {
			if fAll || (fActive && !it.Completed) || (!fActive && !fAll && it.Completed) {
				out = append(out, it)
			}
		}
		visibleItems.SetAll(out)
	})

	addDraft := func() {
		title := strings.TrimSpace(draft.Peek())
		if title == "" {
			return
		}
		id := int(nextID.Add(1))
		items.Append(demoTodoItem{ID: id, Title: title, Completed: false})
		draft.Set("")
	}

	inputID := a11y.UseID(ctx, "site-todo-input")

	filterTab := func(f demoTodoFilter) h.Node {
		return h.Button(
			btnSmallStyle,
			h.Type("button"),
			h.Role("tab"),
			css.When(
				func(t *rx.Track) bool { return filterSel.Is(t, f) },
				css.Bg(tokCyan), css.Color(tokCyanInk), css.BorderColor(tokCyanHi),
			),
			h.Click(func() { filter.Set(f) }),
			h.T(f.String()),
		)
	}

	return h.Div(
		colStackStyle,
		h.Div(
			rowBetweenStyle,
			h.Span(css.Style(css.FontSizeSM(), css.Color(tokFgSoft)), h.BindText(func(t *rx.Track) string {
				return strconv.Itoa(completed.Get(t)) + " of " + strconv.Itoa(total.Get(t)) + " completed (" + strconv.Itoa(int(math.Round(progressPct.Get(t)))) + "%)"
			})),
			h.Span(badgeEmeraldStyle, h.BindText(func(t *rx.Track) string {
				rem := remaining.Get(t)
				if rem == 1 {
					return "1 item left"
				}
				return strconv.Itoa(rem) + " items left"
			})),
		),
		h.Div(
			meterTrackStyle,
			h.Div(
				d2FillStyle,
				h.Role("progressbar"),
				h.Aria("label", "Todo completion progress"),
				css.BindPercent("--site-todo-pct", progressSpring.Get),
			),
		),
		anim.Presence(
			func(t *rx.Track) bool {
				return total.Get(t) == 0 || remaining.Get(t) == 0
			},
			siteBannerTrans,
			func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerEmeraldStyle,
					rowBetweenStyle,
					h.Span(h.BindText(func(t *rx.Track) string {
						if total.Get(t) == 0 {
							return "Queue empty — add a task below to animate it in via anim.ForFLIP."
						}
						return "All tasks completed! 100% done."
					})),
					h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
						return "presence: " + phase.Get(t).String()
					})),
				)
			},
		),
		h.Form(
			css.Style(css.DisplayFlex(), css.Gap(css.Var("--fw-space-sm"))),
			h.OnSubmit(func(ev h.Event) {
				ev.PreventDefault()
				addDraft()
			}),
			h.Label(css.Style(css.SROnly()), h.HtmlFor(inputID), h.T("Add task")),
			h.Input(
				inputDarkStyle,
				h.ID(inputID),
				h.Type("text"),
				h.Placeholder("Add a task and press Enter..."),
				h.BindValue(draft),
			),
			h.Button(btnPrimaryStyle, h.Type("submit"), h.T("Add")),
		),
		h.Div(
			rowBetweenStyle,
			h.Div(
				rowWrapStyle,
				h.Role("tablist"),
				filterTab(demoFilterAll),
				filterTab(demoFilterActive),
				filterTab(demoFilterCompleted),
			),
			h.Div(
				rowWrapStyle,
				h.Button(
					btnSmallStyle,
					h.Type("button"),
					h.Click(func() {
						cur := items.PeekAll()
						for i, j := 0, len(cur)-1; i < j; i, j = i+1, j-1 {
							cur[i], cur[j] = cur[j], cur[i]
						}
						items.SetAll(cur)
					}),
					h.T("Reverse FLIP"),
				),
				h.If(func(t *rx.Track) bool { return completed.Get(t) > 0 }, func(_ context.Context) h.Node {
					return h.Button(
						btnSmallStyle,
						h.Type("button"),
						h.Click(func() {
							all := items.PeekAll()
							keep := make([]demoTodoItem, 0, len(all))
							for _, it := range all {
								if !it.Completed {
									keep = append(keep, it)
								}
							}
							items.SetAll(keep)
						}),
						h.T("Clear Completed"),
					)
				}),
			),
		),
		h.Ul(
			d2ListStyle,
			anim.ForFLIP(visibleItems, siteFlipOpts, func(rowCtx context.Context, item rx.Read[demoTodoItem], _ rx.Read[int]) h.Node {
				initVal := item.Peek()
				id := initVal.ID
				chkID := a11y.UseID(rowCtx, "todo-chk")
				checked := rx.New(initVal.Completed)
				rx.Watch(rowCtx, func(t *rx.Track) {
					checked.Set(item.Get(t).Completed)
				})
				return h.Li(
					d2RowStyle,
					css.When(func(t *rx.Track) bool { return item.Get(t).Completed }, css.Bg(tokSurfaceAlt)),
					h.Label(
						css.Style(css.DisplayFlex(), css.ItemsCenter(), css.Gap(css.Var("--fw-space-sm")), css.Flex1(), css.CursorPointer()),
						h.HtmlFor(chkID),
						h.Input(
							h.ID(chkID),
							h.Type("checkbox"),
							h.BindChecked(checked),
							h.OnChange(func(ev h.Event) {
								items.UpdateKey(id, func(it *demoTodoItem) { it.Completed = ev.Checked() })
							}),
						),
						h.Span(
							css.Style(css.FontSizeSM(), css.Color(tokFg)),
							css.When(func(t *rx.Track) bool { return item.Get(t).Completed },
								css.TextDecoration("line-through"),
								css.Color(tokMuted),
							),
							h.BindText(func(t *rx.Track) string { return item.Get(t).Title }),
						),
					),
					h.Button(
						btnDangerStyle,
						h.Type("button"),
						h.Click(func() { items.RemoveKey(id) }),
						h.T("Remove"),
					),
				)
			}),
		),
	)
}

// -----------------------------------------------------------------------------
// Demo 03: Typed Forms, Validation & Server 422 + Spring Completion + Presence
// -----------------------------------------------------------------------------

type demoSignupData struct {
	Name     string
	Email    string
	Password string
	Age      int
	Role     string
	Terms    bool
}

var demoSignupSchema = validate.NewSchema[demoSignupData](
	validate.Field("name", func(d demoSignupData) string { return d.Name },
		validate.Required("name is required"),
		validate.MinLen(2, "name must be at least 2 characters"),
	),
	validate.Field("email", func(d demoSignupData) string { return d.Email },
		validate.Required("email is required"),
		validate.Email("enter a valid email address"),
	),
	validate.Field("password", func(d demoSignupData) string { return d.Password },
		validate.Required("password is required"),
		validate.MinLen(8, "password must be at least 8 characters"),
	),
	validate.Field("age", func(d demoSignupData) int { return d.Age },
		validate.Range(18, 120, "age must be between 18 and 120"),
	),
	validate.Field("role", func(d demoSignupData) string { return d.Role },
		validate.Required("select a role"),
	),
	validate.Field("terms", func(d demoSignupData) bool { return d.Terms },
		validate.Custom(func(accepted bool) string {
			if !accepted {
				return "you must accept the terms of service"
			}
			return ""
		}),
	),
)

type demoServer422Error struct {
	msg    string
	fields map[string]string
}

func (e demoServer422Error) Error() string                  { return e.msg }
func (e demoServer422Error) FieldErrors() map[string]string { return e.fields }

var d3MeterFillStyle = css.Style(
	meterFillBaseStyle,
	css.Width(css.Length("var(--site-form-pct, 0%)")),
)

func renderDemo03Forms(ctx context.Context) h.Node {
	initial := demoSignupData{Age: 24}
	form := validate.NewForm(ctx, initial, demoSignupSchema)

	nameSig := rx.New("")
	emailSig := rx.New("")
	passSig := rx.New("")
	ageSig := rx.New("24")
	roleSig := rx.New("")
	termsSig := rx.New(false)
	submitted := rx.New(false)
	statusMsg := rx.New("")
	a11yLog := rx.New("Screen-reader live region ready.")

	completionPct := rx.NewMemo(ctx, func(t *rx.Track) float64 {
		done := 0
		if len(strings.TrimSpace(nameSig.Get(t))) >= 2 {
			done++
		}
		if strings.Contains(strings.TrimSpace(emailSig.Get(t)), "@") {
			done++
		}
		if len(passSig.Get(t)) >= 8 {
			done++
		}
		if age, err := strconv.Atoi(strings.TrimSpace(ageSig.Get(t))); err == nil && age >= 18 && age <= 120 {
			done++
		}
		if roleSig.Get(t) != "" {
			done++
		}
		if termsSig.Get(t) {
			done++
		}
		return float64(done) * 100.0 / 6.0
	})
	completionSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, completionPct.Get)

	syncFields := func() {
		form.SetField("name", nameSig.Peek())
		form.SetField("email", emailSig.Peek())
		form.SetField("password", passSig.Peek())
		form.SetField("age", ageSig.Peek())
		form.SetField("role", roleSig.Peek())
		if termsSig.Peek() {
			form.SetField("terms", "true")
		} else {
			form.SetField("terms", "false")
		}
	}

	submitForm := func() {
		syncFields()
		for _, f := range []string{"name", "email", "password", "age", "role", "terms"} {
			form.TouchField(f)
		}
		if !form.Validate() {
			submitted.Set(false)
			statusMsg.Set("Client schema rejected submission. Check highlighted fields.")
			a11y.Announce(ctx, "Validation errors present in signup form.", a11y.Assertive)
			a11yLog.Set("[Assertive] Validation errors present in signup form.")
			return
		}
		if strings.EqualFold(strings.TrimSpace(emailSig.Peek()), "taken@example.com") {
			form.ApplyRPCError(demoServer422Error{
				msg:    "HTTP 422 Unprocessable Entity",
				fields: map[string]string{"email": "server 422: taken@example.com is already registered"},
			})
			submitted.Set(false)
			statusMsg.Set("Simulated 422 RPC error mapped directly onto the email field via ApplyRPCError.")
			a11y.Announce(ctx, "Server rejected email: already registered.", a11y.Assertive)
			a11yLog.Set("[Assertive] Server 422 applied via validate.Form.ApplyRPCError.")
			return
		}
		submitted.Set(true)
		statusMsg.Set("Account verified for " + nameSig.Peek() + " (" + roleSig.Peek() + ").")
		a11y.Announce(ctx, "Account created successfully.", a11y.Polite)
		a11yLog.Set("[Polite] Account created successfully.")
	}

	hasErr := func(field string) rx.Getter[bool] {
		return func(t *rx.Track) bool { return form.FieldError(field).Get(t) != "" }
	}
	renderErr := func(field, errID string) h.Node {
		return h.If(hasErr(field), func(_ context.Context) h.Node {
			return h.P(
				h.ID(errID),
				h.Role("alert"),
				css.Style(css.Color(tokRoseHi), css.FontSizeXS(), css.Margin(css.Zero)),
				h.BindText(func(t *rx.Track) string { return form.FieldError(field).Get(t) }),
			)
		})
	}
	textField := func(field, label, typ, ph string, sig *rx.Signal[string]) h.Node {
		id := a11y.UseID(ctx, "d3-"+field)
		errID := a11y.UseID(ctx, "d3-"+field+"-err")
		return h.Div(
			colTightStyle,
			h.Label(css.Style(css.FontSizeXS(), css.FontSemibold(), css.Color(tokFgSoft)), h.HtmlFor(id), h.T(label)),
			h.Input(
				inputDarkStyle,
				css.When(hasErr(field), css.BorderColor(tokRose), css.Bg(tokRoseTint)),
				h.ID(id),
				h.Name(field),
				h.Type(typ),
				h.Placeholder(ph),
				h.BindValue(sig),
				h.Aria("describedby", errID),
				h.OnInput(func(_ h.Event) {
					form.SetField(field, sig.Peek())
					if form.FieldTouched(field).Peek() {
						form.Validate()
					}
				}),
				h.OnBlur(func(_ h.Event) {
					form.SetField(field, sig.Peek())
					form.TouchField(field)
					form.Validate()
				}),
			),
			renderErr(field, errID),
		)
	}

	roleID := a11y.UseID(ctx, "d3-role")
	roleErrID := a11y.UseID(ctx, "d3-role-err")
	termsID := a11y.UseID(ctx, "d3-terms")
	termsErrID := a11y.UseID(ctx, "d3-terms-err")

	return h.Div(
		colStackStyle,
		h.Div(
			surfacePanelStyle,
			colTightStyle,
			h.Div(
				rowBetweenStyle,
				h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.T("anim.NewSpringSignal Form Completion Meter")),
				h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
					return strconv.Itoa(int(math.Round(completionPct.Get(t)))) + "% ready"
				})),
			),
			h.Div(
				meterTrackStyle,
				h.Div(
					d3MeterFillStyle,
					h.Role("progressbar"),
					h.Aria("label", "Form completion progress"),
					css.BindPercent("--site-form-pct", completionSpring.Get),
				),
			),
		),
		h.Div(
			rowWrapStyle,
			h.Button(
				btnSmallStyle,
				h.Type("button"),
				h.Click(func() {
					nameSig.Set("Ada Lovelace")
					emailSig.Set("taken@example.com")
					passSig.Set("supersecret123")
					ageSig.Set("29")
					roleSig.Set("engineer")
					termsSig.Set(true)
					syncFields()
				}),
				h.T("Prefill 422 Conflict"),
			),
			h.Button(
				btnEmeraldStyle,
				h.Type("button"),
				h.Click(func() {
					nameSig.Set("Grace Hopper")
					emailSig.Set("grace@gopher.dev")
					passSig.Set("compiler-v1-rocks")
					ageSig.Set("35")
					roleSig.Set("architect")
					termsSig.Set(true)
					syncFields()
				}),
				h.T("Prefill Valid Data"),
			),
		),
		h.Form(
			colStackStyle,
			h.Attr("novalidate", "novalidate"),
			h.OnSubmit(func(ev h.Event) {
				ev.PreventDefault()
				submitForm()
			}),
			h.Div(
				grid2Style,
				textField("name", "Full Name", "text", "Ada Lovelace", nameSig),
				textField("email", "Email (try taken@example.com)", "email", "ada@example.com", emailSig),
				textField("password", "Password (min 8 chars)", "password", "••••••••", passSig),
				textField("age", "Age (18-120)", "number", "24", ageSig),
			),
			h.Div(
				grid2Style,
				h.Div(
					colTightStyle,
					h.Label(css.Style(css.FontSizeXS(), css.FontSemibold(), css.Color(tokFgSoft)), h.HtmlFor(roleID), h.T("Role")),
					h.Select(
						inputDarkStyle,
						css.When(hasErr("role"), css.BorderColor(tokRose)),
						h.ID(roleID),
						h.BindSelect(roleSig),
						h.Aria("describedby", roleErrID),
						h.OnChange(func(_ h.Event) {
							form.SetField("role", roleSig.Peek())
							form.TouchField("role")
							form.Validate()
						}),
						h.Option(h.Value(""), h.T("Select a role...")),
						h.Option(h.Value("engineer"), h.T("Systems Engineer")),
						h.Option(h.Value("architect"), h.T("Platform Architect")),
						h.Option(h.Value("designer"), h.T("Product Designer")),
					),
					renderErr("role", roleErrID),
				),
				h.Div(
					css.Style(css.DisplayFlex(), css.FlexCol(), css.JustifyCenter(), css.Gap(css.Var("--fw-space-xs"))),
					h.Label(
						css.Style(css.DisplayFlex(), css.ItemsCenter(), css.Gap(css.Var("--fw-space-sm")), css.FontSizeSM(), css.Color(tokFgSoft), css.CursorPointer()),
						h.HtmlFor(termsID),
						h.Input(
							h.ID(termsID),
							h.Type("checkbox"),
							h.BindChecked(termsSig),
							h.OnChange(func(_ h.Event) {
								if termsSig.Peek() {
									form.SetField("terms", "true")
								} else {
									form.SetField("terms", "false")
								}
								form.TouchField("terms")
								form.Validate()
							}),
						),
						h.T("Accept Terms of Service"),
					),
					renderErr("terms", termsErrID),
				),
			),
			h.Div(
				rowWrapStyle,
				h.Button(btnPrimaryStyle, h.Type("submit"), h.T("Validate & Submit")),
				h.Button(
					btnSecondaryStyle,
					h.Type("button"),
					h.Click(func() {
						nameSig.Set("")
						emailSig.Set("")
						passSig.Set("")
						ageSig.Set("24")
						roleSig.Set("")
						termsSig.Set(false)
						form.Reset()
						submitted.Set(false)
						statusMsg.Set("")
						a11yLog.Set("[Polite] Form reset.")
					}),
					h.T("Reset"),
				),
			),
			anim.Presence(
				func(t *rx.Track) bool { return statusMsg.Get(t) != "" },
				siteBannerTrans,
				func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
					return h.Div(
						h.Role("status"),
						bannerRoseStyle,
						rowBetweenStyle,
						css.When(submitted.Get,
							css.Bg(tokEmeraldTint),
							css.Color(tokEmeraldHi),
							css.BorderColor(tokEmerald),
						),
						h.Span(h.BindText(statusMsg.Get)),
						h.Span(chipStyle, h.BindText(func(t *rx.Track) string { return phase.Get(t).String() })),
					)
				},
			),
			h.Div(
				css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)),
				h.T("a11y.Announce live log: "),
				h.Span(css.Style(css.Color(tokCyanHi)), h.BindText(a11yLog.Get)),
			),
		),
	)
}

// -----------------------------------------------------------------------------
// Demo 04: i18n, CLDR Plurals & RTL Dashboard + Spring Gauge + Presence + MotionPref
// -----------------------------------------------------------------------------

func newSiteI18nBundle() *i18n.Bundle {
	b := i18n.NewBundle("en")

	b.AddCatalog("en", i18n.Catalog{
		Messages: map[string]string{
			"title":   "Global Operations Dashboard",
			"welcome": "Welcome back, {name}",
			"dir":     "Direction",
			"locale":  "English",
			"revenue": "Monthly Revenue",
			"updated": "Last Deployment",
			"synced":  "Replication Lag",
			"alerts":  "Alert Queue",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				One:   "{count} unread alert",
				Other: "{count} unread alerts",
			},
		},
	})

	b.AddCatalog("es", i18n.Catalog{
		Messages: map[string]string{
			"title":   "Panel de Operaciones Globales",
			"welcome": "Bienvenido de nuevo, {name}",
			"dir":     "Dirección",
			"locale":  "Español",
			"revenue": "Ingresos Mensuales",
			"updated": "Último Despliegue",
			"synced":  "Estado de Réplica",
			"alerts":  "Cola de Alertas",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				One:   "{count} alerta sin leer",
				Other: "{count} alertas sin leer",
			},
		},
	})

	b.AddCatalog("de", i18n.Catalog{
		Messages: map[string]string{
			"title":   "Globales Betriebs-Dashboard",
			"welcome": "Willkommen zurück, {name}",
			"dir":     "Richtung",
			"locale":  "Deutsch",
			"revenue": "Monatsumsatz",
			"updated": "Letztes Deployment",
			"synced":  "Replikationsstatus",
			"alerts":  "Meldungswarteschlange",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				One:   "{count} ungelesene Meldung",
				Other: "{count} ungelesene Meldungen",
			},
		},
	})

	b.AddCatalog("ar", i18n.Catalog{
		Messages: map[string]string{
			"title":   "لوحة العمليات العالمية",
			"welcome": "مرحبًا بعودتك، {name}",
			"dir":     "الاتجاه",
			"locale":  "العربية",
			"revenue": "الإيرادات الشهرية",
			"updated": "آخر نشر",
			"synced":  "حالة المزامنة",
			"alerts":  "قائمة التنبيهات",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				Zero:  "لا توجد تنبيهات غير مقروءة ({count})",
				One:   "تنبيه واحد غير مقروء ({count})",
				Two:   "تنبيهان غير مقروءين ({count})",
				Few:   "{count} تنبيهات غير مقروءة",
				Many:  "{count} تنبيهًا غير مقروء",
				Other: "{count} تنبيه غير مقروء",
			},
		},
	})

	b.AddCatalog("ru", i18n.Catalog{
		Messages: map[string]string{
			"title":   "Панель глобальных операций",
			"welcome": "С возвращением, {name}",
			"dir":     "Направление",
			"locale":  "Русский",
			"revenue": "Месячная выручка",
			"updated": "Последний релиз",
			"synced":  "Статус синхронизации",
			"alerts":  "Очередь уведомлений",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				One:   "{count} непрочитанное уведомление",
				Few:   "{count} непрочитанных уведомления",
				Many:  "{count} непрочитанных уведомлений",
				Other: "{count} непрочитанного уведомления",
			},
		},
	})

	return b
}

var (
	siteI18nBundle    = newSiteI18nBundle()
	d4AlertFillStyle  = css.Style(meterFillBaseStyle, css.Width(css.Length("var(--site-i18n-alert-pct, 12%)")))
	d4MetricCardStyle = css.Style(
		css.Bg(tokBg),
		css.Border("1px solid "+tokBorder),
		css.Radius(css.Var("--fw-radius-md")),
		css.Padding(css.Rem(0.95)),
		css.RawDecl("border-inline-start", "4px solid "+tokCyan),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-xs")),
	)
)

func renderDemo04I18n(ctx context.Context) h.Node {
	ctx = i18n.WithBundle(ctx, siteI18nBundle)
	alerts := rx.New(3.0)
	revenue := rx.New(128450.75)
	updatedAt := rx.New(time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC))
	syncLag := rx.New(-4.0)

	reducedMotion := anim.MotionPreference(ctx)
	alertSpring := anim.NewSpringSignal(ctx, anim.SpringBouncy, func(t *rx.Track) float64 {
		pct := (alerts.Get(t) / 25.0) * 100.0
		if pct < 0 {
			return 0
		}
		if pct > 100 {
			return 100
		}
		return pct
	})

	dtOpts := intl.DateTimeOptions{
		DateStyle: "medium",
		TimeStyle: "short",
		TimeZone:  "UTC",
	}

	locales := []struct {
		code  string
		label string
	}{
		{"en", "English (LTR)"},
		{"es", "Español (LTR)"},
		{"de", "Deutsch (LTR)"},
		{"ar", "العربية (RTL)"},
		{"ru", "Русский (Slavic CLDR)"},
	}

	locBtns := make([]h.Item, 0, len(locales))
	for _, opt := range locales {
		code := opt.code
		isActive := func(t *rx.Track) bool { return i18n.Locale(ctx).Get(t) == code }
		locBtns = append(locBtns, h.Button(
			btnSmallStyle,
			h.Type("button"),
			css.When(isActive, css.Bg(tokCyan), css.Color(tokCyanInk), css.BorderColor(tokCyanHi)),
			h.Click(func() { i18n.SetLocale(ctx, code) }),
			h.T(opt.label),
		))
	}

	quickCounts := []float64{0, 1, 2, 3, 5, 11, 21}
	countBtns := make([]h.Item, 0, len(quickCounts)+2)
	for _, c := range quickCounts {
		cv := c
		countBtns = append(countBtns, h.Button(
			btnSmallStyle,
			h.Type("button"),
			css.When(func(t *rx.Track) bool { return alerts.Get(t) == cv },
				css.Bg(tokCobalt), css.Color("#FFFFFF"), css.BorderColor(tokCyanHi),
			),
			h.Click(func() { alerts.Set(cv) }),
			h.T(strconv.Itoa(int(cv))),
		))
	}
	countBtns = append(countBtns,
		h.Button(btnSmallStyle, h.Type("button"), h.Click(func() {
			alerts.Update(func(n float64) float64 {
				if n <= 0 {
					return 0
				}
				return n - 1
			})
		}), h.T("-1")),
		h.Button(btnEmeraldStyle, h.Type("button"), h.Click(func() {
			alerts.Update(func(n float64) float64 { return n + 1 })
		}), h.T("+1")),
	)

	return h.Div(
		colStackStyle,
		h.Div(
			rowBetweenStyle,
			h.Div(rowWrapStyle, h.Fragment(locBtns...)),
			h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
				if reducedMotion.Get(t) {
					return "MotionPref: Reduced (snaps)"
				}
				return "MotionPref: Full Springs"
			})),
		),
		anim.Presence(
			func(t *rx.Track) bool { return i18n.Locale(ctx).Get(t) != "en" },
			siteBannerTrans,
			func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					bannerInfoStyle,
					rowBetweenStyle,
					css.When(func(t *rx.Track) bool { return i18n.BindDir(ctx)(t) == "rtl" },
						css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber),
					),
					h.Span(h.BindText(func(t *rx.Track) string {
						loc := i18n.Locale(ctx).Get(t)
						if i18n.BindDir(ctx)(t) == "rtl" {
							return "RTL Layout Active (dir=\"rtl\") · Logical border-inline-start flipped automatically for " + loc
						}
						if loc == "ru" {
							return "Slavic CLDR Plural Rules Active (one / few / many / other) for Russian"
						}
						return "Locale switched live to " + loc + " without page reload"
					})),
					h.Span(chipStyle, h.BindText(func(t *rx.Track) string { return phase.Get(t).String() })),
				)
			},
		),
		h.Div(
			surfacePanelStyle,
			colStackStyle,
			h.BindAttr("dir", i18n.BindDir(ctx)),
			h.BindAttr("lang", i18n.Locale(ctx).Get),
			h.Div(
				rowBetweenStyle,
				h.Div(
					colTightStyle,
					h.H3(css.Style(css.Margin(css.Zero), css.FontSizeXL(), css.FontBold()), h.BindText(i18n.BindT(ctx, "title"))),
					h.P(css.Style(css.Margin(css.Zero), css.FontSizeSM(), css.Color(tokMuted)), h.BindText(i18n.BindT(ctx, "welcome", i18n.Str("name", "Amira")))),
				),
				h.Span(
					badgeEmeraldStyle,
					h.BindText(func(t *rx.Track) string {
						return i18n.BindT(ctx, "locale")(t) + " · dir=" + i18n.BindDir(ctx)(t)
					}),
				),
			),
			h.Div(
				grid2Style,
				h.Div(
					d4MetricCardStyle,
					h.Div(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.BindText(i18n.BindT(ctx, "revenue"))),
					h.Div(css.Style(css.FontSizeXL(), css.FontBold(), css.FontMono()), h.BindText(i18n.BindCurrency(ctx, "USD", revenue.Get))),
				),
				h.Div(
					d4MetricCardStyle,
					h.Div(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.BindText(i18n.BindT(ctx, "updated"))),
					h.Div(css.Style(css.FontSizeBase(), css.FontSemibold()), h.BindText(i18n.BindDateTime(ctx, updatedAt.Get, dtOpts))),
				),
				h.Div(
					d4MetricCardStyle,
					h.Div(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.BindText(i18n.BindT(ctx, "synced"))),
					h.Div(css.Style(css.FontSizeBase(), css.FontSemibold()), h.BindText(i18n.BindRelativeTime(ctx, syncLag.Get, intl.UnitMinute))),
				),
				h.Div(
					d4MetricCardStyle,
					h.Div(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.BindText(i18n.BindT(ctx, "alerts"))),
					h.Div(css.Style(css.FontSizeLG(), css.FontBold(), css.Color(tokCyanHi)), h.BindText(i18n.BindPlural(ctx, "alerts.unread", alerts.Get))),
					h.Div(
						meterTrackStyle,
						h.Div(
							d4AlertFillStyle,
							h.Role("progressbar"),
							h.Aria("label", "Alert queue spring gauge"),
							css.BindPercent("--site-i18n-alert-pct", alertSpring.Get),
						),
					),
				),
			),
		),
		h.Div(
			rowWrapStyle,
			h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T("Test CLDR plural rules & spring alert gauge (try 0, 1, 2, 3, 5, 11, 21 in AR/RU):")),
			h.Fragment(countBtns...),
		),
	)
}
