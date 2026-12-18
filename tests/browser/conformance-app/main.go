//go:build js && wasm

package main

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type listItem struct {
	ID    string
	Label string
}

var portalThemeKey = rx.NewContextKey[string]("portal.theme")

func main() {
	_ = app.Mount("#app", conformanceRoot)
}

func conformanceRoot(ctx context.Context) h.Node {
	// 1. Signal / Memo diamond counter
	a := rx.New(1)
	b := rx.NewMemo(ctx, func(t *rx.Track) int { return a.Get(t) * 2 })
	c := rx.NewMemo(ctx, func(t *rx.Track) int { return a.Get(t) * 3 })
	var dEvals atomic.Int64
	d := rx.NewMemo(ctx, func(t *rx.Track) int {
		dEvals.Add(1)
		return b.Get(t) + c.Get(t)
	})

	// 2. h.If / h.Switch toggle
	showIf := rx.New(true)
	switchTab := rx.New("alpha")

	// 3. h.For keyed list + rx.Selector
	nextListID := 4
	items := rx.NewKeyedListEqual(
		[]listItem{
			{ID: "1", Label: "One"},
			{ID: "2", Label: "Two"},
			{ID: "3", Label: "Three"},
		},
		func(it listItem) string { return it.ID },
		func(x, y listItem) bool { return x == y },
	)
	selectedID := rx.New("")
	sel := rx.NewSelector(ctx, selectedID.Get)

	// 4. Controlled inputs + h.Submit
	nameSig := rx.New("")
	agreeSig := rx.New(false)
	planSig := rx.New("free")
	formOutput := rx.New("")
	submitCount := rx.New(0)

	// 6. h.Suspense + async h.Await
	susSeq := rx.New(0)
	asyncRes := rx.NewResourceSource(ctx, susSeq.Get, func(fctx context.Context, seq int) (string, error) {
		if seq == 0 {
			return "Initial Async Ready", nil
		}
		select {
		case <-time.After(120 * time.Millisecond):
			return "Async Payload #" + strconv.Itoa(seq), nil
		case <-fctx.Done():
			return "", fctx.Err()
		}
	})

	// 7. h.Portal modal with provided context
	showPortal := rx.New(false)
	portalCtx := rx.Provide(ctx, portalThemeKey, "Portal Context Active")

	// 8. a11y.Announce + css.When sublayer cascade
	announceSeq := 0
	whenLow := rx.New(true)
	whenHigh := rx.New(false)
	cascadeBase := css.Style(css.Padding(css.Px(8)), css.Color("#ffffff"))

	// 9. Non-bubbling <dialog> OnClose
	var dlgRef h.ElRef
	dlgCloseCount := rx.New(0)

	return h.Div(
		h.ID("conformance-root"),
		h.H1(h.Text("GoWebFrameWerks Conformance App")),

		// 1. Signal / Memo diamond
		h.Section(
			h.TestID("sec-diamond"),
			h.Span(h.TestID("diamond-a"), h.BindInt(a.Get)),
			h.Span(h.TestID("diamond-val"), h.BindInt(d.Get)),
			h.Span(h.TestID("diamond-evals"), h.BindText(func(t *rx.Track) string {
				_ = d.Get(t)
				return strconv.FormatInt(dEvals.Load(), 10)
			})),
			h.Button(h.TestID("diamond-inc"), h.Text("Inc Diamond"), h.Click(func() {
				a.Update(func(v int) int { return v + 1 })
			})),
		),

		// 2. h.If / h.Switch
		h.Section(
			h.TestID("sec-control"),
			h.Button(h.TestID("toggle-if"), h.Text("Toggle If"), h.Click(func() {
				showIf.Update(func(v bool) bool { return !v })
			})),
			h.IfElse(showIf.Get,
				func(_ context.Context) h.Node { return h.Span(h.TestID("if-branch"), h.Text("Visible")) },
				func(_ context.Context) h.Node { return h.Span(h.TestID("else-branch"), h.Text("Hidden")) },
			),
			h.Button(h.TestID("switch-alpha"), h.Text("Alpha"), h.Click(func() { switchTab.Set("alpha") })),
			h.Button(h.TestID("switch-beta"), h.Text("Beta"), h.Click(func() { switchTab.Set("beta") })),
			h.Button(h.TestID("switch-gamma"), h.Text("Gamma"), h.Click(func() { switchTab.Set("gamma") })),
			h.Switch(switchTab.Get,
				h.Case("alpha", func(_ context.Context) h.Node { return h.Span(h.TestID("switch-panel"), h.Text("Panel Alpha")) }),
				h.Case("beta", func(_ context.Context) h.Node { return h.Span(h.TestID("switch-panel"), h.Text("Panel Beta")) }),
				h.Default[string](func(_ context.Context) h.Node { return h.Span(h.TestID("switch-panel"), h.Text("Panel Default")) }),
			),
		),

		// 3. h.For keyed list
		h.Section(
			h.TestID("sec-for"),
			h.Button(h.TestID("list-append"), h.Text("Append"), h.Click(func() {
				id := strconv.Itoa(nextListID)
				nextListID++
				items.Append(listItem{ID: id, Label: "Item " + id})
			})),
			h.Button(h.TestID("list-swap"), h.Text("Swap"), h.Click(func() {
				if n := items.PeekLen(); n >= 2 {
					items.Swap(0, n-1)
				}
			})),
			h.Button(h.TestID("list-remove-first"), h.Text("Remove First"), h.Click(func() {
				all := items.PeekAll()
				if len(all) > 0 {
					items.RemoveKey(all[0].ID)
				}
			})),
			h.Button(h.TestID("list-clear"), h.Text("Clear"), h.Click(func() {
				items.Clear()
			})),
			h.Ul(
				h.TestID("for-list"),
				h.For(items, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
					it := item.Peek()
					id := it.ID
					return h.Li(
						h.TestID("list-row-"+id),
						h.Data("row-id", id),
						h.BindAttr("data-selected", func(t *rx.Track) string {
							if sel.Is(t, id) {
								return "true"
							}
							return "false"
						}),
						h.Span(h.Text(it.Label)),
						h.Button(
							h.TestID("select-"+id),
							h.Text("Select "+id),
							h.Click(func() { selectedID.Set(id) }),
						),
					)
				}),
			),
		),

		// 4. Controlled inputs + h.Submit
		h.Section(
			h.TestID("sec-form"),
			h.Form(
				h.Submit(func() {
					submitCount.Update(func(v int) int { return v + 1 })
					chk := "false"
					if agreeSig.Peek() {
						chk = "true"
					}
					formOutput.Set(nameSig.Peek() + "|" + chk + "|" + planSig.Peek())
				}),
				h.Label(h.HtmlFor("ctrl-name"), h.Text("Name")),
				h.Input(h.ID("ctrl-name"), h.TestID("ctrl-name"), h.Type("text"), h.Placeholder("Your name"), h.BindValue(nameSig)),
				h.Label(
					h.Text("Agree Terms"),
					h.Input(h.TestID("ctrl-agree"), h.Type("checkbox"), h.BindChecked(agreeSig)),
				),
				h.Select(
					h.TestID("ctrl-plan"),
					h.Aria("label", "Plan"),
					h.BindSelect(planSig),
					h.Option(h.Value("free"), h.Text("Free")),
					h.Option(h.Value("pro"), h.Text("Pro")),
					h.Option(h.Value("enterprise"), h.Text("Enterprise")),
				),
				h.Button(h.TestID("form-submit"), h.Type("submit"), h.Text("Submit Form")),
			),
			h.Span(h.TestID("form-output"), h.BindText(formOutput.Get)),
			h.Span(h.TestID("form-submit-count"), h.BindInt(submitCount.Get)),
		),

		// 5. h.ErrorBoundary trigger & reset
		h.Section(
			h.TestID("sec-eb"),
			h.ErrorBoundary(
				func(err error, reset func()) h.Node {
					return h.Div(
						h.TestID("eb-fallback"),
						h.Span(h.Text("Caught: "+err.Error())),
						h.Button(h.TestID("eb-reset"), h.Text("Reset Error"), h.Click(func() {
							reset()
						})),
					)
				},
				func(_ context.Context) h.Node {
					return h.Div(
						h.TestID("eb-healthy"),
						h.Span(h.Text("Boundary Healthy")),
						h.Button(h.TestID("eb-trigger"), h.Text("Trigger Error"), h.Click(func() {
							panic("ui-boom")
						})),
					)
				},
			),
		),

		// 6. h.Suspense + async h.Await
		h.Section(
			h.TestID("sec-suspense"),
			h.Button(h.TestID("sus-reload"), h.Text("Reload Async"), h.Click(func() {
				susSeq.Update(func(v int) int { return v + 1 })
			})),
			h.Suspense(
				h.Span(h.TestID("sus-fallback"), h.Text("Loading async...")),
				func(_ context.Context) h.Node {
					return h.Await(asyncRes, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.Span(h.TestID("sus-resolved"), h.BindText(v.Get))
					})
				},
			),
		),

		// 7. h.Portal modal
		h.Section(
			h.TestID("sec-portal"),
			h.Button(h.TestID("portal-open"), h.Text("Open Portal"), h.Click(func() {
				showPortal.Set(true)
			})),
			h.If(showPortal.Get, func(_ context.Context) h.Node {
				return h.Portal("#portal-root", func(_ context.Context) h.Node {
					return h.Div(
						h.TestID("portal-modal"),
						h.Role("dialog"),
						h.Span(h.Text(rx.MustUse(portalCtx, portalThemeKey))),
						h.Button(h.TestID("portal-close"), h.Text("Close Portal"), h.Click(func() {
							showPortal.Set(false)
						})),
					)
				})
			}),
		),

		// 8. a11y.Announce + css.When sublayer cascade
		h.Section(
			h.TestID("sec-a11y-css"),
			h.Button(h.TestID("a11y-announce-btn"), h.Text("Announce"), h.Click(func() {
				announceSeq++
				a11y.Announce(ctx, "Announcement #"+strconv.Itoa(announceSeq), a11y.Polite)
			})),
			h.Button(h.TestID("css-cascade-btn"), h.Text("Activate High Layer"), h.Click(func() {
				whenHigh.Set(true)
			})),
			h.Div(
				h.TestID("cascade-box"),
				cascadeBase,
				css.When(whenLow.Get, css.Bg("rgb(220, 38, 38)")),
				css.When(whenHigh.Get, css.Bg("rgb(22, 163, 74)")),
				h.Text("Cascade Target"),
			),
		),

		// 9. Non-bubbling <dialog> OnClose event
		h.Section(
			h.TestID("sec-dialog"),
			h.Button(h.TestID("dialog-open"), h.Text("Open Dialog"), h.Click(func() {
				dlgRef.ShowModal()
			})),
			h.Span(h.TestID("dialog-close-count"), h.BindInt(dlgCloseCount.Get)),
			h.Dialog(
				h.TestID("test-dialog"),
				h.Ref(&dlgRef),
				h.OnClose(func(_ h.Event) {
					dlgCloseCount.Update(func(v int) int { return v + 1 })
				}),
				h.Span(h.Text("Native Dialog")),
				h.Button(h.TestID("dialog-close"), h.Text("Close Dialog"), h.Click(func() {
					dlgRef.Close()
				})),
			),
		),
	)
}
