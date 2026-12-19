//go:build !js || !wasm

package fuzzhydrate

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func buildTreeApp(spec *treeSpec) *app.App {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		return spec.build(ctx)
	})
	return app.New(mux, app.WithBuildHash("fuzz-hydrate-1"))
}

// assertRoundTrip verifies:
//  1. SSR succeeds and contains the #app[data-fw-root="app"] container.
//  2. testkit.Env.HydrateSSR succeeds with zero mismatches.
//  3. The hydrated DOM canonical HTML equals the SSR app-root inner canonical HTML.
//  4. After each random signal mutation + Flush, the live hydrated DOM canonical HTML
//     equals a fresh SSR render of the mutated state.
//  5. env.AssertNoLeaks reports zero leaked owners, frame subscribers, or goroutines.
func assertRoundTrip(t testing.TB, spec *treeSpec, mutateTape *byteTape, mutations int) {
	t.Helper()

	a := buildTreeApp(spec)
	env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/"))

	ssr0 := env.RenderSSR("/")
	ssrInner0, ok := extractAppRootInner(ssr0.HTML)
	if !ok {
		t.Fatalf("extractAppRootInner failed: missing #app root in SSR HTML (%d bytes)", len(ssr0.HTML))
	}

	dom := env.HydrateSSR("/")
	got0 := canonicalizeHTML(dom.HTML())
	want0 := canonicalizeHTML(ssrInner0)
	if got0 != want0 {
		t.Fatalf("initial hydrate HTML mismatch:\ngot  %q\nwant %q\n(raw SSR inner: %q)\n(raw DOM HTML:  %q)",
			got0, want0, ssrInner0, dom.HTML())
	}

	for step := 1; step <= mutations; step++ {
		spec.state.mutate(mutateTape, step)
		env.Flush()

		ssrN := testkit.RenderSSR(t, a, "/")
		ssrInnerN, ok := extractAppRootInner(ssrN.HTML)
		if !ok {
			t.Fatalf("step %d: extractAppRootInner failed on fresh SSR", step)
		}
		gotN := canonicalizeHTML(dom.HTML())
		wantN := canonicalizeHTML(ssrInnerN)
		if gotN != wantN {
			t.Fatalf("step %d: post-mutation HTML mismatch:\ngot  %q\nwant %q\n(raw SSR inner: %q)\n(raw DOM HTML:  %q)",
				step, gotN, wantN, ssrInnerN, dom.HTML())
		}
	}

	env.AssertNoLeaks()
}

func TestHydrateRoundTripRandomTrees(t *testing.T) {
	const numSeeds = 64
	const mutationsPerSeed = 6

	for seed := uint64(1); seed <= numSeeds; seed++ {
		t.Run(fmt.Sprintf("seed_%02d", seed), func(t *testing.T) {
			treeTape := seedTape(seed, 512)
			mutTape := seedTape(seed^0x5a5a5a5a5a5a5a5a, 512)
			spec := generateTreeSpec(treeTape, 4, true, true)
			assertRoundTrip(t, spec, mutTape, mutationsPerSeed)
		})
	}
}

func TestHydrateRoundTripEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		build func() (*treeSpec, *byteTape)
	}{
		{
			name: "nested_cond_in_for",
			build: func() (*treeSpec, *byteTape) {
				st := &treeState{}
				list := st.newList([]listRow{
					{key: "a", label: "one", count: 1},
					{key: "b-->c", label: "<tag>&\"", count: 2},
					{key: "row with space", label: "café", count: -5},
				})
				show := st.newBool(true)
				return &treeSpec{
					state: st,
					nodes: []nodeSpec{
						{
							kind:    nkCond,
							boolSig: show,
							thenB: []nodeSpec{
								{kind: nkFor, listSig: list, rowTmpl: nkElem},
							},
							elseB: []nodeSpec{
								{kind: nkText, text: "empty"},
							},
						},
					},
				}, seedTape(101, 256)
			},
		},
		{
			name: "dynamic_attrs_and_url_sanitization",
			build: func() (*treeSpec, *byteTape) {
				st := &treeState{}
				u := st.newURL("javascript:alert(1)")
				txt := st.newText(`a & b <c> "d" 'e'`)
				hid := st.newBool(true)
				return &treeSpec{
					state: st,
					nodes: []nodeSpec{
						{
							kind:    nkAnchor,
							urlSig:  u,
							textSig: txt,
							attrs:   []attrSpec{{name: "title", dyn: txt}},
						},
						{
							kind:     nkElem,
							tag:      "div",
							attrs:    []attrSpec{{name: "hidden", bdyn: hid}},
							hasStyle: true,
							whenSig:  hid,
							cssVar:   st.newCSSVar("8px"),
							children: []nodeSpec{{kind: nkBindText, textSig: txt}},
						},
					},
				}, seedTape(202, 256)
			},
		},
		{
			name: "switch_with_default_branch",
			build: func() (*treeSpec, *byteTape) {
				st := &treeState{}
				cs := st.newCase(99) // hits default
				return &treeSpec{
					state: st,
					nodes: []nodeSpec{
						{
							kind:    nkSwitch,
							caseSig: cs,
							cases: [][]nodeSpec{
								{{kind: nkBindText, textSig: st.newText("case0")}},
								{{kind: nkBindInt, intSig: st.newInt(42)}},
								{{kind: nkVoid, tag: "hr"}},
							},
						},
					},
				}, seedTape(303, 256)
			},
		},
		{
			name: "rawtext_textarea_bind_text",
			build: func() (*treeSpec, *byteTape) {
				st := &treeState{}
				txt := st.newText("hello <textarea> & \"quotes\"")
				return &treeSpec{
					state: st,
					nodes: []nodeSpec{
						{kind: nkTextarea, textSig: txt},
					},
				}, seedTape(404, 256)
			},
		},
		{
			name: "error_boundary_and_suspense",
			build: func() (*treeSpec, *byteTape) {
				st := &treeState{}
				txt := st.newText("inside")
				return &treeSpec{
					state: st,
					nodes: []nodeSpec{
						{
							kind: nkErrorBoundary,
							children: []nodeSpec{
								{
									kind: nkSuspense,
									children: []nodeSpec{
										{kind: nkBindText, textSig: txt},
									},
								},
							},
						},
					},
				}, seedTape(505, 256)
			},
		},
		{
			name: "bind_value_and_bind_checked",
			build: func() (*treeSpec, *byteTape) {
				st := &treeState{}
				val := st.newInput("initial")
				chk := st.newCheck(true)
				return &treeSpec{
					state: st,
					nodes: []nodeSpec{
						{kind: nkInputVal, textSig: val},
						{kind: nkInputCheck, boolSig: chk},
					},
				}, seedTape(606, 256)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, mutTape := tc.build()
			assertRoundTrip(t, spec, mutTape, 8)
		})
	}
}

func TestHydrateRoundTripTextareaBindTextAfterMutation(t *testing.T) {
	st := &treeState{}
	txt := st.newText("initial")
	spec := &treeSpec{
		state: st,
		nodes: []nodeSpec{
			{kind: nkTextarea, textSig: txt},
		},
	}
	a := buildTreeApp(spec)
	env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/"))
	dom := env.HydrateSSR("/")

	// Mutate to empty string and verify HTML matches fresh SSR.
	txt.Set("")
	env.Flush()

	ssr := testkit.RenderSSR(t, a, "/")
	inner, ok := extractAppRootInner(ssr.HTML)
	if !ok {
		t.Fatal("missing app root")
	}
	got := canonicalizeHTML(dom.HTML())
	want := canonicalizeHTML(inner)
	if got != want {
		t.Fatalf("textarea empty mutation mismatch:\ngot  %q\nwant %q", got, want)
	}
	env.AssertNoLeaks()
}

func TestSSRBindPropDoubleValidationBug(t *testing.T) {
	t.Skip("BUG: css.BindProp escapes value with EscapeCSS before css.Sink.AddVarRule re-validates it, panicking on valid-by-ValidateCSSValue strings like \"a<b\" (css/style.go:252, css/global.go:254)")
	// Minimal repro:
	// "a<b" passes css.ValidateCSSValue, but css.BindProp returns css.EscapeCSS("a<b")
	// which contains backslash escapes. SSR then passes that escaped string to
	// css.Sink.AddVarRule, which panics with FW-SEC-RAW-CSS-ESCAPE.
	if err := css.ValidateCSSValue("a<b"); err != nil {
		t.Fatalf("precondition failed: ValidateCSSValue(%q) returned %v", "a<b", err)
	}
	val := rx.New("a<b")
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(css.BindProp("--fw-x", val.Get), h.T("ok"))
	})
	a := app.New(mux, app.WithBuildHash("css-bug"))
	_ = testkit.RenderSSR(t, a, "/")
}

func TestHydrateRawHTMLSiblingMismatchBug(t *testing.T) {
	t.Skip("BUG: testkit hydrator does not advance childCursor past RawHTMLNode elements, causing FW-HYDRATE-MISMATCH on any following static sibling element (testkit/hydrate.go:388)")
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			h.RawHTML(sanitize.TrustedHTML("<b>raw</b>")),
			h.Hr(),
		)
	})
	a := app.New(mux, app.WithBuildHash("rawhtml-bug"))
	dom := testkit.RoundTripHydrate(t, a, "/")
	_ = dom
}

func TestHydrateMismatchRecoveryEmitsCodedWarning(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		count := rx.New(7)
		return h.Div(
			h.Attr("data-testid", "wrap"),
			h.P(h.BindInt(count.Get)),
			h.Button(h.Type("button"), h.T("Go"), h.Click(func() {})),
			h.Span(h.RawHTML(sanitize.TrustedHTML("<em>ok</em>")), css.Style(css.Color("red"))),
		)
	})
	a := app.New(mux, app.WithBuildHash("mismatch-test"))

	cases := []struct {
		name   string
		mutate func(string) string
	}{
		{
			name: "missing_app_root",
			mutate: func(s string) string {
				s = strings.ReplaceAll(s, `data-fw-root="app"`, `data-other="x"`)
				return strings.ReplaceAll(s, `id="app"`, `id="gone"`)
			},
		},
		{
			name: "corrupted_scope_attr",
			mutate: func(s string) string {
				return strings.Replace(s, `data-fw="1"`, `data-fw="999"`, 1)
			},
		},
		{
			name: "dropped_text_comment_marker",
			mutate: func(s string) string {
				return strings.Replace(s, `<!--$0-->`, ``, 1)
			},
		},
		{
			name: "wrong_tag_inside_root",
			mutate: func(s string) string {
				return strings.Replace(s, `<button`, `<article`, 1)
			},
		},
		{
			name: "truncated_after_app_root",
			mutate: func(s string) string {
				idx := strings.Index(s, `data-fw-root="app">`)
				if idx < 0 {
					return ""
				}
				return s[:idx+len(`data-fw-root="app">`)+10]
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/", tc.mutate)
			if dom == nil {
				t.Fatal("RoundTripHydrateMismatch returned nil TestDOM")
			}
			if len(warns) == 0 {
				t.Fatalf("expected coded %s warning for %s, got none", errcode.HydrateMismatch, tc.name)
			}
			wantPrefix := "[" + string(errcode.HydrateMismatch) + "]"
			for i, w := range warns {
				if !strings.HasPrefix(w, wantPrefix) {
					t.Errorf("warning[%d] got %q, want prefix %q", i, w, wantPrefix)
				}
			}
		})
	}
}

func FuzzHydrateRoundTrip(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	f.Add([]byte{0xff, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66})
	f.Add([]byte{12, 0, 14, 1, 13, 2, 15, 3, 16, 4, 6, 5, 7, 6})
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			data = data[:4096]
		}
		split := len(data) / 2
		treeTape := newByteTape(data[:split])
		mutTape := newByteTape(data[split:])
		spec := generateTreeSpec(treeTape, 3, true, true)
		assertRoundTrip(t, spec, mutTape, 3)
	})
}
